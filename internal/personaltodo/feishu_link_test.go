//go:build cgo

package personaltodo

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func setupFeishuPairing(t *testing.T) (*Service, *gorm.DB, *time.Time) {
	t.Helper()
	svc, db, now := setupTodos(t)
	up, err := os.ReadFile("../../migrations/sqlite/000055_personal_todo_feishu.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(up)).Error)
	for _, account := range []struct {
		tenant uint64
		user   string
	}{{7, "alice"}, {7, "bob"}, {8, "alice"}} {
		require.NoError(t, db.Create(&types.TenantMember{
			TenantID: account.tenant, UserID: account.user, Status: types.TenantMemberStatusActive,
		}).Error)
	}
	t.Cleanup(func() {
		down, err := os.ReadFile("../../migrations/sqlite/000055_personal_todo_feishu.down.sql")
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(down)).Error)
	})
	return svc, db, now
}

func TestFeishuPairingAuthorizationAndExpiry(t *testing.T) {
	svc, db, now := setupFeishuPairing(t)
	alice := todoContext(7, "alice")
	sender := FeishuSender{TenantID: 7, ChannelID: "channel-a", SenderID: "ou_alice"}
	viaFeishu := svc.WithFeishuAccess(alice, sender)
	value, ok := FeishuAccessFromContext(viaFeishu)
	require.True(t, ok)
	require.Equal(t, sender, value)
	_, ok = FeishuAccessFromContext(alice)
	require.False(t, ok)
	for _, forbidden := range []context.Context{
		context.Background(),
		types.WithPrincipal(alice, types.Principal{Type: types.PrincipalIMUser, ID: "alice"}),
		types.WithPrincipal(alice, types.Principal{Type: types.PrincipalWebUser, ID: "alice", ActingVia: "automation:1"}),
		viaFeishu,
	} {
		_, err := svc.IssueFeishuPairingCode(forbidden)
		require.ErrorIs(t, err, ErrForbidden)
		require.ErrorIs(t, svc.RevokeFeishuLinks(forbidden), ErrForbidden)
	}
	_, err := svc.IssueFeishuPairingCode(todoContext(7, "not-a-member"))
	require.ErrorIs(t, err, ErrForbidden)
	first, err := svc.IssueFeishuPairingCode(alice)
	require.NoError(t, err)
	require.Equal(t, now.Add(10*time.Minute), first.ExpiresAt)
	var stored feishuPairing
	require.NoError(t, db.Take(&stored).Error)
	require.Equal(t, feishuCodeHash(first.Code), stored.CodeHash)
	require.NotEqual(t, first.Code, stored.CodeHash)
	second, err := svc.IssueFeishuPairingCode(alice)
	require.NoError(t, err)
	require.NotEqual(t, first.Code, second.Code)
	require.ErrorIs(t, svc.ConsumeFeishuPairingCode(alice, sender, first.Code), ErrFeishuInvalidPairingCode)
	*now = second.ExpiresAt
	require.ErrorIs(t, svc.ConsumeFeishuPairingCode(alice, sender, second.Code), ErrFeishuInvalidPairingCode)
}

