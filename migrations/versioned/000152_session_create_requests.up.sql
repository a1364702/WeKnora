-- 事务内先占用请求键，提交时要么回执完整，要么仅保留删除后的防重键。
CREATE TABLE session_create_requests (
    tenant_id BIGINT NOT NULL,
    user_id VARCHAR(512) NOT NULL,
    client_request_id VARCHAR(36) NOT NULL,
    session_id VARCHAR(36),
    request_hash VARCHAR(64),
    created_at TIMESTAMPTZ,
    PRIMARY KEY (tenant_id, user_id, client_request_id),
    CHECK ((session_id IS NULL AND request_hash IS NULL AND created_at IS NULL) OR
           (session_id IS NOT NULL AND request_hash IS NOT NULL AND created_at IS NOT NULL))
);

CREATE UNIQUE INDEX idx_session_create_requests_session_id
    ON session_create_requests (session_id) WHERE session_id IS NOT NULL;

-- 不能级联删除请求键。普通删除、账号清理和直接硬删都必须在原事务内解除关联。
CREATE FUNCTION clear_session_create_receipt() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE session_create_requests SET session_id = NULL, request_hash = NULL, created_at = NULL
    WHERE session_id = OLD.id;
    RETURN NULL;
END;
$$;

CREATE TRIGGER clear_session_create_receipt_on_soft_delete
AFTER UPDATE OF deleted_at ON sessions
FOR EACH ROW WHEN (NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION clear_session_create_receipt();

CREATE TRIGGER clear_session_create_receipt_on_delete
AFTER DELETE ON sessions
FOR EACH ROW EXECUTE FUNCTION clear_session_create_receipt();
