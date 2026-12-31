package service

import (
	"context"
	stderrors "errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/Tencent/WeKnora/internal/application/repository"
	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/application/service/sandboxalloc"
	"github.com/Tencent/WeKnora/internal/config"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
)

func sessionUserIDFromContext(ctx context.Context) string {
	return types.SessionOwnerIDFromContext(ctx)
}

// 只有网页管理员可以跨归属管理渠道会话，其他入口不能借用租户角色扩大范围。
func isSessionConsoleAdmin(ctx context.Context) bool {
	principal, ok := types.PrincipalFromContext(ctx)
	return ok && principal.Type == types.PrincipalWebUser &&
		types.TenantRoleFromContext(ctx).HasPermission(types.TenantRoleAdmin)
}

// 归属查询兼容空 user_id 的历史会话，命中不代表有权操作渠道会话。
func canManageScopedSession(ctx context.Context, session *types.Session, imPlatform string) bool {
	return !types.SessionRequiresAdminConsoleRead(session, imPlatform) ||
		isSessionConsoleAdmin(ctx) || runtimeMayBypassAdminConsoleRead(ctx, session, imPlatform)
}

// 管理操作必须先核实渠道来源，不能沿用详情读取时忽略来源查询错误的策略。
func loadSessionForManage(
	ctx context.Context,
	repo interfaces.SessionRepository,
	tenantID uint64,
	ownerID, sessionID string,
) (*types.Session, error) {
	if ownerID == "" {
		return nil, apperrors.ErrSessionNotFound
	}
	session, err := repo.Get(ctx, tenantID, ownerID, sessionID)
	ownerScoped := err == nil
	if err != nil {
		if !stderrors.Is(err, apperrors.ErrSessionNotFound) || !isSessionConsoleAdmin(ctx) {
			return nil, err
		}
		session, err = repo.GetByID(ctx, tenantID, sessionID)
		if err != nil {
			return nil, err
		}
		if session.Kind == types.SessionKindPersonalIM {
			return nil, apperrors.ErrSessionNotFound
		}
	}

	imPlatform, err := repo.GetIMPlatform(ctx, tenantID, sessionID)
	if err != nil {
		return nil, err
	}
	if ownerScoped {
		if !canManageScopedSession(ctx, session, imPlatform) {
			return nil, apperrors.ErrSessionNotFound
		}
	} else if !types.SessionRequiresAdminConsoleRead(session, imPlatform) {
		return nil, apperrors.ErrSessionNotFound
	}
	return session, nil
}

// runtimeMayBypassAdminConsoleRead reports whether a non-admin caller on the
// owner-scoped read path may open a channel-managed session. Admin console reads
// use the GetByID fallback in loadSessionForRead and never call this helper.
func runtimeMayBypassAdminConsoleRead(
	ctx context.Context,
	session *types.Session,
	imPlatform string,
) bool {
	principal, ok := types.PrincipalFromContext(ctx)
	if !ok || session == nil {
		return false
	}

	switch principal.Type {
	case types.PrincipalIMUser:
		return strings.TrimSpace(imPlatform) != ""
	case types.PrincipalAPITenant, types.PrincipalAPIExternalUser:
		ownerID := types.SessionOwnerIDFromContext(ctx)
		return types.IsAPISessionOwnerID(session.UserID) && session.UserID == ownerID
	case types.PrincipalEmbedSession, types.PrincipalEmbedVisitor, types.PrincipalEmbedUser:
		// An embed widget runs as a Viewer but is the legitimate owner of its own
		// channel session (verified upstream by ensureEmbedSession, including the
		// signed handle). Allow it to read only sessions it owns; the owner
		// scope in repo.Get confines it to matching rows.
		ownerID := types.SessionOwnerIDFromContext(ctx)
		return session.UserID == ownerID
	default:
		return false
	}
}

// loadSessionForRead loads a session honoring the caller's per-user scope, with
// an Admin+ fallback that additionally permits reading tenant channel sessions
// (API-key, IM, and embed) from the Web console. Non-admin callers must not
// open channel-managed rows even when legacy empty user_id scope would match.
// Chat runtime writes keep the strict owner scope and must not use this helper.
func loadSessionForRead(
	ctx context.Context,
	repo interfaces.SessionRepository,
	tenantID uint64,
	ownerID, sessionID string,
) (*types.Session, error) {
	isAdmin := types.TenantRoleFromContext(ctx).HasPermission(types.TenantRoleAdmin)

	session, err := repo.Get(ctx, tenantID, ownerID, sessionID)
	if err == nil {
		imPlatform, _ := repo.GetIMPlatform(ctx, tenantID, sessionID)
		if types.SessionRequiresAdminConsoleRead(session, imPlatform) &&
			!isAdmin &&
			!runtimeMayBypassAdminConsoleRead(ctx, session, imPlatform) {
			return nil, apperrors.ErrSessionNotFound
		}
		if imPlatform != "" {
			session.IMPlatform = imPlatform
		}
		return session, nil
	}
	if !stderrors.Is(err, apperrors.ErrSessionNotFound) {
		return session, err
	}
	if !isAdmin {
		return nil, err
	}
	s, e := repo.GetByID(ctx, tenantID, sessionID)
	if e != nil {
		return nil, err
	}
	if s.Kind == types.SessionKindPersonalIM {
		return nil, apperrors.ErrSessionNotFound
	}
	imPlatform, _ := repo.GetIMPlatform(ctx, tenantID, sessionID)
	if !types.SessionRequiresAdminConsoleRead(s, imPlatform) {
		return nil, err
	}
	if imPlatform != "" {
		s.IMPlatform = imPlatform
	}
	return s, nil
}

// generateEventID generates a unique event ID with type suffix for better traceability
func generateEventID(suffix string) string {
	return fmt.Sprintf("%s-%s", uuid.New().String()[:8], suffix)
}

