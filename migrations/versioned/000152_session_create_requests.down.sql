DROP TRIGGER IF EXISTS clear_session_create_receipt_on_delete ON sessions;
DROP TRIGGER IF EXISTS clear_session_create_receipt_on_soft_delete ON sessions;
DROP FUNCTION IF EXISTS clear_session_create_receipt();
DROP TABLE IF EXISTS session_create_requests;
