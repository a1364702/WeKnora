package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/Tencent/WeKnora/internal/agent/approval"
	"github.com/Tencent/WeKnora/internal/agent/operations"
	"github.com/Tencent/WeKnora/internal/agent/policy"
	"github.com/Tencent/WeKnora/internal/agent/tools"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type agentSkillPackageService interface {
	ListSkillPackages(context.Context, uint64, SkillPackageQuery) ([]SkillPackageView, error)
	ListSkillPackageFiles(context.Context, uint64, string) ([]SkillFileEntry, error)
	ReadSkillPackageFile(context.Context, uint64, string, string) (*SkillFileContent, error)
	DownloadSkillPackage(context.Context, uint64, string) (string, []byte, error)
	CreateSkillPackage(context.Context, uint64, map[string]string) (*SkillPackageView, error)
	UpdateSkillPackage(context.Context, uint64, string, types.SkillPackageUpdate) (*SkillPackageView, error)
	DeleteCatalog(context.Context, uint64, string) error
}

// BindAgentSkillPackages connects the services before the container starts agent runs.
func BindAgentSkillPackages(agents interfaces.AgentService, skills *TenantSkillService) error {
	svc, ok := agents.(*agentService)
	if !ok || skills == nil {
		return fmt.Errorf("cannot bind workspace skill packages to the agent service")
	}
	svc.skillPackages = skills
	return nil
}

const (
	skillPackageIDParam    = `"package_id":{"type":"string","minLength":1,"description":"ID from list_skill_packages."}`
	skillPackageFilesParam = `"files":{"type":"object","additionalProperties":{"type":"string"},"description":"Map of relative paths to complete UTF-8 file contents."}`
)

var agentSkillPackageSpecs = map[string]struct {
	description string
	schema      string
	risk        operations.Risk
}{
	tools.ToolListSkillPackages: {
		"List skill packages in the signed-in caller's workspace, including their current revisions. An optional name filters names and descriptions.",
		`{"type":"object","properties":{"name":{"type":"string"}},"additionalProperties":false}`, operations.RiskRead,
	},
	tools.ToolListSkillPackageFiles: {
		"List file paths and sizes inside a skill package in the caller's workspace.",
		`{"type":"object","properties":{` + skillPackageIDParam + `},"required":["package_id"],"additionalProperties":false}`, operations.RiskRead,
	},
	tools.ToolReadSkillPackageFile: {
		"Preview one UTF-8 text file by its relative path. Script contents are returned only as text; this tool does not execute them.",
		`{"type":"object","properties":{` + skillPackageIDParam + `,"path":{"type":"string","minLength":1}},"required":["package_id","path"],"additionalProperties":false}`, operations.RiskRead,
	},
	tools.ToolGetSkillPackageDownload: {
		"Get a link to the skill package page. Give it to the user to open in WeKnora and download the ZIP with their current login.",
		`{"type":"object","properties":{` + skillPackageIDParam + `},"required":["package_id"],"additionalProperties":false}`, operations.RiskRead,
	},
	tools.ToolCreateSkillPackage: {
		"Create a skill package from text files. Include a root SKILL.md with name and description in YAML front matter. The package is only stored; nothing is installed or executed.",
		`{"type":"object","properties":{` + skillPackageFilesParam + `},"required":["files"],"additionalProperties":false}`, operations.RiskWrite,
	},
	tools.ToolUpdateSkillPackage: {
		"Update a stored skill package. Get its current revision from list_skill_packages first. Send only files to add or replace plus any paths to delete; other files are kept.",
		`{"type":"object","properties":{` + skillPackageIDParam + `,"revision":{"type":"integer","minimum":0},` + skillPackageFilesParam + `,"delete_files":{"type":"array","items":{"type":"string"}}},"required":["package_id","revision"],"additionalProperties":false}`, operations.RiskDestructive,
	},
	tools.ToolDeleteSkillPackage: {
		"Permanently remove a skill package from this workspace. This does not uninstall it from sandboxes. An installed package cannot be deleted.",
		`{"type":"object","properties":{` + skillPackageIDParam + `},"required":["package_id"],"additionalProperties":false}`, operations.RiskDestructive,
	},
}

type agentSkillPackageTool struct {
	tools.BaseTool
	service     agentSkillPackageService
	caller      types.Caller
	minimumRole types.TenantRole
}

type confirmedSkillPackageTool struct {
	types.Tool
	scope *agentSkillPackageTool
}

func (s *agentService) agentSkillPackageTool(ctx context.Context, config *types.AgentConfig, name string) types.Tool {
	if s.skillPackages == nil {
		return nil
	}
	spec := agentSkillPackageSpecs[name]
	if !policy.Offered(config.AssistantAccess, spec.risk) || (config.SharedAgentReadOnly && spec.risk.Mutates()) {
		return nil
	}
	tool := &agentSkillPackageTool{
		BaseTool: tools.NewBaseTool(name, spec.description, json.RawMessage(spec.schema)),
		service:  s.skillPackages, caller: types.CallerFromContext(ctx), minimumRole: types.TenantRoleViewer,
	}
	if spec.risk.Mutates() {
		tool.minimumRole = types.TenantRoleAdmin
	}
	if !tool.allowed(ctx) {
		return nil
	}
	if !spec.risk.Mutates() {
		return tool
	}
	gate, _ := s.toolApprovalGate.(approval.BuiltinApproval)
	confirmed := tools.NewConfirmedTool(tool, spec.risk, operations.Access{Level: config.AssistantAccess}, gate)
	return &confirmedSkillPackageTool{Tool: confirmed, scope: tool}
}

