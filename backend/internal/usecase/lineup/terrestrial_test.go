package lineup_test

import (
	"log/slog"
	"strconv"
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

// nhkNetwork は、地上波の NHK 総合 (東京) のネットワーク ID。
const nhkNetwork = 32736

// sdtSection は、地上波の SDT[actual] の 1 つのセクション。services のサービスを、サービス記述子付きで載せる。
// サービス名は「テレビ」に service_id を続けたもの。
func sdtSection(number, last uint8, services ...uint16) *ts.SDT {
	sdt := &ts.SDT{
		Actual: true, TransportStreamID: nhkNetwork, OriginalNetworkID: nhkNetwork, Version: 1,
		SectionNumber: number, LastSectionNumber: last, Services: []*ts.SDTService{},
	}
	for _, id := range services {
		sdt.Services = append(sdt.Services, &ts.SDTService{
			ServiceID: id, HasServiceDescriptor: true, ServiceType: 0x01, ProviderName: "", Name: "テレビ" + strconv.Itoa(int(id)),
		})
	}

	return sdt
}

// grTV は、チューナーサーバーの地上波のテレビのサービス。
func grTV(serviceID int) *tunerserver.Service {
	return &tunerserver.Service{
		ID: int64(nhkNetwork*100000 + serviceID), ServiceID: serviceID, NetworkID: nhkNetwork, Name: "GR", Type: 0x01,
		LogoID: nil, RemoteControlKeyID: nil, Channel: &tunerserver.ChannelRef{Type: "GR", Channel: "27"},
	}
}

// TestTerrestrialCollector は、地上波の SDT[actual] のセクションが揃ったら、サービス記述子のあるサービスを DB に書くことを確認する。
func TestTerrestrialCollector(t *testing.T) {
	t.Parallel()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	q := sqlc.New(pool)
	clk := clocktest.NewFake(time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC))
	collector := lineup.NewTerrestrialCollector(clk, slog.New(slog.DiscardHandler))

	// 衛星、SDT[other]、サービス記述子のない (ロゴの対応だけの) SDT は使わない。
	bs := sdtSection(0, 0, 101)
	bs.OriginalNetworkID = 4
	collector.Observe(bs)
	other := sdtSection(0, 0, 1024)
	other.Actual = false
	collector.Observe(other)
	logoOnly := sdtSection(0, 0, 1024)
	logoOnly.Services[0].HasServiceDescriptor = false
	collector.Observe(logoOnly)
	// 2 つのセクションのうち 1 つだけでは、まだ組み上がらない。
	collector.Observe(sdtSection(0, 1, 1024))
	collector.Flush(t.Context(), q)
	got, err := lineup.LoadTerrestrial(t.Context(), q)
	require.NoError(t, err)
	assert.Empty(t, got)

	collector.Observe(sdtSection(1, 1, 1025))
	collector.Flush(t.Context(), q)
	got, err = lineup.LoadTerrestrial(t.Context(), q)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, uint16(nhkNetwork), got[0].NetworkID)
	// SDT のサービス名も書き、読み直せる (#2034)。
	assert.Equal(t, []lineup.Service{
		{ServiceID: 1024, ServiceType: 0x01, Name: "テレビ1024"}, {ServiceID: 1025, ServiceType: 0x01, Name: "テレビ1025"},
	}, got[0].Services)
}

// TestCheckerTerrestrial は、地上波のサービスがチューナーサーバーと食い違ったら、管理者に 1 回だけ通知し、
// 同じになったら忘れて、また食い違ったら通知することを確認する (#1519)。
func TestCheckerTerrestrial(t *testing.T) {
	t.Parallel()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	q := sqlc.New(pool)
	clk := clocktest.NewFake(time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC))
	createAdmin(t, pool, clk)
	collector := lineup.NewTerrestrialCollector(clk, slog.New(slog.DiscardHandler))
	collector.Observe(sdtSection(0, 0, 1024, 1025))
	collector.Flush(t.Context(), q)
	tuner := new(fakeServices)
	checker := lineup.NewChecker(pool, tuner, clk, slog.New(slog.DiscardHandler), 0)

	// チューナーサーバーにないネットワークは比較しない。
	tuner.set(bsTV(101))
	require.NoError(t, checker.Check(t.Context()))
	assert.Empty(t, lineupNotifications(t, pool))

	// 放送にあってチューナーサーバーにない局 (1025) があれば、通知する。続いている間は繰り返さない。
	tuner.set(grTV(1024))
	require.NoError(t, checker.Check(t.Context()))
	require.NoError(t, checker.Check(t.Context()))
	got := lineupNotifications(t, pool)
	require.Len(t, got, 1)
	assert.Equal(t, map[string]any{
		keyKind: "GR", "networkId": float64(nhkNetwork), "channel": "27", "added": float64(1), "removed": float64(0), "url": systemURL,
		"addedServices": []any{"テレビ1025（サービス 1025）"}, "removedServices": []any{},
	}, got[0])

	// スキャンし直して同じになれば忘れ、また食い違ったら通知する。
	tuner.set(grTV(1024), grTV(1025))
	require.NoError(t, checker.Check(t.Context()))
	tuner.set(grTV(1024))
	require.NoError(t, checker.Check(t.Context()))
	assert.Len(t, lineupNotifications(t, pool), 2)
}

