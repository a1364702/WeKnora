CREATE TABLE personal_todo_feishu_pairings (
    tenant_id BIGINT NOT NULL,
    owner_user_id VARCHAR(36) NOT NULL,
    code_hash VARCHAR(64) NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, owner_user_id)
);

CREATE TABLE personal_todo_feishu_links (
    tenant_id BIGINT NOT NULL,
    channel_id VARCHAR(255) NOT NULL,
    sender_id VARCHAR(255) NOT NULL,
    owner_user_id VARCHAR(36) NOT NULL,
    PRIMARY KEY (tenant_id, channel_id, sender_id)
);
CREATE INDEX idx_personal_todo_feishu_links_owner ON personal_todo_feishu_links(tenant_id, owner_user_id);