// sessionService implements the SessionService interface for managing conversation sessions.
// History for multi-turn conversations is rebuilt from the messages table on demand
// (see service.LoadAgentHistory and chat_pipeline history loading) — there is no
// separate cross-turn cache layer.
type sessionService struct {
	// 仅保存本进程正在回答的网页会话，键为核实过的 event.SessionScope，值为本次运行独有的 *string。
	activeWebTurns        sync.Map
	events                event.Events                           // 会话提交后的应用级通知。
	cfg                   *config.Config                         // Application configuration
	sessionRepo           interfaces.SessionRepository           // Repository for session data
	messageRepo           interfaces.MessageRepository           // Repository for message data
	knowledgeBaseService  interfaces.KnowledgeBaseService        // Service for knowledge base operations
	modelService          interfaces.ModelService                // Service for model operations
	tenantService         interfaces.TenantService               // Service for tenant operations
	eventManager          *chatpipeline.EventManager             // Event manager for chat pipeline
	agentService          interfaces.AgentService                // Service for agent operations
	knowledgeService      interfaces.KnowledgeService            // Service for knowledge operations
	chunkService          interfaces.ChunkService                // Service for chunk operations
	webSearchStateRepo    interfaces.WebSearchStateService       // Service for web search state
	webSearchProviderRepo interfaces.WebSearchProviderRepository // Repository for web search provider entities
	kbShareService        interfaces.KBShareService              // Service for KB sharing operations
	sandboxMgr            sandbox.Manager                        // Default sandbox backend; used to reclaim per-session MicroVMs on delete
	sandboxResolver       sandbox.TenantSandboxResolver
	sandboxPinner         *SessionSandboxPinner
	sandboxPolicy         WorkspaceSandboxPolicy
	hostSandbox           sandbox.Manager
	hostDesktop           bool
	hostSkillTree         HostSkillTree
	memoryService         interfaces.MemoryService // Service for cross-session long-term memory
	// sandboxConfigRepo and tenantSkillRepo answer "which installed skills can
	// this turn actually invoke". They are repositories rather than
	// TenantSkillService because that service depends on this one.
	sandboxConfigRepo repository.TenantSandboxConfigRepository
	tenantSkillRepo   repository.TenantSkillRepository
	// forkSnapshots retires provider snapshots when a forked session is deleted
	// before its sandbox is provisioned. Nil uses NewResolverForkSnapshotDeleter
	// from sandboxResolver/sandboxMgr.
	forkSnapshots ForkSnapshotDeleter
	busyGate      *SessionBusyGate
	// workspaceCleaner retires sessions on delete and removes a user-mode
	// session's directory from the shared machine. Nil (Lite, host, or no
	// remote resolver) keeps the historical delete path and writes no
	// allocation rows.
	workspaceCleaner *sandboxalloc.WorkspaceCleaner
	background       *BackgroundWork
}

// NewSessionService creates a new session service instance with all required dependencies
func NewSessionService(cfg *config.Config,
	sessionRepo interfaces.SessionRepository,
	messageRepo interfaces.MessageRepository,
	knowledgeBaseService interfaces.KnowledgeBaseService,
	knowledgeService interfaces.KnowledgeService,
	chunkService interfaces.ChunkService,
	modelService interfaces.ModelService,
	tenantService interfaces.TenantService,
	eventManager *chatpipeline.EventManager,
	agentService interfaces.AgentService,
	webSearchStateRepo interfaces.WebSearchStateService,
	webSearchProviderRepo interfaces.WebSearchProviderRepository,
	kbShareService interfaces.KBShareService,
	sandboxMgr sandbox.Manager,
	sandboxResolver sandbox.TenantSandboxResolver,
	sandboxPinner *SessionSandboxPinner,
	sandboxPolicy WorkspaceSandboxPolicy,
	hostSandbox HostSandboxManager,
	memoryService interfaces.MemoryService,
	sandboxConfigRepo repository.TenantSandboxConfigRepository,
	tenantSkillRepo repository.TenantSkillRepository,
	busyGate *SessionBusyGate,
	backgroundWork *BackgroundWork,
	events event.Events,
) interfaces.SessionService {
	return &sessionService{
		events:                events,
		cfg:                   cfg,
		sessionRepo:           sessionRepo,
		messageRepo:           messageRepo,
		knowledgeBaseService:  knowledgeBaseService,
		knowledgeService:      knowledgeService,
		chunkService:          chunkService,
		modelService:          modelService,
		tenantService:         tenantService,
		eventManager:          eventManager,
		agentService:          agentService,
		webSearchStateRepo:    webSearchStateRepo,
		webSearchProviderRepo: webSearchProviderRepo,
		kbShareService:        kbShareService,
		sandboxMgr:            sandboxMgr,
		sandboxResolver:       sandboxResolver,
		sandboxPinner:         sandboxPinner,
		sandboxPolicy:         sandboxPolicy,
		hostSandbox:           hostSandbox.Manager,
		hostDesktop:           hostSandbox.Desktop,
		hostSkillTree:         hostSandbox.SkillTree,
		memoryService:         memoryService,
		sandboxConfigRepo:     sandboxConfigRepo,
		tenantSkillRepo:       tenantSkillRepo,
		busyGate:              busyGate,
		background:            backgroundWork,
	}
}

// CreateSession creates a new conversation session
func (s *sessionService) CreateSession(ctx context.Context, session *types.Session) (*types.Session, error) {
	logger.Info(ctx, "Start creating session")

	// Validate tenant ID
	if session.TenantID == 0 {
		logger.Error(ctx, "Failed to create session: tenant ID cannot be empty")
		return nil, stderrors.New("tenant ID is required")
	}

	logger.Infof(ctx, "Creating session, tenant ID: %d", session.TenantID)

	// Owner type and source are server facts, never client input.
	types.StampSessionOwnerSource(ctx, session)

	// Create session in repository
	createdSession, err := s.sessionRepo.Create(ctx, session)
	if err != nil {
		return nil, err
	}

	s.events.Session.Created.EmitAfterCommit(ctx, sessionEventData(createdSession))
	logger.Infof(ctx, "Session created successfully, ID: %s, tenant ID: %d", createdSession.ID, createdSession.TenantID)
	return createdSession, nil
}

// CreateSessionOnce 只为已认证网页用户的本人普通会话提供幂等创建。租户与归属由请求上下文核实，
// 不能拿其他入口的所有者 ID 或旧请求号绕过当前权限，也不在重放时再次通知在线端。
func (s *sessionService) CreateSessionOnce(
	ctx context.Context, session *types.Session, requestID string,
) (*types.Session, error) {
	id, err := uuid.Parse(requestID)
	tenantID, ok := types.TenantIDFromContext(ctx)
	if err != nil || id == uuid.Nil || len(requestID) != 36 || !ok || tenantID == 0 ||
		session == nil || session.TenantID != tenantID || session.Kind != "" {
		return nil, apperrors.ErrInvalidSessionCreateRequest
	}
	principal, ok := types.PrincipalFromContext(ctx)
	if !ok || principal.Type != types.PrincipalWebUser || principal.ActingVia != "" || principal.ID != session.UserID {
		return nil, apperrors.ErrInvalidSessionCreateRequest
	}
	types.StampSessionOwnerSource(ctx, session)
	if session.OwnerAuthSource != types.AuthSourceWeb || types.SessionRequiresAdminConsoleRead(session, session.IMPlatform) {
		return nil, apperrors.ErrInvalidSessionCreateRequest
	}

	created, inserted, err := s.sessionRepo.CreateOnce(ctx, session, id.String())
	if err != nil {
		return nil, err
	}
	if inserted {
		s.events.Session.Created.EmitAfterCommit(ctx, sessionEventData(created))
	}
	return created, nil
}

