package desktopdevice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/workspaceturn"
	"github.com/google/uuid"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

const (
	executionPollTTL = 15 * time.Second
	turnClaimTTL     = 20 * time.Second
	turnRunTTL       = 5 * time.Minute
	turnResultTTL    = time.Minute
	turnPollInterval = 250 * time.Millisecond
	turnQueryLimit   = 32 << 10
	turnHistoryBytes = 32 << 10
	turnJobLimit     = 448 << 10 // JSON 转义最多将 UTF-8 字节数放大六倍。
	turnAnswerLimit  = 64 << 10
	turnHistoryLimit = 64
	turnStepLimit    = 65
)

var (
	// ErrExecutionOffline 表示选中的执行端当前无法接收任务。
	ErrExecutionOffline = errors.New("the selected execution device is unavailable")
	// ErrExecutionUnclaimed 表示等待期限内没有设备领取，且任务从未开始执行。
	ErrExecutionUnclaimed = errors.New("the selected device did not claim the turn")
	// ErrExecutionInterrupted 表示执行未能完成，不能确定设备是否已有副作用。
	ErrExecutionInterrupted = errors.New("device execution was interrupted")

	errTurnUnavailable = errors.New("device turn not available")
	errTurnSequence    = errors.New("invalid or conflicting device turn sequence")
	errTurnPayload     = errors.New("invalid device turn payload")
	errTurnStorage     = errors.New("device turn storage failed")
)

const readyExecution = `d.execution_kind IN ('local', 'cloud') AND d.execution_poll_at > ?`

const turnDeviceOwner = `EXISTS (SELECT 1 FROM desktop_devices AS d WHERE d.id = q.device_id AND d.tenant_id = ? AND d.user_id = ?)`

var directTurnSession = repository.OrdinaryProjectSessionSQL("s")

const turnAssistant = `msg.id = q.id AND msg.role = 'assistant' AND msg.deleted_at IS NULL`

var turnSessionScope = `EXISTS (SELECT 1 FROM sessions AS s JOIN messages AS msg ON msg.session_id = s.id
	WHERE s.id = q.session_id AND ` + turnAssistant + ` AND s.tenant_id = ? AND s.user_id = ? AND ` + directTurnSession + `)`

const turnDeviceScope = `EXISTS (SELECT 1 FROM desktop_devices AS d WHERE d.id = q.device_id
	AND d.tenant_id = ? AND d.user_id = ? AND d.credential_digest = q.device_digest
	AND d.execution_kind = q.kind AND ` + eligibleDevice + `)`

func eligibleTurnDeviceArgs(owner deviceOwner, digest string, now time.Time) []any {
	return []any{owner.TenantID, owner.UserID, digest, deviceLeaseCutoff(now), now.Add(-loginTokenGrace), connectRoles}
}

func validExecutionKind(kind string) bool { return kind == "local" || kind == "cloud" }

func validTurnID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed != uuid.Nil && id == parsed.String()
}

func (s store) turnDB(ctx context.Context) *gorm.DB {
	// 中转数据可能包含私密对话；SQL 跟踪和外部错误均不包含原始值。
	return s.db.WithContext(ctx).Session(&gorm.Session{Logger: gormlogger.Discard})
}

