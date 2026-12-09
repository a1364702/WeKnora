//go:build cgo

package desktopdevice

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func testMigration(t *testing.T, db *gorm.DB, dir, filename string) {
	t.Helper()
	sql, err := os.ReadFile(filepath.Join("..", "..", "migrations", dir, filename+".sql"))
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(sql)).Error)
}

func TestDeviceLifecycleSQLite(t *testing.T) {
	dsn := filepath.ToSlash(filepath.Join(t.TempDir(), "devices.db")) + "?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=on"
	testDeviceLifecycle(t, sqlite.Open(dsn), "sqlite", "000066_desktop_devices")
}

func TestDeviceLifecyclePostgres(t *testing.T) {
	dsn := os.Getenv("WEKNORA_DEVICE_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_DEVICE_TEST_POSTGRES_DSN to run against PostgreSQL")
	}
	root, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	pool, err := root.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	schema := "desktop_device_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, root.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() { require.NoError(t, root.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })
	databaseURL, err := url.Parse(dsn)
	require.NoError(t, err)
	query := databaseURL.Query()
	query.Set("search_path", schema)
	databaseURL.RawQuery = query.Encode()
	testDeviceLifecycle(t, postgres.Open(databaseURL.String()), "versioned", "000151_desktop_devices")
}

func testDeviceLifecycle(t *testing.T, dialector gorm.Dialector, migrationsDir, migration string) {
	t.Helper()
	db, err := gorm.Open(dialector, &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	require.NoError(t, db.Exec(`CREATE TABLE tenants (id BIGINT PRIMARY KEY, status VARCHAR(20) NOT NULL, deleted_at TIMESTAMP);
		CREATE TABLE users (id VARCHAR(36) PRIMARY KEY, is_active BOOLEAN NOT NULL, deleted_at TIMESTAMP);
		CREATE TABLE auth_tokens (id VARCHAR(36) PRIMARY KEY, user_id VARCHAR(36) NOT NULL, token TEXT NOT NULL,
			token_type VARCHAR(50) NOT NULL, is_revoked BOOLEAN NOT NULL DEFAULT FALSE, expires_at TIMESTAMP NOT NULL, updated_at TIMESTAMP);
		CREATE TABLE tenant_members (tenant_id BIGINT NOT NULL, user_id VARCHAR(36) NOT NULL,
			role VARCHAR(20) NOT NULL, status VARCHAR(20) NOT NULL, deleted_at TIMESTAMP);
		INSERT INTO tenants VALUES (7, 'active', NULL), (8, 'active', NULL);
		INSERT INTO users VALUES ('alice', TRUE, NULL), ('bob', TRUE, NULL);
		INSERT INTO tenant_members VALUES (7, 'alice', 'contributor', 'active', NULL),
			(8, 'alice', 'owner', 'active', NULL), (7, 'bob', 'admin', 'active', NULL);`).Error)
	testMigration(t, db, migrationsDir, migration+".up")
	readMigration, scopedMigration := setupProjectReads(t, db, migrationsDir)
	require.NoError(t, db.Exec(`CREATE TABLE messages (id VARCHAR(36) PRIMARY KEY, session_id VARCHAR(36) NOT NULL,
		role VARCHAR(50) NOT NULL, is_completed BOOLEAN NOT NULL DEFAULT FALSE, deleted_at TIMESTAMP)`).Error)
	directoryMigration, workspaceMigration, turnMigration := "000156_project_directories", "000157_project_workspace", "000158_device_turns"
	if migrationsDir == "sqlite" {
		directoryMigration, workspaceMigration, turnMigration = "000071_project_directories", "000072_project_workspace", "000073_device_turns"
	}
	testMigration(t, db, migrationsDir, directoryMigration+".up")
	testMigration(t, db, migrationsDir, workspaceMigration+".up")
	testMigration(t, db, migrationsDir, turnMigration+".up")
	require.NoError(t, db.Exec(`INSERT INTO auth_tokens (id, user_id, token, token_type, expires_at) VALUES
		('alice-token', 'alice', 'alice-web', 'access_token', ?), ('bob-token', 'bob', 'bob-web', 'access_token', ?),
		('other-token', 'alice', 'alice-workspace-8', 'access_token', ?)`,
		time.Now().Add(time.Hour).UTC(), time.Now().Add(time.Hour).UTC(), time.Now().Add(time.Hour).UTC()).Error)

	handler := NewHandler(db)
	engine := gin.New()
	engine.POST("/devices/heartbeat", handler.Heartbeat)
	engine.POST("/devices/disconnect", handler.Disconnect)
	// 这里直接设入网页登录中间件的身份，单独验证设备边界与数据库状态。
	web := engine.Group("/devices", func(c *gin.Context) {
		caller := types.Caller{UserID: "alice", TenantID: 7, Role: types.TenantRoleContributor}
		switch c.GetHeader("Authorization") {
		case "Bearer alice-web":
		case "Bearer alice-workspace-8":
			caller.TenantID = 8
		case "Bearer bob-web":
			caller.UserID = "bob"
		case "Bearer internal":
			c.Request = c.Request.WithContext(types.WithInternalDispatch(c.Request.Context(), types.InternalDispatch{UserID: "alice", TenantID: 7}))
		default:
			if c.GetHeader("X-API-Key") != "api-key" {
				c.AbortWithStatus(http.StatusUnauthorized)
				return
			}
			c.Next()
			return
		}
		ctx := types.WithCaller(c.Request.Context(), caller)
		ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: caller.UserID})
		ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	web.POST("/register", handler.Register)
	web.GET("", handler.List)
	web.DELETE("/:id", handler.Revoke)
	call := func(method, path, auth, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, "/devices"+path, strings.NewReader(body))
		request.Header.Set("X-Tenant-ID", "8")
		if auth != "" {
			request.Header.Set("Authorization", "Bearer "+auth)
		}
		if auth == "api-key" {
			request.Header.Set("X-API-Key", auth)
		}
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)
		return response
	}
	expect := func(response *httptest.ResponseRecorder, status int) {
		t.Helper()
		require.Equal(t, status, response.Code, response.Body.String())
	}
	list := func(auth string) []Device {
		response := call("GET", "", auth, "")
		expect(response, 200)
		require.NotContains(t, response.Body.String(), "credential")
		require.NotContains(t, response.Body.String(), "last_sequence")
		require.NotContains(t, response.Body.String(), "user_id")
		require.NotContains(t, response.Body.String(), "tenant_id")
		var result struct{ Data []Device }
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
		require.NotNil(t, result.Data)
		return result.Data
	}
	t.Run("AuthenticatedRegistration", func(t *testing.T) {
		registerBody := `{"name":"  Windows client  "}`
		expect(call("POST", "/register", "", registerBody), 401)
		expect(call("POST", "/register", "api-key", registerBody), 403)
		expect(call("POST", "/register", "internal", registerBody), 403)
		expect(call("POST", "/register", "alice-web", `{"name":"Desktop","tenant_id":8}`), 400)
		expect(call("POST", "/register", "alice-web", `{"name":"Desktop","device_id":"bad"}`), 400)
		expect(call("POST", "/register", "alice-web", `{"name":"   "}`), 400)
		require.NoError(t, db.Exec("UPDATE tenant_members SET role = 'viewer' WHERE tenant_id = 7 AND user_id = 'alice'").Error)
		expect(call("POST", "/register", "alice-web", registerBody), 403)
		require.NoError(t, db.Exec("UPDATE tenant_members SET role = 'owner' WHERE tenant_id = 7 AND user_id = 'alice'").Error)

		register := func(body string) registeredDevice {
			t.Helper()
			response := call("POST", "/register", "alice-web", body)
			expect(response, 201)
			require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
			var result struct{ Data registeredDevice }
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
			require.Equal(t, "alice", result.Data.UserID)
			require.EqualValues(t, 7, result.Data.TenantID)
			require.True(t, result.Data.Device.Online)
			require.NotNil(t, result.Data.Device.LastSeenAt)
			require.True(t, strings.HasPrefix(result.Data.Credential, registeredPrefix))
			return result.Data
		}
		initial := register(registerBody)
		require.Equal(t, "Windows client", initial.Device.Name)
		var savedDigest string
		require.NoError(t, db.Raw("SELECT credential_digest FROM desktop_devices WHERE id = ?", initial.Device.ID).Scan(&savedDigest).Error)
		require.Equal(t, deviceCredentialDigest(initial.Credential), savedDigest)
		require.NotContains(t, savedDigest, initial.Credential)
		require.Empty(t, list("bob-web"))
		require.Empty(t, list("alice-workspace-8"))
		expect(call("GET", "", initial.Credential, ""), 401)
		expect(call("POST", "/register", initial.Credential, registerBody), 401)
		expect(call("POST", "/heartbeat", "alice-web", `{"sequence":1}`), 401)
		expect(call("POST", "/heartbeat", "api-key", `{"sequence":1}`), 401)
		expect(call("POST", "/heartbeat", initial.Credential, `{"sequence":0}`), 400)
		expect(call("POST", "/heartbeat", initial.Credential, `{"sequence":1}`), 204)
		t.Run("AtomicFolderProject", func(t *testing.T) {
			testAtomicFolderProject(t, db, initial.Credential, initial.Device.ID)
		})
		response := call("POST", "/heartbeat", initial.Credential, `{"sequence":1}`)
		expect(response, 409)
		require.JSONEq(t, `{"error":"heartbeat sequence already passed","data":{"last_sequence":1}}`, response.Body.String())
		require.NoError(t, db.Exec("UPDATE tenants SET status = 'disabled' WHERE id = 7").Error)
		expect(call("POST", "/heartbeat", initial.Credential, `{"sequence":2}`), 401)
		require.NoError(t, db.Exec("UPDATE tenants SET status = 'active' WHERE id = 7").Error)
		require.NoError(t, db.Exec("UPDATE tenant_members SET role = 'viewer' WHERE tenant_id = 7 AND user_id = 'alice'").Error)
		expect(call("POST", "/heartbeat", initial.Credential, `{"sequence":2}`), 401)
		require.False(t, list("alice-web")[0].Online)
		require.NoError(t, db.Exec("UPDATE tenant_members SET role = 'owner' WHERE tenant_id = 7 AND user_id = 'alice'").Error)
		require.NoError(t, db.Exec("UPDATE desktop_devices SET last_seen_at = ? WHERE id = ?", time.Now().UTC().Add(-2*onlineTTL), initial.Device.ID).Error)
		require.False(t, list("alice-web")[0].Online)
		expect(call("POST", "/heartbeat", initial.Credential, `{"sequence":2}`), 401)
		expect(call("POST", "/heartbeat", initial.Credential, `{"sequence":1}`), 401)

		resumeBody := `{"name":"Desktop again","device_id":"` + initial.Device.ID + `"}`
		expect(call("POST", "/register", "bob-web", resumeBody), 404)
		expect(call("POST", "/register", "alice-workspace-8", resumeBody), 404)
		resumed := register(resumeBody)
		require.Equal(t, initial.Device.ID, resumed.Device.ID)
		require.WithinDuration(t, initial.Device.CreatedAt, resumed.Device.CreatedAt, time.Microsecond)
		require.NotEqual(t, initial.Credential, resumed.Credential)
		expect(call("POST", "/heartbeat", initial.Credential, `{"sequence":2}`), 401)
		expect(call("POST", "/heartbeat", resumed.Credential, `{"sequence":1}`), 204)
		expect(call("POST", "/disconnect", "alice-web", ""), 401)
		expect(call("POST", "/disconnect", resumed.Credential, ""), 204)
		require.False(t, list("alice-web")[0].Online)
		expect(call("POST", "/heartbeat", resumed.Credential, `{"sequence":2}`), 401)
		expect(call("POST", "/disconnect", resumed.Credential, ""), 401)

		reconnected := register(resumeBody)
		require.Equal(t, initial.Device.ID, reconnected.Device.ID)
		expect(call("DELETE", "/"+reconnected.Device.ID, "bob-web", ""), 404)
		expect(call("DELETE", "/"+reconnected.Device.ID, "alice-workspace-8", ""), 404)
		expect(call("DELETE", "/"+reconnected.Device.ID, "alice-web", ""), 204)
		revoked := list("alice-web")[0]
		require.NotNil(t, revoked.RevokedAt)
		require.False(t, revoked.Online)
		expect(call("DELETE", "/"+reconnected.Device.ID, "alice-web", ""), 204)
		require.True(t, revoked.RevokedAt.Equal(*list("alice-web")[0].RevokedAt))
		expect(call("POST", "/heartbeat", reconnected.Credential, `{"sequence":1}`), 401)
		expect(call("POST", "/register", "alice-web", resumeBody), 404)
	})
	t.Run("LegacyDeviceRetired", func(t *testing.T) {
		id := uuid.NewString()
		credential := "wd1_" + strings.Repeat("a", 43)
		now := time.Now().UTC()
		require.NoError(t, db.Exec(`INSERT INTO desktop_devices (id, tenant_id, user_id, name, credential_digest, created_at, last_seen_at)
			VALUES (?, 7, 'alice', 'Legacy desktop', ?, ?, ?)`, id, fmt.Sprintf("%x", sha256.Sum256([]byte(credential))), now, now).Error)
		expect(call("POST", "/heartbeat", credential, `{"sequence":1}`), 401)
		expect(call("POST", "/disconnect", credential, ""), 401)
		expect(call("POST", "/register", "alice-web", `{"name":"Desktop","device_id":"`+id+`"}`), 404)
		devices := list("alice-web")
		require.Len(t, devices, 2)
		require.Equal(t, id, devices[0].ID)
		require.False(t, devices[0].Online)
		expect(call("DELETE", "/"+id, "alice-web", ""), 204)
	})
	t.Run("TurnRelay", func(t *testing.T) { testTurnRelay(t, db) })
	if !t.Run("LocalProjectReads", func(t *testing.T) {
		testLocalProjectReads(t, db, migrationsDir, readMigration, scopedMigration, directoryMigration)
	}) {
		return
	}
	testMigration(t, db, migrationsDir, turnMigration+".down")
	testMigration(t, db, migrationsDir, migration+".down")
	require.False(t, db.Migrator().HasTable("desktop_devices"))
	require.False(t, db.Migrator().HasTable("desktop_device_pairings"))
}
