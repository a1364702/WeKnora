package desktopdevice

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

const projectOwnerScope = `p.id = ? AND p.tenant_id = ? AND p.user_id = ?`

var (
	errDirectoryNotFound = errors.New("project directory not found")
	errDirectoryLimit    = errors.New("project directory limit reached")
)

type projectDirectory struct {
	ID         string `json:"id"`          // 本机授权对应的目录 ID。
	Name       string `json:"name"`        // 目录末级名称。
	DeviceID   string `json:"device_id"`   // 授权此目录的设备。
	DeviceName string `json:"device_name"` // 设备显示名称。
	Online     bool   `json:"online"`      // 授权设备的登录租约当前可用。
	IsPrimary  bool   `json:"is_primary"`  // 当前默认目录。
}

type projectDirectorySpec struct {
	ProjectID string `json:"project_id"`   // 目录所属项目。
	ID        string `json:"directory_id"` // 本机已保存的授权代次。
	Name      string `json:"name"`         // 目录末级名称。
}

type projectDirectoryRow struct {
	Directory projectDirectory `gorm:"embedded"`
	Legacy    bool
	IsLocal   bool
}

// 既有授权保留原代次；此前没有记录末级名称时使用固定标签，不从项目名推断路径。
const projectDirectoryRows = `SELECT id, project_id, device_id, COALESCE(directory_name, 'Local folder') AS name,
		native_authorized, TRUE AS legacy, NULL AS created_at FROM local_project_bindings
	UNION ALL
	SELECT id, project_id, device_id, name, TRUE, FALSE, created_at FROM project_work_directories WHERE removed_at IS NULL`

func findProjectDirectories(db *gorm.DB, projectID string, owner types.Caller, limit int) ([]projectDirectoryRow, error) {
	dirs := make([]projectDirectoryRow, 0)
	now := time.Now().UTC()
	query := `SELECT dirs.id, dirs.name, dirs.legacy, (p.storage_mode = 'local') AS is_local, d.id AS device_id, d.name AS device_name,
		CASE WHEN dirs.native_authorized AND ` + activeDevice + ` AND ` + deviceLeaseCondition + ` THEN TRUE ELSE FALSE END AS online
		FROM (` + projectDirectoryRows + `) AS dirs JOIN projects AS p ON p.id = dirs.project_id
		JOIN desktop_devices AS d ON d.id = dirs.device_id AND d.tenant_id = p.tenant_id AND d.user_id = p.user_id
		WHERE ` + projectOwnerScope + `
		ORDER BY CASE WHEN dirs.id = p.primary_directory_id THEN 0
			WHEN dirs.legacy AND dirs.native_authorized THEN 1
			WHEN NOT dirs.legacy THEN 2 ELSE 3 END, dirs.created_at, dirs.id`
	args := []any{deviceLeaseCutoff(now), now.Add(-loginTokenGrace), projectID, owner.TenantID, owner.UserID}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	err := db.Raw(query, args...).Scan(&dirs).Error
	if len(dirs) > 0 {
		dirs[0].Directory.IsPrimary = true
	}
	return dirs, err
}

// 锁住项目行以串行化目录管理和任务入队。需要设备锁的路径先锁设备，再锁项目。
func lockDirectoryProject(db *gorm.DB, projectID string, owner types.Caller) error {
	query := `SELECT p.id FROM projects AS p WHERE ` + projectOwnerScope
	if db.Dialector.Name() == "postgres" {
		query += ` FOR NO KEY UPDATE OF p`
	}
	result := db.Raw(query, projectID, owner.TenantID, owner.UserID).Scan(new(string))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errProjectNotFound
	}
	return nil
}

