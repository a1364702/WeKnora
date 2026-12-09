ALTER TABLE projects ADD COLUMN tool_preferences TEXT NOT NULL DEFAULT '{}';
ALTER TABLE sessions ADD COLUMN archived_at TIMESTAMPTZ;