// GetSession retrieves a session by its ID
func (s *sessionService) GetSession(ctx context.Context, id string) (*types.Session, error) {
	logger.Info(ctx, "Start retrieving session")

	// Validate session ID
	if id == "" {
		logger.Error(ctx, "Failed to get session: session ID cannot be empty")
		return nil, stderrors.New("session id is required")
	}

	// Get tenant ID from context
	tenantID := types.MustTenantIDFromContext(ctx)
	userID := sessionUserIDFromContext(ctx)
	logger.Infof(ctx, "Retrieving session, ID: %s, tenant ID: %d", id, tenantID)

	// Get session from repository
	session, err := loadSessionForRead(ctx, s.sessionRepo, tenantID, userID, id)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"session_id": id,
			"tenant_id":  tenantID,
		})
		return nil, err
	}

	// Best-effort IM origin so the Web console can classify the session's
	// folder on read; a lookup failure must not fail the detail request.
	if session.IMPlatform == "" {
		if platform, pErr := s.sessionRepo.GetIMPlatform(ctx, tenantID, session.ID); pErr == nil {
			session.IMPlatform = platform
		} else {
			logger.Warnf(ctx, "Failed to resolve IM platform for session %s: %v", session.ID, pErr)
		}
	}

	logger.Infof(ctx, "Session retrieved successfully, ID: %s, tenant ID: %d", session.ID, session.TenantID)
	return session, nil
}

// GetOwnedSession loads a session strictly within the caller's owner scope.
// Unlike GetSession it does NOT apply the Admin+ API-key read fallback
// (loadSessionForRead), so it is the correct check for write/mutation
// endpoints: a tenant admin may open and read an API-key session, but must not
// be able to modify it (title, attachments, streaming state, messages).
func (s *sessionService) GetOwnedSession(ctx context.Context, id string) (*types.Session, error) {
	if id == "" {
		return nil, stderrors.New("session id is required")
	}
	tenantID := types.MustTenantIDFromContext(ctx)
	userID := sessionUserIDFromContext(ctx)
	return s.sessionRepo.Get(ctx, tenantID, userID, id)
}

// GetSessionByID loads a session by tenant and id without user scoping.
func (s *sessionService) GetSessionByID(ctx context.Context, tenantID uint64, id string) (*types.Session, error) {
	if id == "" {
		return nil, stderrors.New("session id is required")
	}
	if tenantID == 0 {
		return nil, stderrors.New("workspace id is required")
	}
	return s.sessionRepo.GetByID(ctx, tenantID, id)
}

// SetSessionOwnerID assigns sessions.user_id for the given session row.
func (s *sessionService) SetSessionOwnerID(ctx context.Context, tenantID uint64, sessionID, ownerID string) error {
	if sessionID == "" || ownerID == "" || tenantID == 0 {
		return stderrors.New("tenant id, session id and owner id are required")
	}
	affected, err := s.sessionRepo.SetOwnerID(ctx, tenantID, sessionID, ownerID)
	if err != nil {
		return err
	}
	if affected == 0 {
		return apperrors.ErrSessionNotFound
	}
	return nil
}

// ListEmbedVisitorSessions returns sessions strictly owned by a host-bound
// embed visitor within one embed channel, newest first.
func (s *sessionService) ListEmbedVisitorSessions(
	ctx context.Context, tenantID uint64, ownerID, channelDescription string, limit int,
) ([]*types.EmbedVisitorSessionItem, error) {
	if tenantID == 0 || strings.TrimSpace(ownerID) == "" || strings.TrimSpace(channelDescription) == "" {
		return []*types.EmbedVisitorSessionItem{}, nil
	}
	return s.sessionRepo.ListByExactOwnerAndDescription(ctx, tenantID, ownerID, channelDescription, limit)
}

// ListSessions returns a page of sessions with search/source filters, scoped to
// the current tenant (and user when the caller is an authenticated user).
func (s *sessionService) ListSessions(
	ctx context.Context, query *types.SessionListQuery,
) (*types.PageResult, error) {
	if query == nil {
		query = &types.SessionListQuery{}
	}
	if !types.IsValidSessionKind(query.Kind) {
		return nil, apperrors.NewBadRequestError("invalid session kind")
	}
	query.TenantID = types.MustTenantIDFromContext(ctx)
	// API / IM / embed source filters are tenant-wide admin views over channel
	// traffic. Gate them behind Admin+ and drop the per-user owner scope so an
	// Owner/admin can observe sessions that are otherwise isolated per key,
	// visitor, or IM identity; everyone else stays scoped to their own principal.
	if query.Kind == types.SessionKindAssistant {
		query.UserID = types.SessionOwnerIDFromContext(ctx)
	} else if types.SessionListSourceRequiresAdmin(query.Source) {
		if !types.TenantRoleFromContext(ctx).HasPermission(types.TenantRoleAdmin) {
			return nil, apperrors.NewForbiddenError(
				"listing channel sessions requires tenant admin or owner role",
			)
		}
		query.UserID = ""
	} else if uid := types.SessionOwnerIDFromContext(ctx); uid != "" {
		query.UserID = uid
	}

	items, total, err := s.sessionRepo.QueryPaged(ctx, query)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"tenant_id": query.TenantID,
			"user_id":   query.UserID,
			"keyword":   query.Keyword,
			"source":    query.Source,
			"agent_id":  query.AgentID,
		})
		return nil, err
	}

	pagination := &types.Pagination{Page: query.Page, PageSize: query.PageSize}
	return types.NewPageResult(total, pagination, items), nil
}

