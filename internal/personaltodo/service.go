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

	"github.com/Tencent/WeKnora/internal/imaccount"
	"github.com/Tencent/WeKnora/internal/logger"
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
	ID                  string     `json:"id" gorm:"primaryKey"`
	TenantID            uint64     `json:"-"`
	OwnerUserID         string     `json:"-"`
	Title               string     `json:"title"`
	Notes               string     `json:"notes"`
	DueDate             string     `json:"due_date"`
	RemindAt            *time.Time `json:"remind_at"`
	RemindViaIM         bool       `json:"remind_via_im"`
	ReminderSentAt      *time.Time `json:"reminder_sent_at"`
	ReminderConfirmedAt *time.Time `json:"reminder_confirmed_at,omitempty" gorm:"-"`
	SourceURL           string     `json:"source_url"`
	Status              string     `json:"status"`
	Revision            int64      `json:"revision"`
	IdempotencyKey      *string    `json:"-"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

func (Todo) TableName() string { return "personal_todos" }

type Fields struct {
	Title       *string `json:"title,omitempty"`
	Notes       *string `json:"notes,omitempty"`
	DueDate     *string `json:"due_date,omitempty"`
	RemindAt    *string `json:"remind_at,omitempty"`
	RemindViaIM *bool   `json:"remind_via_im,omitempty"`
	SourceURL   *string `json:"source_url,omitempty"`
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

// owned 按账号限定待办查询；返回的空间 ID 只用于记录新待办的 IM 投递来源。
func (svc *Service) owned(ctx context.Context) (*gorm.DB, uint64, string, error) {
	tenantID, userID, err := imaccount.PersonalOwner(ctx)
	if err != nil {
		return nil, 0, "", ErrForbidden
	}
	return svc.db.WithContext(ctx).Model(&Todo{}).Where("owner_user_id = ?", userID), tenantID, userID, nil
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
		query = query.Where("status = ?", Pending)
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
	query, _, userID, err := svc.owned(ctx)
	if err != nil {
		return nil, err
	}
	todo, err := find(query, id)
	if err != nil || todo.ReminderSentAt == nil {
		return todo, err
	}
	todo.ReminderConfirmedAt, err = imaccount.ReminderConfirmedAt(
		svc.db.WithContext(ctx), 0, userID, "todo:"+todo.ID,
	)
	return todo, err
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
	todo := &Todo{
		ID:          uuid.NewString(),
		TenantID:    tenantID,
		OwnerUserID: userID,
		Status:      Pending,
		Revision:    1,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := applyFields(todo, input.Fields); err != nil {
		return nil, err
	}
	if todo.RemindAt == nil {
		todo.RemindViaIM = false
	}

	// 同一账号切换空间后重试，仍使用同一个幂等键。
	key := strings.TrimSpace(input.IdempotencyKey)
	if len(key) > 128 || strings.ContainsRune(key, 0) {
		return nil, InvalidInput("invalid idempotency key")
	}
	if key != "" {
		todo.IdempotencyKey = &key
	}

	result := svc.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "owner_user_id"}, {Name: "idempotency_key"}},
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
	reminderChanged := !sameTime(previous.RemindAt, todo.RemindAt)
	enablingIM := input.RemindViaIM != nil && *input.RemindViaIM && !previous.RemindViaIM
	if enablingIM && (todo.RemindAt == nil || (!reminderChanged && previous.ReminderSentAt != nil)) {
		return nil, InvalidInput("set a new reminder time before enabling IM delivery")
	}
	if todo.RemindAt == nil {
		todo.RemindViaIM = false
	}

	now := svc.now().UTC()
	updates := map[string]any{
		"title":         todo.Title,
		"notes":         todo.Notes,
		"due_date":      todo.DueDate,
		"remind_at":     todo.RemindAt,
		"remind_via_im": todo.RemindViaIM,
		"source_url":    todo.SourceURL,
		"status":        todo.Status,
		"revision":      gorm.Expr("revision + 1"),
		"updated_at":    now,
	}
	if reminderChanged {
		updates["reminder_sent_at"] = nil
		todo.ReminderSentAt = nil
	}

	if err := query.Transaction(func(tx *gorm.DB) error {
		write := tx.Session(&gorm.Session{}).Where("id = ? AND revision = ?", id, input.Revision)
		if enablingIM && !reminderChanged {
			// 提醒调度不递增待办版本，仍需检查它是否已在读取后触发。
			write = write.Where("reminder_sent_at IS NULL")
		}
		result := write.Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrConflict
		}
		if reminderChanged || (previous.RemindViaIM && !todo.RemindViaIM) {
			return cancelReminderPush(tx.Session(&gorm.Session{NewDB: true}), todo.OwnerUserID, todo.ID)
		}
		if todo.RemindAt != nil && (previous.Title != todo.Title || previous.Notes != todo.Notes) {
			return imaccount.RefreshReminderPush(tx.Session(&gorm.Session{NewDB: true}),
				todo.OwnerUserID, "todo:"+todo.ID, todo.Title, reminderDetails(*todo))
		}
		return nil
	}); err != nil {
		return nil, err
	}
	todo.UpdatedAt = now
	todo.Revision++
	return todo, nil
}

func (svc *Service) Delete(ctx context.Context, id string, revision int64) error {
	query, _, userID, err := svc.owned(ctx)
	if err != nil {
		return err
	}
	if revision < 1 {
		return InvalidInput("revision must be positive")
	}
	if _, err := uuid.Parse(id); err != nil {
		return ErrNotFound
	}

	return query.Transaction(func(tx *gorm.DB) error {
		result := tx.Session(&gorm.Session{}).Where("id = ? AND revision = ?", id, revision).Delete(&Todo{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 1 {
			return cancelReminderPush(tx.Session(&gorm.Session{NewDB: true}), userID, id)
		}
		if _, err := find(tx, id); err != nil {
			return err
		}
		return ErrConflict
	})
}

func cancelReminderPush(tx *gorm.DB, owner, id string) error {
	return imaccount.CancelPush(tx, owner, "todo:"+id)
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
	if fields.RemindViaIM != nil {
		todo.RemindViaIM = *fields.RemindViaIM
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

// StartReminderWorker 立即扫描一次到期事项，随后定期扫描；退出时关闭返回的通道。
func (svc *Service) StartReminderWorker(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for ctx.Err() == nil {
			if err := svc.DeliverReminders(ctx); err != nil && ctx.Err() == nil {
				logger.Warnf(ctx, "Deliver personal todo reminders: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return done
}

// DeliverReminders 在同一事务中领取到期提醒并写入通知，避免多实例重复投递。
func (svc *Service) DeliverReminders(ctx context.Context) error {
	now := svc.now().UTC()
	var due []Todo
	const activeOwner = `EXISTS (SELECT 1 FROM users AS u WHERE u.id = personal_todos.owner_user_id
		AND u.is_active = TRUE AND u.deleted_at IS NULL)`
	query := svc.db.WithContext(ctx).Model(&Todo{}).
		Where("status = ? AND reminder_sent_at IS NULL AND remind_at <= ?", Pending, now).
		Where(activeOwner)
	if err := query.Order("remind_at, id").Limit(100).Find(&due).Error; err != nil {
		return fmt.Errorf("list due todo reminders: %w", err)
	}

	var failures []error
	for _, todo := range due {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		err := svc.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			claim := tx.Model(&Todo{}).
				Where("id = ? AND revision = ?", todo.ID, todo.Revision).
				Where("status = ? AND reminder_sent_at IS NULL", Pending).
				Where(activeOwner).
				UpdateColumn("reminder_sent_at", now)
			if claim.Error != nil || claim.RowsAffected == 0 {
				return claim.Error
			}

			if err := tx.Create(&types.Notification{
				TenantID:   todo.TenantID,
				UserID:     todo.OwnerUserID,
				Kind:       ReminderKind,
				Title:      todo.Title,
				SourceType: "todo",
				SourceID:   todo.ID,
				Link:       "/platform/todos?todoId=" + todo.ID,
				CreatedAt:  now,
			}).Error; err != nil {
				return fmt.Errorf("create todo reminder notification: %w", err)
			}
			preference, err := reminderPreference(tx, todo.OwnerUserID, true)
			if errors.Is(err, ErrForbidden) {
				return nil
			}
			if err != nil {
				return err
			}
			tenantID := todo.TenantID
			if preference == nil {
				// 兼容旧客户端已单独勾选的提醒；账号偏好一旦保存，优先使用账号设置。
				if !todo.RemindViaIM || tenantID == 0 {
					return nil
				}
			} else if !*preference {
				return nil
			} else {
				tenantID, err = imaccount.ReminderTenant(tx, todo.OwnerUserID, tenantID)
				if err != nil || tenantID == 0 {
					return err
				}
			}

			return imaccount.EnqueuePush(tx, imaccount.PushRequest{
				TenantID:            tenantID,
				OwnerUserID:         todo.OwnerUserID,
				SourceKey:           "todo:" + todo.ID,
				Content:             todo.Title,
				RequireConfirmation: true,
				ReminderDetails:     reminderDetails(todo),
			}, now)
		})
		if err != nil {
			failures = append(failures, fmt.Errorf("todo %s reminder: %w", todo.ID, err))
		}
	}
	return errors.Join(failures...)
}

func reminderDetails(todo Todo) string {
	details := "提醒时间（UTC）：" + todo.RemindAt.UTC().Format("2006-01-02 15:04")
	if todo.DueDate != "" {
		details = "截止日期：" + todo.DueDate + "\n" + details
	}
	if notes := strings.TrimSpace(todo.Notes); notes != "" {
		const maxCardNotesBytes = 3800
		if len(notes) > maxCardNotesBytes {
			end := maxCardNotesBytes
			for !utf8.RuneStart(notes[end]) {
				end--
			}
			notes = notes[:end] + "…\n（完整备注见待办详情）"
		}
		details += "\n备注：" + notes
	}
	return details
}
