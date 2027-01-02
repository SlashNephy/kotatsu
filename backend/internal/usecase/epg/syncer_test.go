package epg_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
)

const (
	waitFor = 10 * time.Second
	tick    = 20 * time.Millisecond
)

// runSyncer は、ctx が終わるまで syncer を動かす。テストの終わりに止まったことを確認する。
func runSyncer(t *testing.T, syncer *epg.Syncer) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- syncer.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		assert.NoError(t, <-done)
	})
}

// TestSyncerAppliesEvents は、イベントで届いた番組の追加、更新、削除が、全量の照合を待たずに反映されることを確認する。
// 反映のたびに、変更の通知のバージョンが上がる。
func TestSyncerAppliesEvents(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	syncer := epg.NewSyncer(f.reconciler, f.client, clocktest.NewFake(testNow()), slog.New(slog.DiscardHandler), &epg.SyncerOptions{
		// 全量の照合で反映されないよう、間隔を長くする。
		FullSyncInterval: time.Hour,
		BatchWindow:      50 * time.Millisecond,
	})
	runSyncer(t, syncer)
	require.Eventually(t, func() bool {
		return f.fake.EventSubscribers() == 1 && f.count(t, "SELECT count(*) FROM programs") == fixturePrograms
	}, waitFor, tick)

	tests := []struct {
		name   string
		change func(t *testing.T)
		query  string
		args   []any
	}{
		{
			name: "create",
			change: func(t *testing.T) {
				t.Helper()
				f.fake.AddProgram(&faketuner.Program{
					ID: programID(100), EventID: 100, ServiceID: grServiceID, NetworkID: grNetworkID,
					StartAt: testNow().Add(6 * time.Hour).UnixMilli(), Duration: time.Hour.Milliseconds(),
					IsFree: true, Name: "追加した番組", Description: "",
				})
			},
			query: "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 100 AND name = '追加した番組'",
			args:  []any{serviceID()},
		},
		{
			name: "update",
			change: func(t *testing.T) {
				t.Helper()
				require.NoError(t, f.fake.ExtendProgram(programID(7), 30*time.Minute))
			},
			query: "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 7 AND end_at = $2",
			args:  []any{serviceID(), programStart(9)},
		},
		{
			name: "remove",
			change: func(t *testing.T) {
				t.Helper()
				require.NoError(t, f.fake.RemoveProgram(programID(5)))
			},
			query: "SELECT 1 - count(*) FROM programs WHERE service_id = $1 AND event_id = 5",
			args:  []any{serviceID()},
		},
	}
	// 順に変えていくので、並行にはしない。
	for _, tt := range tests {
		before := f.count(t, "SELECT coalesce(max(version), 0) FROM epg_changes")
		tt.change(t)
		require.Eventually(t, func() bool {
			return f.count(t, tt.query, tt.args...) == 1
		}, waitFor, tick, tt.name)
		assert.Greater(t, f.count(t, "SELECT coalesce(max(version), 0) FROM epg_changes"), before, tt.name)
	}
}

// TestSyncerSyncsAllPeriodically は、イベントで届かない削除が、定期的な全量の照合で反映されることを確認する。
func TestSyncerSyncsAllPeriodically(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	syncer := epg.NewSyncer(f.reconciler, f.client, clock.Real{}, slog.New(slog.DiscardHandler), &epg.SyncerOptions{
		FullSyncInterval: 100 * time.Millisecond,
	})
	runSyncer(t, syncer)
	require.Eventually(t, func() bool {
		return f.count(t, "SELECT count(*) FROM programs") == fixturePrograms
	}, waitFor, tick)

	require.NoError(t, f.fake.ForgetProgram(programID(5)))
	require.Eventually(t, func() bool {
		return f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 5", serviceID()) == 0
	}, waitFor, tick)
}

// countingUpstream は、全量の取得の回数を数える。
type countingUpstream struct {
	epg.Upstream

	fullFetches atomic.Int32
}

func (u *countingUpstream) Programs(ctx context.Context, query *tunerserver.ProgramsQuery) ([]*tunerserver.Program, error) {
	if query == nil {
		u.fullFetches.Add(1)
	}

	return u.Upstream.Programs(ctx, query)
}

// failingEvents は、イベントストリームを開くたびに失敗し、開こうとした時刻を記録する。
type failingEvents struct {
	mu    sync.Mutex
	calls []time.Time
}

func (e *failingEvents) OpenEvents(context.Context) (tunerserver.EventStream, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls = append(e.calls, time.Now())

	return nil, errors.New("connection refused")
}

func (e *failingEvents) snapshot() []time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()

	return append([]time.Time{}, e.calls...)
}

