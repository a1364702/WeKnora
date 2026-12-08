
package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	sessionhandler "github.com/Tencent/WeKnora/internal/handler/session"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestPersonalProjectsAndWebSessions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.Project{}, &types.Session{}))
	require.NoError(t, db.Exec(`CREATE TABLE im_channel_sessions (
		id INTEGER PRIMARY KEY, session_id TEXT, platform TEXT, chat_id TEXT,
		thread_id TEXT, user_id TEXT, agent_id TEXT, im_channel_id TEXT, deleted_at DATETIME
	)`).Error)

	sessionSvc := service.NewSessionService(
		nil, repository.NewSessionRepository(db), nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		service.HostSandboxManager{}, nil, nil, nil, nil, nil,
	)
	sessionHandler := sessionhandler.NewHandler(sessionSvc,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	engine := gin.New()
	engine.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), types.MustTenantIDFromContext(c.Request.Context()))
	})
	guards := &rbacGuards{cfg: &config.Config{Tenant: &config.TenantConfig{}}}
	RegisterSessionRoutes(engine.Group("/api/v1"), sessionHandler, nil, guards)

	webContext := func(tenantID uint64, userID string) context.Context {
		ctx := context.WithValue(t.Context(), types.TenantIDContextKey, tenantID)
		ctx = context.WithValue(ctx, types.UserIDContextKey, userID)
		ctx = types.WithCaller(ctx, types.Caller{TenantID: tenantID, UserID: userID, Role: types.TenantRoleAdmin})
		return types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	}
	alice := webContext(1, "alice")
	bob := webContext(1, "bob")
	aliceElsewhere := webContext(2, "alice")
	api := types.WithPrincipalAuthSource(types.WithPrincipal(alice, types.Principal{Type: types.PrincipalAPITenant, ID: "1"}),
		types.AuthSourceAPITenantKey)
	request := func(ctx context.Context, method, path, body string, status int) (map[string]json.RawMessage, string) {
		req := httptest.NewRequestWithContext(ctx, method, "/api/v1"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, req)
		require.Equal(t, status, response.Code, "%s %s: %s", method, path, response.Body)
		var result map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
		return result, response.Body.String()
	}
	createProject := func(ctx context.Context, name, mode string) types.Project {
		result, body := request(ctx, http.MethodPost, "/projects", `{"name":"`+name+`","storage_mode":"`+mode+
			`","tenant_id":99,"user_id":"spoofed"}`, http.StatusCreated)
		require.NotContains(t, body, "tenant_id")
		require.NotContains(t, body, "user_id")
		var project types.Project
		require.NoError(t, json.Unmarshal(result["data"], &project))
		require.Equal(t, mode, project.StorageMode)
		require.NotEmpty(t, project.ID)
		return project
	}
	request(alice, http.MethodPost, "/projects", `{"name":" ","storage_mode":"cloud"}`, http.StatusBadRequest)
	request(alice, http.MethodPost, "/projects", `{"name":"x","storage_mode":"unknown"}`, http.StatusBadRequest)
	cloud := createProject(alice, "  Research  ", types.ProjectStorageCloud)
	local := createProject(alice, "Local", types.ProjectStorageLocal)
	require.Equal(t, "Research", cloud.Name)
	for _, other := range []context.Context{bob, aliceElsewhere} {
		result, _ := request(other, http.MethodGet, "/projects", "", http.StatusOK)
		require.JSONEq(t, `[]`, string(result["data"]))
		request(other, http.MethodGet, "/sessions?project_id="+cloud.ID, "", http.StatusNotFound)
		request(other, http.MethodPost, "/sessions", `{"project_id":"`+cloud.ID+`"}`, http.StatusNotFound)
	}
	request(api, http.MethodGet, "/projects", "", http.StatusForbidden)
	request(api, http.MethodPost, "/sessions", `{"project_id":"`+cloud.ID+`"}`, http.StatusForbidden)
	request(alice, http.MethodPost, "/sessions", `{"kind":"assistant","project_id":"`+cloud.ID+`"}`, http.StatusBadRequest)
	for _, ctx := range []context.Context{bob, aliceElsewhere} {
		foreign := createProject(ctx, "Hidden", types.ProjectStorageCloud)
		request(alice, http.MethodGet, "/sessions?project_id="+foreign.ID+"&source=api", "", http.StatusNotFound)
	}

	createSession := func(body string, wantProjectID *string) types.Session {
		result, _ := request(alice, http.MethodPost, "/sessions", body, http.StatusCreated)
		var created types.Session
		require.NoError(t, json.Unmarshal(result["data"], &created))
		require.Equal(t, wantProjectID, created.ProjectID)
		return created
	}
	first := createSession(`{"title":"First","project_id":"`+cloud.ID+`"}`, &cloud.ID)
	second := createSession(`{"title":"Second","project_id":"`+cloud.ID+`"}`, &cloud.ID)
	regular := createSession(`{"title":"No project"}`, nil)
	assistant := createSession(`{"kind":"assistant"}`, nil)
	channel := createSession(`{"title":"IM history"}`, nil)
	require.NoError(t, db.Exec(`INSERT INTO im_channel_sessions (session_id, platform, deleted_at)
		VALUES (?, 'feishu', CURRENT_TIMESTAMP)`, channel.ID).Error)
	ownerless := &types.Session{TenantID: 1}
	require.NoError(t, db.Create(ownerless).Error)
	patchBody := `{"project_id":"` + cloud.ID + `"}`
	for _, id := range []string{assistant.ID, channel.ID, ownerless.ID} {
		request(alice, http.MethodPatch, "/sessions/"+id+"/project", patchBody, http.StatusNotFound)
	}
	for _, other := range []context.Context{bob, aliceElsewhere} {
		request(other, http.MethodPatch, "/sessions/"+first.ID+"/project", `{"project_id":null}`, http.StatusNotFound)
		request(other, http.MethodGet, "/sessions/"+first.ID, "", http.StatusNotFound)
	}
	request(alice, http.MethodPatch, "/sessions/"+regular.ID+"/project", `{}`, http.StatusBadRequest)
	request(alice, http.MethodPatch, "/sessions/"+regular.ID+"/project", `{"project_id":1}`, http.StatusBadRequest)
	request(alice, http.MethodPut, "/sessions/"+regular.ID, patchBody, http.StatusOK)
	detail, _ := request(alice, http.MethodGet, "/sessions/"+regular.ID, "", http.StatusOK)
	require.Contains(t, string(detail["data"]), `"project_id":null`)

	path := "/sessions?project_id=" + cloud.ID
	result, _ := request(alice, http.MethodGet, path+"&page_size=1", "", http.StatusOK)
	require.Equal(t, "2", string(result["total"]))
	var list []types.SessionListItem
	require.NoError(t, json.Unmarshal(result["data"], &list))
	require.Len(t, list, 1)
	require.Equal(t, &cloud.ID, list[0].ProjectID)
	result, _ = request(alice, http.MethodPatch, "/sessions/"+first.ID+"/project",
		`{"project_id":"`+local.ID+`"}`, http.StatusOK)
	require.JSONEq(t, `{"id":"`+first.ID+`","project_id":"`+local.ID+`"}`, string(result["data"]))
	result, _ = request(alice, http.MethodPatch, "/sessions/"+second.ID+"/project",
		`{"project_id":null}`, http.StatusOK)
	require.JSONEq(t, `{"id":"`+second.ID+`","project_id":null}`, string(result["data"]))
	result, _ = request(alice, http.MethodGet, path, "", http.StatusOK)
	require.Equal(t, "0", string(result["total"]))
	require.JSONEq(t, `[]`, string(result["data"]))
}
