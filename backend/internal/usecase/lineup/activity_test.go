package lineup_test

import (
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/lineup"
)

// observePresentFollowing は、BS のサービス serviceID の、EIT[p/f] の放送中と次の番組のセクションを collector に渡す。
// hasEvent が false なら、どちらのセクションにも番組を載せない。
func observePresentFollowing(collector *lineup.ActivityCollector, serviceID uint16, hasEvent bool) {
	for _, following := range []bool{false, true} {
		collector.Observe(&ts.PresentFollowingSection{
			OriginalNetworkID: 4, TransportStreamID: 0x4010, ServiceID: serviceID, Following: following, HasEvent: hasEvent,
		})
	}
}

// TestCheckerIdleServices は、EIT[p/f] で番組のないサービスを、NIT に載っていても新しい局と数えないことを確認する (#2034)。
// 番組が載ったら、新しい局と数えて通知する。
func TestCheckerIdleServices(t *testing.T) {
	t.Parallel()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	q := sqlc.New(pool)
	start := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	clk := clocktest.NewFake(start)
	createAdmin(t, pool, clk)
	collector := lineup.NewActivityCollector(clk, slog.New(slog.DiscardHandler))
	tuner := new(fakeServices)
	tuner.set(bsTV(101))
	checker := lineup.NewChecker(pool, tuner, clk, slog.New(slog.DiscardHandler), 0)

	// 放送中の番組のセクションしか読んでいなければ、まだ書かない。
	collector.Observe(&ts.PresentFollowingSection{OriginalNetworkID: 4, TransportStreamID: 0x4010, ServiceID: 103, Following: false, HasEvent: false})
	collector.Flush(t.Context(), q)
	activities, err := lineup.LoadActivities(t.Context(), q)
	require.NoError(t, err)
	assert.Empty(t, activities)

	// 103 は、NIT に載っているが、EIT[p/f] に番組がない。2 回読んでも通知しない。
	observePresentFollowing(collector, 101, true)
	observePresentFollowing(collector, 103, false)
	collector.Flush(t.Context(), q)
	activities, err = lineup.LoadActivities(t.Context(), q)
	require.NoError(t, err)
	assert.Equal(t, map[lineup.Known]bool{{NetworkID: 4, ServiceID: 101}: true, {NetworkID: 4, ServiceID: 103}: false}, activities)
	writeLineup(t, q, start, 101, 103)
	require.NoError(t, checker.Check(t.Context()))
	writeLineup(t, q, start.Add(lineup.DefaultRecheckInterval), 101, 103)
	require.NoError(t, checker.Check(t.Context()))
	assert.Empty(t, lineupNotifications(t, pool))

	// 103 に番組が載ったら、NIT の version が同じでも比較し直し、2 回読んだら通知する。
	observePresentFollowing(collector, 103, true)
	collector.Flush(t.Context(), q)
	writeLineup(t, q, start.Add(2*lineup.DefaultRecheckInterval), 101, 103)
	require.NoError(t, checker.Check(t.Context()))
	assert.Empty(t, lineupNotifications(t, pool))
	writeLineup(t, q, start.Add(3*lineup.DefaultRecheckInterval), 101, 103)
	require.NoError(t, checker.Check(t.Context()))
	got := lineupNotifications(t, pool)
	require.Len(t, got, 1)
	assert.Equal(t, []any{addedLabel103}, got[0]["addedServices"])
}

// TestCheckerIdleRegisteredService は、チューナーサーバーにあるサービスは、番組がなくても終わった局と数えないことを確認する (#2034)。
func TestCheckerIdleRegisteredService(t *testing.T) {
	t.Parallel()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	q := sqlc.New(pool)
	start := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	clk := clocktest.NewFake(start)
	createAdmin(t, pool, clk)
	collector := lineup.NewActivityCollector(clk, slog.New(slog.DiscardHandler))
	tuner := new(fakeServices)
	tuner.set(bsTV(101), bsTV(102))
	checker := lineup.NewChecker(pool, tuner, clk, slog.New(slog.DiscardHandler), 0)

	observePresentFollowing(collector, 101, true)
	observePresentFollowing(collector, 102, false)
	collector.Flush(t.Context(), q)
	writeLineup(t, q, start, 101, 102)
	require.NoError(t, checker.Check(t.Context()))
	writeLineup(t, q, start.Add(lineup.DefaultRecheckInterval), 101, 102)
	require.NoError(t, checker.Check(t.Context()))
	assert.Empty(t, lineupNotifications(t, pool))
}

