package imaccount

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
)

var ErrConfirmation = errors.New("confirmation is invalid or expired")
var ErrConfirmationBusy = errors.New("another change is awaiting confirmation")

type confirmation struct {
	code      string
	owner     string
	scope     string
	tool      string
	expiresAt time.Time
	apply     func(context.Context) error
}

type Confirmations struct {
	mu      sync.Mutex
	pending map[Sender]confirmation
}

type confirmationKey struct{}

type confirmationTurn struct {
	queue   *Confirmations
	scope   string
	preview func(context.Context, string, string) error
}

func WithConfirmations(ctx context.Context, queue *Confirmations, scope string, preview func(context.Context, string, string) error) context.Context {
	return context.WithValue(ctx, confirmationKey{}, confirmationTurn{queue: queue, scope: scope, preview: preview})
}

func CanConfirm(ctx context.Context) bool {
	turn, ok := ctx.Value(confirmationKey{}).(confirmationTurn)
	return ok && turn.queue != nil && turn.scope != "" && turn.preview != nil && HasLinkedAccount(ctx)
}

func StageChange(ctx context.Context, tool, summary string, apply func(context.Context) error) error {
	account, linked := accountFromContext(ctx)
	turn, ok := ctx.Value(confirmationKey{}).(confirmationTurn)
	if !linked || !ok || turn.queue == nil || turn.scope == "" || turn.preview == nil || ctx.Err() != nil {
		return ErrForbidden
	}
	if _, _, err := PersonalOwner(ctx); err != nil {
		return err
	}
	queue := turn.queue
	now := time.Now()
	queue.mu.Lock()
	for key, pending := range queue.pending {
		if !now.Before(pending.expiresAt) {
			delete(queue.pending, key)
		}
	}
	if _, exists := queue.pending[account.sender]; exists || len(queue.pending) >= 1000 {
		queue.mu.Unlock()
		return ErrConfirmationBusy
	}
	if queue.pending == nil {
		queue.pending = make(map[Sender]confirmation)
	}
	code := uuid.NewString()
	queue.pending[account.sender] = confirmation{code: code, owner: account.userID, scope: turn.scope, tool: tool, expiresAt: now.Add(5 * time.Minute), apply: apply}
	queue.mu.Unlock()
	if err := turn.preview(ctx, code, summary); err != nil {
		_ = queue.Resolve(context.WithoutCancel(ctx), code, false, nil)
		return err
	}
	return nil
}

func (queue *Confirmations) Resolve(ctx context.Context, code string, apply bool, allowed func(string) bool) error {
	account, linked := accountFromContext(ctx)
	turn, ok := ctx.Value(confirmationKey{}).(confirmationTurn)
	if !linked || !ok || turn.queue != queue || ctx.Err() != nil {
		return ErrConfirmation
	}
	queue.mu.Lock()
	pending, exists := queue.pending[account.sender]
	if !exists || pending.code != code || pending.owner != account.userID || !time.Now().Before(pending.expiresAt) {
		queue.mu.Unlock()
		return ErrConfirmation
	}
	delete(queue.pending, account.sender)
	queue.mu.Unlock()
	if !apply {
		return nil
	}
	if pending.scope != turn.scope || allowed == nil || !allowed(pending.tool) {
		return ErrConfirmation
	}
	if _, _, err := PersonalOwner(ctx); err != nil {
		return err
	}
	return pending.apply(ctx)
}
