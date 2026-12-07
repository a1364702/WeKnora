package mcpserver

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/mark3labs/mcp-go/mcp"
)

var (
	errSkillPackagesUnavailable = errors.New("skill packages are unavailable")
	errSkillPackageNotFound     = errors.New("skill package not found in this workspace")
)

const maxMCPSkillPackageZIPBytes = 4 * 1024 * 1024

type skillPackageService interface {
	ListSkillPackages(context.Context, uint64, service.SkillPackageQuery) ([]service.SkillPackageView, error)
	ListSkillPackageFiles(context.Context, uint64, string) ([]service.SkillFileEntry, error)
	ReadSkillPackageFile(context.Context, uint64, string, string) (*service.SkillFileContent, error)
	DownloadSkillPackage(context.Context, uint64, string) (string, []byte, error)
	CreateSkillPackage(context.Context, uint64, map[string]string) (*service.SkillPackageView, error)
	UpdateSkillPackage(context.Context, uint64, string, types.SkillPackageUpdate) (*service.SkillPackageView, error)
	SaveSkillPackage(context.Context, uint64, []byte, string, string) (*service.SkillPackageView, error)
	DeleteCatalog(context.Context, uint64, string) error
}

type skillPackageSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version"`
	Revision    int64  `json:"revision"`
}

func summarizeSkillPackage(pkg service.SkillPackageView) skillPackageSummary {
	return skillPackageSummary{ID: pkg.ID, Name: pkg.Name, Description: pkg.Description, Version: pkg.Version, Revision: pkg.Revision}
}

func listSkillPackagesTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolListSkillPackages,
		mcp.WithDescription("List skill packages and their revisions in this endpoint's workspace. Optional knowledge base and document filters match package associations within the endpoint's knowledge base scope."),
		mcp.WithString("name", mcp.Description("Optional name or description substring")),
		mcp.WithString("knowledge_base_id", mcp.Description("Optional knowledge base ID from list_knowledge_bases")),
		mcp.WithString("document_id", mcp.Description("Optional document ID from list_documents")),
		readOnlyEndpointAnnotations(),
	)
}

func listSkillPackageFilesTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolListSkillPackageFiles,
		mcp.WithDescription("List the files and their sizes in a workspace skill package."),
		mcp.WithString("package_id", mcp.Required(), mcp.Description("Package ID from list_skill_packages")),
		readOnlyEndpointAnnotations(),
	)
}

func readSkillPackageFileTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolReadSkillPackageFile,
		mcp.WithDescription("Read a text preview of a skill package file, such as SKILL.md. Large previews are truncated."),
		mcp.WithString("package_id", mcp.Required(), mcp.Description("Package ID from list_skill_packages")),
		mcp.WithString("path", mcp.Required(), mcp.Description("Relative file path from list_skill_package_files")),
		readOnlyEndpointAnnotations(),
	)
}

func getSkillPackageDownloadTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolGetSkillPackageDownload,
		mcp.WithDescription("Return a protected ZIP download path. Resolve it against the MCP endpoint's origin and GET it with the same Authorization header."),
		mcp.WithString("package_id", mcp.Required(), mcp.Description("Package ID from list_skill_packages")),
		readOnlyEndpointAnnotations(),
	)
}

func createSkillPackageTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolCreateSkillPackage,
		mcp.WithDescription("Create a skill package in this workspace and return its ID and revision. File contents are stored as text without execution."),
		mcp.WithObject("files", mcp.Required(), mcp.MinProperties(1), mcp.AdditionalProperties(map[string]any{"type": "string"}),
			mcp.Description("Relative paths mapped to UTF-8 contents; include a root SKILL.md with skill metadata")),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithOpenWorldHintAnnotation(false),
	)
}

func updateSkillPackageTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolUpdateSkillPackage,
		mcp.WithDescription("Atomically add, replace, or delete files in a workspace skill package. A stale revision is rejected and other files are preserved. Returns the new revision."),
		mcp.WithString("package_id", mcp.Required(), mcp.Description("Package ID from list_skill_packages or create_skill_package")),
		mcp.WithInteger("revision", mcp.Required(), mcp.Min(0), mcp.Description("Current package revision")),
		mcp.WithObject("files", mcp.AdditionalProperties(map[string]any{"type": "string"}),
			mcp.Description("Relative paths mapped to new UTF-8 contents")),
		mcp.WithArray("delete_files", mcp.WithStringItems(), mcp.Description("Relative paths to remove from the package")),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
	)
}

func importSkillPackageTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolImportSkillPackage,
		mcp.WithDescription("Import a ZIP skill package into this workspace without running its files. For larger ZIPs, use workspace upload."),
		mcp.WithString("zip_base64", mcp.Required(), mcp.MaxLength(base64.StdEncoding.EncodedLen(maxMCPSkillPackageZIPBytes)),
			mcp.Description("ZIP bytes in standard base64, up to 4 MiB before encoding")),
		mcp.WithString("replace_id", mcp.Description("Explicit existing package ID to replace. Omit to create a new package")),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
	)
}

func deleteSkillPackageTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolDeleteSkillPackage,
		mcp.WithDescription("Delete a skill package from this workspace. Links in existing documents no longer open the package."),
		mcp.WithString("package_id", mcp.Required(), mcp.Description("Package ID from list_skill_packages")),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
	)
}

func (srv *Server) handleListSkillPackages(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, err := srv.skillPackageEndpoint(ctx)
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	var query service.SkillPackageQuery
	for key, target := range map[string]*string{
		"name": &query.Name, "knowledge_base_id": &query.KnowledgeBaseID, "document_id": &query.DocumentID,
	} {
		if _, supplied := req.GetArguments()[key]; !supplied {
			continue
		}
		value, err := req.RequireString(key)
		if err != nil || strings.TrimSpace(value) == "" {
			return mcp.NewToolResultErrorf("%s must be a non-empty string when supplied", key), nil
		}
		*target = strings.TrimSpace(value)
	}
	if query.KnowledgeBaseID != "" || query.DocumentID != "" {
		kbs, err := srv.allowedKnowledgeBases(ctx, ep)
		if err != nil {
			return skillPackageToolError(ctx, err), nil
		}
		if query.KnowledgeBaseID != "" {
			index := slices.IndexFunc(kbs, func(kb *types.KnowledgeBase) bool { return kb.ID == query.KnowledgeBaseID })
			if index < 0 {
				return mcp.NewToolResultError("knowledge base not found or outside this endpoint's scope"), nil
			}
			kbs = kbs[index : index+1]
		}
		if query.DocumentID != "" {
			_, kb, err := srv.knowledgeInKnowledgeBases(ctx, kbs, query.DocumentID)
			if err != nil {
				return mcp.NewToolResultError("document not found or outside the selected scope"), nil
			}
			kbs = []*types.KnowledgeBase{kb}
		}
		query.AllowedKnowledgeBaseIDs = knowledgeBaseIDs(kbs)
	}
	packages, err := srv.skillPackages.ListSkillPackages(ctx, ep.TenantID, query)
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	out := make([]skillPackageSummary, 0, len(packages))
	for _, pkg := range packages {
		out = append(out, summarizeSkillPackage(pkg))
	}
	return jsonResult(map[string]any{"skill_packages": out, "total": len(out)})
}

func (srv *Server) skillPackageEndpoint(ctx context.Context) (*types.MCPEndpoint, error) {
	ep, err := endpointFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if srv.skillPackages == nil {
		return nil, errSkillPackagesUnavailable
	}
	return ep, nil
}

func (srv *Server) skillPackageTarget(ctx context.Context, req mcp.CallToolRequest) (*types.MCPEndpoint, string, error) {
	ep, err := srv.skillPackageEndpoint(ctx)
	if err != nil {
		return nil, "", err
	}
	packageID, err := req.RequireString("package_id")
	packageID = strings.TrimSpace(packageID)
	if err != nil || packageID == "" {
		return nil, "", apperrors.NewBadRequestError("package_id must be a non-empty string")
	}
	return ep, packageID, nil
}

func (srv *Server) handleListSkillPackageFiles(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, packageID, err := srv.skillPackageTarget(ctx, req)
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	files, err := srv.skillPackages.ListSkillPackageFiles(ctx, ep.TenantID, packageID)
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	return jsonResult(map[string]any{"package_id": packageID, "files": files})
}

