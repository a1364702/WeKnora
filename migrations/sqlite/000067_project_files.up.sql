CREATE TABLE project_files (
    id VARCHAR(36) NOT NULL PRIMARY KEY,
    project_id VARCHAR(36) NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    size BIGINT NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    storage_ref TEXT NOT NULL
);

CREATE INDEX idx_project_files_by_project ON project_files(project_id, created_at DESC, id DESC);
