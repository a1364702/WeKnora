ALTER TABLE sessions DROP COLUMN IF EXISTS title_manual;
ALTER TABLE sessions DROP COLUMN IF EXISTS version;
DROP INDEX IF EXISTS idx_sessions_project_id;
ALTER TABLE sessions DROP COLUMN IF EXISTS project_id;
