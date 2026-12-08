-- 只记录签发设备凭据时的网页登录记录 ID，不保存网页登录令牌。
ALTER TABLE desktop_devices ADD COLUMN login_token_id VARCHAR(36);

-- 仅显式提交本机持久授权代次的新绑定置真；旧绑定不自动取得授权。
ALTER TABLE local_project_bindings ADD COLUMN native_authorized BOOLEAN NOT NULL DEFAULT FALSE;

-- 旧服务只读写旧表，无法读取会话任务或误领目录任务。
CREATE TABLE local_project_scoped_jobs (
    id VARCHAR(36) NOT NULL PRIMARY KEY,
    project_id VARCHAR(36) NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    binding_id VARCHAR(36) REFERENCES local_project_bindings(id) ON DELETE SET NULL,
    session_id VARCHAR(36) REFERENCES sessions(id) ON DELETE CASCADE,
    path VARCHAR(1024) NOT NULL,
    operation VARCHAR(4) NOT NULL CHECK (operation IN ('read', 'list')),
    status VARCHAR(12) NOT NULL CHECK (status IN ('pending', 'running', 'completed', 'failed')),
    content TEXT,
    entries TEXT,
    truncated BOOLEAN,
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    CHECK (session_id IS NOT NULL OR operation = 'list')
);
CREATE INDEX idx_local_project_scoped_jobs_history ON local_project_scoped_jobs (project_id, session_id, created_at DESC, id DESC);
CREATE INDEX idx_local_project_scoped_jobs_claim ON local_project_scoped_jobs (binding_id, status, expires_at);
CREATE INDEX idx_local_project_scoped_jobs_session ON local_project_scoped_jobs (session_id);