// TestSyncerBacksOffWhileReconnecting は、接続し直しが続くときに待つ時間を延ばし、
// 全量の照合を下限の間隔より頻繁には行わないことを確認する (設計書 3.3)。
func TestSyncerBacksOffWhileReconnecting(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	upstream := &countingUpstream{Upstream: f.client}
	events := &failingEvents{}
	const (
		initial = 20 * time.Millisecond
		maximum = 80 * time.Millisecond
	)
	reconciler := epg.NewReconciler(f.pool, upstream, clock.Real{}, func(context.Context, pgx.Tx) error { return nil })
	syncer := epg.NewSyncer(reconciler, events, clock.Real{}, slog.New(slog.DiscardHandler), &epg.SyncerOptions{
		MinFullSyncInterval: time.Hour,
		BackoffInitial:      initial,
		BackoffMax:          maximum,
	})
	runSyncer(t, syncer)
	require.Eventually(t, func() bool { return len(events.snapshot()) >= 6 }, waitFor, tick)

	calls := events.snapshot()
	// 待つ時間は 20ms、40ms、80ms と倍になり、上限の 80ms で止まる。
	for i, want := range []time.Duration{initial, 2 * initial, maximum, maximum, maximum} {
		assert.GreaterOrEqual(t, calls[i+1].Sub(calls[i]), want, "wait before reconnect %d", i+1)
	}
	// 接続し直しても、下限の間隔 (1 時間) が過ぎるまで全量は取得し直さない。
	assert.Equal(t, int32(1), upstream.fullFetches.Load())
}

// TestSyncerNotifiesTunerEvents は、チューナーのイベントが届くと OnTunerEvent を呼ぶことを確認する (設計書 3.6)。
func TestSyncerNotifiesTunerEvents(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	called := make(chan struct{}, 1)
	syncer := epg.NewSyncer(f.reconciler, f.client, clocktest.NewFake(testNow()), slog.New(slog.DiscardHandler), &epg.SyncerOptions{
		BatchWindow: 50 * time.Millisecond,
		OnTunerEvent: func() {
			select {
			case called <- struct{}{}:
			default:
			}
		},
	})
	runSyncer(t, syncer)
	require.Eventually(t, func() bool { return f.fake.EventSubscribers() == 1 }, waitFor, tick)

	f.fake.SetTuners([]*faketuner.TunerConfig{{Name: "GR0", Types: []string{"GR"}}})
	select {
	case <-called:
	case <-time.After(waitFor):
		t.Fatal("OnTunerEvent was not called")
	}
}

// flakyEvents は、最初の failures 回はイベントストリームを開くのに失敗し、その後は本物を開く。
type flakyEvents struct {
	epg.EventSource

	failures atomic.Int32
}

func (e *flakyEvents) OpenEvents(ctx context.Context) (tunerserver.EventStream, error) {
	if e.failures.Add(-1) >= 0 {
		return nil, errors.New("connection refused")
	}

	return e.EventSource.OpenEvents(ctx)
}

// TestSyncerSyncsAllAfterReconnect は、接続できない状態から戻ったら、全量の照合からやり直すことを確認する (設計書 3.7)。
func TestSyncerSyncsAllAfterReconnect(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	upstream := &countingUpstream{Upstream: f.client}
	events := &flakyEvents{EventSource: f.client}
	events.failures.Store(3)
	reconciler := epg.NewReconciler(f.pool, upstream, clock.Real{}, func(context.Context, pgx.Tx) error { return nil })
	syncer := epg.NewSyncer(reconciler, events, clock.Real{}, slog.New(slog.DiscardHandler), &epg.SyncerOptions{
		// 接続できない間に下限の間隔が過ぎるようにする。
		MinFullSyncInterval: 10 * time.Millisecond,
		BackoffInitial:      20 * time.Millisecond,
	})
	runSyncer(t, syncer)

	require.Eventually(t, func() bool { return f.fake.EventSubscribers() == 1 }, waitFor, tick)
	// 接続に失敗した 3 回と、つながった後に、全量を取得し直す。
	require.Eventually(t, func() bool { return upstream.fullFetches.Load() >= 4 }, waitFor, tick)
}

// changingEvents は、at 回目にイベントストリームを開く直前に change を呼ぶ。closeFirst なら、最初のストリームはすぐに終わる。
type changingEvents struct {
	epg.EventSource

	opened     atomic.Int32
	at         int32
	change     func()
	closeFirst bool
}

func (e *changingEvents) OpenEvents(ctx context.Context) (tunerserver.EventStream, error) {
	n := e.opened.Add(1)
	if n == e.at {
		e.change()
	}
	if n == 1 && e.closeFirst {
		return closedStream{}, nil
	}

	return e.EventSource.OpenEvents(ctx)
}

// closedStream は、すぐに終わるイベントストリーム。
type closedStream struct{}

