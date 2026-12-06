WITH duplicate_requests AS (
    SELECT id, ROW_NUMBER() OVER (PARTITION BY owner_user_id, idempotency_key ORDER BY created_at, id) AS position
    FROM personal_todos
    WHERE idempotency_key IS NOT NULL
)
UPDATE personal_todos SET idempotency_key = NULL
WHERE id IN (SELECT id FROM duplicate_requests WHERE position > 1);

CREATE UNIQUE INDEX idx_personal_todos_account_request ON personal_todos(owner_user_id, idempotency_key);
CREATE INDEX idx_personal_todos_account ON personal_todos(owner_user_id, status, due_date);
