package audit_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/netip"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
)

const (
	actorUser        = "user"
	targetRule       = "rule"
	actionRuleCreate = "rule.create"
)

func testNow() time.Time {
	return time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)
}

func TestRecordStoresUserAndSystemActors(t *testing.T) {
	t.Parallel()

	userID := id.New()
	tests := []struct {
		name  string
		event *audit.Event
		want  sqlc.AuditEvent
	}{
		{
			name: "user",
			event: &audit.Event{
				Actor:      audit.User(userID),
				Action:     "rule.update",
				TargetType: targetRule,
				TargetID:   "01a12053-0000-7000-8000-000000000001",
				Summary:    map[string]any{"enabled": map[string]bool{"from": true, "to": false}},
				SourceIP:   netip.MustParseAddr("192.0.2.10"),
				UserAgent:  "Mozilla/5.0",
			},
			want: sqlc.AuditEvent{
				ActorType:   actorUser,
				ActorUserID: &userID,
				Action:      "rule.update",
				TargetType:  targetRule,
				TargetID:    new("01a12053-0000-7000-8000-000000000001"),
				Summary:     []byte(`{"enabled": {"to": false, "from": true}}`),
				SourceIP:    new(netip.MustParseAddr("192.0.2.10")),
				UserAgent:   new("Mozilla/5.0"),
			},
		},
		{
			name: "system role",
			event: &audit.Event{
				Actor:      audit.System("neko"),
				Action:     "reservation.create",
				TargetType: "reservation",
				TargetID:   "01a12053-0000-7000-8000-000000000002",
				Summary:    nil,
			},
			want: sqlc.AuditEvent{
				ActorType:  "system",
				ActorRole:  new("neko"),
				Action:     "reservation.create",
				TargetType: "reservation",
				TargetID:   new("01a12053-0000-7000-8000-000000000002"),
				Summary:    []byte(`{}`),
			},
		},
		{
			name: "user without target",
			event: &audit.Event{
				Actor:      audit.User(userID),
				Action:     "user.login_failed",
				TargetType: actorUser,
				SourceIP:   netip.MustParseAddr("2001:db8::1"),
			},
			want: sqlc.AuditEvent{
				ActorType:   actorUser,
				ActorUserID: &userID,
				Action:      "user.login_failed",
				TargetType:  actorUser,
				Summary:     []byte(`{}`),
				SourceIP:    new(netip.MustParseAddr("2001:db8::1")),
			},
		},
		{
			name: "user with the client on the actor",
			event: &audit.Event{
				Actor:      audit.UserFrom(userID, netip.MustParseAddr("192.0.2.20"), "Kotatsu/1.0"),
				Action:     "rule.delete",
				TargetType: targetRule,
			},
			want: sqlc.AuditEvent{
				ActorType:   actorUser,
				ActorUserID: &userID,
				Action:      "rule.delete",
				TargetType:  targetRule,
				Summary:     []byte(`{}`),
				SourceIP:    new(netip.MustParseAddr("192.0.2.20")),
				UserAgent:   new("Kotatsu/1.0"),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pool := migratedPool(t)
			recorder := audit.NewRecorder(clocktest.NewFake(testNow()))
			require.NoError(t, recorder.Record(t.Context(), pool, tt.event))

			events, err := sqlc.New(pool).ListAuditEvents(t.Context(), 10)
			require.NoError(t, err)
			require.Len(t, events, 1)
			got := events[0]

			assert.NotEqual(t, uuid.Nil(), got.ID)
			assert.True(t, testNow().Equal(got.OccurredAt))
			assert.Equal(t, tt.want.ActorType, got.ActorType)
			assert.Equal(t, tt.want.ActorUserID, got.ActorUserID)
			assert.Equal(t, tt.want.ActorRole, got.ActorRole)
			assert.Equal(t, tt.want.Action, got.Action)
			assert.Equal(t, tt.want.TargetType, got.TargetType)
			assert.Equal(t, tt.want.TargetID, got.TargetID)
			assert.JSONEq(t, string(tt.want.Summary), string(got.Summary))
			assert.Equal(t, tt.want.SourceIP, got.SourceIP)
			assert.Equal(t, tt.want.UserAgent, got.UserAgent)
		})
	}
}

