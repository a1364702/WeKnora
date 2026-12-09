-- 主目录可能来自旧绑定或新目录表，由项目事务维护归属并在移除时清理。
ALTER TABLE projects ADD COLUMN primary_directory_id VARCHAR(36);
ALTER TABLE local_project_bindings ADD COLUMN directory_name VARCHAR(255);

CREATE TABLE project_work_directories (
    id VARCHAR(36) NOT NULL PRIMARY KEY,
    project_id VARCHAR(36) NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    device_id VARCHAR(36) NOT NULL REFERENCES desktop_devices(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    removed_at TIMESTAMPTZ
);
CREATE INDEX idx_project_work_directories_project ON project_work_directories (project_id, created_at, id) WHERE removed_at IS NULL;

-- 目录任务单独存储，旧服务和未声明能力的设备都不能领取。
CREATE TABLE project_directory_jobs (
    id VARCHAR(36) NOT NULL PRIMARY KEY,
    project_id VARCHAR(36) NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    directory_id VARCHAR(36) NOT NULL,
    session_id VARCHAR(36) REFERENCES sessions(id) ON DELETE CASCADE,
    path VARCHAR(1024) NOT NULL,
    operation VARCHAR(4) NOT NULL CHECK (operation IN ('read', 'list')),
    status VARCHAR(12) NOT NULL CHECK (status IN ('pending', 'running', 'completed', 'failed')),
    content TEXT,
    entries TEXT,
    truncated BOOLEAN,
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_project_directory_jobs_history ON project_directory_jobs (project_id, session_id, created_at DESC, id DESC);
CREATE INDEX idx_project_directory_jobs_claim ON project_directory_jobs (directory_id, status, expires_at);
CREATE INDEX idx_project_directory_jobs_session ON project_directory_jobs (session_id);