func TestFeishuPairingScopeOwnershipMembershipAndRevocation(t *testing.T) {
	svc, db, _ := setupFeishuPairing(t)
	ctx := context.Background()
	alice := todoContext(7, "alice")
	aliceOtherWorkspace := todoContext(8, "alice")
	bob := todoContext(7, "bob")
	sender := FeishuSender{TenantID: 7, ChannelID: "channel-a", SenderID: "ou_sender"}
	otherWorkspace := sender
	otherWorkspace.TenantID = 8
	otherChannel := sender
	otherChannel.ChannelID = "channel-b"
	otherSender := sender
	otherSender.SenderID = "ou_other"
	code, err := svc.IssueFeishuPairingCode(alice)
	require.NoError(t, err)
	require.ErrorIs(t, svc.ConsumeFeishuPairingCode(ctx, otherWorkspace, code.Code), ErrFeishuInvalidPairingCode)
	require.ErrorIs(t, svc.ConsumeFeishuPairingCode(ctx, FeishuSender{TenantID: 7, ChannelID: "*", SenderID: sender.SenderID}, code.Code), ErrFeishuInvalidPairingCode)
	require.NoError(t, svc.ConsumeFeishuPairingCode(ctx, sender, code.Code))
	require.ErrorIs(t, svc.ConsumeFeishuPairingCode(ctx, sender, code.Code), ErrFeishuInvalidPairingCode)
	for _, unmatched := range []FeishuSender{otherWorkspace, otherChannel, otherSender} {
		_, err := svc.LookupFeishuOwner(ctx, unmatched)
		require.ErrorIs(t, err, ErrFeishuNotLinked)
	}
	owner, err := svc.LookupFeishuOwner(ctx, sender)
	require.NoError(t, err)
	require.Equal(t, "alice", owner)
	replayOwner, err := svc.IssueFeishuPairingCode(alice)
	require.NoError(t, err)
	require.NoError(t, svc.ConsumeFeishuPairingCode(ctx, sender, replayOwner.Code))

	otherCode, err := svc.IssueFeishuPairingCode(aliceOtherWorkspace)
	require.NoError(t, err)
	require.NoError(t, svc.ConsumeFeishuPairingCode(ctx, otherWorkspace, otherCode.Code))
	pending, err := svc.IssueFeishuPairingCode(alice)
	require.NoError(t, err)
	require.NoError(t, db.Where("tenant_id = ? AND user_id = ?", 7, "alice").Delete(&types.TenantMember{}).Error)
	_, err = svc.LookupFeishuOwner(ctx, sender)
	require.ErrorIs(t, err, ErrFeishuNotLinked)
	require.ErrorIs(t, svc.ConsumeFeishuPairingCode(ctx, otherChannel, pending.Code), ErrFeishuInvalidPairingCode)
	bobCode, err := svc.IssueFeishuPairingCode(bob)
	require.NoError(t, err)
	require.ErrorIs(t, svc.ConsumeFeishuPairingCode(ctx, sender, bobCode.Code), ErrFeishuAlreadyLinked)
	require.NoError(t, svc.RevokeFeishuLinks(bob))
	require.ErrorIs(t, svc.ConsumeFeishuPairingCode(ctx, sender, bobCode.Code), ErrFeishuInvalidPairingCode)
	bobCode, err = svc.IssueFeishuPairingCode(bob)
	require.NoError(t, err)
	require.ErrorIs(t, svc.ConsumeFeishuPairingCode(ctx, sender, bobCode.Code), ErrFeishuAlreadyLinked)

	require.NoError(t, svc.RevokeFeishuLinks(alice))
	require.NoError(t, db.Unscoped().Model(&types.TenantMember{}).Where("tenant_id = ? AND user_id = ?", 7, "alice").Update("deleted_at", nil).Error)
	require.ErrorIs(t, svc.ConsumeFeishuPairingCode(ctx, otherChannel, pending.Code), ErrFeishuInvalidPairingCode)
	bobCode, err = svc.IssueFeishuPairingCode(bob)
	require.NoError(t, err)
	require.NoError(t, svc.ConsumeFeishuPairingCode(ctx, sender, bobCode.Code))
	owner, err = svc.LookupFeishuOwner(ctx, sender)
	require.NoError(t, err)
	require.Equal(t, "bob", owner)
	owner, err = svc.LookupFeishuOwner(ctx, otherWorkspace)
	require.NoError(t, err)
	require.Equal(t, "alice", owner)
}

func TestFeishuPairingConcurrentConsume(t *testing.T) {
	svc, _, _ := setupFeishuPairing(t)
	testFeishuPairingConcurrentConsume(t, svc)
}

func TestFeishuPairingPostgresConcurrentConsume(t *testing.T) {
	dsn := os.Getenv("WEKNORA_FEISHU_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_FEISHU_TEST_POSTGRES_DSN to run the PostgreSQL pairing test")
	}
	dbURL, err := url.Parse(dsn)
	require.NoError(t, err)
	root, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	rootPool, err := root.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, rootPool.Close()) })
	schema := fmt.Sprintf("feishu_pairing_%d", time.Now().UnixNano())
	require.NoError(t, root.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() { require.NoError(t, root.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })
	options := dbURL.Query()
	options.Set("search_path", schema)
	dbURL.RawQuery = options.Encode()
	db, err := gorm.Open(postgres.Open(dbURL.String()), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	up, err := os.ReadFile("../../migrations/versioned/000140_personal_todo_feishu.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(up)).Error)
	require.NoError(t, db.AutoMigrate(&types.TenantMember{}))
	require.NoError(t, db.Create(&types.TenantMember{TenantID: 7, UserID: "alice", Status: types.TenantMemberStatusActive}).Error)
	testFeishuPairingConcurrentConsume(t, NewService(db))
	down, err := os.ReadFile("../../migrations/versioned/000140_personal_todo_feishu.down.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(down)).Error)
}

func testFeishuPairingConcurrentConsume(t *testing.T, svc *Service) {
	t.Helper()
	pairing, err := svc.IssueFeishuPairingCode(todoContext(7, "alice"))
	require.NoError(t, err)
	senders := []FeishuSender{
		{TenantID: 7, ChannelID: "channel-a", SenderID: "ou_first"},
		{TenantID: 7, ChannelID: "channel-b", SenderID: "ou_second"},
	}
	start := make(chan struct{})
	var group sync.WaitGroup
	results := make([]error, len(senders))
	for i, sender := range senders {
		group.Go(func() {
			<-start
			results[i] = svc.ConsumeFeishuPairingCode(context.Background(), sender, pairing.Code)
		})
	}
	close(start)
	group.Wait()
	var successes int
	for i, err := range results {
		owner, lookupErr := svc.LookupFeishuOwner(context.Background(), senders[i])
		if err == nil {
			successes++
			require.NoError(t, lookupErr)
			require.Equal(t, "alice", owner)
		} else {
			require.ErrorIs(t, err, ErrFeishuInvalidPairingCode)
			require.ErrorIs(t, lookupErr, ErrFeishuNotLinked)
		}
	}
	require.Equal(t, 1, successes)
}