// CountSessionsBySource returns the total session count for a source filter
// without the Admin+ gate used by ListSessions. Aggregate stats endpoints may
// expose counts to Viewer+ while keeping session rows admin-only.
func (s *sessionService) CountSessionsBySource(
	ctx context.Context, query *types.SessionListQuery,
) (int64, error) {
	if query == nil {
		query = &types.SessionListQuery{}
	}
	query.TenantID = types.MustTenantIDFromContext(ctx)
	if query.Kind == types.SessionKindAssistant {
		query.UserID = types.SessionOwnerIDFromContext(ctx)
	} else if types.SessionListSourceRequiresAdmin(query.Source) {
		query.UserID = ""
	} else if uid := types.SessionOwnerIDFromContext(ctx); uid != "" {
		query.UserID = uid
	}
	_, total, err := s.sessionRepo.QueryPaged(ctx, query)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"tenant_id": query.TenantID,
			"user_id":   query.UserID,
			"source":    query.Source,
		})
		return 0, err
	}
	return total, nil
}

// SetSessionPinned pins or unpins a session for the current user scope.
// Returns the number of rows affected; 0 means the session doesn't exist
// or is not owned by the caller so the handler can respond 404.
func (s *sessionService) SetSessionPinned(
	ctx context.Context, sessionID string, pinned bool,
) (int64, error) {
	if sessionID == "" {
		return 0, stderrors.New("session id is required")
	}
	tenantID := types.MustTenantIDFromContext(ctx)
	userID := sessionUserIDFromContext(ctx)
	// 旧的空归属行也可能来自渠道。管理权限先于写入，零命中仍按原接口返回 404。
	if _, err := loadSessionForManage(ctx, s.sessionRepo, tenantID, userID, sessionID); err != nil {
		if stderrors.Is(err, apperrors.ErrSessionNotFound) {
			return 0, nil
		}
		return 0, err
	}
	changed, err := s.sessionRepo.SetPinned(ctx, tenantID, userID, sessionID, pinned)
	if stderrors.Is(err, apperrors.ErrSessionNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if changed != nil {
		s.emitSessionUpdated(ctx, changed, true)
	}
	return 1, nil
}

func (s *sessionService) UpdateSession(ctx context.Context, update types.SessionUpdate) (*types.Session, error) {
	if update.ID == "" {
		return nil, stderrors.New("session id is required")
	}
	owner := sessionUserIDFromContext(ctx)
	// 同一批字段可由其他端先完成一部分，重读时仍按这次提交的原值检查。
	const maxAttempts = 3
	for range maxAttempts {
		current, err := loadSessionForManage(ctx, s.sessionRepo, update.TenantID, owner, update.ID)
		if err != nil {
			return nil, err
		}
		patch := update
		if update.Description != nil {
			description := *update.Description
			description.New = types.SanitizeClientSessionDescription(description.New, current.Description)
			patch.Description = &description
		}
		row, changed, err := s.sessionRepo.Update(ctx, current, patch)
		if err != nil {
			return nil, err
		}
		if row == nil {
			continue
		}
		if changed {
			s.emitSessionUpdated(ctx, row, false)
		}
		return row, nil
	}
	return nil, apperrors.NewConflictError("session fields changed during update")
}

// UpdateSessionLastRequestState persists the input-bar state used by the most
// recent QA request on this session. Called from the QA handler after a
// request is accepted so the UI can rehydrate the same settings on reopen.
// Best-effort: scope mismatches are logged and swallowed — failing to record
// the UI memo should never fail the user's chat request.
func (s *sessionService) UpdateSessionLastRequestState(
	ctx context.Context, sessionID string, state *types.SessionLastRequestState,
) error {
	if sessionID == "" {
		return stderrors.New("session id is required")
	}
	tenantID := types.MustTenantIDFromContext(ctx)
	userID := sessionUserIDFromContext(ctx)
	changed, err := s.sessionRepo.UpdateLastRequestState(ctx, tenantID, userID, sessionID, state)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"session_id": sessionID,
			"tenant_id":  tenantID,
		})
		return err
	}
	if changed == nil {
		logger.Warnf(ctx, "UpdateSessionLastRequestState: no rows affected for session %s", sessionID)
	} else {
		s.emitSessionUpdated(ctx, changed, true)
	}
	return nil
}

// DeleteSession removes a session by its ID
func (s *sessionService) DeleteSession(ctx context.Context, id string) error {
	// Validate session ID
	if id == "" {
		logger.Error(ctx, "Failed to delete session: session ID cannot be empty")
		return stderrors.New("session id is required")
	}

	// Get tenant ID from context
	tenantID := types.MustTenantIDFromContext(ctx)
	userID := sessionUserIDFromContext(ctx)

	session, err := loadSessionForManage(ctx, s.sessionRepo, tenantID, userID, id)
	if err != nil {
		return err
	}

	handled, err := s.userWorkspaceSessions(ctx, []string{id})
	if err != nil {
		return fmt.Errorf("read sandbox workspace: %w", err)
	}

	finishBackgroundDelete, err := s.beginBackgroundDelete(ctx, []*types.Session{session})
	if err != nil {
		return fmt.Errorf("stop background work before deleting session: %w", err)
	}
	var deleted map[string]bool
	defer func() { finishBackgroundDelete(deleted) }()

	// NOTE: Skill-generated artifact blobs are intentionally NOT purged here.
	// Their lifecycle mirrors messages, which are soft-deleted (deleted_at
	// timestamp) rather than physically removed. Hard-deleting the blobs on a
	// soft session delete would (a) diverge from message semantics, (b) make
	// any future "restore soft-deleted session" flow silently broken, and (c)
	// leave 404s in the download endpoint if the message row is ever surfaced
	// again. A dedicated GC job or explicit hard-delete API is the right
	// place to reclaim storage — not this soft-delete path.

	if !handled[id] {
		s.destroyBoundSandbox(ctx, id)
	}
	// Delete session from repository
	handled, deleted, err = s.deleteSessionBatch(ctx, tenantID, map[string][]string{session.UserID: {id}})
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"session_id": id,
			"tenant_id":  tenantID,
		})
		return err
	}
	if len(deleted) == 0 {
		return apperrors.ErrSessionNotFound
	}

	s.cleanupDeletedSessions(ctx, deleted)
	s.releaseForkSnapshot(ctx, session)
	s.runUserWorkspaceCleanups(ctx, handled)
	return nil
}

// 只清理已成功删除的会话。软删除会话不删除消息行，仍可按会话查询历史知识引用。
func (s *sessionService) cleanupDeletedSessions(ctx context.Context, deleted map[string]bool) {
	if len(deleted) == 0 {
		return
	}
	ctx = context.WithoutCancel(ctx)
	for id := range deleted {
		if err := s.webSearchStateRepo.DeleteWebSearchTempKBState(ctx, id); err != nil {
			logger.Warnf(ctx, "Failed to cleanup temporary KB for session %s: %v", id, err)
		}
	}
	// 每次删除只启动一个后台任务，不按会话数创建 goroutine。
	go func() {
		for batch := range slices.Chunk(slices.Collect(maps.Keys(deleted)), 400) {
			ids, err := s.messageRepo.GetKnowledgeIDsBySessionIDs(ctx, batch)
			if err != nil {
				logger.Warnf(ctx, "Failed to load deleted sessions' knowledge: %v", err)
				continue
			}
			deleteSessionKnowledgeIDs(ctx, s.knowledgeService, ids)
		}
	}()
}

