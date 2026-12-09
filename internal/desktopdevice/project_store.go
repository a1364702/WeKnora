package desktopdevice

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	gormlogger "gorm.io/gorm/logger"
)

const (
	maxActiveReads = 4
	queuedReadTTL  = 15 * time.Minute
	runningReadTTL = 2 * time.Minute
	localProject   = projectOwnerScope + " AND p.storage_mode = 'local'"
	legacyJobs     = "local_project_read_jobs"
	scopedJobs     = "local_project_scoped_jobs"
	directoryJobs  = "project_directory_jobs"
)

// 按原表分别写入三类任务，避免旧服务看到新目录或会话内容。
const (
	jobFields      = "id, project_id, path, status, content, created_at, expires_at"
	allProjectJobs = `SELECT ` + jobFields + `, binding_id, NULL AS directory_id, 'read' AS operation,
		NULL AS session_id, NULL AS entries, NULL AS truncated, FALSE AS scoped FROM ` + legacyJobs + `
		UNION ALL SELECT ` + jobFields + `, binding_id, NULL, operation, session_id, entries, truncated, TRUE FROM ` + scopedJobs + `
		UNION ALL SELECT ` + jobFields + `, NULL, directory_id, operation, session_id, entries, truncated, TRUE FROM ` + directoryJobs
)

var (
	errProjectNotFound  = errors.New("local project not found")
	errSessionNotFound  = errors.New("project session not found")
	errJobNotFound      = errors.New("read job not found or no longer active")
	errInvalidJobResult = errors.New("invalid local project job result")
	errAlreadyBound     = errors.New("local project is bound to another device")
	errBindingConflict  = errors.New("local project binding ID conflicts with an existing binding")
	errNotBound         = errors.New("local project has no authorized device")
	errQueueFull        = errors.New("local project read queue is full")
)

type projectBinding struct {
	DeviceID   string `json:"device_id"`   // 登记的设备 ID。
	DeviceName string `json:"device_name"` // 设备列表中的名称。
	Online     bool   `json:"online"`      // 未撤销且最近有有效心跳。
}

type folderProjectSpec struct {
	ProjectID string `json:"project_id"` // 设备为本次创建预留的项目 ID，重试沿用原值。
	BindingID string `json:"binding_id"` // 本机已持久化的授权代次，重试不会替换原绑定。
	Name      string `json:"name"`       // 项目展示名称。
}

type bindingRow struct {
	BindingID  string // 本次绑定的标识，解绑重绑会换 ID。
	DeviceID   string // 登记的设备 ID。
	DeviceName string // 设备列表中的名称。
	Eligible   bool   // 凭据、登录租约及本机授权允许该绑定服务任务。
}

type readOperation string

const (
	operationRead readOperation = "read"
	operationList readOperation = "list"
)

type directoryEntry struct {
	Name string `json:"name"` // 直接子项的名称，不包含父路径。
	Kind string `json:"kind"` // file 或 directory，不暴露链接及特殊文件。
}

type readResult struct {
	Status    string            `json:"status"`              // 设备只能报告 completed 或 failed。
	Content   *string           `json:"content,omitempty"`   // 读取成功时可返回正文，失败时丢弃。
	Entries   *[]directoryEntry `json:"entries,omitempty"`   // 目录成功结果；空目录必须发 [] 而非缺省。
	Truncated *bool             `json:"truncated,omitempty"` // 目录成功时声明是否因上限截断，false 不等于缺省。
}

type projectReadJob struct {
	chatTool    bool              // 聊天工具须在入队时再核对会话选中的设备。
	ID          string            `json:"id"`                                       // 单次只读任务 ID。
	DirectoryID string            `json:"directory_id,omitempty"`                   // 提交时指定或解析出的目录代次。
	Path        string            `json:"path"`                                     // 项目内相对路径，目录根使用 .。
	Operation   readOperation     `json:"operation"`                                // 单文件读取或单层目录列表。
	SessionID   string            `json:"session_id,omitempty"`                     // 缺省表示项目而非会话任务。
	Status      string            `json:"status"`                                   // 服务端根据绑定和期限推导的当前状态。
	Content     *string           `json:"content,omitempty"`                        // 读取成功的正文，不用于目录任务。
	Entries     *[]directoryEntry `json:"entries,omitempty" gorm:"serializer:json"` // 已完成列表的直接子项；空列表仍返回 []。
	Truncated   *bool             `json:"truncated,omitempty"`                      // 列表是否截断；非列表结果不返回。
	CreatedAt   time.Time         `json:"created_at"`                               // 用户提交时间，用于历史排序。
}

