package watch_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertest"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/usecase/watch"
)

// count は、テーブル table の行の数を返す。
func (f *fixture) count(t *testing.T, table string) int {
	t.Helper()

	var n int
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT count(*) FROM `+table).Scan(&n))

	return n
}

// advanceTo は、時計を now まで進める。
func (f *fixture) advanceTo(now time.Time) {
	f.clock.Advance(now.Sub(f.clock.Now()))
}

// TestNotifyWorkerRecordsOutput は、通知のジョブが、通知した数と片付けた数をジョブの出力に残し、
// 同じ時刻にもう一度動かしても、通知も片付けもしないことを確認する (#2350)。
func TestNotifyWorkerRecordsOutput(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	require.NoError(t, jobs.Migrate(t.Context(), slog.New(slog.DiscardHandler), f.pool))
	// 12:25 には、alice の 12:30 の番組 (既定の 5 分前) と、bob の 12:30 の番組 (30 分前) を通知する。
	// alice の 13:30 の番組はまだ通知しない。EPG から消した 13:00 の番組は片付ける。
	f.reserve(t, "alice", 4)
	f.reserve(t, "bob", 4)
	f.reserve(t, "alice", 6)
	f.reserve(t, "alice", 5)
	_, err := f.pool.Exec(t.Context(), `DELETE FROM programs WHERE service_id = $1 AND event_id = 5`, serviceID())
	require.NoError(t, err)
	f.advanceTo(at(12, 25))

	worker := rivertest.NewWorker(t, riverpgxv5.New(nil), &river.Config{}, watch.NewNotifyWorker(f.notifier))
	for _, want := range []map[string]int64{{"notified": 2, "pruned": 1}, {"notified": 0, "pruned": 0}} {
		tx, err := f.pool.Begin(t.Context())
		require.NoError(t, err)
		result, err := worker.Work(t.Context(), t, tx, watch.NotifyArgs{}, nil)
		require.NoError(t, err)
		assert.Equal(t, river.EventKindJobCompleted, result.EventKind)
		var got map[string]int64
		require.NoError(t, json.Unmarshal(result.Job.Output(), &got))
		assert.Equal(t, want, got)
		require.NoError(t, tx.Commit(t.Context()))
	}
	assert.Equal(t, []sentEvent{reminder("alice", 4), reminder("bob", 4)}, sortedByUser(f.sent(t)))
	assert.Equal(t, 1, f.count(t, "watch_reservations"), "the reservation that is not due yet remains")
}

// sortedByUser は、同じ時刻に記録した通知を、受け取るユーザーの名前の順に並べる。
func sortedByUser(events []sentEvent) []sentEvent {
	return slices.SortedFunc(slices.Values(events), func(a, b sentEvent) int { return strings.Compare(a.User, b.User) })
}

// TestNotifyRollsBackWhenEmitFails は、通知を記録できなければ、視聴予約を消したことも、通知済みとした記録も戻し、
// 記録できるようになってから動かせば、一度だけ通知することを確認する (#2350)。
func TestNotifyRollsBackWhenEmitFails(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.reserve(t, "alice", 4)
	f.advanceTo(at(12, 25))
	_, err := f.pool.Exec(t.Context(), `
CREATE FUNCTION reject_notification() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	RAISE EXCEPTION 'rejected by the test' USING ERRCODE = 'check_violation';
END;
$$;
CREATE TRIGGER reject_notification BEFORE INSERT ON notification_events FOR EACH ROW EXECUTE FUNCTION reject_notification();`)
	require.NoError(t, err)

	_, _, err = f.notifier.Notify(t.Context())
	require.Error(t, err)
	assert.Empty(t, f.sent(t))
	assert.Equal(t, 1, f.count(t, "watch_reservations"))
	assert.Zero(t, f.count(t, "watch_rule_dismissals"))

	_, err = f.pool.Exec(t.Context(), `DROP TRIGGER reject_notification ON notification_events`)
	require.NoError(t, err)
	for _, want := range []int{1, 0} {
		notified, _, err := f.notifier.Notify(t.Context())
		require.NoError(t, err)
		assert.Equal(t, want, notified)
	}
	assert.Equal(t, []sentEvent{reminder("alice", 4)}, f.sent(t))
}

// TestNotifyConcurrently は、通知の処理が同時に動いても、視聴予約ごとに一度だけ通知することを確認する (#2350)。
// 視聴予約の行をロックしておき、2 つの処理がどちらもロックを待ってから、ロックを外す。
func TestNotifyConcurrently(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.reserve(t, "alice", 4)
	f.reserve(t, "bob", 4)
	f.advanceTo(at(12, 25))
	lock, err := f.pool.Begin(t.Context())
	require.NoError(t, err)
	// 途中で失敗しても、ロックを外し、通知の処理が終わってからテストを終える。
	defer func() { _ = lock.Rollback(context.Background()) }()
	_, err = lock.Exec(t.Context(), `SELECT 1 FROM watch_reservations FOR UPDATE`)
	require.NoError(t, err)

	const workers = 2
	notified := make([]int, workers)
	var wg sync.WaitGroup
	defer wg.Wait()
	for i := range workers {
		wg.Go(func() {
			n, _, err := f.notifier.Notify(t.Context())
			assert.NoError(t, err)
			notified[i] = n
		})
	}
	require.Eventually(t, func() bool {
		var waiting int
		err := f.pool.QueryRow(t.Context(),
			`SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting)

		return err == nil && waiting == workers
	}, 10*time.Second, 10*time.Millisecond, "both notifiers wait for the lock")
	require.NoError(t, lock.Commit(t.Context()))
	wg.Wait()

	assert.Equal(t, 2, notified[0]+notified[1])
	assert.Equal(t, []sentEvent{reminder("alice", 4), reminder("bob", 4)}, sortedByUser(f.sent(t)))
	assert.Zero(t, f.count(t, "watch_reservations"))
	assert.Equal(t, 2, f.count(t, "watch_rule_dismissals"))
}