func (srv *Server) handleReadSkillPackageFile(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	relativePath, err := req.RequireString("path")
	if err != nil || strings.TrimSpace(relativePath) == "" {
		return mcp.NewToolResultError("path must be a non-empty string"), nil
	}
	ep, packageID, err := srv.skillPackageTarget(ctx, req)
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	file, err := srv.skillPackages.ReadSkillPackageFile(ctx, ep.TenantID, packageID, relativePath)
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	if file.Binary || file.Encoding != "utf-8" {
		return mcp.NewToolResultError("file has no text preview; download the ZIP to access binary files"), nil
	}
	return jsonResult(file)
}

func (srv *Server) handleGetSkillPackageDownload(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, packageID, err := srv.skillPackageTarget(ctx, req)
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	packages, err := srv.skillPackages.ListSkillPackages(ctx, ep.TenantID, service.SkillPackageQuery{PackageID: packageID})
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	if len(packages) == 0 {
		return skillPackageToolError(ctx, errSkillPackageNotFound), nil
	}
	downloadURL := fmt.Sprintf("/mcp/%s/skill-packages/%s/download", url.PathEscape(ep.ID), url.PathEscape(packageID))
	return jsonResult(map[string]string{"package_id": packageID, "download_url": downloadURL})
}

func skillPackageWriteArguments(req mcp.CallToolRequest, requireRevision bool) (types.SkillPackageUpdate, error) {
	var args struct {
		Revision    *int64             `json:"revision"`
		Files       map[string]*string `json:"files"`
		DeleteFiles []*string          `json:"delete_files"`
	}
	if err := req.BindArguments(&args); err != nil {
		return types.SkillPackageUpdate{}, apperrors.NewBadRequestError("revision must be an integer, files must map paths to strings, and delete_files must be a list of paths")
	}
	if _, supplied := req.GetArguments()["files"]; supplied && args.Files == nil {
		return types.SkillPackageUpdate{}, apperrors.NewBadRequestError("files must map paths to strings")
	}
	if _, supplied := req.GetArguments()["delete_files"]; supplied && args.DeleteFiles == nil {
		return types.SkillPackageUpdate{}, apperrors.NewBadRequestError("delete_files must be a list of paths")
	}
	update := types.SkillPackageUpdate{Files: make(map[string]string, len(args.Files))}
	if requireRevision {
		if args.Revision == nil || *args.Revision < 0 {
			return types.SkillPackageUpdate{}, apperrors.NewBadRequestError("revision must be a non-negative integer")
		}
		update.Revision = *args.Revision
	}
	for path, content := range args.Files {
		if content == nil {
			return types.SkillPackageUpdate{}, apperrors.NewBadRequestError("file contents must be strings")
		}
		update.Files[path] = *content
	}
	for _, path := range args.DeleteFiles {
		if path == nil || strings.TrimSpace(*path) == "" {
			return types.SkillPackageUpdate{}, apperrors.NewBadRequestError("delete_files must contain non-empty paths")
		}
		update.DeleteFiles = append(update.DeleteFiles, *path)
	}
	return update, nil
}

func (srv *Server) handleCreateSkillPackage(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, err := srv.skillPackageEndpoint(ctx)
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	args, err := skillPackageWriteArguments(req, false)
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	if len(args.Files) == 0 {
		return mcp.NewToolResultError("files must contain at least one file"), nil
	}
	pkg, err := srv.skillPackages.CreateSkillPackage(ctx, ep.TenantID, args.Files)
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	return jsonResult(summarizeSkillPackage(*pkg))
}

func (srv *Server) handleUpdateSkillPackage(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, packageID, err := srv.skillPackageTarget(ctx, req)
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	update, err := skillPackageWriteArguments(req, true)
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	if len(update.Files) == 0 && len(update.DeleteFiles) == 0 {
		return mcp.NewToolResultError("provide files to add or replace, or delete_files to remove"), nil
	}
	pkg, err := srv.skillPackages.UpdateSkillPackage(ctx, ep.TenantID, packageID, update)
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	return jsonResult(summarizeSkillPackage(*pkg))
}

