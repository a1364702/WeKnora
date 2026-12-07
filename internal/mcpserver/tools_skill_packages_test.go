package mcpserver

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

type stubSkillPackageService struct {
	linkedKB      string
	fileContent   string
	query         service.SkillPackageQuery
	tenantID      uint64
	listLookups   int
	archiveAccess int
	files         map[string]string
	update        types.SkillPackageUpdate
	imported      []byte
	replaceID     string
	deleted       string
}

func (stub *stubSkillPackageService) ListSkillPackages(_ context.Context, tenantID uint64, query service.SkillPackageQuery) ([]service.SkillPackageView, error) {
	stub.tenantID, stub.query = tenantID, query
	stub.listLookups++
	if tenantID != 1 || (query.AllowedKnowledgeBaseIDs != nil && !slices.Contains(query.AllowedKnowledgeBaseIDs, stub.linkedKB)) ||
		(query.PackageID != "" && query.PackageID != "pkg") {
		return nil, nil
	}
	return []service.SkillPackageView{{ID: "pkg", Name: "workflow", Version: "1.0", Revision: 3}}, nil
}

func (stub *stubSkillPackageService) ListSkillPackageFiles(_ context.Context, tenantID uint64, id string) ([]service.SkillFileEntry, error) {
	if tenantID != 1 || id != "pkg" {
		return nil, apperrors.NewNotFoundError("skill package not found")
	}
	stub.archiveAccess++
	return []service.SkillFileEntry{{Path: "SKILL.md", Size: 6}}, nil
}

func (stub *stubSkillPackageService) ReadSkillPackageFile(_ context.Context, tenantID uint64, id, path string) (*service.SkillFileContent, error) {
	if tenantID != 1 || id != "pkg" {
		return nil, apperrors.NewNotFoundError("skill package not found")
	}
	stub.archiveAccess++
	if path == "image.png" {
		return &service.SkillFileContent{Path: path, Binary: true, Encoding: "base64", Content: "cHJpdmF0ZQ=="}, nil
	}
	return &service.SkillFileContent{Path: path, Encoding: "utf-8", Content: stub.fileContent}, nil
}

func (stub *stubSkillPackageService) DownloadSkillPackage(_ context.Context, tenantID uint64, id string) (string, []byte, error) {
	if tenantID != 1 || id != "pkg" {
		return "", nil, apperrors.NewNotFoundError("skill package not found")
	}
	stub.archiveAccess++
	return "workflow.zip", []byte("original ZIP bytes"), nil
}

func (stub *stubSkillPackageService) CreateSkillPackage(_ context.Context, tenantID uint64, files map[string]string) (*service.SkillPackageView, error) {
	stub.tenantID, stub.files = tenantID, files
	return &service.SkillPackageView{ID: "pkg", Revision: 1}, nil
}

func (stub *stubSkillPackageService) UpdateSkillPackage(_ context.Context, tenantID uint64, id string, update types.SkillPackageUpdate) (*service.SkillPackageView, error) {
	if tenantID != 1 || id != "pkg" {
		return nil, apperrors.NewNotFoundError("skill package not found")
	}
	if update.Revision != 0 {
		return nil, apperrors.NewConflictError("skill package revision changed")
	}
	stub.update = update
	return &service.SkillPackageView{ID: id, Revision: 1}, nil
}

func (stub *stubSkillPackageService) SaveSkillPackage(_ context.Context, tenantID uint64, archive []byte, replaceID, kbID string) (*service.SkillPackageView, error) {
	if tenantID != 1 || kbID != "" {
		return nil, apperrors.NewBadRequestError("unexpected import target")
	}
	stub.imported, stub.replaceID = archive, replaceID
	return &service.SkillPackageView{ID: "pkg", Revision: 1}, nil
}

func (stub *stubSkillPackageService) DeleteCatalog(_ context.Context, tenantID uint64, id string) error {
	if tenantID != 1 || id != "pkg" {
		return apperrors.NewNotFoundError("skill package not found")
	}
	stub.deleted = id
	return nil
}

func TestSkillPackageListWithoutFilterDoesNotResolveKnowledgeBases(t *testing.T) {
	stub := &stubSkillPackageService{}
	srv := &Server{skillPackages: stub}
	ep := &types.MCPEndpoint{ID: "ep", TenantID: 1, KnowledgeBaseIDs: types.StringArray{"unavailable"}}
	result, err := srv.handleListSkillPackages(mcpCallContext(1, ep), mcp.CallToolRequest{})
	require.NoError(t, err)
	require.False(t, result.IsError)
	require.Equal(t, service.SkillPackageQuery{}, stub.query)
	require.Equal(t, []skillPackageSummary{{ID: "pkg", Name: "workflow", Version: "1.0", Revision: 3}},
		result.StructuredContent.(map[string]any)["skill_packages"])
}

