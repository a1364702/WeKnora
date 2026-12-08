CREATE TABLE projects (
    id VARCHAR(36) NOT NULL PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    user_id VARCHAR(36) NOT NULL,
    name VARCHAR(255) NOT NULL,
    storage_mode VARCHAR(8) NOT NULL CHECK (storage_mode IN ('cloud', 'local'))
);

CREATE INDEX idx_projects_owner ON projects(tenant_id, user_id);

ALTER TABLE sessions ADD COLUMN project_id VARCHAR(36) REFERENCES projects(id) ON DELETE SET NULL;
CREATE INDEX idx_sessions_project_id ON sessions(project_id);