func (srv *Server) handleImportSkillPackage(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, err := srv.skillPackageEndpoint(ctx)
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	encoded, err := req.RequireString("zip_base64")
	if err != nil || encoded == "" {
		return mcp.NewToolResultError("zip_base64 must be a non-empty base64 string"), nil
	}
	var replaceID string
	if _, supplied := req.GetArguments()["replace_id"]; supplied {
		replaceID, err = req.RequireString("replace_id")
		replaceID = strings.TrimSpace(replaceID)
		if err != nil || replaceID == "" {
			return mcp.NewToolResultError("replace_id must be a non-empty string when supplied"), nil
		}
	}
	maxBytes := int(min(int64(maxMCPSkillPackageZIPBytes), utils.GetMaxSkillBundleSize()))
	if len(encoded) > base64.StdEncoding.EncodedLen(maxBytes) {
		return mcp.NewToolResultErrorf("ZIP must not exceed %d bytes", maxBytes), nil
	}
	archive, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(archive) == 0 {
		return mcp.NewToolResultError("zip_base64 must contain a non-empty ZIP in standard base64"), nil
	}
	if len(archive) > maxBytes {
		return mcp.NewToolResultErrorf("ZIP must not exceed %d bytes", maxBytes), nil
	}
	pkg, err := srv.skillPackages.SaveSkillPackage(ctx, ep.TenantID, archive, replaceID, "")
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	return jsonResult(summarizeSkillPackage(*pkg))
}

func (srv *Server) handleDeleteSkillPackage(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, packageID, err := srv.skillPackageTarget(ctx, req)
	if err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	if err := srv.skillPackages.DeleteCatalog(ctx, ep.TenantID, packageID); err != nil {
		return skillPackageToolError(ctx, err), nil
	}
	return jsonResult(map[string]any{"package_id": packageID, "deleted": true})
}

// ServeSkillPackageDownload 在端点鉴权之后处理下载。每次重新检查工作区和工具权限，旧地址不会保留已撤回的授权。
func (srv *Server) ServeSkillPackageDownload(w http.ResponseWriter, req *http.Request, packageID string) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := req.Context()
	ep, err := endpointFromContext(ctx)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !ep.Enabled || !ep.HasTool(types.MCPEndpointToolGetSkillPackageDownload) {
		http.Error(w, "skill package download is not enabled on this endpoint", http.StatusForbidden)
		return
	}
	if !srv.limiter.Allow(ctx, ep.ID, ep.RateLimitPerMinute) {
		http.Error(w, "rate limit exceeded for this endpoint", http.StatusTooManyRequests)
		return
	}
	srv.touchLastUsed(ctx, ep.ID)
	packageID = strings.TrimSpace(packageID)
	if packageID == "" {
		http.NotFound(w, req)
		return
	}
	if srv.skillPackages == nil {
		writeSkillPackageDownloadError(w, req, errSkillPackagesUnavailable)
		return
	}
	name, archive, err := srv.skillPackages.DownloadSkillPackage(ctx, ep.TenantID, packageID)
	if err != nil {
		writeSkillPackageDownloadError(w, req, err)
		return
	}
	if !strings.HasSuffix(strings.ToLower(name), ".zip") {
		name += ".zip"
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Content-Length", strconv.Itoa(len(archive)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(archive)
}

func writeSkillPackageDownloadError(w http.ResponseWriter, req *http.Request, err error) {
	var appErr *apperrors.AppError
	switch {
	case errors.As(err, &appErr) && appErr.Code == apperrors.ErrNotFound:
		http.NotFound(w, req)
	case errors.Is(err, errSkillPackagesUnavailable):
		http.Error(w, errSkillPackagesUnavailable.Error(), http.StatusServiceUnavailable)
	default:
		logger.Warnf(req.Context(), "[mcpserver] skill package download failed: %v", err)
		http.Error(w, "skill package download failed", http.StatusInternalServerError)
	}
}

func skillPackageToolError(ctx context.Context, err error) *mcp.CallToolResult {
	var appErr *apperrors.AppError
	switch {
	case errors.Is(err, errNoEndpoint):
		return mcp.NewToolResultError("unauthorized")
	case errors.Is(err, errSkillPackageNotFound), errors.Is(err, errSkillPackagesUnavailable):
		return mcp.NewToolResultError(err.Error())
	case errors.Is(err, service.ErrSkillBundleInvalid):
		return mcp.NewToolResultError(err.Error())
	case errors.As(err, &appErr) && (appErr.Code == apperrors.ErrBadRequest || appErr.Code == apperrors.ErrNotFound || appErr.Code == apperrors.ErrConflict):
		return mcp.NewToolResultError(appErr.Message)
	default:
		logger.Warnf(ctx, "[mcpserver] skill package tool failed: %v", err)
		return mcp.NewToolResultError("skill package request failed")
	}
}