// BatchDeleteSessions 允许部分命中，调用方只能按提交回执移除本地会话。
func (s *sessionService) BatchDeleteSessions(ctx context.Context, ids []string) ([]string, error) {
	if len(ids) == 0 {
		logger.Error(ctx, "Failed to batch delete sessions: IDs list is empty")
		return nil, stderrors.New("session ids are required")
	}

	// Get tenant ID from context
	tenantID := types.MustTenantIDFromContext(ctx)
	userID := sessionUserIDFromContext(ctx)

	visible := make([]*types.Session, 0, len(ids))
	visibleIDs := make([]string, 0, len(ids))
	idsByOwner := make(map[string][]string)
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		session, err := loadSessionForManage(ctx, s.sessionRepo, tenantID, userID, id)
		if err == nil {
			visible = append(visible, session)
			visibleIDs = append(visibleIDs, id)
			idsByOwner[session.UserID] = append(idsByOwner[session.UserID], id)
		} else if !stderrors.Is(err, apperrors.ErrSessionNotFound) {
			return nil, err
		}
	}
	if len(visibleIDs) == 0 {
		return nil, apperrors.ErrSessionNotFound
	}

	handled, err := s.userWorkspaceSessions(ctx, visibleIDs)
	if err != nil {
		return nil, fmt.Errorf("read sandbox workspace: %w", err)
	}

	finishBackgroundDelete, err := s.beginBackgroundDelete(ctx, visible)
	if err != nil {
		return nil, fmt.Errorf("stop background work before deleting session: %w", err)
	}
	var deleted map[string]bool
	defer func() { finishBackgroundDelete(deleted) }()

	// Tear down sandboxes while session rows (and pins) are still readable.
	// A session on a shared machine keeps that machine; only its directory
	// is removed after the rows are gone.
	for _, id := range visibleIDs {
		if handled[id] {
			continue
		}
		s.destroyBoundSandbox(ctx, id)
	}

	// Batch delete sessions from repository
	handled, deleted, err = s.deleteSessionBatch(ctx, tenantID, idsByOwner)
	if err != nil {
		return nil, err
	}
	if len(deleted) == 0 {
		return nil, apperrors.ErrSessionNotFound
	}

	s.cleanupDeletedSessions(ctx, deleted)
	s.releaseForkSnapshots(ctx, committedSessions(visible, deleted))
	s.runUserWorkspaceCleanups(ctx, handled)
	return slices.Sorted(maps.Keys(deleted)), nil
}

// DeleteAllSessions 只对列表快照中实际提交的普通会话返回回执。
func (s *sessionService) DeleteAllSessions(ctx context.Context) ([]string, error) {
	tenantID := types.MustTenantIDFromContext(ctx)
	userID := sessionUserIDFromContext(ctx)
	if userID == "" {
		return nil, apperrors.ErrSessionNotFound
	}
	logger.Infof(ctx, "Deleting all sessions for tenant %d", tenantID)

	candidates, err := s.sessionRepo.GetByTenantID(ctx, tenantID, userID)
	if err != nil {
		// A failed list is not an empty list; do not delete any rows.
		logger.Warnf(ctx, "Failed to list sessions for cleanup: %v", err)
		return nil, err
	}
	// 在任何清理动作之前批量查证历史 IM 映射；全删不扩大到管理员可逐条管理的其他归属。
	ids := make([]string, 0, len(candidates))
	for _, session := range candidates {
		if session != nil && session.ID != "" {
			ids = append(ids, session.ID)
		}
	}
	if len(ids) == 0 {
		return []string{}, nil
	}
	im, err := s.sessionRepo.GetIMSessionIDs(ctx, tenantID, ids)
	if err != nil {
		return nil, err
	}

	sessions := make([]*types.Session, 0, len(ids))
	ids = ids[:0]
	idsByOwner := make(map[string][]string)
	for _, session := range candidates {
		if session == nil || session.ID == "" {
			continue
		}
		// 权限只区分映射是否存在，不将批查标识写回具体平台字段。
		platform := session.IMPlatform
		if im[session.ID] {
			platform = types.AuthSourceIM
		}
		if !canManageScopedSession(ctx, session, platform) {
			continue
		}
		sessions = append(sessions, session)
		ids = append(ids, session.ID)
		idsByOwner[session.UserID] = append(idsByOwner[session.UserID], session.ID)
	}
	if len(ids) == 0 {
		return []string{}, nil
	}
	handled, err := s.userWorkspaceSessions(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read sandbox workspace: %w", err)
	}
	finishBackgroundDelete, err := s.beginBackgroundDelete(ctx, sessions)
	if err != nil {
		return nil, fmt.Errorf("stop background work before deleting session: %w", err)
	}
	var deleted map[string]bool
	defer func() { finishBackgroundDelete(deleted) }()

	// Tear down sandboxes while session rows (and pins) are still readable.
	for _, session := range sessions {
		if handled[session.ID] {
			continue
		}
		s.destroyBoundSandbox(ctx, session.ID)
	}

	// 仅删除本次列出的会话，不影响列表读取之后新建的会话。
	handled, deleted, err = s.deleteSessionBatch(ctx, tenantID, idsByOwner)
	if err != nil {
		return nil, err
	}
	s.cleanupDeletedSessions(ctx, deleted)
	sessions = committedSessions(sessions, deleted)

	s.releaseForkSnapshots(ctx, sessions)
	// One detached goroutine: reclaim empty machines before directory cleanup.
	// Cleanup holds a machine admission member, so starting it first makes
	// reclaim see the machine as busy and leave it until retention.
	// A machine another session still occupies fails the in-lock check and
	// stays; its retired directories are cleaned afterwards. A reclaimed
	// machine has no registry row, and execute completes those tasks.
	if s.workspaceCleaner != nil && userID != "" {
		ids := make([]string, 0, len(handled))
		for id := range handled {
			ids = append(ids, id)
		}
		bg := context.WithoutCancel(ctx)
		go func() {
			machines, err := s.workspaceCleaner.OwnerMachines(bg, tenantID, userID)
			if err != nil {
				logger.Warnf(bg, "Failed to list user sandboxes of %s: %v", userID, err)
			} else {
				s.workspaceCleaner.ReclaimOwnerMachines(bg, machines)
			}
			if len(ids) > 0 {
				s.workspaceCleaner.RunCleanups(bg, ids)
			}
		}()
	} else {
		s.runUserWorkspaceCleanups(ctx, handled)
	}
	logger.Infof(ctx, "All sessions deleted for tenant %d", tenantID)
	return slices.Sorted(maps.Keys(deleted)), nil
}

