package router

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/config"
	sessionhandler "github.com/Tencent/WeKnora/internal/handler/session"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestCloudProjectFiles(t *testing.T) {
	gin.SetMode(gin.TestMode)
	baseDir := t.TempDir()
	t.Setenv("LOCAL_STORAGE_BASE_DIR", baseDir)
	t.Setenv("MAX_FILE_SIZE_MB", "1")
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.Project{}, &types.ProjectFile{}, &types.StorageBackend{},
		&types.StoredResource{}, &types.ResourceBinding{}))

	storageRepo := repository.NewStorageBackendRepository(db)
	makeBackend := func(name string) string {
		backend := &types.StorageBackend{TenantID: 1, Name: name, Provider: "local", Config: types.StorageBackendConfig{PathPrefix: name}}
		require.NoError(t, storageRepo.Create(t.Context(), backend))
		return backend.ID
	}
	originalBackend := makeBackend("original")
	defaultBackendID := originalBackend
	catalog := service.NewResourceCatalogWithStorage(repository.NewResourceRepository(db), storageRepo)
	storage := service.NewStorageBackendServiceWithResources(storageRepo, db, catalog)
	sessions := service.NewSessionService(
		nil, repository.NewSessionRepository(db), nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		service.HostSandboxManager{}, nil, nil, nil, nil, nil,
	)
	sessionHandler := sessionhandler.NewHandler(sessions,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	sessionHandler.WithProjectFiles(service.NewProjectFileService(db, sessions, storage, catalog))
	engine := gin.New()
	engine.Use(middleware.ErrorHandler())
	guards := &rbacGuards{cfg: &config.Config{Tenant: &config.TenantConfig{}}}
	RegisterSessionRoutes(engine.Group("/api/v1"), sessionHandler, nil, guards)
	engine.GET("/files", newFileServeHandler(nil, storage, catalog))

	makeProject := func(mode string) string {
		project := types.Project{ID: uuid.NewString(), TenantID: 1, UserID: "alice", Name: mode, StorageMode: mode}
		require.NoError(t, db.Create(&project).Error)
		return "/api/v1/projects/" + project.ID + "/files"
	}
	cloud := makeProject(types.ProjectStorageCloud)
	otherCloud := makeProject(types.ProjectStorageCloud)
	local := makeProject(types.ProjectStorageLocal)
	webContext := func(tenantID uint64, userID string) context.Context {
		ctx := context.WithValue(t.Context(), types.TenantIDContextKey, tenantID)
		ctx = context.WithValue(ctx, types.UserIDContextKey, userID)
		ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{ID: tenantID, DefaultStorageBackendID: &defaultBackendID})
		ctx = types.WithCaller(ctx, types.Caller{TenantID: tenantID, UserID: userID, Role: types.TenantRoleAdmin})
		return types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	}
	alice, bob, otherTenant := webContext(1, "alice"), webContext(1, "bob"), webContext(2, "alice")
	api := types.WithPrincipalAuthSource(types.WithPrincipal(alice, types.Principal{Type: types.PrincipalAPITenant, ID: "1"}), types.AuthSourceAPITenantKey)
	request := func(ctx context.Context, method, target, name, content, storageURL string, wantStatus int) *httptest.ResponseRecorder {
		var body bytes.Buffer
		var contentType string
		if method == http.MethodPost {
			writer := multipart.NewWriter(&body)
			part, err := writer.CreateFormFile("file", name)
			require.NoError(t, err)
			_, err = part.Write([]byte(content))
			require.NoError(t, err)
			if storageURL != "" {
				require.NoError(t, writer.WriteField("storage_url", storageURL))
			}
			require.NoError(t, writer.Close())
			contentType = writer.FormDataContentType()
		}
		req := httptest.NewRequestWithContext(ctx, method, target, &body)
		req.Header.Set("Content-Type", contentType)
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, req)
		require.Equal(t, wantStatus, response.Code, "%s %s: %s", method, target, response.Body)
		return response
	}
	get := func(ctx context.Context, target string, wantStatus int) *httptest.ResponseRecorder {
		return request(ctx, http.MethodGet, target, "", "", "", wantStatus)
	}
	require.JSONEq(t, `{"success":true,"data":[]}`, get(alice, cloud, http.StatusOK).Body.String())
	const content = "<script>test</script>"
	const filename = "report.html"
	for _, ctx := range []context.Context{bob, otherTenant} {
		get(ctx, cloud, http.StatusNotFound)
		request(ctx, http.MethodPost, cloud, filename, content, "", http.StatusNotFound)
	}
	get(api, cloud, http.StatusForbidden)
	get(alice, local, http.StatusNotFound)
	request(alice, http.MethodPost, local, filename, content, "", http.StatusNotFound)
	request(alice, http.MethodPost, cloud, filename, content, "local://other-file", http.StatusBadRequest)
	for _, size := range []int{(1 << 20) + 1, (2 << 20) + 1} {
		request(alice, http.MethodPost, cloud, filename, strings.Repeat("x", size), "", http.StatusRequestEntityTooLarge)
	}
	created := request(alice, http.MethodPost, cloud, filename, content, "", http.StatusCreated)
	var response struct{ Data types.ProjectFile }
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &response))
	require.Equal(t, filename, response.Data.Name)
	require.EqualValues(t, len(content), response.Data.Size)
	require.NotEmpty(t, response.Data.ID)
	require.False(t, response.Data.CreatedAt.IsZero())
	require.NotContains(t, created.Body.String(), "storage_ref")
	require.Contains(t, get(alice, cloud, http.StatusOK).Body.String(), response.Data.ID)
	filePath := "/" + response.Data.ID + "/download"
	get(alice, otherCloud+filePath, http.StatusNotFound)
	get(bob, cloud+filePath, http.StatusNotFound)
	get(otherTenant, cloud+filePath, http.StatusNotFound)

	var stored types.ProjectFile
	require.NoError(t, db.Take(&stored, "id = ?", response.Data.ID).Error)
	resource, err := catalog.Resolve(alice, stored.StorageRef)
	require.NoError(t, err)
	require.Equal(t, originalBackend, resource.StorageBackendID)
	for _, privatePath := range []string{stored.StorageRef, resource.PhysicalPath,
		strings.Replace(resource.PhysicalPath, utils.ProjectFileStoragePrefix, "%77kproj", 1)} {
		get(bob, "/files?file_path="+url.QueryEscape(privatePath), http.StatusNotFound)
	}
	_, physicalPath, _ := types.ParseStorageBackendPath(resource.PhysicalPath)
	objectPath := filepath.FromSlash(strings.TrimPrefix(physicalPath, "local://"))
	nestedRoot := filesvc.NewLocalFileService(filepath.Join(baseDir, "original", filepath.Dir(objectPath)), "")
	_, err = nestedRoot.GetFile(bob, "local://"+filepath.Base(objectPath))
	require.ErrorIs(t, err, os.ErrPermission)
	defaultBackendID = makeBackend("replacement")
	download := get(alice, cloud+filePath, http.StatusOK)
	require.Equal(t, content, download.Body.String())
	require.Equal(t, "application/octet-stream", download.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", download.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "private, no-store", download.Header().Get("Cache-Control"))
	require.Contains(t, download.Header().Get("Content-Disposition"), `attachment; filename="report.html"`)
}
