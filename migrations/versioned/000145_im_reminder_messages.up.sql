CREATE TABLE im_reminder_messages (
    delivery_id VARCHAR(36) NOT NULL REFERENCES im_push_outbox(id) ON DELETE CASCADE,
    message_id VARCHAR(255) NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    retry_at TIMESTAMPTZ,
    PRIMARY KEY (delivery_id, message_id)
);
CREATE INDEX idx_im_reminder_messages_due ON im_reminder_messages (retry_at) WHERE retry_at IS NOT NULL;