type claimedReadJob struct {
	ID          string        `json:"id"`                     // 交付结果时使用的任务 ID。
	ProjectID   string        `json:"project_id"`             // 设备本机用此 ID 查找已授权目录。
	BindingID   string        `json:"binding_id,omitempty"`   // 显式原生授权代次，设备需与本机持久记录精确比较。
	DirectoryID string        `json:"directory_id,omitempty"` // 新目录授权代次；旧绑定任务缺省。
	Path        string        `json:"path"`                   // 项目内相对路径。
	Operation   readOperation `json:"operation"`              // 单文件读取或单层目录列表。
}

type deviceOwner struct {
	ID       string // 设备 ID。
	TenantID uint64 // 登记时固定的空间。
	UserID   string // 登记时固定的账号。
}

// 网页项目权限与设备共用同一个归属条件。当前账号必须有活跃空间成员身份。
func checkLocalProject(db *gorm.DB, projectID string, owner types.Caller, required types.TenantRole) (types.TenantRole, error) {
	return checkOwnedProject(db, projectID, owner, required, localProject)
}

func checkOwnedProject(db *gorm.DB, projectID string, owner types.Caller, required types.TenantRole, scope string) (types.TenantRole, error) {
	var role types.TenantRole
	result := db.Raw(activeMemberQuery+` AND m.tenant_id = ? AND m.user_id = ?`, owner.TenantID, owner.UserID).Scan(&role)
	if result.Error != nil {
		return "", result.Error
	}
	if !role.HasPermission(required) {
		return "", errForbidden
	}
	result = db.Raw(`SELECT p.id FROM projects AS p WHERE `+scope, projectID, owner.TenantID, owner.UserID).Scan(new(string))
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
	query := `SELECT d.id, d.tenant_id, d.user_id FROM desktop_devices AS d WHERE ` + eligibleDevice
	if db.Dialector.Name() == "postgres" {
		query += ` FOR UPDATE OF d`
	}
	now := time.Now().UTC()
	result := db.Raw(query,
		deviceCredentialDigest(credential), deviceLeaseCutoff(now), now.Add(-loginTokenGrace), connectRoles,
	).Scan(&owner)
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
	query := `SELECT b.id AS binding_id, d.id AS device_id, d.name AS device_name,
		CASE WHEN b.native_authorized AND ` + activeDevice + ` AND ` + deviceLeaseCondition + ` THEN TRUE ELSE FALSE END AS eligible
		FROM local_project_bindings AS b JOIN desktop_devices AS d ON d.id = b.device_id
		WHERE b.project_id = ? AND d.tenant_id = ? AND d.user_id = ?`
	if lock && db.Dialector.Name() == "postgres" {
		query += ` FOR UPDATE OF d`
	}
	now := time.Now().UTC()
	err := db.Raw(query, deviceLeaseCutoff(now), now.Add(-loginTokenGrace),
		projectID, owner.TenantID, owner.UserID).Scan(&binding).Error
	return binding, err
}

