package desktopdevice

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

const (
	maxActiveReads = 4
	queuedReadTTL  = 15 * time.Minute
	runningReadTTL = 2 * time.Minute
	localProject   = "p.id = ? AND p.tenant_id = ? AND p.user_id = ? AND p.storage_mode = 'local'"
	activeDevice   = "d.revoked_at IS NULL AND d.credential_digest IS NOT NULL"
	deviceMember   = "EXISTS (" + activeMemberQuery + " AND m.tenant_id = d.tenant_id AND m.user_id = d.user_id AND m.role IN ?)"
)

var (
	errProjectNotFound = errors.New("local project not found")
	errJobNotFound     = errors.New("read job not found or no longer active")
	errAlreadyBound    = errors.New("local project is bound to another device")
	errNotBound        = errors.New("local project has no authorized device")
	errQueueFull       = errors.New("local project read queue is full")
)

type projectBinding struct {
	DeviceID   string `json:"device_id"`   // 登记的设备 ID。
	DeviceName string `json:"device_name"` // 设备列表中的名称。
	Online     bool   `json:"online"`      // 未撤销且最近有有效心跳。
}

type bindingRow struct {
	BindingID  string     // 本次绑定的标识，解绑重绑会换 ID。
	DeviceID   string     // 登记的设备 ID。
	DeviceName string     // 设备列表中的名称。
	LastSeenAt *time.Time // 最近一次设备心跳。
	RevokedAt  *time.Time // 撤销后保留绑定显示，供网页解绑。
}

type projectReadJob struct {
	ID        string    `json:"id"`                // 单次只读任务 ID。
	Path      string    `json:"path"`              // 项目内相对文件名。
	Status    string    `json:"status"`            // 当前状态，过期时从持久期限推导。
	Content   *string   `json:"content,omitempty"` // 成功读取的文本，失败不保存详情。
	CreatedAt time.Time `json:"created_at"`        // 网页发起时间。
}

type claimedReadJob struct {
	ID        string `json:"id"`         // 交付结果时使用的任务 ID。
	ProjectID string `json:"project_id"` // 设备本机用此 ID 查找已授权目录。
	Path      string `json:"path"`       // 需要读取的相对文件名。
}

type deviceOwner struct {
	ID       string // 设备 ID。
	TenantID uint64 // 配对时固定的空间。
	UserID   string // 配对时固定的账号。
}

// 网页项目权限与设备共用同一个归属条件。当前账号必须有活跃空间成员身份。
func checkLocalProject(db *gorm.DB, projectID string, owner types.Caller, required types.TenantRole) (types.TenantRole, error) {
	var role types.TenantRole
	result := db.Raw(activeMemberQuery+` AND m.tenant_id = ? AND m.user_id = ?`, owner.TenantID, owner.UserID).Scan(&role)
	if result.Error != nil {
		return "", result.Error
	}
	if !role.HasPermission(required) {
		return "", errForbidden
	}
	result = db.Raw(`SELECT p.id FROM projects AS p WHERE `+localProject, projectID, owner.TenantID, owner.UserID).Scan(new(string))
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected == 0 {
		return "", errProjectNotFound
	}
	return role, nil
}

// PostgreSQL 锁住设备行，与撤销、解绑和该设备的任务变更排队。SQLite 在读取前先取得写锁，避免读事务升级冲突。
func projectWrite(db *gorm.DB, work func(*gorm.DB) error) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if tx.Dialector.Name() == "sqlite" {
			if err := tx.Exec(`UPDATE local_project_bindings SET device_id = device_id WHERE FALSE`).Error; err != nil {
				return err
			}
		}
		return work(tx)
	})
}

func lockDevice(db *gorm.DB, credential string) (deviceOwner, error) {
	var owner deviceOwner
	query := `SELECT d.id, d.tenant_id, d.user_id FROM desktop_devices AS d WHERE d.credential_digest = ? AND ` + activeDevice + ` AND ` + deviceMember
	if db.Dialector.Name() == "postgres" {
		query += ` FOR UPDATE OF d`
	}
	result := db.Raw(query, secretDigest(credential), connectRoles).Scan(&owner)
	if result.Error != nil {
		return owner, result.Error
	}
	if result.RowsAffected == 0 {
		return owner, errInvalidCredential
	}
	return owner, nil
}

