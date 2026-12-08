CREATE TABLE local_project_bindings (
    id VARCHAR(36) NOT NULL PRIMARY KEY,
    project_id VARCHAR(36) NOT NULL UNIQUE REFERENCES projects(id) ON DELETE CASCADE,
    device_id VARCHAR(36) NOT NULL REFERENCES desktop_devices(id) ON DELETE CASCADE
);
CREATE INDEX idx_local_project_bindings_device ON local_project_bindings (device_id);

CREATE TABLE local_project_read_jobs (
    id VARCHAR(36) NOT NULL PRIMARY KEY,
    project_id VARCHAR(36) NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    binding_id VARCHAR(36) REFERENCES local_project_bindings(id) ON DELETE SET NULL,
    path VARCHAR(1024) NOT NULL,
    status VARCHAR(12) NOT NULL CHECK (status IN ('pending', 'running', 'completed', 'failed')),
    content TEXT,
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_local_project_read_jobs_history ON local_project_read_jobs (project_id, created_at DESC, id DESC);
CREATE INDEX idx_local_project_read_jobs_claim ON local_project_read_jobs (binding_id, status, expires_at);
