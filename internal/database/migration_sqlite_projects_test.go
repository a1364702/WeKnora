package database

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSQLiteProjectMigrationPreservesExistingSessions(t *testing.T) {
	root := sqliteRepoRoot(t)
	chdirAndRestore(t, copySQLiteMigrationsThrough(t, root, 64))
	dbPath := filepath.Join(t.TempDir(), "projects.db")
	opts := MigrationOptions{SQLiteDBPath: dbPath}
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", opts))
	db := openSQLiteDB(t, dbPath)
	_, err := db.Exec(`INSERT INTO sessions (id, tenant_id, title) VALUES ('existing', 1, 'Keep this title')`)
	require.NoError(t, err)
	chdirAndRestore(t, root)
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", opts))
	var title string
	var projectID sql.NullString
	require.NoError(t, db.QueryRow(`SELECT title, project_id FROM sessions WHERE id = 'existing'`).Scan(&title, &projectID))
	require.Equal(t, "Keep this title", title)
	require.False(t, projectID.Valid)
	_, err = db.Exec(`INSERT INTO projects (id, tenant_id, user_id, name, storage_mode)
		VALUES ('project', 1, 'owner', 'Shared topic', 'cloud')`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE sessions SET project_id = 'project' WHERE id = 'existing'`)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT project_id FROM sessions WHERE id = 'existing'`).Scan(&projectID))
	require.Equal(t, sql.NullString{String: "project", Valid: true}, projectID)
}
