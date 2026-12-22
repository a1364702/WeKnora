ALTER TABLE sessions DROP COLUMN title_manual;
ALTER TABLE sessions DROP COLUMN version;
DROP INDEX IF EXISTS idx_sessions_project_id;
ALTER TABLE sessions DROP COLUMN project_id;
