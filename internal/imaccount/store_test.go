//go:build cgo

package imaccount

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestStoreSQLite(t *testing.T) {
	dsn := filepath.ToSlash(filepath.Join(t.TempDir(), "link.db")) + "?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=on"
	testStore(t, sqlite.Open(dsn), "sqlite", "000055_personal_todo_feishu", "000056_im_account_links", "000062_im_account_trust")
}

func TestStorePostgres(t *testing.T) {
	dsn := os.Getenv("WEKNORA_IM_ACCOUNT_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_IM_ACCOUNT_TEST_POSTGRES_DSN to run against PostgreSQL")
	}
	root, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	pool, err := root.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	schema := "im_account_" + uuid.New().String()[:8]
	require.NoError(t, root.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() { require.NoError(t, root.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })
	dbURL, err := url.Parse(dsn)
	require.NoError(t, err)
	params := dbURL.Query()
	params.Set("search_path", schema)
	dbURL.RawQuery = params.Encode()
	testStore(t, postgres.Open(dbURL.String()), "versioned", "000140_personal_todo_feishu", "000141_im_account_links", "000147_im_account_trust")
}

func testStore(t *testing.T, dialector gorm.Dialector, dir, legacy, migration, trustMigration string) {
	t.Helper()
	db, err := gorm.Open(dialector, &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(4)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	require.NoError(t, db.Exec(`CREATE TABLE im_channels (
		id VARCHAR(36) PRIMARY KEY, tenant_id BIGINT NOT NULL, platform VARCHAR(20) NOT NULL,
		mode VARCHAR(20) NOT NULL, enabled BOOLEAN NOT NULL, bot_identity VARCHAR(255) NOT NULL, deleted_at TIMESTAMP,
		credentials JSONB NOT NULL DEFAULT '{}'
	);
	CREATE TABLE users (id VARCHAR(36) PRIMARY KEY, is_active BOOLEAN NOT NULL, deleted_at TIMESTAMP);
	INSERT INTO users VALUES ('alice', TRUE, NULL), ('bob', TRUE, NULL), ('charlie', TRUE, NULL),
		('removed', TRUE, NULL), ('suspended', TRUE, NULL), ('inactive', FALSE, NULL);
	CREATE TABLE tenant_members (tenant_id BIGINT, user_id VARCHAR(36), status VARCHAR(20), deleted_at TIMESTAMP);
	CREATE UNIQUE INDEX active_members ON tenant_members (user_id, tenant_id) WHERE deleted_at IS NULL;
	INSERT INTO im_channels (id, tenant_id, platform, mode, enabled, bot_identity, deleted_at) VALUES
		('channel-a', 7, 'feishu', 'websocket', TRUE, 'feishu:app-a', NULL),
		('channel-b', 7, 'feishu', 'websocket', TRUE, 'feishu:app-b', NULL),
		('channel-c', 8, 'feishu', 'websocket', TRUE, 'feishu:app-c', NULL),
		('disabled', 7, 'feishu', 'websocket', FALSE, 'feishu:disabled', NULL),
		('webhook', 7, 'feishu', 'webhook', TRUE, 'feishu:webhook', NULL),
		('other-platform', 7, 'lark', 'websocket', TRUE, 'lark:app', NULL),
		('empty-bot', 7, 'feishu', 'websocket', TRUE, '', NULL),
		('deleted', 7, 'feishu', 'websocket', TRUE, 'feishu:deleted', CURRENT_TIMESTAMP);
	INSERT INTO tenant_members VALUES
		(7, 'alice', 'active', NULL), (7, 'bob', 'active', NULL), (8, 'alice', 'active', NULL),
		(7, 'suspended', 'suspended', NULL), (7, 'removed', 'active', CURRENT_TIMESTAMP);`).Error)
	applyMigration(t, db, dir, legacy+".up.sql")
	legacyCode := "legacy-code-never-used-123456789"
	require.NoError(t, db.Exec(`INSERT INTO personal_todo_feishu_pairings (tenant_id, owner_user_id, code_hash, expires_at)
		VALUES (7, 'alice', ?, ?)`, codeHash("channel-a\x00"+legacyCode), time.Now().Add(time.Hour)).Error)
	require.NoError(t, db.Exec(`INSERT INTO personal_todo_feishu_links (tenant_id, channel_id, sender_id, owner_user_id)
		VALUES (7, 'channel-a', 'ou_legacy', 'alice')`).Error)
	applyMigration(t, db, dir, migration+".up.sql")
	require.NoError(t, db.Exec(`INSERT INTO im_account_links VALUES
		(7, 'channel-a', 'feishu', 'feishu:app-a', 'ou_disabled', 'inactive'),
		(7, 'channel-b', 'feishu', 'feishu:app-b', 'ou_custom', 'alice');
		UPDATE im_channels SET credentials = '{"api_base_url":"https://feishu-proxy.example"}' WHERE id = 'channel-b';`).Error)
	applyMigration(t, db, dir, trustMigration+".up.sql")

	store := NewStore(db)
	ctx := t.Context()
	alice := webContext(ctx, 7, "alice")
	bob := webContext(ctx, 7, "bob")
	otherWorkspace := webContext(ctx, 8, "alice")
	sender := Sender{TenantID: 7, ChannelID: "channel-a", Platform: "feishu", BotIdentity: "feishu:app-a", SenderID: "ou_sender"}
	otherChannel := Sender{TenantID: 7, ChannelID: "channel-b", Platform: "feishu", BotIdentity: "feishu:app-b", SenderID: sender.SenderID}

	issue := func(t *testing.T, caller context.Context, channelID string) PairingCode {
		t.Helper()
		code, err := store.Issue(caller, channelID)
		require.NoError(t, err)
		return code
	}
	assertOwner := func(t *testing.T, sender Sender, want string) {
		t.Helper()
		owner, err := store.Resolve(ctx, sender)
		if want == "" {
			require.ErrorIs(t, err, ErrNotLinked)
		} else {
			require.NoError(t, err)
		}
		require.Equal(t, want, owner)
	}
	assertStatus := func(t *testing.T, caller context.Context, channelID string, want bool) {
		t.Helper()
		linked, err := store.Status(caller, channelID)
		require.NoError(t, err)
		require.Equal(t, want, linked)
	}

	t.Run("only official origin and active owners survive", func(t *testing.T) {
		var count int64
		require.NoError(t, db.Table("im_account_links").Count(&count).Error)
		require.Zero(t, count)
		_, err := store.Issue(alice, otherChannel.ChannelID)
		require.ErrorIs(t, err, ErrNotFound)
		require.NoError(t, db.Exec(`UPDATE im_channels SET credentials = '{}' WHERE id = 'channel-b'`).Error)
		require.NoError(t, store.Consume(ctx, sender, issue(t, alice, sender.ChannelID).Code))
		pending := issue(t, alice, sender.ChannelID)
		require.NoError(t, db.Exec(`UPDATE im_channels SET credentials = '{"api_base_url":" https://open.feishu.cn/ "}'
			WHERE id = 'channel-a'`).Error)
		assertOwner(t, sender, "alice")
		require.NoError(t, db.Exec(`UPDATE im_channels SET credentials = '{"api_base_url":"https://feishu-proxy.example"}'
			WHERE id = 'channel-a'`).Error)
		assertOwner(t, sender, "")
		_, err = store.Issue(alice, sender.ChannelID)
		require.ErrorIs(t, err, ErrNotFound)
		require.NoError(t, db.Exec(`UPDATE im_channels SET credentials = '{}' WHERE id = 'channel-a'`).Error)
		assertOwner(t, sender, "")
		require.ErrorIs(t, store.Consume(ctx, sender, pending.Code), ErrInvalidCode)
		require.NoError(t, store.Consume(ctx, sender, issue(t, alice, sender.ChannelID).Code))
		pending = issue(t, alice, sender.ChannelID)
		require.NoError(t, db.Exec(`UPDATE users SET is_active = FALSE WHERE id = 'alice'`).Error)
		assertOwner(t, sender, "")
		_, err = store.Issue(alice, sender.ChannelID)
		require.ErrorIs(t, err, ErrForbidden)
		require.ErrorIs(t, store.Consume(ctx, sender, pending.Code), ErrInvalidCode)
		require.NoError(t, db.Exec(`UPDATE users SET is_active = TRUE WHERE id = 'alice'`).Error)
		assertOwner(t, sender, "")
		require.ErrorIs(t, store.Consume(ctx, sender, pending.Code), ErrInvalidCode)
	})

	t.Run("authorization and expiry", func(t *testing.T) {
		for _, caller := range []context.Context{
			ctx,
			types.WithPrincipalAuthSource(alice, types.AuthSourceIM),
			types.WithPrincipal(alice, types.Principal{Type: types.PrincipalIMUser, ID: "alice"}),
			types.WithPrincipal(alice, types.Principal{Type: types.PrincipalWebUser, ID: "bob"}),
			types.WithPrincipal(alice, types.Principal{Type: types.PrincipalWebUser, ID: "alice", ActingVia: "automation:1"}),
		} {
			_, err := store.Issue(caller, sender.ChannelID)
			require.ErrorIs(t, err, ErrForbidden)
			_, err = store.Status(caller, sender.ChannelID)
			require.ErrorIs(t, err, ErrForbidden)
			require.ErrorIs(t, store.Revoke(caller, sender.ChannelID), ErrForbidden)
		}
		for _, user := range []string{"nonmember", "suspended", "removed"} {
			_, err := store.Issue(webContext(ctx, 7, user), sender.ChannelID)
			require.ErrorIs(t, err, ErrForbidden)
		}
		for _, channel := range []string{"channel-c", "disabled", "webhook", "other-platform", "empty-bot", "deleted", "missing"} {
			_, err := store.Issue(alice, channel)
			require.ErrorIs(t, err, ErrNotFound)
		}
		_, err := store.Issue(types.WithExecutionTenant(alice, 8), "channel-c")
		require.ErrorIs(t, err, ErrNotFound)
		first := issue(t, alice, sender.ChannelID)
		require.WithinDuration(t, time.Now().Add(codeTTL), first.ExpiresAt, time.Second)
		var stored string
		require.NoError(t, db.Raw(`SELECT code_hash FROM im_account_pairings WHERE owner_user_id = 'alice'`).Scan(&stored).Error)
		require.Equal(t, codeHash(first.Code), stored)
		require.NotEqual(t, first.Code, stored)
		second := issue(t, alice, sender.ChannelID)
		require.ErrorIs(t, store.Consume(ctx, sender, first.Code), ErrInvalidCode)
		require.NoError(t, db.Exec(`UPDATE im_account_pairings SET expires_at = ? WHERE code_hash = ?`,
			time.Now().UTC().Add(-time.Minute), codeHash(second.Code)).Error)
		require.ErrorIs(t, store.Consume(ctx, sender, second.Code), ErrInvalidCode)
	})

	t.Run("exact scope, conflict and disabled revocation", func(t *testing.T) {
		first := issue(t, alice, sender.ChannelID)
		second := issue(t, alice, otherChannel.ChannelID)
		foreign := Sender{TenantID: 8, ChannelID: "channel-c", Platform: "feishu", BotIdentity: "feishu:app-c", SenderID: sender.SenderID}
		foreignCode := issue(t, otherWorkspace, foreign.ChannelID)
		wrongTenant, wrongPlatform, wrongBot, wrongSender := sender, sender, sender, sender
		wrongTenant.TenantID, wrongPlatform.Platform, wrongBot.BotIdentity, wrongSender.SenderID = 8, "lark", "feishu:app-other", "ou_else"
		for _, unrelated := range []Sender{otherChannel, foreign, wrongTenant, wrongPlatform, wrongBot} {
			require.ErrorIs(t, store.Consume(ctx, unrelated, first.Code), ErrInvalidCode)
		}
		require.NoError(t, store.Consume(ctx, sender, first.Code))
		require.ErrorIs(t, store.Consume(ctx, sender, first.Code), ErrInvalidCode)
		for _, unrelated := range []Sender{otherChannel, foreign, wrongTenant, wrongPlatform, wrongBot, wrongSender} {
			assertOwner(t, unrelated, "")
		}
		assertStatus(t, alice, sender.ChannelID, true)
		assertStatus(t, bob, sender.ChannelID, false)
		assertOwner(t, sender, "alice")

		require.NoError(t, store.Consume(ctx, sender, issue(t, alice, sender.ChannelID).Code))
		conflicting := issue(t, bob, sender.ChannelID)
		require.ErrorIs(t, store.Consume(ctx, sender, conflicting.Code), ErrAlreadyLinked)
		require.ErrorIs(t, store.Consume(ctx, wrongSender, conflicting.Code), ErrInvalidCode)
		pending := issue(t, alice, sender.ChannelID)
		bobPending := issue(t, bob, sender.ChannelID)
		require.NoError(t, db.Exec(`UPDATE im_channels SET mode = 'webhook' WHERE id = 'channel-a'`).Error)
		assertStatus(t, alice, sender.ChannelID, true)
		assertOwner(t, sender, "")
		require.ErrorIs(t, store.Consume(ctx, sender, pending.Code), ErrInvalidCode)
		require.NoError(t, db.Exec(`UPDATE im_channels SET mode = 'websocket' WHERE id = 'channel-a'`).Error)
		require.NoError(t, db.Exec(`UPDATE im_channels SET enabled = FALSE WHERE id = 'channel-a'`).Error)
		assertStatus(t, alice, sender.ChannelID, true)
		assertStatus(t, bob, sender.ChannelID, false)
		assertOwner(t, sender, "")
		require.ErrorIs(t, store.Consume(ctx, sender, pending.Code), ErrInvalidCode)
		require.ErrorIs(t, store.Revoke(otherWorkspace, sender.ChannelID), ErrNotFound)
		require.NoError(t, store.Revoke(alice, sender.ChannelID))
		assertStatus(t, alice, sender.ChannelID, false)
		require.NoError(t, db.Exec(`UPDATE im_channels SET enabled = TRUE WHERE id = 'channel-a'`).Error)
		assertStatus(t, alice, sender.ChannelID, false)
		require.ErrorIs(t, store.Consume(ctx, sender, pending.Code), ErrInvalidCode)
		require.NoError(t, store.Consume(ctx, sender, bobPending.Code))
		require.NoError(t, store.Consume(ctx, otherChannel, second.Code))
		require.NoError(t, store.Consume(ctx, foreign, foreignCode.Code))
		assertOwner(t, sender, "bob")
		assertOwner(t, otherChannel, "alice")
		assertOwner(t, foreign, "alice")
	})

	t.Run("bot replacement and membership loss", func(t *testing.T) {
		require.NoError(t, store.Consume(ctx, sender, issue(t, bob, sender.ChannelID).Code))
		require.NoError(t, store.Consume(ctx, otherChannel, issue(t, alice, otherChannel.ChannelID).Code))
		pending := issue(t, bob, sender.ChannelID)
		require.NoError(t, db.Exec(`UPDATE im_channels SET bot_identity = 'feishu:replacement' WHERE id = 'channel-a'`).Error)
		replacement := sender
		replacement.BotIdentity = "feishu:replacement"
		assertOwner(t, sender, "")
		assertOwner(t, replacement, "")
		assertStatus(t, bob, sender.ChannelID, false)
		require.ErrorIs(t, store.Consume(ctx, replacement, pending.Code), ErrInvalidCode)
		fresh := issue(t, bob, sender.ChannelID)
		require.ErrorIs(t, store.Consume(ctx, sender, fresh.Code), ErrInvalidCode)
		require.NoError(t, store.Consume(ctx, replacement, fresh.Code))
		require.NoError(t, db.Exec(`UPDATE im_channels SET bot_identity = 'feishu:app-a' WHERE id = 'channel-a'`).Error)
		require.ErrorIs(t, store.Consume(ctx, sender, pending.Code), ErrInvalidCode)
		assertOwner(t, sender, "")
		require.NoError(t, store.Consume(ctx, sender, issue(t, bob, sender.ChannelID).Code))
		pending = issue(t, bob, sender.ChannelID)
		require.NoError(t, db.Exec(`UPDATE tenant_members SET status = 'suspended' WHERE tenant_id = 7 AND user_id = 'bob'`).Error)
		assertOwner(t, sender, "")
		require.ErrorIs(t, store.Consume(ctx, sender, pending.Code), ErrInvalidCode)
		require.NoError(t, store.Revoke(bob, sender.ChannelID))
		assertOwner(t, otherChannel, "alice")
	})

	t.Run("concurrent consume", func(t *testing.T) {
		concurrentSender := sender
		concurrentSender.SenderID = "ou_concurrent"
		code := issue(t, alice, sender.ChannelID)
		start := make(chan struct{})
		results := make(chan error, 8)
		for range cap(results) {
			go func() {
				<-start
				results <- store.Consume(ctx, concurrentSender, code.Code)
			}()
		}
		close(start)
		wins := 0
		for range cap(results) {
			if err := <-results; err == nil {
				wins++
			} else {
				require.ErrorIs(t, err, ErrInvalidCode)
			}
		}
		require.Equal(t, 1, wins)
		assertOwner(t, concurrentSender, "alice")
	})

	t.Run("concurrent reclaim after removal", func(t *testing.T) {
		require.NoError(t, db.Exec(`UPDATE tenant_members SET status = 'active'
			WHERE tenant_id = 7 AND user_id = 'bob'`).Error)
		require.NoError(t, db.Exec(`INSERT INTO tenant_members VALUES (7, 'charlie', 'active', NULL)`).Error)
		charlie := webContext(ctx, 7, "charlie")
		stale := sender
		stale.SenderID = "ou_stale"
		require.NoError(t, store.Consume(ctx, stale, issue(t, bob, stale.ChannelID).Code))
		require.NoError(t, db.Exec(`UPDATE tenant_members SET deleted_at = CURRENT_TIMESTAMP
			WHERE tenant_id = 7 AND user_id = 'bob'`).Error)
		assertOwner(t, stale, "")

		codes := map[string]PairingCode{
			"alice":   issue(t, alice, stale.ChannelID),
			"charlie": issue(t, charlie, stale.ChannelID),
		}
		type claimResult struct {
			owner string
			err   error
		}
		start := make(chan struct{})
		results := make(chan claimResult, len(codes))
		for owner, code := range codes {
			go func() {
				<-start
				results <- claimResult{owner: owner, err: store.Consume(ctx, stale, code.Code)}
			}()
		}
		close(start)
		var winner string
		for range codes {
			result := <-results
			if result.err == nil {
				require.Empty(t, winner)
				winner = result.owner
			} else {
				require.ErrorIs(t, result.err, ErrAlreadyLinked)
			}
		}
		require.NotEmpty(t, winner)
		assertOwner(t, stale, winner)
		otherSender := stale
		otherSender.SenderID = "ou_unclaimed"
		for owner, code := range codes {
			require.ErrorIs(t, store.Consume(ctx, otherSender, code.Code), ErrInvalidCode,
				"pairing code for %s must be consumed even if reclaim lost", owner)
		}
	})

	if dir == "versioned" {
		t.Run("reclaim rechecks concurrent membership restore", func(t *testing.T) {
			stale := sender
			stale.SenderID = "ou_restored"
			require.NoError(t, db.Exec(`INSERT INTO im_account_links
				(tenant_id, channel_id, platform, bot_identity, sender_id, owner_user_id)
				VALUES (?, ?, ?, ?, ?, 'removed')`,
				stale.TenantID, stale.ChannelID, stale.Platform, stale.BotIdentity, stale.SenderID).Error)
			code := issue(t, alice, stale.ChannelID)
			restore := db.Begin()
			require.NoError(t, restore.Error)
			defer restore.Rollback()
			require.NoError(t, restore.Exec(`INSERT INTO tenant_members VALUES (7, 'removed', 'active', NULL)`).Error)
			claimed := make(chan error, 1)
			go func() { claimed <- store.Consume(t.Context(), stale, code.Code) }()
			require.Eventually(t, func() bool {
				var waiting bool
				err := db.Raw(`SELECT EXISTS (SELECT 1 FROM pg_locks WHERE relation = 'tenant_members'::regclass
					AND mode = 'ShareLock' AND NOT granted)`).Scan(&waiting).Error
				return err == nil && waiting
			}, 3*time.Second, 10*time.Millisecond)
			require.NoError(t, restore.Commit().Error)
			select {
			case err := <-claimed:
				require.ErrorIs(t, err, ErrAlreadyLinked)
			case <-time.After(3 * time.Second):
				t.Fatal("reclaim did not finish after the member was restored")
			}
			assertOwner(t, stale, "removed")
		})
	}

	t.Run("legacy rows preserved and unread", func(t *testing.T) {
		legacySender := sender
		legacySender.SenderID = "ou_legacy"
		assertOwner(t, legacySender, "")
		require.ErrorIs(t, store.Consume(ctx, legacySender, legacyCode), ErrInvalidCode)
		applyMigration(t, db, dir, trustMigration+".down.sql")
		applyMigration(t, db, dir, migration+".down.sql")
		for _, table := range []string{"personal_todo_feishu_pairings", "personal_todo_feishu_links"} {
			var count int64
			require.NoError(t, db.Table(table).Count(&count).Error)
			require.EqualValues(t, 1, count)
		}
		require.NoError(t, db.Exec(`UPDATE im_channels SET bot_identity = 'feishu:rollback' WHERE id = 'channel-a'`).Error)
	})
}

func webContext(ctx context.Context, tenant uint64, user string) context.Context {
	ctx = types.WithCaller(ctx, types.Caller{TenantID: tenant, UserID: user})
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: user})
	return types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
}

func applyMigration(t *testing.T, db *gorm.DB, dir, name string) {
	t.Helper()
	sql, err := os.ReadFile(filepath.Join("..", "..", "migrations", dir, name))
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(sql)).Error)
}