func (storage store) bindProject(ctx context.Context, credential, projectID, bindingID string) error {
	return projectWrite(storage.db.WithContext(ctx), func(tx *gorm.DB) error {
		owner, err := lockDevice(tx, credential)
		if err != nil {
			return err
		}
		if err := lockDirectoryProject(tx, projectID, types.Caller{TenantID: owner.TenantID, UserID: owner.UserID}); err != nil {
			return err
		}
		collision := tx.Raw(`SELECT id FROM project_work_directories WHERE id = ? AND project_id = ?`, bindingID, projectID).Scan(new(string))
		if collision.Error != nil {
			return collision.Error
		}
		if collision.RowsAffected != 0 {
			return errBindingConflict
		}
		// 只允许替换已撤销的旧绑定。新绑定使用不同 ID，旧任务不能跟过去。
		if err := tx.Exec(`DELETE FROM local_project_bindings AS b WHERE b.project_id = ?
			AND EXISTS (SELECT 1 FROM projects AS p WHERE p.id = b.project_id AND p.tenant_id = ? AND p.user_id = ? AND p.storage_mode = 'local')
			AND EXISTS (SELECT 1 FROM desktop_devices AS d WHERE d.id = b.device_id AND d.revoked_at IS NOT NULL)`,
			projectID, owner.TenantID, owner.UserID).Error; err != nil {
			return err
		}
		// 显式授权接管同设备的旧绑定时，先删旧代次，避免旧任务在新授权下继续。
		if err := tx.Exec(`DELETE FROM local_project_bindings AS b WHERE b.project_id = ? AND b.device_id = ? AND NOT b.native_authorized
			AND EXISTS (SELECT 1 FROM projects AS p WHERE `+localProject+`)`,
			projectID, owner.ID, projectID, owner.TenantID, owner.UserID).Error; err != nil {
			return err
		}
		result := tx.Exec(`INSERT INTO local_project_bindings (id, project_id, device_id, native_authorized)
			SELECT ?, p.id, ?, TRUE FROM projects AS p WHERE `+localProject+` ON CONFLICT DO NOTHING`,
			bindingID, owner.ID, projectID, owner.TenantID, owner.UserID)
		if result.Error != nil || result.RowsAffected != 0 {
			return result.Error
		}
		var current bindingRow
		result = tx.Raw(`SELECT b.id AS binding_id, b.device_id FROM projects AS p LEFT JOIN local_project_bindings AS b ON b.project_id = p.id WHERE `+localProject,
			projectID, owner.TenantID, owner.UserID).Scan(&current)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errProjectNotFound
		}
		if current.DeviceID != "" && current.DeviceID != owner.ID {
			return errAlreadyBound
		}
		if bindingID != current.BindingID {
			return errBindingConflict
		}
		return nil
	})
}

// 项目和绑定必须一起提交；收到重复请求时，只确认原有归属和授权代次，不重新绑定。
func (storage store) createFolderProject(ctx context.Context, credential string, spec folderProjectSpec) (bool, error) {
	created := false
	err := projectWrite(storage.db.WithContext(ctx), func(tx *gorm.DB) error {
		owner, err := lockDevice(tx, credential)
		if err != nil {
			return err
		}

		project := types.Project{
			ID:          spec.ProjectID,
			UserID:      owner.UserID,
			TenantID:    owner.TenantID,
			Name:        spec.Name,
			StorageMode: types.ProjectStorageLocal,
		}
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&project)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			result = tx.Raw(`SELECT p.id
				FROM projects AS p JOIN local_project_bindings AS b ON b.project_id = p.id
				WHERE `+localProject+` AND b.id = ? AND b.device_id = ? AND b.native_authorized`,
				spec.ProjectID, owner.TenantID, owner.UserID, spec.BindingID, owner.ID,
			).Scan(new(string))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return errBindingConflict
			}
			return nil
		}

		var directoryName any
		if validProjectDirectoryName(spec.Name) {
			directoryName = spec.Name
		}
		result = tx.Exec(`INSERT INTO local_project_bindings (id, project_id, device_id, native_authorized, directory_name)
			VALUES (?, ?, ?, TRUE, ?) ON CONFLICT DO NOTHING`, spec.BindingID, spec.ProjectID, owner.ID, directoryName)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errBindingConflict
		}
		created = true
		return nil
	})
	return created && err == nil, err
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
	dirs, err := findProjectDirectories(db, projectID, owner, 1)
	if err != nil || len(dirs) == 0 {
		return nil, err
	}
	primary := dirs[0].Directory
	online := role.HasPermission(types.TenantRoleContributor) && primary.Online
	return &projectBinding{DeviceID: primary.DeviceID, DeviceName: primary.DeviceName, Online: online}, nil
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
		if err := lockDirectoryProject(tx, projectID, owner); err != nil {
			return err
		}
		if err := removeLegacyBinding(tx, projectID, binding.BindingID); err != nil {
			return err
		}
		return tx.Exec(`UPDATE projects SET primary_directory_id = NULL WHERE id = ? AND primary_directory_id = ?`, projectID, binding.BindingID).Error
	})
}