// TestActivityCollectorRevert は、書く前に番組の有無が書いた値に戻ったら、戻る前の値を書かないことを確認する (#2034)。
func TestActivityCollectorRevert(t *testing.T) {
	t.Parallel()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	q := sqlc.New(pool)
	clk := clocktest.NewFake(time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC))
	collector := lineup.NewActivityCollector(clk, slog.New(slog.DiscardHandler))

	observePresentFollowing(collector, 103, true)
	collector.Flush(t.Context(), q)
	observePresentFollowing(collector, 103, false)
	observePresentFollowing(collector, 103, true)
	collector.Flush(t.Context(), q)

	activities, err := lineup.LoadActivities(t.Context(), q)
	require.NoError(t, err)
	assert.Equal(t, map[lineup.Known]bool{{NetworkID: 4, ServiceID: 103}: true}, activities)
}

// writeStreams は、BS の構成 (version 1) を、トランスポートストリームの並びを指定して DB に書く。
func writeStreams(t *testing.T, q *sqlc.Queries, observedAt time.Time, streams ...lineup.Stream) {
	t.Helper()

	raw, err := json.Marshal(streams)
	require.NoError(t, err)
	require.NoError(t, q.UpsertBroadcastLineup(t.Context(), sqlc.UpsertBroadcastLineupParams{
		NetworkID: 4, Version: 1, Streams: raw, ObservedAt: observedAt,
	}))
}