var _ tunerserver.EventStream = closedStream{}

func (closedStream) Next() (*tunerserver.Event, error) { return nil, io.EOF }

func (closedStream) Close() error { return nil }

// TestSyncerCatchesChangesBeforeSubscribing は、イベントを購読していない間に変わった番組を、次の定期の照合を待たずに反映することを確認する。
// 購読する前の変化は、チューナーサーバーがイベントで送り直さない。
func TestSyncerCatchesChangesBeforeSubscribing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		at         int32
		closeFirst bool
	}{
		{name: "最初に購読する直前", at: 1, closeFirst: false},
		{name: "全量の照合の下限の間隔より短い間につなぎ直す直前", at: 2, closeFirst: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			events := &changingEvents{EventSource: f.client, at: tt.at, closeFirst: tt.closeFirst, change: func() {
				assert.NoError(t, f.fake.ExtendProgram(programID(7), 30*time.Minute))
			}}
			// 時計を止めて、つなぎ直したときに、全量の照合から下限の間隔が経っていないようにする。
			syncer := epg.NewSyncer(f.reconciler, events, clocktest.NewFake(testNow()), slog.New(slog.DiscardHandler), &epg.SyncerOptions{
				FullSyncInterval:    time.Hour,
				MinFullSyncInterval: 200 * time.Millisecond,
				BatchWindow:         20 * time.Millisecond,
				BackoffInitial:      20 * time.Millisecond,
			})
			runSyncer(t, syncer)

			require.Eventually(t, func() bool {
				return f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 7 AND end_at = $2", serviceID(), programStart(9)) == 1
			}, waitFor, tick)
		})
	}
}

// failOnceUpstream は、サービスを指定した番組の取得を、最初の 1 回だけ失敗させる。
type failOnceUpstream struct {
	epg.Upstream

	failed atomic.Bool
}

func (u *failOnceUpstream) Programs(ctx context.Context, query *tunerserver.ProgramsQuery) ([]*tunerserver.Program, error) {
	if query != nil && u.failed.CompareAndSwap(false, true) {
		return nil, errors.New("temporary failure")
	}

	return u.Upstream.Programs(ctx, query)
}

// TestSyncerSyncsAllAfterApplyFailure は、イベントの反映に失敗したら、全量の照合から下限の間隔が経っていなくても、
// つなぎ直したときに全量を照合して、失ったイベントの変化を反映することを確認する (#2718)。
// つなぎ直してもチューナーサーバーは同じイベントを送り直さないので、全量を照合しないと、次の定期の照合まで反映されない。
func TestSyncerSyncsAllAfterApplyFailure(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	upstream := &failOnceUpstream{Upstream: f.client}
	reconciler := epg.NewReconciler(f.pool, upstream, f.clock, func(context.Context, pgx.Tx) error { return nil })
	// 時計を止めて、つなぎ直したときに、全量の照合から下限の間隔が経っていないようにする。
	syncer := epg.NewSyncer(reconciler, f.client, clocktest.NewFake(testNow()), slog.New(slog.DiscardHandler), &epg.SyncerOptions{
		FullSyncInterval: time.Hour,
		BatchWindow:      20 * time.Millisecond,
		BackoffInitial:   20 * time.Millisecond,
	})
	runSyncer(t, syncer)
	require.Eventually(t, func() bool {
		return f.fake.EventSubscribers() == 1 && f.count(t, "SELECT count(*) FROM programs") == fixturePrograms
	}, waitFor, tick)

	f.fake.AddProgram(&faketuner.Program{
		ID: programID(100), EventID: 100, ServiceID: grServiceID, NetworkID: grNetworkID,
		StartAt: testNow().Add(6 * time.Hour).UnixMilli(), Duration: time.Hour.Milliseconds(),
		IsFree: true, Name: "追加した番組", Description: "",
	})
	require.Eventually(t, upstream.failed.Load, waitFor, tick)
	require.Eventually(t, func() bool {
		return f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 100", serviceID()) == 1
	}, waitFor, tick)
}

// TestSyncAllWithNULInProgram は、番組の文字列に、PostgreSQL に保存できない NUL が入っていても、番組表の全体を同期できることを確認する。
func TestSyncAllWithNULInProgram(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.fake.AddProgram(&faketuner.Program{
		ID: programID(100), EventID: 100, ServiceID: grServiceID, NetworkID: grNetworkID,
		StartAt: testNow().Add(6 * time.Hour).UnixMilli(), Duration: time.Hour.Milliseconds(),
		IsFree: true, Name: "NUL の入った\x00番組", Description: "概要\x00",
	})
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, fixturePrograms+1, f.count(t, "SELECT count(*) FROM programs"))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM programs WHERE name = 'NUL の入った番組' AND description = '概要'"))
}

