package router

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/mcpserver"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type skillPackageStorage struct {
	interfaces.StorageBackendResolver
	files interfaces.FileService
}

func (s skillPackageStorage) ResolveFileService(context.Context, *types.Tenant, string, string, string) (interfaces.FileService, string, error) {
	return s.files, "", nil
}

type skillPackageProtocolEndpoint struct{ protocolEndpointService }

func (s skillPackageProtocolEndpoint) Authenticate(ctx context.Context, id, token string) (*types.MCPEndpoint, error) {
	ep, err := s.protocolEndpointService.Authenticate(ctx, id, token)
	if ep != nil {
		ep.Tools = append(ep.Tools, types.MCPEndpointToolListSkillPackages,
			types.MCPEndpointToolReadSkillPackageFile, types.MCPEndpointToolGetSkillPackageDownload)
	}
	return ep, err
}

func TestMCPSkillPackageDownloadRequiresEndpointCredentialAndTool(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	server := &mcpserver.Server{}
	RegisterMCPSkillPackageDownloadRoute(engine, server, &protocolEndpointService{}, nil)
	require.Empty(t, engine.Routes())
	RegisterMCPSkillPackageDownloadRoute(engine, server, &protocolEndpointService{}, &protocolTenantService{})
	for _, testCase := range []struct {
		token string
		want  int
	}{
		{"", http.StatusUnauthorized},
		{"wrong", http.StatusUnauthorized},
		{"fixture", http.StatusForbidden},
	} {
		request := httptest.NewRequest(http.MethodGet, "/mcp/ep-1/skill-packages/pkg/download", nil)
		if testCase.token != "" {
			request.Header.Set("Authorization", "Bearer "+testCase.token)
		}
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)
		require.Equal(t, testCase.want, response.Code, response.Body.String())
	}
}

func TestSkillPackageWebAndMCPRoundTrip(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "package.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}, &types.Knowledge{},
		&types.TenantSkillCatalogEntity{}, &types.TenantSkillEntity{}, &repository.SkillPackageFile{}))
	migration, err := os.ReadFile("../../migrations/sqlite/000063_workspace_skill_packages.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(migration)).Error)
	require.NoError(t, db.Create(&types.KnowledgeBase{ID: "kb-own", TenantID: 1}).Error)
	sk := service.NewTenantSkillService(repository.NewTenantSkillRepository(db), nil,
		skillPackageStorage{files: file.NewLocalFileService(dir, "")}, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, service.HostSandboxManager{}, repository.NewSkillPackageRepository(db))
	enforce := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enforce}}
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	server := mcpserver.NewServer(&protocolKBService{}, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, sk)
	RegisterMCPServerRoutes(r, server, skillPackageProtocolEndpoint{}, &protocolTenantService{})
	RegisterMCPSkillPackageDownloadRoute(r, server, skillPackageProtocolEndpoint{}, &protocolTenantService{})
	v1 := r.Group("/api/v1", func(c *gin.Context) {
		ctx := types.WithExecutionTenant(c.Request.Context(), 1)
		c.Request = c.Request.WithContext(types.WithCaller(ctx, types.Caller{TenantID: 1, Role: types.TenantRoleAdmin}))
	})
	RegisterSkillPackageRoutes(v1, handler.NewSkillPackageHandler(sk), &rbacGuards{
		cfg: cfg, kbService: repository.NewKnowledgeBaseRepository(db),
	})

	var archive bytes.Buffer
	zipWriter := zip.NewWriter(&archive)
	manifest, err := zipWriter.Create("SKILL.md")
	require.NoError(t, err)
	_, err = manifest.Write([]byte("---\nname: workspace-check\ndescription: Example package\n---\nPackage instructions\n"))
	require.NoError(t, err)
	require.NoError(t, zipWriter.Close())
	var body bytes.Buffer
	multipartWriter := multipart.NewWriter(&body)
	part, err := multipartWriter.CreateFormFile("file", "workspace-check.zip")
	require.NoError(t, err)
	_, err = part.Write(archive.Bytes())
	require.NoError(t, err)
	require.NoError(t, multipartWriter.WriteField("knowledge_base_id", "kb-own"))
	require.NoError(t, multipartWriter.Close())
	req := httptest.NewRequest(http.MethodPost, "/api/v1/skill-packages", &body)
	req.Header.Set("Content-Type", multipartWriter.FormDataContentType())
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)
	require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
	var saved struct{ Data service.SkillPackageView }
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &saved))
	require.NotEmpty(t, saved.Data.ID)

	download := func(path, token string) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		r.ServeHTTP(res, req)
		return res
	}
	id := saved.Data.ID
	web := download("/api/v1/skill-packages/"+id+"/download", "")
	require.Equal(t, http.StatusOK, web.Code, web.Body.String())
	require.Equal(t, archive.Bytes(), web.Body.Bytes())
	call := func(name string, args map[string]string) json.RawMessage {
		t.Helper()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args}})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/mcp/ep-1", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer fixture")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
		res := httptest.NewRecorder()
		r.ServeHTTP(res, req)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		raw := res.Body.String()
		for _, line := range strings.Split(raw, "\n") {
			if data, ok := strings.CutPrefix(line, "data:"); ok {
				raw = strings.TrimSpace(data)
				break
			}
		}
		var result struct {
			Result struct {
				IsError           bool
				StructuredContent json.RawMessage
			}
		}
		require.NoError(t, json.Unmarshal([]byte(raw), &result))
		require.False(t, result.Result.IsError, raw)
		require.NotEmpty(t, result.Result.StructuredContent, raw)
		return result.Result.StructuredContent
	}
	listed := call(types.MCPEndpointToolListSkillPackages, map[string]string{"knowledge_base_id": "kb-own"})
	require.Contains(t, string(listed), id)
	preview := call(types.MCPEndpointToolReadSkillPackageFile, map[string]string{"package_id": id, "path": "SKILL.md"})
	require.Contains(t, string(preview), "Package instructions")
	result := call(types.MCPEndpointToolGetSkillPackageDownload, map[string]string{"package_id": id})
	var link map[string]string
	require.NoError(t, json.Unmarshal(result, &link))
	url := link["download_url"]
	require.Equal(t, "/mcp/ep-1/skill-packages/"+id+"/download", url)
	published := download(url, "fixture")
	require.Equal(t, http.StatusOK, published.Code, published.Body.String())
	require.Equal(t, archive.Bytes(), published.Body.Bytes())

	res = httptest.NewRecorder()
	r.ServeHTTP(res, httptest.NewRequest(http.MethodDelete, "/api/v1/skill-packages/"+id+"/knowledge-bases/kb-own", nil))
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	require.Equal(t, http.StatusOK, download(url, "fixture").Code)
}