// WithWorkspaceCleaner enables user-mode session teardown.
func (s *sessionService) WithWorkspaceCleaner(c *sandboxalloc.WorkspaceCleaner) {
	s.workspaceCleaner = c
}

// userWorkspaceSessions identifies shared machines before legacy teardown.
// This lookup does not retire anything; retirement commits with row deletion.
func (s *sessionService) userWorkspaceSessions(ctx context.Context, ids []string) (map[string]bool, error) {
	if s.workspaceCleaner == nil || len(ids) == 0 {
		return nil, nil
	}
	return s.workspaceCleaner.UserSessions(ctx, ids)
}

// deleteSessionBatch commits every listed owner's deletion and retirement
// together. Lite/host retain their existing repository-only deletion path.
func (s *sessionService) deleteSessionBatch(
	ctx context.Context, tenantID uint64, idsByOwner map[string][]string,
) (map[string]bool, map[string]bool, error) {
	var handled map[string]bool
	var rows []*types.Session
	var err error
	if s.workspaceCleaner != nil {
		handled, rows, err = s.workspaceCleaner.DeleteSessions(ctx, tenantID, idsByOwner)
	} else {
		rows, err = s.sessionRepo.DeleteCommittedSessions(ctx, tenantID, idsByOwner)
	}
	if err != nil {
		return nil, nil, err
	}
	deleted := make(map[string]bool, len(rows))
	for _, row := range rows {
		deleted[row.ID] = true
	}
	s.emitSessionsDeleted(ctx, rows)
	return handled, deleted, nil
}

// 删除回执只含同步所需字段，清理分支快照需使用原本加载的完整行。
func committedSessions(loaded []*types.Session, deleted map[string]bool) []*types.Session {
	var committed []*types.Session
	for _, session := range loaded {
		if session != nil && deleted[session.ID] {
			committed = append(committed, session)
		}
	}
	return committed
}

// runUserWorkspaceCleanups deletes released directories after the rows are
// gone. It waits for each session's operations to drain, so it runs detached
// from the request; anything left is retried by the user machine GC (T13).
func (s *sessionService) runUserWorkspaceCleanups(ctx context.Context, handled map[string]bool) {
	if s.workspaceCleaner == nil || len(handled) == 0 {
		return
	}
	ids := make([]string, 0, len(handled))
	for id := range handled {
		ids = append(ids, id)
	}
	bg := context.WithoutCancel(ctx)
	go s.workspaceCleaner.RunCleanups(bg, ids)
}

// 预先关闭后台任务入口，按实际提交的 ID 恢复未删会话。部分命中不能按整批成功处理。
func (s *sessionService) beginBackgroundDelete(ctx context.Context, sessions []*types.Session) (func(map[string]bool), error) {
	var attempted []*types.Session
	finish := func(deleted map[string]bool) {
		if s.background == nil || s.background.Listeners == nil {
			return
		}
		cleanup := context.WithoutCancel(ctx)
		for _, session := range attempted {
			if deleted[session.ID] {
				continue
			}
			// 本次未命中也可能是另一请求已经删除。只有确认原会话仍存活才恢复入口。
			if _, err := s.sessionRepo.GetByID(cleanup, session.TenantID, session.ID); err != nil {
				if !stderrors.Is(err, apperrors.ErrSessionNotFound) {
					logger.Warnf(cleanup, "Cannot verify session before reopening background work: %v", err)
				}
				continue
			}
			s.background.Listeners.NotifyDeleteAborted(cleanup,
				interfaces.SessionRef{TenantID: session.TenantID, SessionID: session.ID})
		}
	}
	for _, session := range sessions {
		if session == nil {
			continue
		}
		attempted = append(attempted, session)
		if err := s.notifyBackgroundDelete(ctx, session); err != nil {
			finish(nil)
			return nil, err
		}
	}
	return finish, nil
}

// notifyBackgroundDelete lets background features stop their work for a
// session about to be deleted, then clears its activity items and notices.
// Call it before destroyBoundSandbox, while features can still reach the
// sandbox, and while the session row is still readable.
func (s *sessionService) notifyBackgroundDelete(ctx context.Context, session *types.Session) error {
	if s.background == nil || s.background.Listeners == nil || session == nil {
		return nil
	}
	return s.background.Listeners.NotifyDelete(context.WithoutCancel(ctx),
		interfaces.SessionRef{TenantID: session.TenantID, SessionID: session.ID})
}

// destroyBoundSandbox tears down the sandbox MicroVM bound to sessionID, if
// the configured sandbox backend supports session-scoped instances.
//
// Only SessionBoundManager implements the DestroySession method, which every
// session-scoped backend resolves to (Cube, E2B, Docker). For Disabled
// the type assertion fails and the call is a no-op — that backend holds no
// resources keyed on session ID.
//
// Errors are logged but never propagated: sandbox teardown must not block
// session deletion. Call this while the session row is still live so the
// sandbox_config_id pin resolves to the correct named backend.
func (s *sessionService) destroyBoundSandbox(ctx context.Context, sessionID string) {
	if sessionID == "" {
		return
	}
	if releaser, ok := s.hostSandbox.(sandbox.SessionStateReleaser); ok {
		releaser.ReleaseSessionState(ctx, sessionID)
	}
	// Resolve the workspace's own manager: the sandbox to release lives on
	// whichever backend that workspace is configured for, not necessarily the
	// process-wide default.
	sessionTenantID, _ := types.TenantIDFromContext(ctx)
	pin, err := sandboxConfigForExistingSandbox(ctx, s.sandboxPinner, sessionID)
	if err != nil {
		logger.Warnf(ctx, "Failed to read sandbox pin for session %s cleanup: %v", sessionID, err)
		return
	}
	// An empty pin normally means there is nothing to destroy, but sessions
	// whose sandbox predates the pin column also read as empty. Falling through
	// to the default manager keeps those reachable: DestroySession is a cheap
	// binding lookup that no-ops when the session truly has no sandbox, whereas
	// skipping would abandon a paused instance that keeps billing.
	//
	// The workspace comes from the pin. This runs from a plain DELETE whose
	// only tenant is the session's own, but a shared agent's sandbox was
	// created on the LENDING workspace's config: resolving that here as the
	// session owner finds nothing and abandons a paused MicroVM that keeps
	// billing with nobody holding its id.
	//
	// Pass nil policy so the workspace kill switch cannot strand an already
	// created sandbox: disabling script execution must still allow teardown.
	mgr, err := resolveTenantSandboxForConfig(
		ctx, s.sandboxResolver, s.sandboxMgr,
		pin.TenantOr(sessionTenantID), pin.ConfigID, nil,
	)
	if err != nil {
		logger.Warnf(ctx, "Failed to resolve sandbox for session %s cleanup: %v", sessionID, err)
		return
	}
	if mgr == nil {
		return
	}
	if mgr.GetType() == sandbox.SandboxTypeHost {
		// Deleting a chat is not deleting the user's directory.
		return
	}
	destroyer, ok := mgr.(interface {
		DestroySession(context.Context, string) error
	})
	if !ok {
		return
	}
	if err := destroyer.DestroySession(ctx, sessionID); err != nil {
		logger.Warnf(ctx, "Failed to destroy sandbox for session %s: %v", sessionID, err)
		return
	}
	if s.sandboxPinner != nil {
		if err := s.sandboxPinner.Clear(ctx, sessionID); err != nil {
			logger.Warnf(ctx, "Failed to clear sandbox pin for session %s: %v", sessionID, err)
		}
	}
}