// TestSyncerSyncsServicesOnServiceEvents は、サービスのイベントでは、全量を照合せずに、サービスの一覧と、
// 増えたか変わったサービスの番組だけを照合することを確認する (#2035)。
// Mirakurun 互換のチューナーサーバーは、EPG の取得が進むたびに service の update を送るので、そのたびに全量を照合すると、
// 全量の照合の間隔によらず、数十秒ごとに全量を読むことになる。
func TestSyncerSyncsServicesOnServiceEvents(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	// later は、始めはチューナーサーバーの一覧になく、後から増えるサービス。
	later := faketuner.ServiceItemID(grNetworkID+2, 0x0410)
	f.fake.SetServiceMissing(later, true)
	upstream := &countingUpstream{Upstream: f.client}
	reconciler := epg.NewReconciler(f.pool, upstream, f.clock, func(context.Context, pgx.Tx) error { return nil })
	syncer := epg.NewSyncer(reconciler, f.client, clock.Real{}, slog.New(slog.DiscardHandler), &epg.SyncerOptions{
		// 全量の照合で反映されないよう、間隔を長くする。
		FullSyncInterval: time.Hour,
		BatchWindow:      50 * time.Millisecond,
	})
	runSyncer(t, syncer)
	require.Eventually(t, func() bool {
		return f.fake.EventSubscribers() == 1 && f.count(t, "SELECT count(*) FROM programs") == fixturePrograms-14
	}, waitFor, tick)
	require.Equal(t, int32(1), upstream.fullFetches.Load())

	// 全量を照合すれば消える番組を、イベントを送らずに消しておき、全量を照合していないことを確認する。
	// 名前を変えるサービスの番組は照合し直すので、別のサービスの番組を消す。
	quiet := faketuner.ServiceItemID(grNetworkID+1, 0x0408)
	require.NoError(t, f.fake.ForgetProgram(faketuner.ProgramID(grNetworkID+1, 0x0408, 5)))

	// 名前などを変えない service の update (EPG の取得が進んだ通知) が続いても、全量を照合しない。
	for range 3 {
		require.NoError(t, f.fake.UpdateService(serviceID(), ""))
	}
	// 名前が変わったサービスは、DB に書く。
	require.NoError(t, f.fake.UpdateService(serviceID(), "こたつテスト1 改"))
	require.Eventually(t, func() bool {
		return f.count(t, "SELECT count(*) FROM services WHERE id = $1 AND name = 'こたつテスト1 改'", serviceID()) == 1
	}, waitFor, tick)

	// 増えたサービスは、そのサービスの番組を取り込む。
	f.fake.SetServiceMissing(later, false)
	require.NoError(t, f.fake.UpdateService(later, ""))
	require.Eventually(t, func() bool {
		return f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1", later) == 14
	}, waitFor, tick)

	assert.Equal(t, int32(1), upstream.fullFetches.Load())
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 5", quiet))
}

// epgChangedEvents は、ストリームを開くと、番組表の全体が変わったかもしれないイベントを 1 つ送る (EDCB の EPG の読み込み直し)。
type epgChangedEvents struct{}

func (epgChangedEvents) OpenEvents(context.Context) (tunerserver.EventStream, error) {
	return &onceStream{event: &tunerserver.Event{Type: tunerserver.EventTypeEPGChanged, ServiceID: 0}, done: make(chan struct{})}, nil
}

// onceStream は、イベントを 1 つ返した後は、閉じるまで待つ。
type onceStream struct {
	event *tunerserver.Event
	sent  bool
	done  chan struct{}
}

func (s *onceStream) Next() (*tunerserver.Event, error) {
	if !s.sent {
		s.sent = true

		return s.event, nil
	}
	<-s.done

	return nil, io.EOF
}

func (s *onceStream) Close() error {
	close(s.done)

	return nil
}

// TestSyncerSyncsAllOnEPGChangedEvents は、番組表の全体が変わったかもしれないイベントでは、全量を照合することを確認する (#2035)。
func TestSyncerSyncsAllOnEPGChangedEvents(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	upstream := &countingUpstream{Upstream: f.client}
	reconciler := epg.NewReconciler(f.pool, upstream, f.clock, func(context.Context, pgx.Tx) error { return nil })
	syncer := epg.NewSyncer(reconciler, epgChangedEvents{}, clock.Real{}, slog.New(slog.DiscardHandler), &epg.SyncerOptions{
		FullSyncInterval: time.Hour,
		BatchWindow:      10 * time.Millisecond,
	})
	runSyncer(t, syncer)
	// 接続したときの 1 回と、イベントでの 1 回。
	require.Eventually(t, func() bool { return upstream.fullFetches.Load() == 2 }, waitFor, tick)
}
