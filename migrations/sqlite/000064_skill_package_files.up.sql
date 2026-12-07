ALTER TABLE tenant_skill_catalog ADD COLUMN revision INTEGER NOT NULL DEFAULT 0;

CREATE TABLE skill_package_files (
    package_id TEXT NOT NULL REFERENCES tenant_skill_catalog(id) ON DELETE CASCADE,
    revision INTEGER NOT NULL,
    path TEXT NOT NULL,
    storage_ref TEXT NOT NULL,
    size INTEGER NOT NULL CHECK (size >= 0),
    PRIMARY KEY (package_id, revision, path)
);

-- 原授权只覆盖已关联的包，工作空间读取权限须重新启用。
UPDATE mcp_endpoints
SET tools = (
    SELECT json_group_array(value)
    FROM json_each(mcp_endpoints.tools)
    WHERE value NOT IN ('list_skill_packages', 'list_skill_package_files', 'read_skill_package_file', 'get_skill_package_download')
)
WHERE EXISTS (
    SELECT 1 FROM json_each(mcp_endpoints.tools)
    WHERE value IN ('list_skill_packages', 'list_skill_package_files', 'read_skill_package_file', 'get_skill_package_download')
);
