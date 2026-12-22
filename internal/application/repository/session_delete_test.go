package repository

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestDeleteCommittedSessionsExactOwnerAndVersion(t *testing.T) {
	allocationBackends(t, func(t *testing.T, _ *sandboxAllocationRepository, db *gorm.DB) {
		repo := &sessionRepository{db: db}
		ctx := context.Background()
		owned, empty, legacy := uuid.NewString(), uuid.NewString(), uuid.NewString()
		other, moved, unowned := uuid.NewString(), uuid.NewString(), uuid.NewString()
		rows := []*types.Session{
			{
				ID:              owned,
				TenantID:        7,
				UserID:          "u-1",
				Version:         8,
				Kind:            types.SessionKindAssistant,
				OwnerAuthSource: types.AuthSourceWeb,
				Description:     "current",
			},
			{ID: empty, TenantID: 7},
			{ID: legacy, TenantID: 7},
			{ID: other, TenantID: 8, UserID: "u-1"},
			{ID: moved, TenantID: 7, UserID: "u-2"},
			{ID: unowned, TenantID: 7},
		}
		require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(&rows).Error)
		require.NoError(t, db.Model(&types.Session{}).
			Where("id = ?", legacy).
			UpdateColumn("user_id", nil).Error)

		ids := map[string][]string{
			"u-1": {owned, owned, unowned, moved, other, uuid.NewString()},
			"":    {empty, legacy, owned, moved},
		}
		deleted, err := repo.DeleteCommittedSessions(ctx, 7, ids)
		require.NoError(t, err)
		require.Len(t, deleted, 3)
		byID := make(map[string]*types.Session)
		for _, row := range deleted {
			byID[row.ID] = row
			require.True(t, row.DeletedAt.Valid)
			require.Equal(t, uint64(7), row.TenantID)
			var stored types.Session
			require.NoError(t, db.Unscoped().Where("id = ?", row.ID).Take(&stored).Error)
			require.True(t, stored.DeletedAt.Valid)
			require.Equal(t, row.Version, stored.Version)
		}
		for _, id := range []string{empty, legacy} {
			require.Contains(t, byID, id)
			require.Empty(t, byID[id].UserID)
			require.Equal(t, int64(2), byID[id].Version)
		}
		require.Contains(t, byID, owned)
		require.Equal(t, "u-1", byID[owned].UserID)
		require.Equal(t, types.SessionKindAssistant, byID[owned].Kind)
		require.Equal(t, types.AuthSourceWeb, byID[owned].OwnerAuthSource)
		require.Equal(t, "current", byID[owned].Description)
		require.Equal(t, int64(9), byID[owned].Version)

		deleted, err = repo.DeleteCommittedSessions(ctx, 7, ids)
		require.NoError(t, err)
		require.Empty(t, deleted)
		var untouched int64
		require.NoError(t, db.Model(&types.Session{}).
			Where("id IN ? AND version = 1", []string{other, moved, unowned}).
			Count(&untouched).Error)
		require.Equal(t, int64(3), untouched)
	})
}

func TestDeleteCommittedSessionsAcrossBatches(t *testing.T) {
	_, db := newAllocationRepo(t)
	repo := &sessionRepository{db: db}
	rows := make([]types.Session, 1001)
	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = fmt.Sprintf("s-%04d", i)
		rows[i] = types.Session{ID: ids[i], TenantID: 7, UserID: "u-1"}
	}
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).CreateInBatches(&rows, 30).Error)
	// 最后一批失败时，前面已执行的批次也不能返回或提交。
	require.NoError(t, db.Exec(`CREATE TRIGGER reject_last BEFORE UPDATE OF deleted_at ON sessions
		WHEN OLD.id = 's-1000' BEGIN SELECT RAISE(ABORT, 'last batch failed'); END`).Error)
	byOwner := map[string][]string{"u-1": ids}
	deleted, err := repo.DeleteCommittedSessions(context.Background(), 7, byOwner)
	require.ErrorContains(t, err, "last batch failed")
	require.Nil(t, deleted)
	var live int64
	require.NoError(t, db.Model(&types.Session{}).Where("version = 1").Count(&live).Error)
	require.Equal(t, int64(len(rows)), live)

	require.NoError(t, db.Exec("DROP TRIGGER reject_last").Error)
	deleted, err = repo.DeleteCommittedSessions(context.Background(), 7, byOwner)
	require.NoError(t, err)
	require.Len(t, deleted, len(rows))
}