// EnqueueTurn 在对话记录和实时运行标记已落地后，为当前用户选定的设备创建唯一任务。
// 执行端按本次发送选定，和输入区偏好无关；设备更换凭据时不会重新投递。
func (h *Handler) EnqueueTurn(ctx context.Context, kind, deviceID string, job workspaceturn.Job) error {
	owner, err := webOwner(ctx)
	if err != nil {
		return err
	}
	if !validExecutionKind(kind) || !validTurnID(deviceID) {
		return ErrExecutionOffline
	}
	if !validTurnID(job.ID) || !validTurnID(job.SessionID) || (job.ProjectID != "" && !validTurnID(job.ProjectID)) ||
		len(job.Query) > turnQueryLimit || strings.TrimSpace(job.Query) == "" || len(job.History) > turnHistoryLimit {
		return errTurnPayload
	}
	size := 0
	for _, message := range job.History {
		if (message.Role != "user" && message.Role != "assistant") || len(message.Content) > turnHistoryBytes-size {
			return errTurnPayload
		}
		size += len(message.Content)
	}
	payload, err := json.Marshal(job)
	if err != nil || len(payload) > turnJobLimit {
		return errTurnPayload
	}

	now := time.Now().UTC()
	result := h.devices.turnDB(ctx).Exec(`INSERT INTO desktop_turns (id, session_id, device_id, device_digest, kind, status, created_at, expires_at, job)
		SELECT msg.id, s.id, d.id, d.credential_digest, d.execution_kind, 'pending', ?, ?, ?
		FROM sessions AS s JOIN messages AS msg ON msg.session_id = s.id
		JOIN desktop_devices AS d ON d.tenant_id = s.tenant_id AND d.user_id = s.user_id
		WHERE s.id = ? AND s.tenant_id = ? AND s.user_id = ? AND d.id = ? AND d.execution_kind = ?
		AND msg.id = ? AND msg.role = 'assistant' AND msg.deleted_at IS NULL AND msg.is_completed = FALSE
		AND `+directTurnSession+` AND `+activeDevice+` AND `+deviceLeaseCondition+` AND `+readyExecution+`
		AND EXISTS (`+activeMemberQuery+` AND m.tenant_id = d.tenant_id AND m.user_id = d.user_id AND m.role IN ?)`,
		now, now.Add(turnClaimTTL), string(payload), job.SessionID, owner.TenantID, owner.UserID,
		deviceID, kind, job.ID, deviceLeaseCutoff(now), now.Add(-loginTokenGrace), now.Add(-executionPollTTL), connectRoles)
	if result.Error != nil {
		return errTurnStorage
	}
	if result.RowsAffected == 0 {
		return ErrExecutionOffline
	}
	return nil
}

func (s store) claimTurn(ctx context.Context, credential, kind string, busy bool) (*workspaceturn.Job, error) {
	var job workspaceturn.Job
	err := s.turnDB(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		digest := deviceCredentialDigest(credential)
		var owner deviceOwner
		// 更新轮询能力时同时锁定设备行，与并发领取和凭据换发互斥。
		result := tx.Raw(`UPDATE desktop_devices AS d SET execution_kind = ?,
			execution_poll_at = CASE WHEN execution_poll_at > ? THEN execution_poll_at ELSE ? END
			WHERE `+eligibleDevice+` AND d.execution_kind IN ('', ?)
			RETURNING id, tenant_id, user_id`,
			kind, now, now, digest, deviceLeaseCutoff(now), now.Add(-loginTokenGrace), connectRoles, kind).Scan(&owner)
		if result.Error != nil {
			return result.Error
		}
		if owner.ID == "" {
			return errInvalidCredential
		}
		now = time.Now().UTC()
		if err := clearExpiredTurns(tx, owner.ID, digest, now); err != nil || busy {
			return err
		}

		var candidate struct{ ID, Job string }
		result = tx.Raw(`SELECT q.id, q.job FROM desktop_turns AS q
			WHERE q.device_id = ? AND q.device_digest = ? AND q.kind = ? AND q.status = 'pending' AND q.expires_at > ?
			AND `+turnSessionScope+`
			AND NOT EXISTS (SELECT 1 FROM desktop_turns AS r WHERE r.device_id = q.device_id AND r.status = 'running')
			ORDER BY q.created_at, q.id LIMIT 1`, owner.ID, digest, kind, now, owner.TenantID, owner.UserID).Scan(&candidate)
		if result.Error != nil || candidate.ID == "" {
			return result.Error
		}
		if err := json.Unmarshal([]byte(candidate.Job), &job); err != nil || job.ID != candidate.ID {
			return errTurnStorage
		}
		now = time.Now().UTC()
		args := []any{now.Add(turnRunTTL), job.ID, now, owner.TenantID, owner.UserID}
		result = tx.Exec(`UPDATE desktop_turns AS q SET status = 'running', job = NULL, expires_at = ?
			WHERE q.id = ? AND q.status = 'pending' AND q.expires_at > ? AND `+turnSessionScope+` AND `+turnDeviceScope,
			append(args, eligibleTurnDeviceArgs(owner, digest, now)...)...)
		if result.RowsAffected == 0 {
			job = workspaceturn.Job{}
		}
		return result.Error
	})
	if err != nil {
		if errors.Is(err, errInvalidCredential) {
			return nil, err
		}
		return nil, errTurnStorage
	}
	if job.ID == "" {
		return nil, nil
	}
	return &job, nil
}