// TestCheckerTerrestrialRescanned は、スキャンし直して増えた局を、その後に放送を読むまで、終わった局と通知しないことを確認する。
// 放送を読んでも載っていなければ、通知する。
func TestCheckerTerrestrialRescanned(t *testing.T) {
	t.Parallel()

	type step struct {
		// observe は、チューナーサーバーの一覧を読む前に、放送から読むサービス。nil なら読まない。
		observe []uint16
		tuner   []*tunerserver.Service
		// want は、この回までに届いた通知の数。
		want int
	}
	tests := []struct {
		name  string
		steps []step
	}{
		{name: "a service is added", steps: []step{
			{observe: []uint16{1024}, tuner: []*tunerserver.Service{grTV(1024)}, want: 0},
			{observe: nil, tuner: []*tunerserver.Service{grTV(1024), grTV(1025)}, want: 0},
			{observe: nil, tuner: []*tunerserver.Service{grTV(1024), grTV(1025)}, want: 0},
			{observe: []uint16{1024}, tuner: []*tunerserver.Service{grTV(1024), grTV(1025)}, want: 1},
		}},
		{name: "a network is added", steps: []step{
			{observe: []uint16{1024}, tuner: []*tunerserver.Service{bsTV(101)}, want: 0},
			{observe: nil, tuner: []*tunerserver.Service{grTV(1024), grTV(1025)}, want: 0},
			{observe: []uint16{1024}, tuner: []*tunerserver.Service{grTV(1024), grTV(1025)}, want: 1},
		}},
		{name: "a network comes back", steps: []step{
			{observe: []uint16{1024, 1025}, tuner: []*tunerserver.Service{grTV(1024), grTV(1025)}, want: 0},
			{observe: []uint16{1024}, tuner: []*tunerserver.Service{bsTV(101)}, want: 0},
			{observe: nil, tuner: []*tunerserver.Service{grTV(1024), grTV(1025)}, want: 0},
		}},
		{name: "a service is lost by the rescan", steps: []step{
			{observe: []uint16{1024, 1025}, tuner: []*tunerserver.Service{grTV(1024), grTV(1025)}, want: 0},
			{observe: nil, tuner: []*tunerserver.Service{grTV(1024)}, want: 1},
		}},
		{name: "a service ended before the rescan", steps: []step{
			{observe: []uint16{1024}, tuner: []*tunerserver.Service{grTV(1024), grTV(1025)}, want: 1},
			// 別の局が増えても、同じ食い違いを通知し直さない。
			{observe: nil, tuner: []*tunerserver.Service{grTV(1024), grTV(1025), grTV(1026)}, want: 1},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
			require.NoError(t, err)
			t.Cleanup(pool.Close)
			clk := clocktest.NewFake(time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC))
			createAdmin(t, pool, clk)
			tuner := new(fakeServices)
			checker := lineup.NewChecker(pool, tuner, clk, slog.New(slog.DiscardHandler), 0)
			for i, s := range tt.steps {
				clk.Advance(time.Hour)
				if s.observe != nil {
					collector := lineup.NewTerrestrialCollector(clk, slog.New(slog.DiscardHandler))
					collector.Observe(sdtSection(0, 0, s.observe...))
					collector.Flush(t.Context(), sqlc.New(pool))
					clk.Advance(time.Minute)
				}
				tuner.set(s.tuner...)
				require.NoError(t, checker.Check(t.Context()))
				assert.Len(t, lineupNotifications(t, pool), s.want, "step %d", i)
			}
		})
	}
}