func TestRecordRejectsInvalidEvents(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		event *audit.Event
	}{
		{name: "no event", event: nil},
		{name: "no actor", event: &audit.Event{Action: actionRuleCreate, TargetType: targetRule}},
		{name: "user without ID", event: &audit.Event{Actor: audit.User(uuid.Nil()), Action: actionRuleCreate, TargetType: targetRule}},
		{name: "system without role", event: &audit.Event{Actor: audit.System(""), Action: actionRuleCreate, TargetType: targetRule}},
		{name: "unknown actor type", event: &audit.Event{Actor: &audit.Actor{Type: "robot", Role: "neko"}, Action: actionRuleCreate, TargetType: targetRule}},
		{name: "no action", event: &audit.Event{Actor: audit.System("neko"), TargetType: targetRule}},
		{name: "no target type", event: &audit.Event{Actor: audit.System("neko"), Action: actionRuleCreate}},
		{name: "unencodable summary", event: &audit.Event{Actor: audit.System("neko"), Action: actionRuleCreate, TargetType: targetRule, Summary: func() {}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// 検査で弾くので、DB には触れない。
			err := audit.NewRecorder(clocktest.NewFake(testNow())).Record(t.Context(), nil, tt.event)
			require.ErrorIs(t, err, audit.ErrInvalidEvent)
		})
	}
}

func TestDatabaseRejectsInconsistentActor(t *testing.T) {
	t.Parallel()

	pool := migratedPool(t)
	userID := id.New()
	// Recorder を通さずに書いても、操作者の種類と ID の組が合わなければ DB が拒否する。
	err := sqlc.New(pool).InsertAuditEvent(t.Context(), sqlc.InsertAuditEventParams{
		ID:          id.New(),
		OccurredAt:  testNow(),
		ActorType:   "system",
		ActorUserID: &userID,
		ActorRole:   nil,
		Action:      actionRuleCreate,
		TargetType:  targetRule,
		Summary:     []byte(`{}`),
	})
	require.ErrorContains(t, err, "audit_events_actor_check")
}

func TestRecordFollowsTransaction(t *testing.T) {
	t.Parallel()

	pool := migratedPool(t)
	recorder := audit.NewRecorder(clocktest.NewFake(testNow()))
	errRollback := errors.New("rollback")

	err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		if err := recorder.Record(t.Context(), tx, &audit.Event{Actor: audit.System("neko"), Action: actionRuleCreate, TargetType: targetRule}); err != nil {
			return err
		}

		return errRollback
	})
	require.ErrorIs(t, err, errRollback)

	events, err := sqlc.New(pool).ListAuditEvents(t.Context(), 10)
	require.NoError(t, err)
	assert.Empty(t, events, "a rolled back operation must not leave an audit event")
	assert.Zero(t, auditVersion(t, pool), "a rolled back operation must not notify the change")

	// コミットしたら、管理の画面に変更を通知する (#869)。
	require.NoError(t, pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		return recorder.Record(t.Context(), tx, &audit.Event{Actor: audit.System("neko"), Action: actionRuleCreate, TargetType: targetRule})
	}))
	assert.EqualValues(t, 1, auditVersion(t, pool))
}

// auditVersion は、監査ログの変更の通知のバージョンを返す。
func auditVersion(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()

	var version int64
	require.NoError(t, pool.QueryRow(t.Context(),
		"SELECT coalesce((SELECT version FROM change_versions WHERE channel = $1), 0)", notify.AuditChannel).Scan(&version))

	return version
}

func TestPruneDeletesEventsPastRetention(t *testing.T) {
	t.Parallel()

	pool := migratedPool(t)
	const retention = 365 * 24 * time.Hour
	record(t, pool, testNow().Add(-retention-time.Hour), "old")
	record(t, pool, testNow().Add(-retention+time.Hour), "recent")

	deleted, err := audit.Prune(t.Context(), pool, clocktest.NewFake(testNow()), retention)
	require.NoError(t, err)
	assert.Equal(t, int64(1), deleted)
	assert.Equal(t, []string{"recent"}, actions(t, pool))
}

// TestPruneDeletesInBatches は、保持期間を過ぎた記録が、1 回で消す件数の上限より多くても、すべて消すことを確認する。
func TestPruneDeletesInBatches(t *testing.T) {
	t.Parallel()

	pool := migratedPool(t)
	const recentAction = "recent"
	const retention = 365 * 24 * time.Hour
	_, err := pool.Exec(t.Context(), `INSERT INTO audit_events (id, occurred_at, actor_type, actor_user_id, actor_role, action, target_type, target_id, summary)
		SELECT gen_random_uuid(), $1, 'system', NULL, 'neko', 'old', 'test', '', '{}'::jsonb FROM generate_series(1, 2500)`,
		testNow().Add(-retention-time.Hour))
	require.NoError(t, err)
	record(t, pool, testNow(), recentAction)

	deleted, err := audit.Prune(t.Context(), pool, clocktest.NewFake(testNow()), retention)
	require.NoError(t, err)
	assert.Equal(t, int64(2500), deleted)
	assert.Equal(t, []string{recentAction}, actions(t, pool))
}