func clearExpiredTurns(tx *gorm.DB, deviceID, digest string, now time.Time) error {
	// 处理网页进程中止后遗留的中转数据。保留不含正文的状态，防止原任务再次领取。
	var ids []string
	result := tx.Raw(`UPDATE desktop_turns SET job = NULL,
		status = CASE WHEN status = 'pending' THEN 'unclaimed' ELSE 'cancelled' END
		WHERE device_id = ? AND ((status IN ('pending', 'running', 'finished') AND expires_at <= ?)
		OR (status IN ('pending', 'running') AND device_digest <> ?)) RETURNING id`, deviceID, now, digest).Scan(&ids)
	if result.Error != nil || len(ids) == 0 {
		return result.Error
	}
	return tx.Exec(`UPDATE desktop_turn_events SET payload = NULL WHERE turn_id IN ?`, ids).Error
}

func (s store) checkTurn(ctx context.Context, credential, id string) error {
	now := time.Now().UTC()
	var alive int
	result := s.turnDB(ctx).Raw(`SELECT CASE WHEN EXISTS (SELECT 1 FROM desktop_turns AS q WHERE q.id = ?
		AND q.device_id = d.id AND q.device_digest = d.credential_digest AND q.kind = d.execution_kind
		AND q.status = 'running' AND q.expires_at > ? AND EXISTS (SELECT 1 FROM sessions AS s JOIN messages AS msg ON msg.session_id = s.id
		WHERE s.id = q.session_id AND `+turnAssistant+` AND s.user_id = d.user_id AND s.tenant_id = d.tenant_id
		AND `+directTurnSession+`)) THEN 1 ELSE 0 END
		FROM desktop_devices AS d WHERE `+eligibleDevice, id, now,
		deviceCredentialDigest(credential), deviceLeaseCutoff(now), now.Add(-loginTokenGrace), connectRoles).Scan(&alive)
	if result.Error != nil {
		return errTurnStorage
	}
	if result.RowsAffected == 0 {
		return errInvalidCredential
	}
	if alive == 0 {
		return errTurnUnavailable
	}
	return nil
}

func encodeTurnUpdate(update workspaceturn.Update) (payload, digest string, terminal bool, err error) {
	if update.Sequence < 1 || update.Sequence > turnStepLimit || len(update.Content) > turnAnswerLimit {
		return "", "", false, errTurnPayload
	}
	switch update.Kind {
	case workspaceturn.KindToolCall, workspaceturn.KindToolResult, workspaceturn.KindToolError:
		if update.Sequence == turnStepLimit || len(update.Tool) == 0 || len(update.Tool) > 64 || len(update.CallID) == 0 || len(update.CallID) > 128 || len(update.Content) > 512 {
			return "", "", false, errTurnPayload
		}
	case workspaceturn.KindAnswer, workspaceturn.KindFailed:
		terminal = true
		if update.Tool != "" || update.CallID != "" || (update.Kind == workspaceturn.KindFailed && len(update.Content) > 512) {
			return "", "", false, errTurnPayload
		}
	default:
		return "", "", false, errTurnPayload
	}
	encoded, err := json.Marshal(update)
	if err != nil {
		return "", "", false, errTurnPayload
	}
	sum := sha256.Sum256(encoded)
	// 工具输出与执行端报错详情不进入网页对话，也不进入中转表。
	if update.Kind != workspaceturn.KindAnswer {
		update.Content = ""
		encoded, err = json.Marshal(update)
		if err != nil {
			return "", "", false, errTurnPayload
		}
	}
	return string(encoded), hex.EncodeToString(sum[:]), terminal, nil
}