func TestSkillPackageScopeRejectsForeignAndMalformedFilters(t *testing.T) {
	srv := newScopeTestServer(&types.KnowledgeBase{ID: "allowed", TenantID: 1}, &types.KnowledgeBase{ID: "private", TenantID: 1})
	stub := &stubSkillPackageService{linkedKB: "allowed"}
	srv.skillPackages = stub
	srv.knowledgeService = &stubKnowledgeService{docs: map[string]*types.Knowledge{
		"linked": {ID: "linked", KnowledgeBaseID: "allowed", TenantID: 1},
		"hidden": {ID: "hidden", KnowledgeBaseID: "private", TenantID: 1},
	}}
	ep := &types.MCPEndpoint{ID: "ep", TenantID: 1, KnowledgeBaseIDs: types.StringArray{"allowed"}}
	ctx := mcpCallContext(1, ep)
	for _, args := range []map[string]any{
		{"knowledge_base_id": "private"}, {"document_id": "hidden"}, {"document_id": 12}, {"knowledge_base_id": " "},
	} {
		result, err := srv.handleListSkillPackages(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: args}})
		require.NoError(t, err)
		require.True(t, result.IsError)
	}
	require.Zero(t, stub.listLookups)
	result, err := srv.handleListSkillPackages(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
		Arguments: map[string]any{"document_id": "linked", "name": "workflow"},
	}})
	require.NoError(t, err)
	require.False(t, result.IsError)
	require.Equal(t, service.SkillPackageQuery{
		Name: "workflow", DocumentID: "linked", AllowedKnowledgeBaseIDs: []string{"allowed"},
	}, stub.query)
	require.Equal(t, uint64(1), stub.tenantID)
}

func TestSkillPackageDownloadRechecksWorkspaceAndEndpointTool(t *testing.T) {
	srv := newScopeTestServer()
	stub := &stubSkillPackageService{}
	srv.skillPackages = stub
	ep := &types.MCPEndpoint{ID: "ep", TenantID: 1, Enabled: true,
		Tools: types.StringArray{types.MCPEndpointToolGetSkillPackageDownload}}
	ctx := mcpCallContext(1, ep)
	result, err := srv.handleGetSkillPackageDownload(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
		Arguments: map[string]any{"package_id": "pkg"},
	}})
	require.NoError(t, err)
	require.False(t, result.IsError)
	link := result.StructuredContent.(map[string]string)["download_url"]
	require.Equal(t, "/mcp/ep/skill-packages/pkg/download", link)
	require.Equal(t, service.SkillPackageQuery{PackageID: "pkg"}, stub.query)
	require.Zero(t, stub.archiveAccess)

	download := func(ctx context.Context) *httptest.ResponseRecorder {
		writer := httptest.NewRecorder()
		srv.ServeSkillPackageDownload(writer, httptest.NewRequest(http.MethodGet, link, nil).WithContext(ctx), "pkg")
		return writer
	}
	require.Equal(t, http.StatusUnauthorized, download(context.Background()).Code)
	response := download(ctx)
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, "original ZIP bytes", response.Body.String())
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	require.Equal(t, "attachment; filename=workflow.zip", response.Header().Get("Content-Disposition"))
	ep.KnowledgeBaseIDs = types.StringArray{"revoked"}
	require.Equal(t, http.StatusOK, download(mcpCallContext(1, ep)).Code)
	foreign := *ep
	foreign.TenantID = 2
	require.Equal(t, http.StatusNotFound, download(mcpCallContext(2, &foreign)).Code)
	ep.Enabled = false
	require.Equal(t, http.StatusForbidden, download(ctx).Code)
	ep.Enabled, ep.Tools = true, nil
	require.Equal(t, http.StatusForbidden, download(ctx).Code)
	require.Equal(t, 2, stub.archiveAccess)
	require.Equal(t, 1, stub.listLookups, "only link creation needs a separate package lookup")
}

func TestSkillPackageFilesRequireWorkspacePackage(t *testing.T) {
	stub := &stubSkillPackageService{fileContent: "# Test"}
	srv := &Server{skillPackages: stub}
	ep := &types.MCPEndpoint{ID: "ep", TenantID: 1, KnowledgeBaseIDs: types.StringArray{"unavailable"}}
	ctx := mcpCallContext(1, ep)
	req := func(id, path string) mcp.CallToolRequest {
		return mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: map[string]any{"package_id": id, "path": path}}}
	}
	for _, handler := range []func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error){
		srv.handleListSkillPackageFiles, srv.handleReadSkillPackageFile,
	} {
		denied, err := handler(ctx, req("private-package", "SKILL.md"))
		require.NoError(t, err)
		require.True(t, denied.IsError)
	}
	require.Zero(t, stub.archiveAccess)
	text, err := srv.handleReadSkillPackageFile(ctx, req("pkg", "SKILL.md"))
	require.NoError(t, err)
	require.False(t, text.IsError)
	require.Equal(t, "# Test", text.StructuredContent.(*service.SkillFileContent).Content)
	binary, err := srv.handleReadSkillPackageFile(ctx, req("pkg", "image.png"))
	require.NoError(t, err)
	require.True(t, binary.IsError)
	require.Nil(t, binary.StructuredContent)
}