func (s *sessionService) releaseForkSnapshot(ctx context.Context, session *types.Session) {
	if s == nil || session == nil {
		return
	}
	snapshots := s.forkSnapshots
	if snapshots == nil {
		snapshots = NewResolverForkSnapshotDeleter(s.sandboxResolver, s.sandboxMgr)
	}
	releaseForkSnapshotOnDelete(ctx, s.sessionRepo, snapshots, session)
}

func (s *sessionService) releaseForkSnapshots(ctx context.Context, sessions []*types.Session) {
	seen := make(map[string]struct{}, len(sessions))
	for _, session := range sessions {
		if session == nil || session.ForkBootstrap == nil {
			continue
		}
		snapshotID := strings.TrimSpace(session.ForkBootstrap.SnapshotID)
		if snapshotID == "" {
			continue
		}
		if _, ok := seen[snapshotID]; ok {
			continue
		}
		seen[snapshotID] = struct{}{}
		s.releaseForkSnapshot(ctx, session)
	}
}

// GenerateTitle generates a title for the current conversation content
// modelID: optional model ID; when empty, uses the workspace utility/chat default.
func (s *sessionService) GenerateTitle(ctx context.Context,
	session *types.Session, messages []types.Message, modelID string,
) (string, error) {
	if session == nil {
		logger.Error(ctx, "Failed to generate title: session cannot be empty")
		return "", stderrors.New("session cannot be empty")
	}
	ctx = types.WithSessionID(ctx, session.ID)

	// Skip if title already exists
	if session.Title != "" || session.TitleManual {
		return session.Title, nil
	}
	var err error
	// Get the first user message, either from provided messages or repository
	var message *types.Message
	if len(messages) == 0 {
		message, err = s.messageRepo.GetFirstMessageOfUser(ctx, session.ID)
		if err != nil {
			logger.ErrorWithFields(ctx, err, map[string]interface{}{
				"session_id": session.ID,
			})
			return "", err
		}
	} else {
		for _, m := range messages {
			if m.Role == "user" {
				message = &m
				break
			}
		}
	}

	// Ensure a user message was found
	if message == nil {
		logger.Error(ctx, "No user message found, cannot generate title")
		return "", stderrors.New("no user message found")
	}

	// Use provided modelID, or fall back to the workspace utility/default chat model
	if modelID == "" {
		models, err := s.modelService.ListModels(ctx)
		if err != nil {
			logger.ErrorWithFields(ctx, err, nil)
			return "", fmt.Errorf("failed to list models: %w", err)
		}
		if model := types.PickUtilityModel(models); model != nil {
			modelID = model.ID
			logger.Infof(ctx, "Using workspace default KnowledgeQA model for title: %s", modelID)
		}
		if modelID == "" {
			logger.Error(ctx, "No KnowledgeQA model found")
			return "", stderrors.New("no KnowledgeQA model available for title generation")
		}
	} else {
		logger.Infof(ctx, "Using specified model for title generation: %s", modelID)
	}

	chatModel, err := s.modelService.GetChatModel(ctx, modelID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"model_id": modelID,
		})
		return "", err
	}

	// Prepare messages for title generation
	titlePrompt := types.RenderPromptPlaceholders(s.cfg.Conversation.GenerateSessionTitlePrompt, types.PlaceholderValues{
		"language": types.LanguageNameFromContext(ctx),
	})
	chatMessages := buildSessionTitleMessages(titlePrompt, message.Content)

	// Call model to generate title
	thinking := false
	response, err := chatModel.Chat(ctx, chatMessages, &chat.ChatOptions{
		Temperature: 0.3,
		Thinking:    &thinking,
	})
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		return "", err
	}

	// Process and store the generated title
	sanitized := sanitizeGeneratedTitle(response.Content, message.Content)
	if sanitized.Truncated {
		logger.Warnf(ctx,
			"Generated session title exceeded %d runes and was truncated, session=%s, model=%s",
			maxSessionTitleRunes, session.ID, modelID,
		)
	}
	if sanitized.FromQuery {
		logger.Warnf(ctx,
			"Generated session title was not plain text, falling back to the user query, session=%s, model=%s",
			session.ID, modelID,
		)
	}
	updated, err := s.sessionRepo.SetGeneratedTitle(ctx, session, sanitized.Title)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		return "", err
	}
	if updated == nil {
		// 生成期间可能已手动改名或删除，不能把候选标题送入单轮流。
		return "", nil
	}
	s.emitSessionUpdated(ctx, updated, false)
	session.Title, session.Version, session.UpdatedAt = updated.Title, updated.Version, updated.UpdatedAt
	return updated.Title, nil
}

