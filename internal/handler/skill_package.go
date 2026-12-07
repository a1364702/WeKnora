package handler

import (
	"mime"
	"net/http"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
)

// SkillPackageHandler 处理工作空间技能包；沙箱安装仍由技能目录的安装接口负责。
type SkillPackageHandler struct {
	skills *service.TenantSkillService
}

func NewSkillPackageHandler(skills *service.TenantSkillService) *SkillPackageHandler {
	return &SkillPackageHandler{skills: skills}
}

// skillPackageTenant 始终取原始调用者的空间。知识库共享授权不能把包读取切换到库所属空间。
func skillPackageTenant(c *gin.Context) uint64 {
	return middleware.KBAccessRequest(c).Caller.TenantID
}

func (h *SkillPackageHandler) List(c *gin.Context) {
	// 当前空间的成员可以读该空间的库和文档。查询只连接同空间资料，不返回共享来源空间的包。
	query := service.SkillPackageQuery{
		Name: c.Query("q"), KnowledgeBaseID: c.Query("knowledge_base_id"), DocumentID: c.Query("document_id"),
	}
	if scope, ok := types.TenantAPIKeyScopeFromContext(c.Request.Context()); ok && (query.KnowledgeBaseID != "" || query.DocumentID != "") {
		if !scope.FullAccess && !scope.HasCapability(types.APIKeyCapabilityRetrieve) {
			_ = c.Error(apperrors.NewForbiddenError("knowledge base access is required to filter skill packages by references"))
			return
		}
		if scope.IsKnowledgeBaseRestricted() {
			query.AllowedKnowledgeBaseIDs = []string(scope.KnowledgeBaseIDs)
		}
	}
	rows, err := h.skills.ListSkillPackages(c.Request.Context(), skillPackageTenant(c), query)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rows})
}

func (h *SkillPackageHandler) Get(c *gin.Context) {
	rows, err := h.skills.ListSkillPackages(c.Request.Context(), skillPackageTenant(c),
		service.SkillPackageQuery{PackageID: c.Param("id")})
	if err != nil {
		_ = c.Error(err)
		return
	}
	if len(rows) == 0 {
		_ = c.Error(apperrors.NewNotFoundError("skill package does not exist or is not accessible"))
		return
	}
	if scope, ok := types.TenantAPIKeyScopeFromContext(c.Request.Context()); ok {
		refs := rows[0].References[:0]
		if scope.FullAccess || scope.HasCapability(types.APIKeyCapabilityRetrieve) {
			for _, ref := range rows[0].References {
				if scope.AllowsKnowledgeBase(ref.KnowledgeBaseID) {
					refs = append(refs, ref)
				}
			}
		}
		rows[0].References = refs
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rows[0]})
}

func (h *SkillPackageHandler) ListFiles(c *gin.Context) {
	files, err := h.skills.ListSkillPackageFiles(c.Request.Context(), skillPackageTenant(c), c.Param("id"))
	if err != nil {
		respondSkillServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": files})
}

func (h *SkillPackageHandler) ReadFile(c *gin.Context) {
	file, err := h.skills.ReadSkillPackageFile(c.Request.Context(), skillPackageTenant(c), c.Param("id"), c.Query("path"))
	if err != nil {
		respondSkillServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": file})
}

func (h *SkillPackageHandler) Download(c *gin.Context) {
	name, archive, err := h.skills.DownloadSkillPackage(c.Request.Context(), skillPackageTenant(c), c.Param("id"))
	if err != nil {
		respondSkillServiceError(c, err)
		return
	}
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".zip"}))
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "application/zip", archive)
}

func (h *SkillPackageHandler) Inspect(c *gin.Context) {
	archive, err := readCatalogUpload(c)
	if err != nil {
		_ = c.Error(err)
		return
	}
	preview, err := h.skills.InspectSkillPackage(c.Request.Context(), skillPackageTenant(c), archive)
	if err != nil {
		respondSkillServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": preview})
}

func (h *SkillPackageHandler) Save(c *gin.Context) {
	archive, err := readCatalogUpload(c)
	if err != nil {
		_ = c.Error(err)
		return
	}
	replaceID := strings.TrimSpace(c.Request.PostFormValue("replace_id"))
	kbID := strings.TrimSpace(c.Request.PostFormValue("knowledge_base_id"))
	if scope, ok := types.TenantAPIKeyScopeFromContext(c.Request.Context()); ok && kbID != "" && (!scope.FullAccess || !scope.AllowsKnowledgeBase(kbID)) {
		_ = c.Error(apperrors.NewForbiddenError("knowledge base link is outside the API key grant"))
		return
	}
	row, err := h.skills.SaveSkillPackage(c.Request.Context(), skillPackageTenant(c), archive, replaceID, kbID)
	if err != nil {
		respondSkillServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": row})
}

func (h *SkillPackageHandler) Delete(c *gin.Context) {
	if err := h.skills.DeleteCatalog(c.Request.Context(), skillPackageTenant(c), c.Param("id")); err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *SkillPackageHandler) CreateFiles(c *gin.Context) {
	var request struct {
		Files map[string]string `json:"files" binding:"required"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, secutils.GetMaxSkillBundleSize())
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("provide a files object with package paths and text"))
		return
	}
	row, err := h.skills.CreateSkillPackage(c.Request.Context(), skillPackageTenant(c), request.Files)
	if err != nil {
		respondSkillServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": row})
}

func (h *SkillPackageHandler) UpdateFiles(c *gin.Context) {
	var request struct {
		Revision    *int64            `json:"revision" binding:"required"`
		Files       map[string]string `json:"files"`
		DeleteFiles []string          `json:"delete_files"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, secutils.GetMaxSkillBundleSize())
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("provide a revision and a set of file changes"))
		return
	}
	update := types.SkillPackageUpdate{Revision: *request.Revision, Files: request.Files, DeleteFiles: request.DeleteFiles}
	row, err := h.skills.UpdateSkillPackage(c.Request.Context(), skillPackageTenant(c), c.Param("id"), update)
	if err != nil {
		respondSkillServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": row})
}

// SetReference 只接受路由已授权的库或文档。跨空间的共享编辑权限不会授予包权限。
func (h *SkillPackageHandler) SetReference(c *gin.Context) {
	tenantID := skillPackageTenant(c)
	grant, ok := middleware.KBAccessFromContext(c)
	if !ok || grant.EffectiveTenantID != tenantID {
		_ = c.Error(apperrors.NewNotFoundError("skill package or target not found"))
		return
	}
	err := h.skills.SetSkillPackageReference(c.Request.Context(), tenantID, c.Param("id"),
		grant.KnowledgeBase.ID, c.Param("documentID"), c.Request.Method == http.MethodPut)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