func (s store) reportTurn(ctx context.Context, credential, id string, update workspaceturn.Update) error {
	payload, eventDigest, terminal, err := encodeTurnUpdate(update)
	if err != nil {
		return err
	}
	err = s.turnDB(ctx).Transaction(func(tx *gorm.DB) error {
		if tx.Dialector.Name() == "sqlite" {
			// 先取得 SQLite 写锁，避免两个设备请求同时升级读事务。
			if err := tx.Exec(`UPDATE desktop_devices SET last_sequence = last_sequence WHERE FALSE`).Error; err != nil {
				return err
			}
		}
		owner, err := lockDevice(tx, credential)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		credentialDigest := deviceCredentialDigest(credential)
		args := []any{id, owner.ID, credentialDigest, now, owner.TenantID, owner.UserID}
		var turn struct {
			Status       string
			LastSequence int
		}
		query := `SELECT q.status, q.last_sequence FROM desktop_turns AS q WHERE q.id = ? AND q.device_id = ?
			AND q.device_digest = ? AND q.expires_at > ? AND q.status IN ('running', 'finished', 'acknowledged') AND ` + turnSessionScope
		if tx.Dialector.Name() == "postgres" {
			query += ` FOR UPDATE OF q`
		}
		result := tx.Raw(query, args...).Scan(&turn)
		if result.Error != nil {
			return result.Error
		}
		if turn.Status == "" {
			return errTurnUnavailable
		}
		if update.Sequence <= turn.LastSequence {
			var previous string
			if err := tx.Raw(`SELECT digest FROM desktop_turn_events WHERE turn_id = ? AND sequence = ?`, id, update.Sequence).Scan(&previous).Error; err != nil {
				return err
			}
			if previous != eventDigest {
				return errTurnSequence
			}
			return nil
		}
		if turn.Status != "running" {
			return errTurnUnavailable
		}
		if update.Sequence != turn.LastSequence+1 {
			return errTurnSequence
		}
		status := "running"
		if terminal {
			status = "finished"
		}
		now = time.Now().UTC()
		args[3] = now
		updateArgs := append([]any{update.Sequence, status, terminal, now.Add(turnResultTTL)}, args...)
		result = tx.Exec(`UPDATE desktop_turns AS q SET last_sequence = ?, status = ?, expires_at = CASE WHEN ? THEN ? ELSE expires_at END
			WHERE q.id = ? AND q.device_id = ? AND q.device_digest = ? AND q.expires_at > ? AND `+turnSessionScope+` AND `+turnDeviceScope,
			append(updateArgs, eligibleTurnDeviceArgs(owner, credentialDigest, now)...)...)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errTurnUnavailable
		}
		return tx.Exec(`INSERT INTO desktop_turn_events (turn_id, sequence, digest, payload) VALUES (?, ?, ?, ?)`, id, update.Sequence, eventDigest, payload).Error
	})
	if err != nil && !errors.Is(err, errInvalidCredential) && !errors.Is(err, errTurnUnavailable) && !errors.Is(err, errTurnSequence) {
		return errTurnStorage
	}
	return err
}

