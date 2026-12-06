package personaltodo

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/imaccount"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Preferences struct {
	ReceiveIMReminders bool `json:"receive_im_reminders"`
}

func (svc *Service) GetPreferences(ctx context.Context) (Preferences, error) {
	_, _, owner, err := svc.owned(ctx)
	if err != nil {
		return Preferences{}, err
	}
	stored, err := reminderPreference(svc.db.WithContext(ctx), owner, false)
	return Preferences{ReceiveIMReminders: stored != nil && *stored}, err
}

func (svc *Service) SetPreferences(ctx context.Context, preferences Preferences) (Preferences, error) {
	_, _, owner, err := svc.owned(ctx)
	if err != nil || types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb {
		return Preferences{}, ErrForbidden
	}
	value := "false"
	if preferences.ReceiveIMReminders {
		value = "true"
	}
	err = svc.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		expr := gorm.Expr("json_set(COALESCE(preferences, '{}'), '$.receive_im_todo_reminders', json(?))", value)
		if tx.Dialector.Name() == "postgres" {
			expr = gorm.Expr("jsonb_set(COALESCE(preferences, '{}'::jsonb), '{receive_im_todo_reminders}', CAST(? AS jsonb))", value)
		}
		result := tx.Model(&types.User{}).Where("id = ? AND is_active = TRUE", owner).UpdateColumn("preferences", expr)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrForbidden
		}
		if !preferences.ReceiveIMReminders {
			return imaccount.CancelPendingTodoPushes(tx, owner)
		}
		return nil
	})
	return preferences, err
}

func reminderPreference(db *gorm.DB, owner string, forDelivery bool) (*bool, error) {
	query := db.Model(&types.User{}).Select("preferences").Where("id = ? AND is_active = TRUE", owner)
	if forDelivery && db.Dialector.Name() == "postgres" {
		query = query.Clauses(clause.Locking{Strength: "SHARE"})
	}
	var user types.User
	if err := query.Take(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrForbidden
		}
		return nil, err
	}
	return user.Preferences.ReceiveIMTodoReminders, nil
}