// TestPruneClientInfoKeepsTheRecord は、保持期間を過ぎた記録の IP アドレスと User-Agent だけを空にし、操作の記録は残すことを確認する (#1367)。
func TestPruneClientInfoKeepsTheRecord(t *testing.T) {
	t.Parallel()

	const retention = 90 * 24 * time.Hour
	tests := []struct {
		name        string
		age         time.Duration
		wantCleared int64
		wantIP      *string
		wantAgent   *string
	}{
		{name: "past retention", age: retention + time.Hour, wantCleared: 1, wantIP: nil, wantAgent: nil},
		{name: "within retention", age: retention - time.Hour, wantCleared: 0, wantIP: new("192.0.2.1/32"), wantAgent: new("viewer-device/1.0")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pool := migratedPool(t)
			_, err := pool.Exec(t.Context(), `INSERT INTO audit_events (id, occurred_at, actor_type, actor_user_id, actor_role, action, target_type, target_id, summary, source_ip, user_agent)
				VALUES (gen_random_uuid(), $1, 'system', NULL, 'neko', 'login', 'test', '', '{}'::jsonb, '192.0.2.1', 'viewer-device/1.0')`, testNow().Add(-tt.age))
			require.NoError(t, err)

			cleared, err := audit.PruneClientInfo(t.Context(), pool, clocktest.NewFake(testNow()), retention)
			require.NoError(t, err)
			assert.Equal(t, tt.wantCleared, cleared)

			var ip, agent *string
			require.NoError(t, pool.QueryRow(t.Context(), `SELECT source_ip::text, user_agent FROM audit_events`).Scan(&ip, &agent))
			assert.Equal(t, tt.wantIP, ip)
			assert.Equal(t, tt.wantAgent, agent)
			assert.Equal(t, []string{"login"}, actions(t, pool), "操作の記録は残す")

			// もう一度走らせても、空にした行を数え直さない。
			again, err := audit.PruneClientInfo(t.Context(), pool, clocktest.NewFake(testNow()), retention)
			require.NoError(t, err)
			assert.Zero(t, again)
		})
	}
}

func TestPruneWorkerRunsPeriodically(t *testing.T) {
	t.Parallel()

	pool := migratedPool(t)
	const retention = 365 * 24 * time.Hour
	now := time.Now()
	record(t, pool, now.Add(-retention-time.Hour), "old")
	record(t, pool, now, "recent")

	workers := river.NewWorkers()
	river.AddWorker(workers, audit.NewPruneWorker(pool, clocktest.NewFake(now), func(context.Context) (*audit.Retentions, error) {
		return &audit.Retentions{Events: retention, ClientInfo: retention}, nil
	}))
	client, err := jobs.NewClient(pool, slog.New(slog.DiscardHandler), &jobs.Options{
		PollOnly:     false,
		Workers:      workers,
		PeriodicJobs: []*river.PeriodicJob{audit.PrunePeriodicJob()},
	})
	require.NoError(t, err)
	require.NoError(t, client.Start(t.Context()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
		defer cancel()
		assert.NoError(t, client.Stop(ctx))
	})

	// nekonote が起動したときにも 1 回消す (RunOnStart)。
	require.Eventually(t, func() bool {
		got := actions(t, pool)

		return len(got) == 1 && got[0] == "recent"
	}, 30*time.Second, 100*time.Millisecond)

	// 消した数は、River がジョブを完了にしたときに記録する。
	var output []byte
	require.Eventually(t, func() bool {
		err := pool.QueryRow(
			t.Context(),
			"SELECT metadata->'output' FROM river_job WHERE kind = $1 AND state = 'completed'",
			audit.PruneArgs{}.Kind(),
		).Scan(&output)

		return err == nil
	}, 30*time.Second, 100*time.Millisecond)
	var result map[string]int64
	require.NoError(t, json.Unmarshal(output, &result))
	assert.Equal(t, int64(1), result["deleted"])
}

func record(t *testing.T, pool *pgxpool.Pool, at time.Time, action string) {
	t.Helper()

	require.NoError(t, audit.NewRecorder(clocktest.NewFake(at)).Record(t.Context(), pool, &audit.Event{
		Actor:      audit.System("neko"),
		Action:     action,
		TargetType: "test",
	}))
}

func actions(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()

	events, err := sqlc.New(pool).ListAuditEvents(t.Context(), 100)
	require.NoError(t, err)
	result := make([]string, 0, len(events))
	for _, event := range events {
		result = append(result, event.Action)
	}

	return result
}

func migratedPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.New(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))
	require.NoError(t, jobs.Migrate(t.Context(), slog.New(slog.DiscardHandler), pool))

	return pool
}
