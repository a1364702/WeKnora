ALTER TABLE personal_todos ADD COLUMN remind_via_im BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE im_push_outbox (
    id VARCHAR(36) PRIMARY KEY NOT NULL,
    tenant_id INTEGER NOT NULL,
    owner_user_id VARCHAR(36) NOT NULL,
    channel_id VARCHAR(36) NOT NULL,
    platform VARCHAR(20) NOT NULL,
    bot_identity VARCHAR(255) NOT NULL,
    sender_id VARCHAR(255) NOT NULL,
    source_key VARCHAR(100) NOT NULL,
    content TEXT NOT NULL,
    due_at DATETIME NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    FOREIGN KEY (tenant_id, channel_id, platform, bot_identity, sender_id)
        REFERENCES im_account_links (tenant_id, channel_id, platform, bot_identity, sender_id) ON DELETE CASCADE
);
CREATE INDEX idx_im_push_due ON im_push_outbox(due_at, id);
CREATE INDEX idx_im_push_source ON im_push_outbox(tenant_id, owner_user_id, source_key);
CREATE INDEX idx_im_push_link ON im_push_outbox(tenant_id, channel_id, platform, bot_identity, sender_id);