var ordinaryProjectSession = `s.project_id = p.id AND s.tenant_id = p.tenant_id AND s.user_id = p.user_id AND ` +
	repository.OrdinaryProjectSessionSQL("s")

var validJobSession = `(j.session_id IS NULL OR EXISTS (SELECT 1 FROM sessions AS s WHERE s.id = j.session_id AND ` + ordinaryProjectSession + `))`

func checkProjectSession(db *gorm.DB, projectID string, owner types.Caller, sessionID string, lock bool) error {
	query := `SELECT s.id FROM sessions AS s JOIN projects AS p ON s.project_id = p.id
		WHERE ` + projectOwnerScope + ` AND s.id = ? AND ` + ordinaryProjectSession
	if lock && db.Dialector.Name() == "postgres" {
		query += ` FOR SHARE OF s`
	}
	err := db.Raw(query, projectID, owner.TenantID, owner.UserID, sessionID).Row().Scan(new(string))
	if errors.Is(err, sql.ErrNoRows) {
		return errSessionNotFound
	}
	return err
}

func (storage store) enqueueRead(ctx context.Context, projectID, deviceID string, job projectReadJob) (projectReadJob, error) {
	owner, err := webOwner(ctx)
	if err != nil {
		return projectReadJob{}, err
	}

	job.ID = uuid.NewString()
	job.Status = "pending"
	err = projectWrite(storage.db.WithContext(ctx), func(tx *gorm.DB) error {
		projectScope := localProject
		if job.SessionID != "" {
			projectScope = projectOwnerScope
		}
		if _, err := checkOwnedProject(tx, projectID, owner, types.TenantRoleContributor, projectScope); err != nil {
			return err
		}
		if err := lockDirectoryProject(tx, projectID, owner); err != nil {
			return err
		}
		dirs, err := findProjectDirectories(tx, projectID, owner, 0)
		if err != nil {
			return err
		}
		var selected projectDirectoryRow
		for _, dir := range dirs {
			if job.DirectoryID == "" || dir.Directory.ID == job.DirectoryID {
				selected = dir
				break
			}
		}
		directory := selected.Directory
		if directory.ID == "" || !directory.Online || (selected.Legacy && !selected.IsLocal) || (deviceID != "" && directory.DeviceID != deviceID) {
			return errNotBound
		}
		job.DirectoryID = directory.ID
		if job.SessionID != "" {
			if err := checkProjectSession(tx, projectID, owner, job.SessionID, true); err != nil {
				return err
			}
		}
		if job.chatTool {
			if err := checkChatDevice(tx, owner, job.SessionID, projectID, deviceID); err != nil {
				return err
			}
		}

		job.CreatedAt = time.Now().UTC()
		// 已失去会话范围的任务不能领取，也不再占用设备绑定的排队额度。
		var active int
		if err := tx.Raw(`SELECT COUNT(*) FROM (`+allProjectJobs+`) AS j JOIN projects AS p ON p.id = j.project_id
			WHERE j.project_id = ? AND COALESCE(j.directory_id, j.binding_id) = ?
			AND j.status IN ('pending', 'running') AND j.expires_at > ? AND `+validJobSession,
			projectID, directory.ID, job.CreatedAt).Scan(&active).Error; err != nil {
			return err
		}
		if active >= maxActiveReads {
			return errQueueFull
		}
		expiresAt := job.CreatedAt.Add(queuedReadTTL)
		if job.chatTool {
			expiresAt = job.CreatedAt.Add(chatFileWait)
		}

		if !selected.Legacy {
			return tx.Exec(`INSERT INTO `+directoryJobs+` (id, project_id, directory_id, path, operation, session_id, status, created_at, expires_at)
				VALUES (?, ?, ?, ?, ?, NULLIF(?, ''), 'pending', ?, ?)`, job.ID, projectID, directory.ID, job.Path, job.Operation,
				job.SessionID, job.CreatedAt, expiresAt).Error
		}
		if job.SessionID == "" && job.Operation == operationRead {
			return tx.Exec(`INSERT INTO `+legacyJobs+` (id, project_id, binding_id, path, status, created_at, expires_at)
				VALUES (?, ?, ?, ?, 'pending', ?, ?)`, job.ID, projectID, directory.ID, job.Path,
				job.CreatedAt, expiresAt).Error
		}
		return tx.Exec(`INSERT INTO `+scopedJobs+` (id, project_id, binding_id, path, operation, session_id, status, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, NULLIF(?, ''), 'pending', ?, ?)`, job.ID, projectID, directory.ID, job.Path, job.Operation,
			job.SessionID, job.CreatedAt, expiresAt).Error
	})
	return job, err
}

