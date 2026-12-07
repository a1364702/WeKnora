package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/approval"
	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestAgentSkillPackageToolSelection(t *testing.T) {
	read := []string{tools.ToolListSkillPackages, tools.ToolListSkillPackageFiles, tools.ToolReadSkillPackageFile, tools.ToolGetSkillPackageDownload}
	write := []string{tools.ToolCreateSkillPackage, tools.ToolUpdateSkillPackage, tools.ToolDeleteSkillPackage}
	all := append(append([]string{}, read...), write...)
	require.ElementsMatch(t, all, tools.CheckAllowedTools(nil, all).Tools)
	for _, tc := range []struct {
		name   string
		role   types.TenantRole
		config types.AgentConfig
		want   []string
	}{
		{"default", types.TenantRoleOwner, types.AgentConfig{}, nil},
		{"explicit empty", types.TenantRoleOwner, types.AgentConfig{AllowedTools: []string{}}, nil},
		{"viewer", types.TenantRoleViewer, types.AgentConfig{AllowedTools: all}, read},
		{"contributor", types.TenantRoleContributor, types.AgentConfig{AllowedTools: all}, read},
		{"admin", types.TenantRoleAdmin, types.AgentConfig{AllowedTools: all}, all},
		{"shared", types.TenantRoleAdmin, types.AgentConfig{AllowedTools: all, SharedAgentReadOnly: true}, read},
		{"read only", types.TenantRoleAdmin, types.AgentConfig{AllowedTools: all, AssistantAccess: types.AssistantAccessReadOnly}, read},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &agentService{skillPackages: &agentSkillPackageStub{}}
			registry := tools.NewToolRegistry()
			ctx := types.WithCaller(t.Context(), types.Caller{TenantID: 7, UserID: "user", Role: tc.role})
			require.NoError(t, svc.registerTools(ctx, registry, &tc.config, nil, nil, "session", nil))
			for _, name := range all {
				if _, err := registry.GetTool(name); err == nil {
					require.Contains(t, tc.want, name)
				}
			}
			for _, name := range tc.want {
				require.Contains(t, registry.ListTools(), name)
			}
		})
	}
}

func TestAgentSkillPackageReadsUseCallerWorkspace(t *testing.T) {
	store := &agentSkillPackageStub{}
	svc := &agentService{skillPackages: store}
	caller := types.Caller{TenantID: 7, UserID: "viewer", Role: types.TenantRoleViewer}
	ctx := types.WithExecutionTenant(types.WithCaller(t.Context(), caller), 99)
	registry := tools.NewToolRegistry()
	config := &types.AgentConfig{AllowedTools: []string{
		tools.ToolListSkillPackages, tools.ToolListSkillPackageFiles, tools.ToolReadSkillPackageFile, tools.ToolGetSkillPackageDownload,
	}, SharedAgentReadOnly: true}
	require.NoError(t, svc.registerTools(ctx, registry, config, nil, nil, "session", nil))
	for _, tc := range []struct{ name, args, want string }{
		{tools.ToolListSkillPackages, `{"name":"demo"}`, `"revision":4`},
		{tools.ToolListSkillPackageFiles, `{"package_id":"own"}`, `"path":"script.sh"`},
		{tools.ToolReadSkillPackageFile, `{"package_id":"own","path":"script.sh"}`, `echo hello`},
		{tools.ToolGetSkillPackageDownload, `{"package_id":"own"}`, `"download_page_url":"/skill-packages/own"`},
	} {
		result, err := registry.ExecuteTool(ctx, tc.name, json.RawMessage(tc.args))
		require.NoError(t, err)
		require.True(t, result.Success, result.Error)
		require.Contains(t, result.Output, tc.want)
		require.NotContains(t, result.Output, "private-kb")
		require.NotContains(t, result.Output, "session-token")
	}
	require.Equal(t, SkillPackageQuery{Name: "demo"}, store.query)
	require.Equal(t, []uint64{7, 7, 7, 7}, store.tenants)
	require.Equal(t, store.tenants, store.executionTenants)

	result, err := registry.ExecuteTool(ctx, tools.ToolListSkillPackageFiles, json.RawMessage(`{"package_id":"other-workspace"}`))
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Equal(t, uint64(7), store.tenants[4])
	for _, unauthorized := range []context.Context{
		types.WithCaller(ctx, types.Caller{TenantID: 99, UserID: "viewer", Role: types.TenantRoleOwner}),
		types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{FullAccess: true}),
	} {
		result, err = registry.ExecuteTool(unauthorized, tools.ToolListSkillPackages, json.RawMessage(`{}`))
		require.NoError(t, err)
		require.False(t, result.Success)
	}
	require.Len(t, store.tenants, 5)
}

