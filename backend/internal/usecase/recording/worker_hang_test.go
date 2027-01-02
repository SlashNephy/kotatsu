package recording_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
)

// hangTimeout は、詰まった問い合わせを打ち切るまでの時間。
const hangTimeout = 200 * time.Millisecond

// hangLeaseTTL は、DB への接続を詰まらせるテストの、担当のリースの長さ。
const hangLeaseTTL = 10 * time.Second

// hangingWorker は、DB への接続を詰まらせられる mikan を動かす。返す関数は、mikan を止め、Run が返ったら閉じるチャンネルを返す。
func (f *fixture) hangingWorker(t *testing.T, session recording.Session) (*databasetest.Switch, func() <-chan struct{}) {
	t.Helper()

	db := databasetest.NewSwitch(t, f.pool)
	worker := recording.NewWorker(db.Pool, f.clock, id.New(), slog.New(slog.DiscardHandler), session, recording.NewRecordingLeases(db.Pool),
		&recording.WorkerOptions{
			LeaseTTL: hangLeaseTTL, RenewInterval: 20 * time.Millisecond, AcquireInterval: 50 * time.Millisecond,
			HandoverTimeout: shortHandoverTimeout, ReleaseCooldown: 0, DatabaseTimeout: hangTimeout, DatabaseClock: false, PollOnly: true, PollInterval: 50 * time.Millisecond,
			DeferAcquire: nil, OnCooldown: nil,
		})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		assert.NoError(t, worker.Run(ctx))
	}()
	// プールを閉じる前に、mikan が止まるのを待つ。
	t.Cleanup(func() {
		cancel()
		<-done
	})

	return db, func() <-chan struct{} {
		cancel()

		return done
	}
}

// waitForAcquire は、mikan が担当を取って録画を始め、started に通知するのを待つ。
// テストの DB が混んでいると、担当を取る問い合わせが、DB では成功したのに、hangTimeout で打ち切られることがある。その担当はリースが切れるまで
// 再取得できないので、録画が始まらなければ、リースの長さずつ時計を進める。
func (f *fixture) waitForAcquire(t *testing.T, started <-chan struct{}) {
	t.Helper()

	timeout := time.After(waitTimeout)
	for {
		select {
		case <-started:
			return
		case <-timeout:
			t.Fatal("the mikan did not acquire the assignment")
		case <-time.After(5 * hangTimeout):
			f.clock.Advance(hangLeaseTTL)
		}
	}
}

// TestWorkerAcquiresAfterDatabaseHangs は、担当を取る問い合わせが、DB への接続が応答のないまま詰まって返らなくても、打ち切ってやり直し、
// DB が戻ったら担当を取ることを確認する。打ち切らないと、OS が接続を切るまで、どの担当も取れない。
func TestWorkerAcquiresAfterDatabaseHangs(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	started := make(chan struct{}, 1)
	db, _ := f.hangingWorker(t, func(ctx context.Context, _ *recording.Assignment) error {
		started <- struct{}{}
		<-ctx.Done()

		return nil
	})
	require.Eventually(t, func() bool { return db.Reached() > 2 }, waitTimeout, 10*time.Millisecond)

	db.Hang()
	// 変更の通知のポーリングと、担当を取る問い合わせの両方が詰まるのを待つ。
	require.Eventually(t, func() bool { return db.Hung() >= 2 }, waitTimeout, 10*time.Millisecond)
	db.Up()
	f.assignOne(t)
	f.waitForAcquire(t, started)
}

// TestWorkerStopsWhileDatabaseHangs は、録画中に DB への接続が応答のないまま詰まっていても、止まる mikan が録画をやめて止まることを確認する。
// 止まらないと、強制終了されるまで、書いているファイルを閉じられない。
func TestWorkerStopsWhileDatabaseHangs(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.assignOne(t)
	f.register(t, id.New())
	started := make(chan struct{}, 1)
	causes := make(chan error, 1)
	db, stop := f.hangingWorker(t, func(ctx context.Context, assignment *recording.Assignment) error {
		assignment.MarkOpening()
		started <- struct{}{}
		<-ctx.Done()
		causes <- context.Cause(ctx)

		return nil
	})
	f.waitForAcquire(t, started)

	db.Hang()
	require.Eventually(t, func() bool { return db.Hung() > 0 }, waitTimeout, 10*time.Millisecond)
	select {
	case <-stop():
	case <-time.After(waitTimeout):
		t.Fatal("the mikan did not stop while the database was hanging")
	}
	require.ErrorIs(t, <-causes, recording.ErrStopped)
}