func (storage store) listReads(ctx context.Context, projectID, sessionID string) ([]projectReadJob, error) {
	owner, err := webOwner(ctx)
	if err != nil {
		return nil, err
	}
	db := storage.db.WithContext(ctx)
	projectScope := localProject
	if sessionID != "" {
		projectScope = projectOwnerScope
	}
	if _, err := checkOwnedProject(db, projectID, owner, types.TenantRoleViewer, projectScope); err != nil {
		return nil, err
	}
	jobs := make([]projectReadJob, 0)
	now := time.Now().UTC()
	args := []any{now, now, projectID, owner.TenantID, owner.UserID}
	scope := `j.session_id IS NULL`
	if sessionID != "" {
		if err := checkProjectSession(db, projectID, owner, sessionID, false); err != nil {
			return nil, err
		}
		scope = `j.session_id = ? AND (p.storage_mode = 'local' OR j.directory_id IS NOT NULL) AND ` + validJobSession
		args = append(args, sessionID)
	}

	// 从持久期限和原绑定推导终止状态。已经开始且无法确认结果的任务显示为 unknown。
	err = db.Raw(`SELECT j.id, j.path, COALESCE(j.directory_id, j.binding_id) AS directory_id,
		j.operation, j.session_id, j.content, j.entries, j.truncated, j.created_at, CASE
		WHEN j.status = 'running' AND (j.expires_at <= ? OR d.id IS NULL) THEN 'unknown'
		WHEN j.status = 'pending' AND (j.expires_at <= ? OR d.id IS NULL) THEN 'canceled'
		ELSE j.status END AS status
		FROM (`+allProjectJobs+`) AS j JOIN projects AS p ON p.id = j.project_id
		LEFT JOIN local_project_bindings AS b ON b.id = j.binding_id AND b.project_id = p.id
		LEFT JOIN project_work_directories AS w ON w.id = j.directory_id AND w.project_id = p.id AND w.removed_at IS NULL
		LEFT JOIN desktop_devices AS d ON d.id = COALESCE(w.device_id, b.device_id) AND `+activeDevice+`
		WHERE `+projectScope+` AND `+scope+` ORDER BY j.created_at DESC, j.id DESC LIMIT 20`, args...).Scan(&jobs).Error
	return jobs, err
}

// 领取和交付都匹配原绑定、项目与会话当前归属；已删除或移出的会话不得继续。
const deviceReadScope = `SELECT 1 FROM local_project_bindings AS b JOIN projects AS p ON p.id = b.project_id
	WHERE b.id = j.binding_id AND b.project_id = j.project_id AND b.device_id = ?
	AND p.tenant_id = ? AND p.user_id = ? AND p.storage_mode = 'local'
	AND b.native_authorized`

const directoryReadScope = `SELECT 1 FROM project_work_directories AS w JOIN projects AS p ON p.id = w.project_id
	WHERE w.id = j.directory_id AND w.project_id = j.project_id AND w.device_id = ?
	AND p.tenant_id = ? AND p.user_id = ? AND (p.storage_mode = 'local' OR j.session_id IS NOT NULL)
	AND w.removed_at IS NULL`

func jobTableAndScope(scoped, directory bool) (string, string) {
	if directory {
		return directoryJobs, directoryReadScope + ` AND ` + validJobSession
	}
	if scoped {
		return scopedJobs, deviceReadScope + ` AND ` + validJobSession
	}
	return legacyJobs, deviceReadScope
}

