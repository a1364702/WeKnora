package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/desktopdevice"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/mcpserver"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDeviceRoutesSplitWebAndClientAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("LOCAL_STORAGE_BASE_DIR", t.TempDir())
	engine := NewRouter(RouterParams{
		Config:               &config.Config{},
		SystemHandler:        &handler.SystemHandler{},
		MCPServer:            &mcpserver.Server{},
		MCPEndpointService:   &stubMCPEndpointServiceForRoutes{},
		TenantService:        &protocolTenantService{},
		DesktopDeviceHandler: desktopdevice.NewHandler(nil),
	})
	for _, route := range engine.Routes() {
		if route.Method == http.MethodPost {
			require.NotContains(t, []string{"/api/v1/devices/pair", "/api/v1/devices/pairings"}, route.Path)
		}
	}
	for _, tc := range []struct {
		method, path, body, expectedError string
	}{
		{http.MethodGet, "/devices", "", "missing authentication"},
		{http.MethodPost, "/devices/register", `{"name":"Desktop"}`, "missing authentication"},
		{http.MethodDelete, "/devices/a-device-id", "", "missing authentication"},
		{http.MethodPost, "/devices/heartbeat", `{"sequence":1}`, "invalid or revoked device credential"},
		{http.MethodPost, "/devices/disconnect", "", "invalid or revoked device credential"},
		{http.MethodPost, "/devices/project-bindings", `{}`, "invalid or revoked device credential"},
		{http.MethodPost, "/devices/folder-projects", `{}`, "invalid or revoked device credential"},
		{http.MethodPost, "/devices/project-jobs/claim", `{}`, "invalid or revoked device credential"},
		{http.MethodPost, "/devices/project-jobs/id/result", `{}`, "invalid or revoked device credential"},
		{http.MethodGet, "/local-projects/id/binding", "", "missing authentication"},
		{http.MethodDelete, "/local-projects/id/binding", "", "missing authentication"},
		{http.MethodGet, "/local-projects/id/jobs", "", "missing authentication"},
		{http.MethodPost, "/local-projects/id/jobs", `{}`, "missing authentication"},
	} {
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, httptest.NewRequest(tc.method, "/api/v1"+tc.path, strings.NewReader(tc.body)))
		require.Equal(t, http.StatusUnauthorized, response.Code, tc.path)
		require.Contains(t, response.Body.String(), tc.expectedError, tc.path)
	}
	for _, path := range []string{"heartbeat", "disconnect", "project-bindings", "folder-projects", "project-jobs/claim", "project-jobs/id/result"} {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/devices/"+path, strings.NewReader(`{}`))
		request.Header.Set("Authorization", "Bearer wd1_"+strings.Repeat("a", 43))
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)
		require.Equal(t, http.StatusUnauthorized, response.Code, path)
		require.Contains(t, response.Body.String(), "invalid or revoked device credential", path)
	}
}
