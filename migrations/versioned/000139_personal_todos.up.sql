CREATE TABLE IF NOT EXISTS personal_todos (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    owner_user_id VARCHAR(36) NOT NULL,
    title VARCHAR(250) NOT NULL,
    notes TEXT NOT NULL DEFAULT '',
    due_date VARCHAR(10) NOT NULL DEFAULT '',
    remind_at TIMESTAMPTZ,
    reminder_sent_at TIMESTAMPTZ,
    source_url TEXT NOT NULL DEFAULT '',
    status VARCHAR(16) NOT NULL CHECK (status IN ('pending', 'completed')),
    revision BIGINT NOT NULL CHECK (revision > 0),
    idempotency_key VARCHAR(128),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_personal_todos_request ON personal_todos(tenant_id, owner_user_id, idempotency_key);
CREATE INDEX IF NOT EXISTS idx_personal_todos_owner ON personal_todos(tenant_id, owner_user_id, status, due_date);
CREATE INDEX IF NOT EXISTS idx_personal_todos_reminder ON personal_todos(remind_at) WHERE status = 'pending' AND reminder_sent_at IS NULL AND remind_at IS NOT NULL;