func TestSkillPackageWriteToolsPassWorkspaceAndFileChanges(t *testing.T) {
	stub := &stubSkillPackageService{}
	srv := &Server{skillPackages: stub}
	ep := &types.MCPEndpoint{ID: "ep", TenantID: 1, KnowledgeBaseIDs: types.StringArray{"unavailable"}}
	ctx := mcpCallContext(1, ep)
	files := map[string]string{"SKILL.md": "# Test", "scripts/demo.sh": "echo stored only", "empty.txt": ""}
	create, err := srv.handleCreateSkillPackage(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
		Arguments: map[string]any{"files": files},
	}})
	require.NoError(t, err)
	require.False(t, create.IsError)
	require.Equal(t, skillPackageSummary{ID: "pkg", Revision: 1}, create.StructuredContent)
	require.Equal(t, uint64(1), stub.tenantID)
	require.Equal(t, files, stub.files)

	args := map[string]any{"package_id": "pkg", "revision": 0, "files": files, "delete_files": []string{"old.txt"}}
	request := mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: args}}
	updated, err := srv.handleUpdateSkillPackage(ctx, request)
	require.NoError(t, err)
	require.False(t, updated.IsError)
	require.Equal(t, skillPackageSummary{ID: "pkg", Revision: 1}, updated.StructuredContent)
	require.Equal(t, types.SkillPackageUpdate{Revision: 0, Files: files, DeleteFiles: []string{"old.txt"}}, stub.update)
	args["revision"] = 1
	conflict, err := srv.handleUpdateSkillPackage(ctx, request)
	require.NoError(t, err)
	require.True(t, conflict.IsError)
	require.Contains(t, conflict.Content[0].(mcp.TextContent).Text, "revision changed")
	delete(args, "revision")
	invalid, err := srv.handleUpdateSkillPackage(ctx, request)
	require.NoError(t, err)
	require.True(t, invalid.IsError)

	foreign := *ep
	foreign.TenantID = 2
	denied, err := srv.handleDeleteSkillPackage(mcpCallContext(2, &foreign), request)
	require.NoError(t, err)
	require.True(t, denied.IsError)
	require.Empty(t, stub.deleted)
	deleted, err := srv.handleDeleteSkillPackage(ctx, request)
	require.NoError(t, err)
	require.False(t, deleted.IsError)
	require.Equal(t, "pkg", stub.deleted)
}

func TestSkillPackageImportBoundsInputAndDoesNotReturnBase64(t *testing.T) {
	stub := &stubSkillPackageService{}
	srv := &Server{skillPackages: stub}
	ctx := mcpCallContext(1, &types.MCPEndpoint{ID: "ep", TenantID: 1})
	for _, encoded := range []string{"", "!!!", strings.Repeat("A", base64.StdEncoding.EncodedLen(maxMCPSkillPackageZIPBytes)+1)} {
		result, err := srv.handleImportSkillPackage(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
			Arguments: map[string]any{"zip_base64": encoded},
		}})
		require.NoError(t, err)
		require.True(t, result.IsError)
	}
	require.Empty(t, stub.imported)
	archive := []byte("original archive bytes")
	result, err := srv.handleImportSkillPackage(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
		Arguments: map[string]any{"zip_base64": base64.StdEncoding.EncodeToString(archive), "replace_id": "pkg"},
	}})
	require.NoError(t, err)
	require.False(t, result.IsError)
	require.Equal(t, archive, stub.imported)
	require.Equal(t, "pkg", stub.replaceID)
	require.Equal(t, skillPackageSummary{ID: "pkg", Revision: 1}, result.StructuredContent)
}

func TestSkillPackagePreviewPreservesFileContent(t *testing.T) {
	fixture := newResourceURLFixture(t)
	fixture.ep.KnowledgeBaseIDs = append(fixture.ep.KnowledgeBaseIDs, "owned")
	fixture.srv.kbService.(*stubKBService).kbs["owned"] = &types.KnowledgeBase{ID: "owned", TenantID: 1}
	ctx := types.WithTenantAPIKeyScope(fixture.ctx, types.MCPEndpointScope(fixture.ep))
	content := "![figure](" + fixture.ref + ")"
	fixture.srv.skillPackages = &stubSkillPackageService{linkedKB: "owned", fileContent: content}

	for _, tool := range fixture.srv.toolCatalog() {
		if tool.Tool.Name != types.MCPEndpointToolReadSkillPackageFile {
			continue
		}
		result, err := tool.Handler(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
			Name: tool.Tool.Name, Arguments: map[string]any{"package_id": "pkg", "path": "SKILL.md"},
		}})
		require.NoError(t, err)
		require.False(t, result.IsError)
		require.Equal(t, content, result.StructuredContent.(*service.SkillFileContent).Content)
		require.Zero(t, fixture.storage.calls)
		return
	}
	t.Fatal("read skill package file is not registered")
}