// TestCheckerUnconfirmedServices は、番組の有無を一度も読んでいない、チューナーサーバーにないサービスを、
// 同じトランスポートストリームの局が登録済みなら、番組の有無を読むまで新しい局と数えないことを確認する。
func TestCheckerUnconfirmedServices(t *testing.T) {
	t.Parallel()

	registered := lineup.Stream{TransportStreamID: 0x4010, FrequencyKHz: 11_727_480, Services: []lineup.Service{
		{ServiceID: 101, ServiceType: 0x01}, {ServiceID: 103, ServiceType: 0x01},
	}}
	// 同じ中継器にある、局が 1 つも登録されていないトランスポートストリーム。
	unregistered := lineup.Stream{TransportStreamID: 0x4011, FrequencyKHz: 11_727_480, Services: []lineup.Service{
		{ServiceID: 222, ServiceType: 0x01},
	}}
	tests := []struct {
		name    string
		streams []lineup.Stream
		tuner   []*tunerserver.Service
		// activity は、読んだ番組の有無。載せないサービスは、一度も読んでいない。
		activity    map[uint16]bool
		wantAdded   []any
		wantRemoved []any
	}{
		{
			name: "読んでいなければ、通知しない", streams: []lineup.Stream{registered}, tuner: []*tunerserver.Service{bsTV(101)},
			activity: map[uint16]bool{}, wantAdded: nil, wantRemoved: nil,
		},
		{
			name: "同じトランスポートストリームのほかの局だけを読んでも、通知しない", streams: []lineup.Stream{registered},
			tuner: []*tunerserver.Service{bsTV(101)}, activity: map[uint16]bool{101: true}, wantAdded: nil, wantRemoved: nil,
		},
		{
			name: "番組がなければ、通知しない", streams: []lineup.Stream{registered}, tuner: []*tunerserver.Service{bsTV(101)},
			activity: map[uint16]bool{103: false}, wantAdded: nil, wantRemoved: nil,
		},
		{
			name: "番組があれば、通知する", streams: []lineup.Stream{registered}, tuner: []*tunerserver.Service{bsTV(101)},
			activity: map[uint16]bool{103: true}, wantAdded: []any{addedLabel103}, wantRemoved: []any{},
		},
		{
			name:    "局が登録されていないトランスポートストリームの局は、読んでいなくても通知し、保留した局は数えない",
			streams: []lineup.Stream{registered, unregistered}, tuner: []*tunerserver.Service{bsTV(101)},
			activity: map[uint16]bool{}, wantAdded: []any{"BS1 のサービス 222"}, wantRemoved: []any{},
		},
		{
			name:    "局が登録されていないトランスポートストリームの局も、番組がなければ通知しない",
			streams: []lineup.Stream{registered, unregistered}, tuner: []*tunerserver.Service{bsTV(101)},
			activity: map[uint16]bool{222: false}, wantAdded: nil, wantRemoved: nil,
		},
		{
			name: "保留した局があっても、終わった局は通知する", streams: []lineup.Stream{registered},
			tuner: []*tunerserver.Service{bsTV(101), bsTV(191)}, activity: map[uint16]bool{},
			wantAdded: []any{}, wantRemoved: []any{"BS（サービス 191）"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
			require.NoError(t, err)
			t.Cleanup(pool.Close)
			q := sqlc.New(pool)
			start := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
			clk := clocktest.NewFake(start)
			createAdmin(t, pool, clk)
			collector := lineup.NewActivityCollector(clk, slog.New(slog.DiscardHandler))
			for id, hasEvent := range tt.activity {
				observePresentFollowing(collector, id, hasEvent)
			}
			collector.Flush(t.Context(), q)
			tuner := new(fakeServices)
			tuner.set(tt.tuner...)
			checker := lineup.NewChecker(pool, tuner, clk, slog.New(slog.DiscardHandler), 0)

			writeStreams(t, q, start, tt.streams...)
			require.NoError(t, checker.Check(t.Context()))
			writeStreams(t, q, start.Add(lineup.DefaultRecheckInterval), tt.streams...)
			require.NoError(t, checker.Check(t.Context()))

			got := lineupNotifications(t, pool)
			if tt.wantAdded == nil && tt.wantRemoved == nil {
				assert.Empty(t, got)

				return
			}
			require.Len(t, got, 1)
			assert.Equal(t, tt.wantAdded, got[0]["addedServices"])
			assert.Equal(t, tt.wantRemoved, got[0]["removedServices"])
		})
	}
}

// TestCheckerUnconfirmedServiceConfirmed は、保留した局に番組があると読んだら、NIT の version が同じでも比較し直して通知することを確認する。
func TestCheckerUnconfirmedServiceConfirmed(t *testing.T) {
	t.Parallel()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	q := sqlc.New(pool)
	start := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	clk := clocktest.NewFake(start)
	createAdmin(t, pool, clk)
	tuner := new(fakeServices)
	tuner.set(bsTV(101))
	checker := lineup.NewChecker(pool, tuner, clk, slog.New(slog.DiscardHandler), 0)

	// 番組の有無を読むまでは、何度読んでも通知しない。
	for i := range 3 {
		writeLineup(t, q, start.Add(time.Duration(i)*lineup.DefaultRecheckInterval), 101, 103)
		require.NoError(t, checker.Check(t.Context()))
	}
	assert.Empty(t, lineupNotifications(t, pool))

	collector := lineup.NewActivityCollector(clk, slog.New(slog.DiscardHandler))
	observePresentFollowing(collector, 103, true)
	collector.Flush(t.Context(), q)
	for i := 3; i < 5; i++ {
		writeLineup(t, q, start.Add(time.Duration(i)*lineup.DefaultRecheckInterval), 101, 103)
		require.NoError(t, checker.Check(t.Context()))
	}
	got := lineupNotifications(t, pool)
	require.Len(t, got, 1)
	assert.Equal(t, []any{addedLabel103}, got[0]["addedServices"])
}
