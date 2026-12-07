package router

import (
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/mcpserver"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// RegisterMCPSkillPackageDownloadRoute 使用端点凭据下载 ZIP，必须在全局登录鉴权之前挂载。
func RegisterMCPSkillPackageDownloadRoute(
	r *gin.Engine,
	srv *mcpserver.Server,
	endpointService interfaces.MCPEndpointService,
	tenantService interfaces.TenantService,
) {
	if srv == nil || endpointService == nil || tenantService == nil {
		return
	}
	auth := middleware.MCPEndpointAuth(endpointService, tenantService)
	r.GET(handler.MCPEndpointPath+":endpoint_id/skill-packages/:package_id/download", auth, func(c *gin.Context) {
		srv.ServeSkillPackageDownload(c.Writer, c.Request, c.Param("package_id"))
	})
}

// RegisterSkillPackageRoutes 挂载登录用户使用的技能包接口。MCP 下载使用单独的端点鉴权路由。
func RegisterSkillPackageRoutes(r *gin.RouterGroup, h *handler.SkillPackageHandler, g *rbacGuards) {
	if h == nil {
		return
	}
	// CLI 可以用单独的工作空间技能包密钥，不必授予其他工作空间能力。
	packages := g.apiKeyGroup(r.Group("/skill-packages"), apiKeyFullAccess())
	writePolicy := apiKeyFullAccess().WithCapability(types.APIKeyCapabilityManageSkillPackages)
	read := packages.With(writePolicy.WithCapability(types.APIKeyCapabilityReadSkillPackages))
	write := packages.With(writePolicy)
	read.GET("", g.Viewer(), h.List)
	read.GET("/:id", g.Viewer(), h.Get)
	read.GET("/:id/files", g.Viewer(), h.ListFiles)
	read.GET("/:id/file", g.Viewer(), h.ReadFile)
	read.GET("/:id/download", g.Viewer(), h.Download)
	write.POST("/inspect", g.Admin(), h.Inspect)
	write.POST("", g.Admin(), h.Save)
	write.POST("/files", g.Admin(), h.CreateFiles)
	write.PATCH("/:id", g.Admin(), h.UpdateFiles)
	write.DELETE("/:id", g.Admin(), h.Delete)

	// 库与文档关联沿用「库创建者或管理员」规则。复用资料鉴权已查出的库，包仍按原始空间检查。
	owner := middleware.RequireOwnershipOrRole(types.TenantRoleAdmin, func(c *gin.Context) (string, error) {
		grant, ok := middleware.KBAccessFromContext(c)
		if !ok || grant.EffectiveTenantID != grant.Caller.TenantID {
			return "", middleware.ErrResourceNotFound
		}
		return grant.KnowledgeBase.CreatorID, nil
	}, g.cfg)
	kbPath := "/:id/knowledge-bases/:kbID"
	documentPath := "/:id/documents/:documentID"
	packages.PUT(kbPath, g.KBAccessWrite("kbID"), owner, h.SetReference)
	packages.DELETE(kbPath, g.KBAccessWrite("kbID"), owner, h.SetReference)
	packages.PUT(documentPath, g.KBAccessWriteFromKnowledgeIDParam("documentID"), owner, h.SetReference)
	packages.DELETE(documentPath, g.KBAccessWriteFromKnowledgeIDParam("documentID"), owner, h.SetReference)
}