func findProjectBinding(db *gorm.DB, projectID string, owner types.Caller, lock bool) (bindingRow, error) {
	var binding bindingRow
	query := `SELECT b.id AS binding_id, d.id AS device_id, d.name AS device_name, d.last_seen_at, d.revoked_at
		FROM local_project_bindings AS b JOIN desktop_devices AS d ON d.id = b.device_id
		WHERE b.project_id = ? AND d.tenant_id = ? AND d.user_id = ?`
	if lock && db.Dialector.Name() == "postgres" {
		query += ` FOR UPDATE OF d`
	}
	err := db.Raw(query, projectID, owner.TenantID, owner.UserID).Scan(&binding).Error
	return binding, err
}

func (storage store) bindProject(ctx context.Context, credential, projectID string) error {
	return projectWrite(storage.db.WithContext(ctx), func(tx *gorm.DB) error {
		owner, err := lockDevice(tx, credential)
		if err != nil {
			return err
		}
		// 只允许替换已撤销的旧绑定。新绑定使用不同 ID，旧任务不能跟过去。
		if err := tx.Exec(`DELETE FROM local_project_bindings AS b WHERE b.project_id = ?
			AND EXISTS (SELECT 1 FROM projects AS p WHERE p.id = b.project_id AND p.tenant_id = ? AND p.user_id = ? AND p.storage_mode = 'local')
			AND EXISTS (SELECT 1 FROM desktop_devices AS d WHERE d.id = b.device_id AND d.revoked_at IS NOT NULL)`,
			projectID, owner.TenantID, owner.UserID).Error; err != nil {
			return err
		}
		result := tx.Exec(`INSERT INTO local_project_bindings (id, project_id, device_id)
			SELECT ?, p.id, ? FROM projects AS p WHERE `+localProject+` ON CONFLICT (project_id) DO NOTHING`,
			uuid.NewString(), owner.ID, projectID, owner.TenantID, owner.UserID)
		if result.Error != nil || result.RowsAffected != 0 {
			return result.Error
		}
		var current string
		result = tx.Raw(`SELECT b.device_id FROM projects AS p JOIN local_project_bindings AS b ON b.project_id = p.id WHERE `+localProject,
			projectID, owner.TenantID, owner.UserID).Scan(&current)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errProjectNotFound
		}
		if current != owner.ID {
			return errAlreadyBound
		}
		return nil
	})
}

func (storage store) projectBinding(ctx context.Context, projectID string) (*projectBinding, error) {
	owner, err := webOwner(ctx)
	if err != nil {
		return nil, err
	}
	db := storage.db.WithContext(ctx)
	role, err := checkLocalProject(db, projectID, owner, types.TenantRoleViewer)
	if err != nil {
		return nil, err
	}
	binding, err := findProjectBinding(db, projectID, owner, false)
	if err != nil || binding.BindingID == "" {
		return nil, err
	}
	online := role.HasPermission(types.TenantRoleContributor) && binding.RevokedAt == nil &&
		binding.LastSeenAt != nil && !binding.LastSeenAt.Before(time.Now().UTC().Add(-onlineTTL))
	return &projectBinding{DeviceID: binding.DeviceID, DeviceName: binding.DeviceName, Online: online}, nil
}

func (storage store) unbindProject(ctx context.Context, projectID string) error {
	owner, err := webOwner(ctx)
	if err != nil {
		return err
	}
	return projectWrite(storage.db.WithContext(ctx), func(tx *gorm.DB) error {
		if _, err := checkLocalProject(tx, projectID, owner, types.TenantRoleViewer); err != nil {
			return err
		}
		binding, err := findProjectBinding(tx, projectID, owner, true)
		if err != nil || binding.BindingID == "" {
			return err
		}
		return tx.Exec(`DELETE FROM local_project_bindings WHERE id = ?`, binding.BindingID).Error
	})
}

func (storage store) enqueueRead(ctx context.Context, projectID, path string) (projectReadJob, error) {
	owner, err := webOwner(ctx)
	if err != nil {
		return projectReadJob{}, err
	}
	job := projectReadJob{ID: uuid.NewString(), Path: path, Status: "pending"}
	err = projectWrite(storage.db.WithContext(ctx), func(tx *gorm.DB) error {
		if _, err := checkLocalProject(tx, projectID, owner, types.TenantRoleContributor); err != nil {
			return err
		}
		binding, err := findProjectBinding(tx, projectID, owner, true)
		if err != nil {
			return err
		}
		if binding.BindingID == "" || binding.RevokedAt != nil {
			return errNotBound
		}
		// 等待设备锁时，旧绑定可能已被网页删除；拿到锁后再读一次。
		current, err := findProjectBinding(tx, projectID, owner, false)
		if err != nil {
			return err
		}
		if current.BindingID != binding.BindingID {
			return errNotBound
		}
		job.CreatedAt = time.Now().UTC()
		result := tx.Exec(`INSERT INTO local_project_read_jobs (id, project_id, binding_id, path, status, created_at, expires_at)
			SELECT ?, ?, ?, ?, 'pending', ?, ? WHERE (SELECT COUNT(*) FROM local_project_read_jobs
			WHERE binding_id = ? AND status IN ('pending', 'running') AND expires_at > ?) < ?`,
			job.ID, projectID, binding.BindingID, job.Path, job.CreatedAt, job.CreatedAt.Add(queuedReadTTL),
			binding.BindingID, job.CreatedAt, maxActiveReads)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errQueueFull
		}
		return nil
	})
	return job, err
}