// GenerateTitleAsync generates a title for the session asynchronously
// This method clones the session and generates the title in a goroutine
// It emits an event when the title is generated
// modelID: optional model ID to use for title generation (if empty, uses first available KnowledgeQA model)
func (s *sessionService) GenerateTitleAsync(
	ctx context.Context,
	session *types.Session,
	userQuery string,
	modelID string,
	eventBus *event.EventBus,
) {
	// Use context tenant (effective tenant when using shared agent) so ListModels/GetChatModel find the agent's model.
	// The session row itself is still updated by its persisted tenant/user owner scope.
	tenantID := ctx.Value(types.TenantIDContextKey)
	requestID := ctx.Value(types.RequestIDContextKey)
	language := ctx.Value(types.LanguageContextKey)
	// Keep the Langfuse trace handle so the async title generation shows up
	// as a child of the same trace as the originating chat request.
	langfuseTrace := ctx.Value(types.LangfuseTraceContextKey)
	copySession := *session
	session = &copySession
	go func() {
		bgCtx := context.Background()
		if tenantID != nil {
			bgCtx = context.WithValue(bgCtx, types.TenantIDContextKey, tenantID)
		}
		if requestID != nil {
			bgCtx = context.WithValue(bgCtx, types.RequestIDContextKey, requestID)
		}
		if language != nil {
			bgCtx = context.WithValue(bgCtx, types.LanguageContextKey, language)
		}
		if langfuseTrace != nil {
			bgCtx = context.WithValue(bgCtx, types.LangfuseTraceContextKey, langfuseTrace)
		}

		// Skip if title already exists
		if session.Title != "" {
			return
		}

		// Generate title using the first user message
		messages := []types.Message{
			{
				Role:    "user",
				Content: userQuery,
			},
		}

		title, err := s.GenerateTitle(bgCtx, session, messages, modelID)
		if err != nil {
			logger.ErrorWithFields(bgCtx, err, map[string]interface{}{
				"session_id": session.ID,
			})
			return
		}

		// Emit title update event - BUG FIX: use bgCtx instead of ctx
		// The original ctx is from the HTTP request and may be cancelled by the time we get here
		if eventBus != nil && title != "" {
			if err := eventBus.Emit(bgCtx, event.Event{
				Type:      event.EventSessionTitle,
				SessionID: session.ID,
				Data: event.SessionTitleData{
					SessionID: session.ID,
					Title:     title,
				},
			}); err != nil {
				logger.ErrorWithFields(bgCtx, err, map[string]interface{}{
					"session_id": session.ID,
				})
			} else {
				logger.Infof(bgCtx, "Title update event emitted successfully, session ID: %s, title: %s", session.ID, title)
			}
		}
	}()
}

// holdSandboxTurn opens a chat-turn lease on the session's remote sandbox so
// a skill-image change mid-turn cannot rebuild the VM between tool calls.
// The first resolve of this turn may still pick up a stale mark from the
// previous turn. The returned closer must be called.
//
// A rewind in progress is a hard failure: the agent must not start on a
// workspace that git reset is about to rewrite. Every other lease error
// degrades to "no lease" and lets the turn run, as it did before rewind
// existed — a Redis blip on the lease script must not reject the user's
// message, and rewind reads the same Redis to decide it is busy, so it
// cannot silently proceed while this store is unreachable either.
func (s *sessionService) holdSandboxTurn(
	ctx context.Context, sessionID, configID string,
) (context.Context, func(), error) {
	noop := func() {}
	if strings.TrimSpace(sessionID) == "" {
		return ctx, noop, nil
	}
	releaseGate, err := s.busyGate.HoldSend(sessionID)
	if err != nil {
		return ctx, noop, err
	}
	begin := func(mgr sandbox.Manager) (context.Context, func(), error) {
		if mgr == nil {
			return ctx, nil, nil
		}
		holder, ok := mgr.(sandbox.SessionTurnHolder)
		if !ok {
			return ctx, nil, nil
		}
		turnCtx, end, err := holder.BeginSessionTurn(ctx, sessionID)
		if err != nil {
			logger.Warnf(ctx, "[sandbox] begin turn for session %s failed: %v", sessionID, err)
			if stderrors.Is(err, sandbox.ErrSessionRewindLocked) {
				return ctx, nil, err
			}
			return ctx, nil, nil
		}
		if turnCtx == nil {
			turnCtx = ctx
		}
		if end == nil {
			end = noop
		}
		return turnCtx, end, nil
	}

	turnCtx, end, err := begin(s.sandboxMgr)
	if err != nil {
		releaseGate()
		return ctx, noop, err
	}
	if end != nil {
		return turnCtx, func() {
			end()
			releaseGate()
		}, nil
	}

	tenantID, _ := types.TenantIDFromContext(ctx)
	if s.sandboxResolver == nil || tenantID == 0 {
		return ctx, releaseGate, nil
	}
	mgr, _, err := resolveSandboxForExecution(
		ctx, s.sandboxResolver, s.sandboxMgr, s.sandboxPinner,
		tenantID, sessionID, configID, s.sandboxPolicy,
		withLiteHostSandbox(s.hostSandbox), withLiteDesktop(s.hostDesktop),
	)
	if err != nil {
		logger.Warnf(ctx, "[sandbox] resolve config %s to begin turn of session %s failed: %v",
			configID, sessionID, err)
		return ctx, releaseGate, nil
	}
	turnCtx, end, err = begin(mgr)
	if err != nil {
		releaseGate()
		return ctx, noop, err
	}
	if end == nil {
		return ctx, releaseGate, nil
	}
	return turnCtx, func() {
		end()
		releaseGate()
	}, nil
}

// RejectSendIfRewinding fails when rewind currently holds sessionID, so
// knowledge-chat (no sandbox turn lease) cannot persist a new turn on a
// session that is about to delete those messages.
func (s *sessionService) RejectSendIfRewinding(ctx context.Context, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	if s.busyGate != nil && s.busyGate.RewindHeld(sessionID) {
		return sandbox.ErrSessionRewindLocked
	}
	type rewindLockReader interface {
		HasRewindLock(context.Context, string) (bool, error)
	}
	check := func(mgr sandbox.Manager) error {
		if mgr == nil {
			return nil
		}
		reader, ok := mgr.(rewindLockReader)
		if !ok {
			return nil
		}
		held, err := reader.HasRewindLock(ctx, sessionID)
		if err != nil {
			return err
		}
		if held {
			return sandbox.ErrSessionRewindLocked
		}
		return nil
	}
	return check(s.sandboxMgr)
}

// HoldSandboxTurn is the exported turn-lease entry so HTTP send can take the
// lease before persisting messages, matching rewind's busy check.
func (s *sessionService) HoldSandboxTurn(
	ctx context.Context, sessionID, configID string,
) (context.Context, func(), error) {
	return s.holdSandboxTurn(ctx, sessionID, configID)
}