// WaitTurn 只中转执行端的有序事件。只有确认原任务未被领取才返回 ErrExecutionUnclaimed。
func (h *Handler) WaitTurn(ctx context.Context, id string, emit func(workspaceturn.Update) error) error {
	owner, err := webOwner(ctx)
	if err != nil || !validTurnID(id) || emit == nil {
		return ErrExecutionInterrupted
	}
	defer h.CancelTurn(ctx, id)
	db := h.devices.turnDB(ctx)
	ticker := time.NewTicker(turnPollInterval)
	defer ticker.Stop()
	for sequence := 1; ; {
		if err := ctx.Err(); err != nil {
			return err
		}
		now := time.Now().UTC()
		var next struct {
			Status  string
			Expired bool
			Leased  bool
			Payload string
		}
		result := db.Raw(`SELECT q.status, q.expires_at <= ? AS expired, COALESCE(e.payload, '') AS payload,
			CASE WHEN d.credential_digest = q.device_digest AND `+activeDevice+` AND `+deviceLeaseCondition+`
			THEN TRUE ELSE FALSE END AS leased
			FROM desktop_turns AS q JOIN desktop_devices AS d ON d.id = q.device_id AND d.tenant_id = ? AND d.user_id = ?
			LEFT JOIN desktop_turn_events AS e ON e.turn_id = q.id AND e.sequence = ?
			WHERE q.id = ? AND `+turnSessionScope+` AND EXISTS (`+activeMemberQuery+` AND m.tenant_id = ? AND m.user_id = ? AND m.role IN ?)`,
			now, deviceLeaseCutoff(now), now.Add(-loginTokenGrace), owner.TenantID, owner.UserID, sequence,
			id, owner.TenantID, owner.UserID, owner.TenantID, owner.UserID, connectRoles).Scan(&next)
		if result.Error != nil || next.Status == "" || next.Status == "cancelled" || next.Status == "acknowledged" {
			return ErrExecutionInterrupted
		}
		if next.Status == "unclaimed" {
			return ErrExecutionUnclaimed
		}
		if next.Status == "running" && !next.Leased {
			return ErrExecutionInterrupted
		}
		if next.Expired {
			if next.Status != "pending" {
				return ErrExecutionInterrupted
			}
			// 与晚到的领取竞争，只有更新成功才能证明设备没有开始执行。
			result = db.Exec(`UPDATE desktop_turns AS q SET status = 'unclaimed', job = NULL
				WHERE q.id = ? AND q.status = 'pending' AND q.expires_at <= ? AND `+turnSessionScope+` AND `+turnDeviceOwner,
				id, now, owner.TenantID, owner.UserID, owner.TenantID, owner.UserID)
			if result.Error != nil {
				return ErrExecutionInterrupted
			}
			if result.RowsAffected != 0 {
				return ErrExecutionUnclaimed
			}
			continue
		}
		if next.Payload != "" {
			var update workspaceturn.Update
			if err := json.Unmarshal([]byte(next.Payload), &update); err != nil || update.Sequence != sequence {
				return ErrExecutionInterrupted
			}
			if err := emit(update); err != nil {
				return err
			}
			switch update.Kind {
			case workspaceturn.KindAnswer:
				return nil
			case workspaceturn.KindFailed:
				return ErrExecutionInterrupted
			}
			sequence++
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// CancelTurn 不重投任务。保留状态和事件摘要用于拒绝重放，清空中转的任务与事件正文。
func (h *Handler) CancelTurn(ctx context.Context, id string) {
	owner, err := webOwner(ctx)
	if err != nil || !validTurnID(id) {
		return
	}
	// 即使网页端已经断开，也尽力完成有时间上限的清理。
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_ = h.devices.turnDB(cleanup).Transaction(func(tx *gorm.DB) error {
		result := tx.Exec(`UPDATE desktop_turns AS q SET job = NULL,
			status = CASE WHEN q.status = 'finished' THEN 'acknowledged' ELSE 'cancelled' END
			WHERE q.id = ? AND q.status IN ('pending', 'running', 'finished') AND `+turnDeviceOwner,
			id, owner.TenantID, owner.UserID)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		return tx.Exec(`UPDATE desktop_turn_events SET payload = NULL WHERE turn_id = ?`, id).Error
	})
}