func TestAgentSkillPackageWriteApproval(t *testing.T) {
	store := &agentSkillPackageStub{}
	gate := &agentSkillPackageGate{}
	svc := &agentService{skillPackages: store, toolApprovalGate: gate}
	caller := types.Caller{TenantID: 7, UserID: "admin", Role: types.TenantRoleAdmin}
	ctx := types.WithCaller(t.Context(), caller)
	ctx = tools.WithToolExecContext(ctx, &tools.ToolExecContext{
		UserID: "admin", EventBus: event.NewEventBus(), Mode: types.RunModeAttended,
	})
	config := &types.AgentConfig{AssistantAccess: types.AssistantAccessConfirm}
	create := svc.agentSkillPackageTool(ctx, config, tools.ToolCreateSkillPackage)
	args := json.RawMessage(`{"files":{"SKILL.md":"skill contents"}}`)
	result, err := create.Execute(ctx, args)
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Empty(t, store.tenants)
	require.Equal(t, uint64(7), gate.requests[0].TenantID)

	gate.approve = true
	result, err = create.Execute(ctx, args)
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.Equal(t, map[string]string{"SKILL.md": "skill contents"}, store.created)

	config.AssistantAccess = types.AssistantAccessAutoWrite
	update := svc.agentSkillPackageTool(ctx, config, tools.ToolUpdateSkillPackage)
	result, err = update.Execute(ctx, json.RawMessage(`{"package_id":"own","revision":0,"files":{"script.sh":""},"delete_files":["old.txt"]}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.Equal(t, types.SkillPackageUpdate{Revision: 0, Files: map[string]string{"script.sh": ""}, DeleteFiles: []string{"old.txt"}}, store.updated)

	deleteTool := svc.agentSkillPackageTool(ctx, config, tools.ToolDeleteSkillPackage)
	cancelled := types.WithCaller(ctx, types.Caller{TenantID: 7, UserID: "admin", Role: types.TenantRoleViewer})
	result, err = deleteTool.Execute(cancelled, json.RawMessage(`{"package_id":"own"}`))
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Len(t, gate.requests, 3, "a caller who lost write access does not open an approval")
	require.Empty(t, store.deleted)
	result, err = deleteTool.Execute(ctx, json.RawMessage(`{"package_id":"own"}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.Len(t, gate.requests, 4, "package deletion requires confirmation even with auto-write")
	require.Equal(t, "own", store.deleted)
	require.Equal(t, []uint64{7, 7, 7}, store.tenants)
}

type agentSkillPackageStub struct {
	tenants, executionTenants []uint64
	query                     SkillPackageQuery
	created                   map[string]string
	updated                   types.SkillPackageUpdate
	deleted                   string
}

func (stub *agentSkillPackageStub) record(ctx context.Context, tenant uint64) {
	stub.tenants = append(stub.tenants, tenant)
	executionTenant, _ := types.TenantIDFromContext(ctx)
	stub.executionTenants = append(stub.executionTenants, executionTenant)
}

func (stub *agentSkillPackageStub) ListSkillPackages(ctx context.Context, tenant uint64, query SkillPackageQuery) ([]SkillPackageView, error) {
	stub.record(ctx, tenant)
	stub.query = query
	return []SkillPackageView{{ID: "own", Name: "demo", Revision: 4, References: []repository.SkillPackageReference{{KnowledgeBaseID: "private-kb"}}}}, nil
}

func (stub *agentSkillPackageStub) ListSkillPackageFiles(ctx context.Context, tenant uint64, id string) ([]SkillFileEntry, error) {
	stub.record(ctx, tenant)
	if id != "own" && tenant != 99 {
		return nil, apperrors.NewNotFoundError("package not found")
	}
	return []SkillFileEntry{{Path: "script.sh", Size: 10}}, nil
}

func (stub *agentSkillPackageStub) ReadSkillPackageFile(ctx context.Context, tenant uint64, _, path string) (*SkillFileContent, error) {
	stub.record(ctx, tenant)
	return &SkillFileContent{Path: path, Content: "echo hello", Encoding: "utf-8"}, nil
}

func (stub *agentSkillPackageStub) DownloadSkillPackage(ctx context.Context, tenant uint64, _ string) (string, []byte, error) {
	stub.record(ctx, tenant)
	return "demo", []byte("session-token"), nil
}

func (stub *agentSkillPackageStub) CreateSkillPackage(ctx context.Context, tenant uint64, files map[string]string) (*SkillPackageView, error) {
	stub.record(ctx, tenant)
	stub.created = files
	return &SkillPackageView{ID: "own", Name: "demo", Revision: 1}, nil
}

func (stub *agentSkillPackageStub) UpdateSkillPackage(ctx context.Context, tenant uint64, _ string, update types.SkillPackageUpdate) (*SkillPackageView, error) {
	stub.record(ctx, tenant)
	stub.updated = update
	return &SkillPackageView{ID: "own", Name: "demo", Revision: update.Revision + 1}, nil
}

func (stub *agentSkillPackageStub) DeleteCatalog(ctx context.Context, tenant uint64, id string) error {
	stub.record(ctx, tenant)
	stub.deleted = id
	return nil
}

type agentSkillPackageGate struct {
	approval.MCPApproval
	approve  bool
	requests []approval.PendingRequest
}

func (gate *agentSkillPackageGate) RequestBuiltinApproval(_ context.Context, req approval.PendingRequest) (approval.Decision, error) {
	gate.requests = append(gate.requests, req)
	return approval.Decision{Approved: gate.approve, PendingID: "approval"}, nil
}

func (*agentSkillPackageGate) MarkExecuted(context.Context, string) {}
