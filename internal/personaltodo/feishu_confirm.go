package personaltodo

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
)

var ErrFeishuConfirmation = errors.New("todo confirmation is invalid or expired")
var ErrFeishuConfirmationBusy = errors.New("another todo change is awaiting confirmation")

type feishuConfirmation struct {
	code      string
	owner     string
	tool      string
	expiresAt time.Time
	apply     func(context.Context) error
}

type FeishuConfirmations struct {
	mu      sync.Mutex
	pending map[FeishuSender]feishuConfirmation
}

type feishuTurnKey struct{}

type feishuTurn struct {
	owner   string
	queue   *FeishuConfirmations
	preview func(context.Context, string, string) error
}

func WithFeishuTodoTurn(ctx context.Context, owner string, queue *FeishuConfirmations, preview func(context.Context, string, string) error) context.Context {
	return context.WithValue(ctx, feishuTurnKey{}, feishuTurn{owner: owner, queue: queue, preview: preview})
}

func FeishuTodoTurn(ctx context.Context) bool {
	turn, ok := ctx.Value(feishuTurnKey{}).(feishuTurn)
	return ok && turn.owner != "" && turn.queue != nil
}

func StageFeishuTodoChange(ctx context.Context, tool, summary string, apply func(context.Context) error) error {
	sender, linked := FeishuAccessFromContext(ctx)
	turn, ok := ctx.Value(feishuTurnKey{}).(feishuTurn)
	if !linked || !ok || turn.queue == nil || turn.owner == "" || turn.preview == nil || ctx.Err() != nil {
		return ErrForbidden
	}
	queue := turn.queue
	now := time.Now()
	queue.mu.Lock()
	for key, pending := range queue.pending {
		if !now.Before(pending.expiresAt) {
			delete(queue.pending, key)
		}
	}
	if _, exists := queue.pending[sender]; exists || len(queue.pending) >= 1000 {
		queue.mu.Unlock()
		return ErrFeishuConfirmationBusy
	}
	if queue.pending == nil {
		queue.pending = make(map[FeishuSender]feishuConfirmation)
	}
	code := uuid.NewString()
	queue.pending[sender] = feishuConfirmation{code: code, owner: turn.owner, tool: tool, expiresAt: now.Add(5 * time.Minute), apply: apply}
	queue.mu.Unlock()
	if err := turn.preview(ctx, code, summary); err != nil {
		_ = queue.Resolve(context.WithoutCancel(ctx), code, false, nil)
		return err
	}
	return nil
}

func (queue *FeishuConfirmations) Resolve(ctx context.Context, code string, apply bool, allowed func(string) bool) error {
	sender, linked := FeishuAccessFromContext(ctx)
	turn, ok := ctx.Value(feishuTurnKey{}).(feishuTurn)
	if !linked || !ok || turn.queue != queue || ctx.Err() != nil {
		return ErrFeishuConfirmation
	}
	queue.mu.Lock()
	pending, exists := queue.pending[sender]
	if !exists || pending.code != code || pending.owner != turn.owner || !time.Now().Before(pending.expiresAt) || (apply && !allowed(pending.tool)) {
		queue.mu.Unlock()
		return ErrFeishuConfirmation
	}
	delete(queue.pending, sender)
	queue.mu.Unlock()
	if !apply {
		return nil
	}
	return pending.apply(ctx)
}