func (storage store) listReads(ctx context.Context, projectID string) ([]projectReadJob, error) {
	owner, err := webOwner(ctx)
	if err != nil {
		return nil, err
	}
	db := storage.db.WithContext(ctx)
	if _, err := checkLocalProject(db, projectID, owner, types.TenantRoleViewer); err != nil {
		return nil, err
	}
	jobs := make([]projectReadJob, 0)
	now := time.Now().UTC()
	// 从持久期限和原绑定推导终止状态。已经开始且无法确认结果的任务显示为 unknown。
	err = db.Raw(`SELECT j.id, j.path, j.content, j.created_at, CASE
		WHEN j.status = 'running' AND (j.expires_at <= ? OR d.id IS NULL) THEN 'unknown'
		WHEN j.status = 'pending' AND (j.expires_at <= ? OR d.id IS NULL) THEN 'canceled'
		ELSE j.status END AS status
		FROM local_project_read_jobs AS j JOIN projects AS p ON p.id = j.project_id
		LEFT JOIN local_project_bindings AS b ON b.id = j.binding_id AND b.project_id = p.id
		LEFT JOIN desktop_devices AS d ON d.id = b.device_id AND `+activeDevice+`
		WHERE `+localProject+` ORDER BY j.created_at DESC, j.id DESC LIMIT 20`, now, now, projectID, owner.TenantID, owner.UserID).Scan(&jobs).Error
	return jobs, err
}

// 领取和交付都按原绑定、当前设备、项目归属和有效期匹配。解绑或撤销后旧任务无法继续。
const deviceReadScope = `SELECT 1 FROM local_project_bindings AS b JOIN projects AS p ON p.id = b.project_id
	WHERE b.id = j.binding_id AND b.project_id = j.project_id AND b.device_id = ?
	AND p.tenant_id = ? AND p.user_id = ? AND p.storage_mode = 'local'`

func (storage store) claimRead(ctx context.Context, credential string) (*claimedReadJob, error) {
	var job claimedReadJob
	err := projectWrite(storage.db.WithContext(ctx), func(tx *gorm.DB) error {
		owner, err := lockDevice(tx, credential)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		return tx.Raw(`UPDATE local_project_read_jobs SET status = 'running', expires_at = ? WHERE id = (
			SELECT j.id FROM local_project_read_jobs AS j WHERE j.status = 'pending' AND j.expires_at > ?
			AND EXISTS (`+deviceReadScope+`) ORDER BY j.created_at, j.id LIMIT 1) RETURNING id, project_id, path`,
			now.Add(runningReadTTL), now, owner.ID, owner.TenantID, owner.UserID).Scan(&job).Error
	})
	if err != nil || job.ID == "" {
		return nil, err
	}
	return &job, nil
}

func (storage store) finishRead(ctx context.Context, credential, jobID, status string, content *string) error {
	return projectWrite(storage.db.WithContext(ctx), func(tx *gorm.DB) error {
		owner, err := lockDevice(tx, credential)
		if err != nil {
			return err
		}
		// SQL 跟踪也不能输出用户文件正文。上层对写入错误只返回通用消息。
		result := tx.Session(&gorm.Session{Logger: gormlogger.Discard}).Exec(`UPDATE local_project_read_jobs AS j SET status = ?, content = ?
			WHERE j.id = ? AND j.status = 'running' AND j.expires_at > ? AND EXISTS (`+deviceReadScope+`)`,
			status, content, jobID, time.Now().UTC(), owner.ID, owner.TenantID, owner.UserID)
		if result.Error != nil {
			return errors.New("could not persist local project read result")
		}
		if result.RowsAffected == 0 {
			return errJobNotFound
		}
		return nil
	})
}
