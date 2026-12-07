ALTER TABLE tenant_skill_catalog ADD COLUMN revision BIGINT NOT NULL DEFAULT 0;

CREATE TABLE skill_package_files (
    package_id VARCHAR(36) NOT NULL REFERENCES tenant_skill_catalog(id) ON DELETE CASCADE,
    revision BIGINT NOT NULL,
    path TEXT NOT NULL,
    storage_ref TEXT NOT NULL,
    size BIGINT NOT NULL CHECK (size >= 0),
    PRIMARY KEY (package_id, revision, path)
);

-- 原授权只覆盖已关联的包。让管理员重新选择工作空间读取权限，避免升级扩大旧令牌的范围。
UPDATE mcp_endpoints
SET tools = tools - ARRAY['list_skill_packages', 'list_skill_package_files', 'read_skill_package_file', 'get_skill_package_download']
WHERE tools ?| ARRAY['list_skill_packages', 'list_skill_package_files', 'read_skill_package_file', 'get_skill_package_download'];
