package personaltodo

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	Pending      = "pending"
	Completed    = "completed"
	ReminderKind = "todo.reminder"
)

var (
	ErrForbidden = errors.New("personal todos require a signed-in WeKnora user")
	ErrNotFound  = errors.New("todo not found")
	ErrConflict  = errors.New("todo changed; reload it and try again")
)

type InvalidInput string

func (err InvalidInput) Error() string { return string(err) }

type Todo struct {
	ID             string     `json:"id" gorm:"primaryKey"`
	TenantID       uint64     `json:"-"`
	OwnerUserID    string     `json:"-"`
	Title          string     `json:"title"`
	Notes          string     `json:"notes"`
	DueDate        string     `json:"due_date"`
	RemindAt       *time.Time `json:"remind_at"`
	ReminderSentAt *time.Time `json:"-"`
	SourceURL      string     `json:"source_url"`
	Status         string     `json:"status"`
	Revision       int64      `json:"revision"`
	IdempotencyKey *string    `json:"-"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

func (Todo) TableName() string { return "personal_todos" }

type Fields struct {
	Title     *string `json:"title,omitempty"`
	Notes     *string `json:"notes,omitempty"`
	DueDate   *string `json:"due_date,omitempty"`
	RemindAt  *string `json:"remind_at,omitempty"`
	SourceURL *string `json:"source_url,omitempty"`
}

type CreateInput struct {
	Fields
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

type UpdateInput struct {
	Fields
	Status   *string `json:"status,omitempty"`
	Revision int64   `json:"revision"`
}

type ListFilter struct {
	View, Timezone string
	Limit, Offset  int
}

type Service struct {
	db  *gorm.DB
	now func() time.Time
}

func NewService(db *gorm.DB) *Service {
	return &Service{db: db, now: time.Now}
}

func (svc *Service) owned(ctx context.Context) (*gorm.DB, uint64, string, error) {
	if sender, ok := FeishuAccessFromContext(ctx); ok {
		turn, allowed := ctx.Value(feishuTurnKey{}).(feishuTurn)
		if !allowed || !FeishuTodoTurn(ctx) || types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceIM || types.ActingViaFromContext(ctx) != "" {
			return nil, 0, "", ErrForbidden
		}
		owner, err := svc.LookupFeishuOwner(ctx, sender)
		if err != nil || owner != turn.owner {
			return nil, 0, "", ErrForbidden
		}
		return svc.db.WithContext(ctx).Model(&Todo{}).Where("tenant_id = ? AND owner_user_id = ?", sender.TenantID, owner), sender.TenantID, owner, nil
	}
	principal, ok := types.PrincipalFromContext(ctx)
	caller := types.CallerFromContext(ctx)
	if !ok || caller.TenantID == 0 || caller.UserID == "" ||
		principal.Type != types.PrincipalWebUser || principal.ID != caller.UserID || principal.ActingVia != "" ||
		types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb {
		return nil, 0, "", ErrForbidden
	}
	return svc.db.WithContext(ctx).Model(&Todo{}).Where("tenant_id = ? AND owner_user_id = ?", caller.TenantID, caller.UserID), caller.TenantID, caller.UserID, nil
}

func (svc *Service) List(ctx context.Context, filter ListFilter) ([]Todo, error) {
	query, _, _, err := svc.owned(ctx)
	if err != nil {
		return nil, err
	}
	location := time.UTC
	if filter.Timezone != "" {
		location, err = time.LoadLocation(filter.Timezone)
		if err != nil || filter.Timezone == "Local" {
			return nil, InvalidInput("timezone must be an IANA time zone")
		}
	}
	today := svc.now().In(location).Format(time.DateOnly)
	switch filter.View {
	case "", "all":
	case "inbox":
		query = query.Where("status = ? AND due_date = ''", Pending)
	case "today":
		query = query.Where("status = ? AND due_date <> '' AND due_date <= ?", Pending, today).Order("due_date ASC")
	case "upcoming":
		query = query.Where("status = ? AND due_date > ?", Pending, today).Order("due_date ASC")
	case "completed":
		query = query.Where("status = ?", Completed).Order("updated_at DESC")
	default:
		return nil, InvalidInput("invalid todo view")
	}
	if filter.Limit == 0 {
		filter.Limit = 50
	}
	if filter.Limit < 0 || filter.Limit > 100 || filter.Offset < 0 {
		return nil, InvalidInput("invalid todo pagination")
	}
	items := []Todo{}
	err = query.Order("created_at DESC, id DESC").Limit(filter.Limit).Offset(filter.Offset).Find(&items).Error
	return items, err
}

func (svc *Service) Get(ctx context.Context, id string) (*Todo, error) {
	query, _, _, err := svc.owned(ctx)
	if err != nil {
		return nil, err
	}
	return find(query, id)
}

func find(query *gorm.DB, id string) (*Todo, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, ErrNotFound
	}
	var todo Todo
	if err := query.Where("id = ?", id).Take(&todo).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &todo, nil
}

func (svc *Service) Create(ctx context.Context, input CreateInput) (*Todo, error) {
	query, tenantID, userID, err := svc.owned(ctx)
	if err != nil {
		return nil, err
	}
	now := svc.now().UTC()
	todo := &Todo{ID: uuid.NewString(), TenantID: tenantID, OwnerUserID: userID, Status: Pending, Revision: 1,
		CreatedAt: now, UpdatedAt: now}
	if err := applyFields(todo, input.Fields); err != nil {
		return nil, err
	}
	key := strings.TrimSpace(input.IdempotencyKey)
	if len(key) > 128 || strings.ContainsRune(key, 0) {
		return nil, InvalidInput("invalid idempotency key")
	}
	if key != "" {
		todo.IdempotencyKey = &key
	}
	result := svc.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "owner_user_id"}, {Name: "idempotency_key"}},
		DoNothing: true,
	}).Create(todo)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		todo = new(Todo)
		if err := query.Where("idempotency_key = ?", key).Take(todo).Error; err != nil {
			return nil, err
		}
	}
	return todo, nil
}

func (svc *Service) Update(ctx context.Context, id string, input UpdateInput) (*Todo, error) {
	query, _, _, err := svc.owned(ctx)
	if err != nil {
		return nil, err
	}
	if input.Revision < 1 {
		return nil, InvalidInput("revision must be positive")
	}
	todo, err := find(query.Session(&gorm.Session{}), id)
	if err != nil {
		return nil, err
	}
	if input.Revision != todo.Revision {
		return nil, ErrConflict
	}
	previous := *todo
	if err := applyFields(todo, input.Fields); err != nil {
		return nil, err
	}
	if input.Status != nil {
		todo.Status = *input.Status
		if todo.Status != Pending && todo.Status != Completed {
			return nil, InvalidInput("invalid todo status")
		}
	}
	if todo.Status == Completed || (previous.DueDate != todo.DueDate && sameTime(previous.RemindAt, todo.RemindAt)) {
		todo.RemindAt = nil
	}
	updates := map[string]any{
		"title": todo.Title, "notes": todo.Notes, "due_date": todo.DueDate, "remind_at": todo.RemindAt,
		"source_url": todo.SourceURL, "status": todo.Status, "revision": gorm.Expr("revision + 1"),
	}
	now := svc.now().UTC()
	updates["updated_at"] = now
	if !sameTime(previous.RemindAt, todo.RemindAt) {
		updates["reminder_sent_at"] = nil
	}
	result := query.Where("id = ? AND revision = ?", id, input.Revision).Updates(updates)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != 1 {
		return nil, ErrConflict
	}
	todo.UpdatedAt = now
	todo.Revision++
	return todo, nil
}

func (svc *Service) Delete(ctx context.Context, id string, revision int64) error {
	query, _, _, err := svc.owned(ctx)
	if err != nil {
		return err
	}
	if revision < 1 {
		return InvalidInput("revision must be positive")
	}
	if _, err := uuid.Parse(id); err != nil {
		return ErrNotFound
	}
	result := query.Session(&gorm.Session{}).Where("id = ? AND revision = ?", id, revision).Delete(&Todo{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}
	if _, err := find(query, id); err != nil {
		return err
	}
	return ErrConflict
}

func sameTime(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == right
	}
	return left.Equal(*right)
}

func applyFields(todo *Todo, fields Fields) error {
	if fields.Title != nil {
		todo.Title = strings.TrimSpace(*fields.Title)
	}
	if todo.Title == "" || utf8.RuneCountInString(todo.Title) > 250 || strings.ContainsRune(todo.Title, 0) {
		return InvalidInput("title must contain 1 to 250 characters")
	}
	if fields.Notes != nil {
		if utf8.RuneCountInString(*fields.Notes) > 8000 || strings.ContainsRune(*fields.Notes, 0) {
			return InvalidInput("notes must contain at most 8000 characters")
		}
		todo.Notes = *fields.Notes
	}
	if fields.DueDate != nil {
		due := *fields.DueDate
		if due != "" {
			if parsed, err := time.Parse(time.DateOnly, due); err != nil || parsed.Year() < 1 {
				return InvalidInput("due date must use YYYY-MM-DD")
			}
		}
		todo.DueDate = due
	}
	if fields.RemindAt != nil {
		todo.RemindAt = nil
		if *fields.RemindAt != "" {
			parsed, err := time.Parse(time.RFC3339, *fields.RemindAt)
			utc := parsed.UTC().Truncate(time.Millisecond)
			if err != nil || utc.Year() < 1000 || utc.Year() > 9999 {
				return InvalidInput("reminder must be an RFC3339 time")
			}
			todo.RemindAt = &utc
		}
	}
	if fields.SourceURL != nil {
		source := strings.TrimSpace(*fields.SourceURL)
		if source != "" {
			parsed, err := url.Parse(source)
			if err != nil || len(source) > 2048 || parsed.User != nil || strings.ContainsAny(source, "\\\x00\r\n\t") ||
				!((parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Hostname() != "" ||
					parsed.Scheme == "" && parsed.Host == "" && strings.HasPrefix(parsed.Path, "/platform/") && strings.HasPrefix(source, "/platform/")) {
				return InvalidInput("source must be an HTTP(S) URL or a /platform/ link")
			}
		}
		todo.SourceURL = source
	}
	return nil
}

func (svc *Service) DeliverReminders(ctx context.Context) error {
	now := svc.now().UTC()
	var due []Todo
	const activeMember = `EXISTS (SELECT 1 FROM tenant_members AS m WHERE m.tenant_id = personal_todos.tenant_id
		AND m.user_id = personal_todos.owner_user_id AND m.status = ? AND m.deleted_at IS NULL)`
	query := svc.db.WithContext(ctx).Model(&Todo{}).
		Where("status = ? AND reminder_sent_at IS NULL AND remind_at <= ?", Pending, now).
		Where(activeMember, types.TenantMemberStatusActive)
	if err := query.Order("remind_at, id").Limit(100).Find(&due).Error; err != nil {
		return err
	}
	var failures []error
	for _, todo := range due {
		err := svc.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			claim := tx.Model(&Todo{}).Where("id = ? AND revision = ? AND status = ? AND reminder_sent_at IS NULL", todo.ID, todo.Revision, Pending).
				Where(activeMember, types.TenantMemberStatusActive).
				UpdateColumn("reminder_sent_at", now)
			if claim.Error != nil || claim.RowsAffected == 0 {
				return claim.Error
			}
			return tx.Create(&types.Notification{
				TenantID: todo.TenantID, UserID: todo.OwnerUserID, Kind: ReminderKind,
				Title: todo.Title, SourceType: "todo", SourceID: todo.ID, Link: "/platform/todos?todoId=" + todo.ID, CreatedAt: now,
			}).Error
		})
		if err != nil {
			failures = append(failures, fmt.Errorf("todo %s reminder: %w", todo.ID, err))
		}
	}
	return errors.Join(failures...)
}