func (tool *agentSkillPackageTool) allowed(ctx context.Context) bool {
	caller := types.CallerFromContext(ctx)
	_, apiKey := types.TenantAPIKeyScopeFromContext(ctx)
	return !apiKey && caller.TenantID != 0 && caller.UserID != "" && caller.TenantID == tool.caller.TenantID &&
		caller.UserID == tool.caller.UserID && caller.Role.HasPermission(tool.minimumRole)
}

func (tool *confirmedSkillPackageTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if !tool.scope.allowed(ctx) {
		return &types.ToolResult{Error: "skill package access is not available to this caller"}, nil
	}
	return tool.Tool.Execute(ctx, args)
}

func (tool *agentSkillPackageTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if !tool.allowed(ctx) {
		return &types.ToolResult{Error: "skill package access is not available to this caller"}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// 共享智能体可以切换模型所在空间；包的存储查询仍只在调用者的空间执行。
	tenantID := tool.caller.TenantID
	ctx = types.WithExecutionTenant(ctx, tenantID)
	var input struct {
		Name        string             `json:"name"`
		ID          string             `json:"package_id"`
		Path        string             `json:"path"`
		Revision    *int64             `json:"revision"`
		Files       map[string]*string `json:"files"`
		DeleteFiles []string           `json:"delete_files"`
	}
	args = bytes.TrimSpace(args)
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if len(args) == 0 || args[0] != '{' || !json.Valid(args) || decoder.Decode(&input) != nil {
		return &types.ToolResult{Error: "invalid skill package arguments"}, nil
	}
	input.ID = strings.TrimSpace(input.ID)
	if tool.Name() != tools.ToolListSkillPackages && tool.Name() != tools.ToolCreateSkillPackage && input.ID == "" {
		return &types.ToolResult{Error: "package_id is required"}, nil
	}
	files := make(map[string]string, len(input.Files))
	for path, text := range input.Files {
		if text == nil {
			return &types.ToolResult{Error: "files must map relative paths to text strings"}, nil
		}
		files[path] = *text
	}
	var output any
	var err error
	switch tool.Name() {
	case tools.ToolListSkillPackages:
		var packages []SkillPackageView
		packages, err = tool.service.ListSkillPackages(ctx, tenantID, SkillPackageQuery{Name: input.Name})
		items := make([]agentSkillPackageSummary, 0, len(packages))
		for _, pkg := range packages {
			items = append(items, summarizeAgentSkillPackage(&pkg))
		}
		output = map[string]any{"skill_packages": items, "total": len(items)}
	case tools.ToolListSkillPackageFiles:
		var entries []SkillFileEntry
		entries, err = tool.service.ListSkillPackageFiles(ctx, tenantID, input.ID)
		output = map[string]any{"package_id": input.ID, "files": entries}
	case tools.ToolReadSkillPackageFile:
		if strings.TrimSpace(input.Path) == "" {
			return &types.ToolResult{Error: "path is required"}, nil
		}
		output, err = tool.service.ReadSkillPackageFile(ctx, tenantID, input.ID, input.Path)
	case tools.ToolGetSkillPackageDownload:
		var name string
		name, _, err = tool.service.DownloadSkillPackage(ctx, tenantID, input.ID)
		output = map[string]string{"package_id": input.ID, "name": name, "download_page_url": "/skill-packages/" + url.PathEscape(input.ID)}
	case tools.ToolCreateSkillPackage:
		if len(files) == 0 {
			return &types.ToolResult{Error: "files must include a root SKILL.md"}, nil
		}
		var pkg *SkillPackageView
		pkg, err = tool.service.CreateSkillPackage(ctx, tenantID, files)
		if err == nil {
			output = summarizeAgentSkillPackage(pkg)
		}
	case tools.ToolUpdateSkillPackage:
		if input.Revision == nil || *input.Revision < 0 {
			return &types.ToolResult{Error: "provide the current revision from list_skill_packages"}, nil
		}
		var pkg *SkillPackageView
		pkg, err = tool.service.UpdateSkillPackage(ctx, tenantID, input.ID, types.SkillPackageUpdate{
			Revision: *input.Revision, Files: files, DeleteFiles: input.DeleteFiles,
		})
		if err == nil {
			output = summarizeAgentSkillPackage(pkg)
		}
	case tools.ToolDeleteSkillPackage:
		err = tool.service.DeleteCatalog(ctx, tenantID, input.ID)
		output = map[string]string{"deleted_package_id": input.ID}
	}
	if err != nil {
		if appErr, ok := apperrors.IsAppError(err); ok && appErr.HTTPCode < 500 {
			return &types.ToolResult{Error: appErr.Message}, nil
		}
		logger.Warnf(ctx, "[Tool][SkillPackage] %s failed: %v", tool.Name(), err)
		return &types.ToolResult{Error: "skill package operation failed"}, nil
	}
	body, err := json.Marshal(output)
	if err != nil {
		return nil, err
	}
	return &types.ToolResult{Success: true, Output: string(body)}, nil
}

type agentSkillPackageSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Version     string `json:"version,omitempty"`
	Revision    int64  `json:"revision"`
}

func summarizeAgentSkillPackage(pkg *SkillPackageView) agentSkillPackageSummary {
	return agentSkillPackageSummary{
		ID: pkg.ID, Name: pkg.Name, Description: pkg.Description, Version: pkg.Version, Revision: pkg.Revision,
	}
}