func (storage store) claimRead(ctx context.Context, credential string, operations []readOperation, supportsDirectories bool) (*claimedReadJob, error) {
	var job struct {
		Job    claimedReadJob `gorm:"embedded"` // 给当前设备的任务及其原授权代次。
		Scoped bool           // 领取时按原表更新，旧服务器只访问非会话读取表。
	}
	err := projectWrite(storage.db.WithContext(ctx), func(tx *gorm.DB) error {
		owner, err := lockDevice(tx, credential)
		if err != nil {
			return err
		}

		now := time.Now().UTC()
		result := tx.Raw(`SELECT j.id, j.project_id, j.path, j.operation, j.scoped, j.directory_id,
			COALESCE(j.directory_id, j.binding_id) AS binding_id
			FROM (`+allProjectJobs+`) AS j
			WHERE j.status = 'pending' AND j.expires_at > ? AND j.operation IN ?
			AND (EXISTS (`+deviceReadScope+` AND `+validJobSession+`)
			OR (? AND EXISTS (`+directoryReadScope+` AND `+validJobSession+`)))
			ORDER BY j.created_at, j.id LIMIT 1`, now, operations, owner.ID, owner.TenantID, owner.UserID,
			supportsDirectories, owner.ID, owner.TenantID, owner.UserID).Scan(&job)
		if result.Error != nil || job.Job.ID == "" {
			return result.Error
		}

		table, scope := jobTableAndScope(job.Scoped, job.Job.DirectoryID != "")
		// 在写入时重新检查作用域，避免选择任务后会话已移动或删除。
		result = tx.Exec(`UPDATE `+table+` AS j SET status = 'running', expires_at = ?
			WHERE j.id = ? AND j.status = 'pending' AND j.expires_at > ? AND EXISTS (`+scope+`)`,
			now.Add(runningReadTTL), job.Job.ID, now, owner.ID, owner.TenantID, owner.UserID)
		if result.RowsAffected == 0 {
			job.Job.ID = ""
		}
		return result.Error
	})
	if err != nil || job.Job.ID == "" {
		return nil, err
	}
	return &job.Job, nil
}

func (storage store) finishRead(ctx context.Context, credential, jobID string, input readResult) error {
	return projectWrite(storage.db.WithContext(ctx), func(tx *gorm.DB) error {
		owner, err := lockDevice(tx, credential)
		if err != nil {
			return err
		}

		where := ` WHERE j.id = ? AND j.status = 'running' AND j.expires_at > ?`
		args := []any{jobID, time.Now().UTC(), owner.ID, owner.TenantID, owner.UserID}
		var operation readOperation
		var scoped, directory bool
		if err := tx.Raw(`SELECT j.operation, j.scoped, (j.directory_id IS NOT NULL) FROM (`+allProjectJobs+`) AS j`+where+`
			AND (EXISTS (`+deviceReadScope+` AND `+validJobSession+`) OR EXISTS (`+directoryReadScope+` AND `+validJobSession+`))`,
			append(args, owner.ID, owner.TenantID, owner.UserID)...).Row().Scan(&operation, &scoped, &directory); errors.Is(err, sql.ErrNoRows) {
			return errJobNotFound
		} else if err != nil {
			return err
		}

		table, scope := jobTableAndScope(scoped, directory)
		fields := `SET status = ?, content = ?`
		values := []any{input.Status, input.Content}
		if scoped {
			fields += `, entries = ?, truncated = ?`
		}
		var entries any
		if input.Status == "completed" {
			if (operation == operationList) != (input.Entries != nil) {
				return errInvalidJobResult
			}
			if input.Entries != nil {
				encoded, err := json.Marshal(input.Entries)
				if err != nil {
					return errInvalidJobResult
				}
				entries = string(encoded)
			}
		}
		if scoped {
			values = append(values, entries, input.Truncated)
		}

		// SQL 跟踪不能输出文件正文或目录项，写入错误只返回通用消息。
		args[1] = time.Now().UTC()
		result := tx.Session(&gorm.Session{Logger: gormlogger.Discard}).Exec(`UPDATE `+table+` AS j `+fields+where+` AND EXISTS (`+scope+`)`,
			append(values, args...)...)
		if result.Error != nil {
			return errors.New("could not persist local project read result")
		}
		if result.RowsAffected == 0 {
			return errJobNotFound
		}
		return nil
	})
}