// TestNotifyWorkerOutputFailure は、通知を記録した後でジョブの出力を残せずにエラーになっても、
// もう一度動かしたときに、同じ視聴予約を二度は通知しないことを確認する (#2350)。
// River の外で Work を呼ぶと、出力を残す先がないので、出力を残すところで失敗する。
func TestNotifyWorkerOutputFailure(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.reserve(t, "alice", 4)
	f.advanceTo(at(12, 25))
	worker := watch.NewNotifyWorker(f.notifier)
	job := &river.Job[watch.NotifyArgs]{JobRow: new(rivertype.JobRow), Args: watch.NotifyArgs{}}

	for range 2 {
		require.Error(t, worker.Work(t.Context(), job))
	}
	assert.Equal(t, []sentEvent{reminder("alice", 4)}, f.sent(t))
}

// TestNotifyFollowsChanges は、視聴予約を付けた後に放送の時刻や通知の設定が変わったら、変わった後の時刻に通知することを確認する (#2350)。
func TestNotifyFollowsChanges(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(t *testing.T, f *fixture)
		steps  []step
	}{
		{
			name: "放送の開始が 30 分遅れた",
			change: func(t *testing.T, f *fixture) {
				t.Helper()
				_, err := f.pool.Exec(t.Context(),
					`UPDATE programs SET start_at = start_at + interval '30 minutes', end_at = end_at + interval '30 minutes' WHERE service_id = $1 AND event_id = 5`,
					serviceID())
				require.NoError(t, err)
			},
			steps: []step{
				{now: at(12, 55), wantSent: []sentEvent{}},
				{now: at(13, 25), wantSent: []sentEvent{reminder("alice", 5)}},
			},
		},
		{
			name: "通知を 30 分前に送る設定にした",
			change: func(t *testing.T, f *fixture) {
				t.Helper()
				_, err := watch.SetReminderMinutes(t.Context(), f.pool, f.clock, f.users["alice"], 30)
				require.NoError(t, err)
			},
			steps: []step{
				{now: at(12, 29), wantSent: []sentEvent{}},
				{now: at(12, 30), wantSent: []sentEvent{reminder("alice", 5)}},
			},
		},
		{
			name: "通知を放送の開始に送る設定にした",
			change: func(t *testing.T, f *fixture) {
				t.Helper()
				_, err := watch.SetReminderMinutes(t.Context(), f.pool, f.clock, f.users["alice"], 0)
				require.NoError(t, err)
			},
			steps: []step{
				{now: at(12, 55), wantSent: []sentEvent{}},
				{now: at(13, 0).Add(-time.Second), wantSent: []sentEvent{}},
				{now: at(13, 0), wantSent: []sentEvent{reminder("alice", 5)}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.reserve(t, "alice", 5)
			tt.change(t, f)
			before := 0
			for _, s := range tt.steps {
				f.advanceTo(s.now)
				notified, _, err := f.notifier.Notify(t.Context())
				require.NoError(t, err)
				all := f.sent(t)
				assert.Equal(t, s.wantSent, all[before:], s.now.Format(time.TimeOnly))
				assert.Equal(t, len(s.wantSent), notified, s.now.Format(time.TimeOnly))
				before = len(all)
			}
		})
	}
}
