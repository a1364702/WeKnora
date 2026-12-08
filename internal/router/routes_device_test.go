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
	for _, tc := range []struct {
		method, path, body, expectedError string
	}{
		{http.MethodGet, "/devices", "", "missing authentication"},
		{http.MethodPost, "/devices/pairings", "", "missing authentication"},
		{http.MethodDelete, "/devices/a-device-id", "", "missing authentication"},
		{http.MethodPost, "/devices/pair", `{"code":"wrong","name":"Desktop"}`, "invalid or expired pairing code"},
		{http.MethodPost, "/devices/heartbeat", `{"sequence":1}`, "invalid or revoked device credential"},
		{http.MethodPost, "/devices/project-bindings", `{}`, "invalid or revoked device credential"},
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
}