func (storage store) addProjectDirectory(ctx context.Context, credential string, spec projectDirectorySpec) (projectDirectory, bool, error) {
	var directory projectDirectory
	var created bool
	err := projectWrite(storage.db.WithContext(ctx), func(tx *gorm.DB) error {
		device, err := lockDevice(tx, credential)
		if err != nil {
			return err
		}
		owner := types.Caller{TenantID: device.TenantID, UserID: device.UserID}
		if err := lockDirectoryProject(tx, spec.ProjectID, owner); err != nil {
			return err
		}
		dirs, err := findProjectDirectories(tx, spec.ProjectID, owner, 0)
		if err != nil {
			return err
		}
		for _, dir := range dirs {
			if dir.Directory.ID != spec.ID {
				continue
			}
			if dir.Legacy || dir.Directory.DeviceID != device.ID || dir.Directory.Name != spec.Name {
				return errBindingConflict
			}
			directory = dir.Directory
			return nil
		}
		if len(dirs) >= 100 {
			return errDirectoryLimit
		}
		result := tx.Exec(`INSERT INTO project_work_directories (id, project_id, device_id, name, created_at)
			VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, spec.ID, spec.ProjectID, device.ID, spec.Name, time.Now().UTC())
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errBindingConflict
		}
		dirs, err = findProjectDirectories(tx, spec.ProjectID, owner, 0)
		if err != nil {
			return err
		}
		for _, dir := range dirs {
			if dir.Directory.ID == spec.ID {
				directory, created = dir.Directory, true
				return nil
			}
		}
		return errDirectoryNotFound
	})
	return directory, created && err == nil, err
}

func (storage store) listProjectDirectories(ctx context.Context, projectID string) ([]projectDirectory, error) {
	owner, err := webOwner(ctx)
	if err != nil {
		return nil, err
	}
	db := storage.db.WithContext(ctx)
	role, err := checkOwnedProject(db, projectID, owner, types.TenantRoleViewer, projectOwnerScope)
	if err != nil {
		return nil, err
	}
	rows, err := findProjectDirectories(db, projectID, owner, 0)
	if err != nil {
		return nil, err
	}
	dirs := make([]projectDirectory, 0, len(rows))
	for _, row := range rows {
		dir := row.Directory
		dir.Online = dir.Online && role.HasPermission(types.TenantRoleContributor)
		dirs = append(dirs, dir)
	}
	return dirs, nil
}

func (storage store) updateProjectDirectory(ctx context.Context, projectID, directoryID string, remove bool) error {
	owner, err := webOwner(ctx)
	if err != nil {
		return err
	}
	return projectWrite(storage.db.WithContext(ctx), func(tx *gorm.DB) error {
		if _, err := checkOwnedProject(tx, projectID, owner, types.TenantRoleContributor, projectOwnerScope); err != nil {
			return err
		}
		if err := lockDirectoryProject(tx, projectID, owner); err != nil {
			return err
		}
		dirs, err := findProjectDirectories(tx, projectID, owner, 0)
		if err != nil {
			return err
		}
		for _, dir := range dirs {
			if dir.Directory.ID != directoryID {
				continue
			}
			if !remove {
				return tx.Exec(`UPDATE projects SET primary_directory_id = ? WHERE id = ?`, directoryID, projectID).Error
			}

			if dir.Legacy {
				err = removeLegacyBinding(tx, projectID, directoryID)
			} else {
				// 丢失添加回执的重试不能恢复已移除的授权；保留代次并清掉目录名称。
				err = tx.Exec(`UPDATE project_work_directories SET removed_at = ?, name = '' WHERE project_id = ? AND id = ?`,
					time.Now().UTC(), projectID, directoryID).Error
			}
			if err != nil {
				return err
			}
			return tx.Exec(`UPDATE projects SET primary_directory_id = NULL WHERE id = ? AND primary_directory_id = ?`,
				projectID, directoryID).Error
		}
		if remove {
			return nil
		}
		return errDirectoryNotFound
	})
}

// 旧绑定的代次也不能在用户解除授权后被同号请求恢复。
func removeLegacyBinding(db *gorm.DB, projectID, bindingID string) error {
	now := time.Now().UTC()
	if err := db.Exec(`INSERT INTO project_work_directories (id, project_id, device_id, name, created_at, removed_at)
		SELECT id, project_id, device_id, '', ?, ? FROM local_project_bindings WHERE project_id = ? AND id = ?
		ON CONFLICT DO NOTHING`, now, now, projectID, bindingID).Error; err != nil {
		return err
	}
	return db.Exec(`DELETE FROM local_project_bindings WHERE project_id = ? AND id = ?`, projectID, bindingID).Error
}

// 只返回本机设备当前可用的主目录，不接受调用方指定另一个设备或目录作为替代。
func (storage store) currentDevicePrimaryDirectory(ctx context.Context, credential, projectID string) (projectDirectoryRow, error) {
	var directory projectDirectoryRow
	err := projectWrite(storage.db.WithContext(ctx), func(tx *gorm.DB) error {
		device, err := lockDevice(tx, credential)
		if err != nil {
			return err
		}
		owner := types.Caller{TenantID: device.TenantID, UserID: device.UserID}
		dirs, err := findProjectDirectories(tx, projectID, owner, 1)
		if err != nil {
			return err
		}
		if len(dirs) == 0 || dirs[0].Directory.DeviceID != device.ID || !dirs[0].Directory.Online {
			return errDirectoryNotFound
		}
		directory = dirs[0]
		return nil
	})
	return directory, err
}
