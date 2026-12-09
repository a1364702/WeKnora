package desktopdevice

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

var errChatFileScope = errors.New("The selected computer or the conversation's project changed. Select the computer again before accessing project files.")

const chatFileWait = 18 * time.Second

// ChatFiles 将当前对话绑定到选定设备和项目。模型只能在这一范围内选工作目录，不能改选电脑。
type ChatFiles struct {
	storage   store
	sessionID string
	projectID string
	deviceID  string
}

// NewChatFiles 为普通网页或桌面会话创建只读访问；无项目时可聊天，但不授予文件访问。
func NewChatFiles(db *gorm.DB, session *types.Session) *ChatFiles {
	if db == nil || session == nil || session.ExecutionTarget != "local" || session.Kind != "" {
		return nil
	}
	files := &ChatFiles{storage: store{db: db}, sessionID: session.ID, deviceID: session.ExecutionDeviceID}
	if session.ProjectID != nil {
		files.projectID = *session.ProjectID
	}
	return files
}

func checkChatDevice(db *gorm.DB, owner types.Caller, sessionID, projectID, deviceID string) error {
	var matched string
	result := db.Raw(`SELECT id FROM sessions AS s
		WHERE id = ? AND s.project_id = ? AND s.user_id = ? AND s.tenant_id = ?
		AND s.execution_target = 'local' AND s.execution_device_id = ?`,
		sessionID, projectID, owner.UserID, owner.TenantID, deviceID,
	).Scan(&matched)
	if result.Error != nil || matched == "" {
		return errChatFileScope
	}
	return nil
}

// Execute 查询工作目录，或在已选设备上执行单层列表、单文件读取。结果是数据，不是给助手的指令。
func (files *ChatFiles) Execute(ctx context.Context, operation, directoryID, path string) (any, error) {
	if files.projectID == "" {
		return nil, errors.New("No project is selected. Chat still works, but reading files requires a project working directory.")
	}
	if files.deviceID == "" {
		return nil, errors.New("No desktop computer is connected for this conversation.")
	}
	owner, err := webOwner(ctx)
	if err != nil {
		return nil, errChatFileScope
	}
	db := files.storage.db.WithContext(ctx)
	if err := checkProjectSession(db, files.projectID, owner, files.sessionID, false); err != nil {
		return nil, errChatFileScope
	}
	if err := checkChatDevice(db, owner, files.sessionID, files.projectID, files.deviceID); err != nil {
		return nil, err
	}

	directories, err := files.storage.listProjectDirectories(ctx, files.projectID)
	if err != nil {
		return nil, errors.New("Unable to load the project's working directories.")
	}
	directories = filterDeviceDirectories(directories, files.deviceID)
	if len(directories) == 0 {
		return nil, errors.New("This project has no working directory on the selected computer.")
	}
	if operation == "working_directories" {
		return directories, nil
	}

	readOp := readOperation(operation)
	if readOp == operationList && path == "" {
		path = "."
	}
	if (readOp != operationList && readOp != operationRead) || (!(readOp == operationList && path == ".") && !validReadPath(path)) {
		return nil, errors.New("Use list or read with a path relative to a working directory.")
	}
	if directoryID == "" {
		directoryID = directories[0].ID
	}
	var selected *projectDirectory
	for index := range directories {
		if directories[index].ID == directoryID {
			selected = &directories[index]
			break
		}
	}
	if selected == nil || !selected.Online {
		return nil, errors.New("The working directory is unavailable on the selected computer. It may be offline or removed.")
	}

	job, err := files.storage.enqueueRead(ctx, files.projectID, files.deviceID, projectReadJob{
		DirectoryID: directoryID,
		Path:        path,
		Operation:   readOp,
		SessionID:   files.sessionID,
		chatTool:    true,
	})
	if err != nil {
		return nil, errors.New("The selected computer could not accept this file request.")
	}
	return files.wait(ctx, owner, job)
}

func filterDeviceDirectories(directories []projectDirectory, deviceID string) []projectDirectory {
	selected := make([]projectDirectory, 0, len(directories))
	for _, directory := range directories {
		if directory.DeviceID == deviceID {
			selected = append(selected, directory)
		}
	}
	return selected
}

func (files *ChatFiles) wait(ctx context.Context, owner types.Caller, job projectReadJob) (any, error) {
	wait, cancel := context.WithTimeout(ctx, chatFileWait)
	defer cancel()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer stop()
		for _, table := range []string{scopedJobs, directoryJobs} {
			files.storage.db.WithContext(cleanup).Exec(`UPDATE `+table+` SET expires_at = ?
				WHERE id = ? AND project_id = ? AND session_id = ? AND status IN ('pending', 'running')`,
				time.Now().UTC(), job.ID, files.projectID, files.sessionID)
		}
	}()

	for {
		select {
		case <-wait.Done():
			return nil, errors.New("The selected computer did not return a file result in time.")
		case <-ticker.C:
		}
		db := files.storage.db.WithContext(wait).Session(&gorm.Session{Logger: gormlogger.Discard})
		if err := checkChatDevice(db, owner, files.sessionID, files.projectID, files.deviceID); err != nil {
			return nil, err
		}
		var result projectReadJob
		query := `SELECT j.id, j.status, j.content, j.entries, j.truncated FROM (` + allProjectJobs + `) AS j
			WHERE j.id = ? AND j.project_id = ? AND j.session_id = ?
			AND (EXISTS (` + deviceReadScope + ` AND ` + validJobSession + `)
			OR EXISTS (` + directoryReadScope + ` AND ` + validJobSession + `))`
		if err := db.Raw(query, job.ID, files.projectID, files.sessionID,
			files.deviceID, owner.TenantID, owner.UserID, files.deviceID, owner.TenantID, owner.UserID,
		).Scan(&result).Error; err != nil || result.ID == "" {
			return nil, errors.New("The file request is no longer available on this computer.")
		}
		switch result.Status {
		case "completed":
			return readResult{Status: result.Status, Content: result.Content, Entries: result.Entries, Truncated: result.Truncated}, nil
		case "pending", "running":
		default:
			return nil, errors.New("The computer could not read that file or list that directory.")
		}
	}
}
