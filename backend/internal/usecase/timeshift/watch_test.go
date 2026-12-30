package timeshift_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
)

// setWhileWatching は、視聴している間だけ録る設定を変える。
func (e *env) setWhileWatching(t *testing.T, enabled bool) {
	t.Helper()

	_, err := e.pool.Exec(t.Context(), `
		INSERT INTO system_settings (id, recording_defaults, archive_retention_days, updated_at, timeshift_while_watching, timeshift_while_watching_retention_seconds)
		VALUES (1, '{}', 90, $1, $2, 1800)
		ON CONFLICT (id) DO UPDATE SET timeshift_while_watching = EXCLUDED.timeshift_while_watching`, e.clk.Now(), enabled)
	require.NoError(t, err)
}

// tenbanA と tenbanB は、配信を流している tenban のプロセスの ID を返す。
func tenbanA() uuid.UUID { return uuid.MustParse("01980000-0000-7000-8000-00000000000a") }
func tenbanB() uuid.UUID { return uuid.MustParse("01980000-0000-7000-8000-00000000000b") }

// watch は、tenbanA が地上波の i 番目のサービスの配信を今流していることを記録し、neko に通知するべきかを返す。
func (e *env) watch(t *testing.T, service int) (bool, error) {
	t.Helper()

	return e.watchOn(t, service, tenbanA())
}

// watchOn は、tenban が地上波の i 番目のサービスの配信を今流していることを記録し、neko に通知するべきかを返す。
func (e *env) watchOn(t *testing.T, service int, tenban uuid.UUID) (bool, error) {
	t.Helper()

	return e.q.TouchTimeshiftWatch(t.Context(), sqlc.TouchTimeshiftWatchParams{
		ServiceID: grService(service), WatchingUntil: e.clk.Now().Add(timeshift.WatchLease), Now: e.clk.Now(),
		Holder: tenban, ActiveUntil: e.clk.Now().Add(timeshift.ViewLease),
	})
}

// leave は、tenban が地上波の 2 番目のサービスの配信を流し終えたことを記録する。
func (e *env) leave(t *testing.T, tenban uuid.UUID) {
	t.Helper()

	_, err := e.q.DeleteTimeshiftViewer(t.Context(), sqlc.DeleteTimeshiftViewerParams{ServiceID: grService(2), Holder: tenban})
	require.NoError(t, err)
}

func (e *env) channelExists(t *testing.T, service int) bool {
	t.Helper()

	exists, err := e.q.TimeshiftChannelExists(t.Context(), grService(service))
	require.NoError(t, err)

	return exists
}

func TestSchedulerWatched(t *testing.T) {
	t.Parallel()

	e := newEnv(t)

	_, err := e.watch(t, 2)
	require.ErrorIs(t, err, pgx.ErrNoRows, "設定が切れていれば、視聴を記録しない")

	e.setWhileWatching(t, true)
	started, err := e.watch(t, 2)
	require.NoError(t, err)
	assert.True(t, started, "視聴が新しく始まった")
	started, err = e.watch(t, 2)
	require.NoError(t, err)
	assert.False(t, started, "視聴が続いている")

	runSteps(t, e, []step{
		{
			name: "視聴しているサービスの担当の行を書く", prepare: func() {},
			wantCreated: 1, wantDeleted: 0, wantChanged: true,
			want: []int64{grService(2)},
		},
		{
			name: "視聴が続いている間は、担当の行を変えない", prepare: func() { e.clk.Advance(time.Minute) },
			wantCreated: 0, wantDeleted: 0, wantChanged: false,
			want: []int64{grService(2)},
		},
		{
			name: "視聴が続いているとみなす時間を過ぎたら、録るのをやめる", prepare: func() { e.clk.Advance(2 * time.Minute) },
			wantCreated: 0, wantDeleted: 1, wantChanged: true,
			want: []int64{},
		},
	})
	assert.True(t, e.channelExists(t, 2), "残す時間の間は、バッファを再生できる")
	channels, err := e.q.ListTimeshiftChannels(t.Context())
	require.NoError(t, err)
	assert.Empty(t, channels, "視聴している間だけ録るチャンネルは、管理者の設定に出さない")

	started, err = e.watch(t, 2)
	require.NoError(t, err)
	assert.True(t, started, "残す時間の間に戻ったら、視聴が新しく始まったものとして通知する")
	_, err = e.scheduler.RunOnce(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []int64{grService(2)}, assignedServices(t, e.pool))

	e.clk.Advance(timeshift.WatchLease + timeshift.WatchKeep + time.Second)
	_, err = e.scheduler.RunOnce(t.Context())
	require.NoError(t, err)
	assert.Empty(t, assignedServices(t, e.pool))
	assert.False(t, e.channelExists(t, 2), "残す時間を過ぎたら、チャンネルを消してバッファを破棄させる")
}

func TestSchedulerWatchedKeepsConfiguredChannels(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	e.setWhileWatching(t, true)
	e.configure(t, 0)
	_, err := e.watch(t, 0)
	require.NoError(t, err)
	_, err = e.watch(t, 1)
	require.NoError(t, err)

	_, err = e.scheduler.RunOnce(t.Context())
	require.NoError(t, err)
	assert.ElementsMatch(t, []int64{grService(0), grService(1)}, assignedServices(t, e.pool))

	e.setWhileWatching(t, false)
	_, err = e.scheduler.RunOnce(t.Context())
	require.NoError(t, err)
	assert.True(t, e.channelExists(t, 0), "管理者の設定したチャンネルは消さない")
	assert.False(t, e.channelExists(t, 1), "設定を切ったら、視聴している間だけ録るチャンネルを消す")
}

// TestSchedulerWatchedPriority は、視聴している間だけ録るサービスの担当だけを、配信を流している間に限って、
// ライブ視聴と同じ優先度にすることを確認する (設計書 1.6、#2664)。
// 行の種類が変わるか、配信を流し終えるか、また流し始めたら、担当の行は残したまま、優先度だけを変える。
func TestSchedulerWatchedPriority(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	e.setWhileWatching(t, true)
	e.configure(t, 0)
	// 管理者が選んだ 0 番目と、選んでいない 2 番目を視聴する。
	for _, service := range []int{0, 2} {
		_, err := e.watch(t, service)
		require.NoError(t, err)
	}
	assignmentIDs := func() map[int64]uuid.UUID {
		rows, err := e.q.ListTimeshiftAssignments(t.Context())
		require.NoError(t, err)
		got := make(map[int64]uuid.UUID, len(rows))
		for _, row := range rows {
			got[row.ServiceID] = row.ID
		}

		return got
	}
	var created map[int64]uuid.UUID
	watchOn := func(tenban uuid.UUID) {
		_, err := e.watchOn(t, 2, tenban)
		require.NoError(t, err)
	}

	steps := []struct {
		name              string
		prepare           func()
		wantReprioritized int
		wantChanged       bool
		want              map[int64]int32
	}{
		{
			name:              "管理者が選んだサービスは、視聴していても常に録る優先度にし、視聴している間だけ録るサービスは視聴と同じ優先度にする",
			prepare:           func() {},
			wantReprioritized: 0, wantChanged: true,
			want: map[int64]int32{grService(0): timeshift.Priority, grService(2): timeshift.WatchPriority},
		},
		{
			name:              "視聴している間だけ録るサービスを管理者が選ぶと、優先度を下げる",
			prepare:           func() { created = assignmentIDs(); e.configure(t, 2) },
			wantReprioritized: 1, wantChanged: false,
			want: map[int64]int32{grService(0): timeshift.Priority, grService(2): timeshift.Priority},
		},
		{
			name:              "変わらなければ、優先度を書き直さない",
			prepare:           func() {},
			wantReprioritized: 0, wantChanged: false,
			want: map[int64]int32{grService(0): timeshift.Priority, grService(2): timeshift.Priority},
		},
		{
			name: "管理者が外したサービスの視聴が続いていれば、視聴している間だけ録るサービスに戻し、優先度を上げる",
			prepare: func() {
				_, err := e.q.DeleteTimeshiftChannel(t.Context(), grService(2))
				require.NoError(t, err)
			},
			wantReprioritized: 1, wantChanged: false,
			want: map[int64]int32{grService(0): timeshift.Priority, grService(2): timeshift.WatchPriority},
		},
		{
			name:              "ほかの tenban も流していれば、片方が流し終えても、優先度を下げない",
			prepare:           func() { watchOn(tenbanB()); e.leave(t, tenbanA()) },
			wantReprioritized: 0, wantChanged: false,
			want: map[int64]int32{grService(0): timeshift.Priority, grService(2): timeshift.WatchPriority},
		},
		{
			name:              "どの tenban も流し終えたら、視聴が続いているとみなす時間の間も、担当の行を残して優先度を下げる",
			prepare:           func() { e.leave(t, tenbanB()) },
			wantReprioritized: 1, wantChanged: false,
			want: map[int64]int32{grService(0): timeshift.Priority, grService(2): timeshift.Priority},
		},
		{
			name:              "また流し始めたら、優先度を上げる",
			prepare:           func() { watchOn(tenbanA()) },
			wantReprioritized: 1, wantChanged: false,
			want: map[int64]int32{grService(0): timeshift.Priority, grService(2): timeshift.WatchPriority},
		},
		{
			name:              "tenban が落ちて記録を消せなくても、期限が過ぎたら、優先度を下げる",
			prepare:           func() { e.clk.Advance(timeshift.ViewLease) },
			wantReprioritized: 1, wantChanged: false,
			want: map[int64]int32{grService(0): timeshift.Priority, grService(2): timeshift.Priority},
		},
	}
	// 各段階は前の段階の結果に続くので、サブテストにしない。
	for _, st := range steps {
		st.prepare()
		before := channelVersion(t, e.pool)

		result, err := e.scheduler.RunOnce(t.Context())
		require.NoError(t, err, st.name)

		assert.Equal(t, st.wantReprioritized, result.Reprioritized, st.name)
		assert.Equal(t, st.want, assignedPriorities(t, e.pool), st.name)
		if st.wantChanged {
			assert.Greater(t, channelVersion(t, e.pool), before, st.name)
		} else {
			// 優先度を変えただけなら、担当を取る mikan を起こさない。録っている mikan は、担当の行を確認するときに気づく。
			assert.Equal(t, before, channelVersion(t, e.pool), st.name)
		}
	}
	assert.Equal(t, created, assignmentIDs(), "優先度が変わっても、担当の行を消して書き直さない")
}

// TestSchedulerWatchedWithoutPriority は、優先度を持たないチューナーサーバー (EDCB) では、配信を流していても、
// 視聴している間だけ録るサービスの担当の優先度を変えないことを確認する (#2664)。変えると、mikan がストリームを開き直して、バッファに穴が開く。
func TestSchedulerWatchedWithoutPriority(t *testing.T) {
	t.Parallel()

	e := newEnvWith(t, &timeshift.SchedulerOptions{
		Interval: 0, Lead: 0, PollOnly: false, PollInterval: 0, ShareByService: false, NoPriority: true, EPGCapture: nil,
	})
	e.setWhileWatching(t, true)
	_, err := e.watch(t, 2)
	require.NoError(t, err)

	_, err = e.scheduler.RunOnce(t.Context())
	require.NoError(t, err)
	assert.Equal(t, map[int64]int32{grService(2): timeshift.Priority}, assignedPriorities(t, e.pool))

	e.leave(t, tenbanA())
	result, err := e.scheduler.RunOnce(t.Context())
	require.NoError(t, err)
	assert.Zero(t, result.Reprioritized)
}

// TestTouchTimeshiftWatchNotifies は、視聴の記録が、neko に通知するべきときだけを返すことを確認する (設計書 5.7、#2664)。
// 視聴が新しく始まったときと、どの tenban も流していなかったサービスを流し始めたときである。
func TestTouchTimeshiftWatchNotifies(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	e.setWhileWatching(t, true)

	// 各段階は前の段階の結果に続くので、サブテストにしない。
	steps := []struct {
		name    string
		prepare func()
		tenban  uuid.UUID
		want    bool
	}{
		{name: "視聴が新しく始まったら通知する", prepare: func() {}, tenban: tenbanA(), want: true},
		{name: "流し続けている間は通知しない", prepare: func() { e.clk.Advance(15 * time.Second) }, tenban: tenbanA(), want: false},
		{name: "ほかの tenban が流しているサービスを流し始めても通知しない", prepare: func() {}, tenban: tenbanB(), want: false},
		{
			name:    "視聴が続いているとみなす時間の間でも、どの tenban も流していなかったら通知する",
			prepare: func() { e.leave(t, tenbanA()); e.leave(t, tenbanB()) }, tenban: tenbanA(), want: true,
		},
		{
			name:    "流している tenban の記録の期限が過ぎていたら通知する",
			prepare: func() { e.clk.Advance(timeshift.ViewLease) }, tenban: tenbanB(), want: true,
		},
	}
	for _, st := range steps {
		st.prepare()

		got, err := e.watchOn(t, 2, st.tenban)

		require.NoError(t, err, st.name)
		assert.Equal(t, st.want, got, st.name)
	}
}

// viewers は、地上波の i 番目のサービスの配信を流している tenban の記録の数を返す。
func (e *env) viewers(ctx context.Context, service int) (int, error) {
	var n int
	err := e.pool.QueryRow(ctx, "SELECT count(*) FROM timeshift_viewers WHERE service_id = $1", grService(service)).Scan(&n)

	return n, err
}

// heldStream は、release を閉じるまで流し続ける配信のハンドラーと、流し始めるたびに値を送るチャンネルを返す。
func heldStream() (http.Handler, chan struct{}, chan struct{}) {
	started, release := make(chan struct{}, 8), make(chan struct{})

	return http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		started <- struct{}{}
		<-release
	}), started, release
}

// TestWatchesRelease は、tenban が、サービスの配信をすべて流し終えてから少し待って、配信を流している記録を消し、
// neko に通知することを確認する (設計書 5.7、#2664)。同じサービスの配信がほかに残っている間と、待つ間にまた始まったときは消さない。
func TestWatchesRelease(t *testing.T) {
	t.Parallel()

	const linger = time.Second
	tests := []struct {
		name string
		// others は、1 つ目の配信を流し終えるときに、流し続けている同じサービスの配信の数。
		others int
		// returns は、1 つ目の配信を流し終えてから、待つ時間のうちに、次の配信を始めるかどうか。
		returns bool
		want    int
	}{
		{name: "すべての配信を流し終えたら、待ってから記録を消す", others: 0, returns: false, want: 0},
		{name: "同じサービスの配信がほかに残っていれば、記録を消さない", others: 1, returns: false, want: 1},
		{name: "待つ間に次の配信が始まれば、記録を消さない", others: 0, returns: true, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newEnv(t)
			e.setWhileWatching(t, true)
			watches := timeshift.NewWatches(e.pool, e.clk, slog.New(slog.DiscardHandler))
			serve := func(next http.Handler) <-chan struct{} {
				request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/internal/streams/services/1", http.NoBody)
				request.SetPathValue("id", "1")
				request = request.WithContext(auth.WithPrincipal(request.Context(), new(auth.Principal)))
				done := make(chan struct{})
				go func() {
					defer close(done)
					watches.Track(func(string) (int64, bool) { return grService(1), true }, linger, next).ServeHTTP(httptest.NewRecorder(), request)
				}()

				return done
			}
			count := func() int {
				// assert.Never と assert.Eventually は、テストが終わった後にも別の goroutine で呼ぶことがあるので、t.Context の取り消しを引き継がない。
				n, err := e.viewers(context.WithoutCancel(t.Context()), 1)
				if err != nil {
					return -1
				}

				return n
			}

			first, firstStarted, releaseFirst := heldStream()
			firstDone := serve(first)
			<-firstStarted
			others, othersStarted, releaseOthers := heldStream()
			t.Cleanup(func() { close(releaseOthers) })
			for range tt.others {
				serve(others)
				<-othersStarted
			}
			require.Eventually(t, func() bool { return count() == 1 }, 5*time.Second, 10*time.Millisecond, "流している間は、記録がある")
			notified := notifyVersion(t, e, timeshift.WatchNotifyChannel)

			close(releaseFirst)
			<-firstDone
			if tt.returns {
				serve(others)
				<-othersStarted
			}

			if tt.want == 0 {
				assert.Eventually(t, func() bool { return count() == 0 }, 5*time.Second, 10*time.Millisecond)
				assert.Eventually(t, func() bool { return notifyVersion(t, e, timeshift.WatchNotifyChannel) > notified },
					5*time.Second, 10*time.Millisecond, "流し終えたら、neko に通知して、優先度を下げさせる")

				return
			}
			assert.Never(t, func() bool { return count() != tt.want }, 2*linger, 10*time.Millisecond)
		})
	}
}

// TestWatchesLingerPerRequest は、流し終えたとみなすまで待つ時間を、終わったリクエストごとに、終わった時刻から数えることを確認する
// (設計書 5.7、#2664)。待つ時間の長い HLS の配信が終わってから長く経っていれば、その後に終わる TS の配信は、TS の配信の分だけ待つ。
func TestWatchesLingerPerRequest(t *testing.T) {
	t.Parallel()

	const (
		segmentLinger = time.Hour
		streamLinger  = 50 * time.Millisecond
	)
	tests := []struct {
		name string
		// elapsed は、HLS の配信が終わってから、TS の配信が終わるまでに経つ時間。
		elapsed time.Duration
		want    int
	}{
		{name: "HLS の配信が終わってから長く経っていれば、TS の配信の分だけ待って記録を消す", elapsed: segmentLinger, want: 0},
		{name: "HLS の配信が終わったばかりなら、TS の配信が終わっても、HLS の配信の分を待つ", elapsed: 0, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newEnv(t)
			e.setWhileWatching(t, true)
			watches := timeshift.NewWatches(e.pool, e.clk, slog.New(slog.DiscardHandler))
			serve := func(linger time.Duration, next http.Handler) <-chan struct{} {
				done := make(chan struct{})
				go func() {
					defer close(done)
					watches.Track(func(string) (int64, bool) { return grService(1), true }, linger, next).ServeHTTP(httptest.NewRecorder(), watchRequest(t))
				}()

				return done
			}
			count := func() int {
				n, err := e.viewers(context.WithoutCancel(t.Context()), 1)
				if err != nil {
					return -1
				}

				return n
			}

			<-serve(segmentLinger, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			stream, started, release := heldStream()
			streamDone := serve(streamLinger, stream)
			<-started
			require.Eventually(t, func() bool { return count() == 1 }, 5*time.Second, 10*time.Millisecond)
			e.clk.Advance(tt.elapsed)

			close(release)
			<-streamDone

			if tt.want == 0 {
				assert.Eventually(t, func() bool { return count() == 0 }, 5*time.Second, 10*time.Millisecond)

				return
			}
			assert.Never(t, func() bool { return count() != tt.want }, 20*streamLinger, 10*time.Millisecond)
		})
	}
}

// TestWatchesIgnoresLateTouch は、流し終えたとみなして記録を消した後に、遅れていた視聴の書き込みが届いても、
// 配信を流している記録を残さないことを確認する (設計書 5.7、#2664)。残ると、誰も見ていないのに、期限まで担当の優先度が視聴と同じになる。
// 視聴の記録の行をロックして、書き込みを遅らせる。
func TestWatchesIgnoresLateTouch(t *testing.T) {
	t.Parallel()

	const linger = 100 * time.Millisecond
	e := newEnv(t)
	e.setWhileWatching(t, true)
	_, err := e.pool.Exec(t.Context(), "INSERT INTO timeshift_watches (service_id, watching_until) VALUES ($1, $2)", grService(1), e.clk.Now())
	require.NoError(t, err)
	tx, err := e.pool.Begin(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) })
	_, err = tx.Exec(t.Context(), "SELECT 1 FROM timeshift_watches WHERE service_id = $1 FOR UPDATE", grService(1))
	require.NoError(t, err)
	watches := timeshift.NewWatches(e.pool, e.clk, slog.New(slog.DiscardHandler))
	handler := watches.Track(func(string) (int64, bool) { return grService(1), true }, linger, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	// 配信はすぐに終わる。視聴の書き込みは、行のロックを待っている。
	handler.ServeHTTP(httptest.NewRecorder(), watchRequest(t))
	// 待つ時間が過ぎて、流し終えたとみなしてから、ロックを外す。
	time.Sleep(5 * linger)
	require.NoError(t, tx.Commit(t.Context()))

	count := func() int {
		n, err := e.viewers(context.WithoutCancel(t.Context()), 1)
		if err != nil {
			return -1
		}

		return n
	}
	var watchingUntil time.Time
	require.Eventually(t, func() bool {
		err := e.pool.QueryRow(context.WithoutCancel(t.Context()), "SELECT watching_until FROM timeshift_watches WHERE service_id = $1", grService(1)).Scan(&watchingUntil)

		return err == nil && watchingUntil.After(e.clk.Now())
	}, 5*time.Second, 10*time.Millisecond, "遅れていた書き込みは、流し終えたとみなす前のものなので、届く")
	assert.Eventually(t, func() bool { return count() == 0 }, 5*time.Second, 10*time.Millisecond)
	assert.Never(t, func() bool { return count() != 0 }, 5*linger, 10*time.Millisecond)
}

// watchRequest は、ログインしたユーザーの、地上波の 1 番目のサービスの配信のリクエストを返す。
func watchRequest(t *testing.T) *http.Request {
	t.Helper()

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/internal/streams/services/1", http.NoBody)
	request.SetPathValue("id", "1")

	return request.WithContext(auth.WithPrincipal(request.Context(), new(auth.Principal)))
}

func TestWatchesTrack(t *testing.T) {
	t.Parallel()

	serviceRequest := func(t *testing.T, method string, principal *auth.Principal) *http.Request {
		t.Helper()

		request := httptest.NewRequestWithContext(t.Context(), method, "/internal/streams/services/1", http.NoBody)
		request.SetPathValue("id", "1")
		if principal != nil {
			request = request.WithContext(auth.WithPrincipal(request.Context(), principal))
		}

		return request
	}

	tests := []struct {
		name      string
		method    string
		principal *auth.Principal
		want      bool
	}{
		{name: "ログインしたユーザーの配信を記録する", method: http.MethodGet, principal: new(auth.Principal), want: true},
		{name: "署名付き URL の外部プレイヤーは記録しない", method: http.MethodGet, principal: nil, want: false},
		{name: "HEAD は配信を流さないので記録しない", method: http.MethodHead, principal: new(auth.Principal), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newEnv(t)
			e.setWhileWatching(t, true)
			watches := timeshift.NewWatches(e.pool, e.clk, slog.New(slog.DiscardHandler))
			handler := watches.Track(func(string) (int64, bool) { return grService(1), true }, timeshift.StreamLinger,
				http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

			handler.ServeHTTP(httptest.NewRecorder(), serviceRequest(t, tt.method, tt.principal))

			watched := func() bool {
				// assert.Never は、テストが終わった後にも別の goroutine で呼ぶことがあるので、t.Context の取り消しを引き継がない。
				rows, err := e.q.ListWatchedTimeshiftChannels(context.WithoutCancel(t.Context()), e.clk.Now())

				return err == nil && len(rows) == 1
			}
			if tt.want {
				assert.Eventually(t, watched, 5*time.Second, 10*time.Millisecond)
				assert.Positive(t, notifyVersion(t, e, timeshift.WatchNotifyChannel), "視聴が新しく始まったら、neko に通知する")

				return
			}
			assert.Never(t, watched, 100*time.Millisecond, 10*time.Millisecond)
		})
	}
}

func notifyVersion(t *testing.T, e *env, channel string) int64 {
	t.Helper()

	var version int64
	require.Eventually(t, func() bool {
		err := e.pool.QueryRow(t.Context(), "SELECT coalesce((SELECT version FROM change_versions WHERE channel = $1), 0)", channel).Scan(&version)

		return err == nil && version > 0
	}, 5*time.Second, 10*time.Millisecond)

	return version
}

// TestExtendWatch は、ライブ視聴を一時停止している間、視聴が続いているとみなす期限を延ばして録り続け、配信は流していないとみなすこと、
// 終わった視聴と、設定が切れているときは延ばさないことを確認する (#3381)。
func TestExtendWatch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// idle は、最後に配信を要求してから、延ばすよう求めるまでの時間。
		idle    time.Duration
		enabled bool
		want    bool
	}{
		{name: "just before the lease ends", idle: timeshift.WatchLease - time.Second, enabled: true, want: true},
		{name: "when the lease ends", idle: timeshift.WatchLease, enabled: true, want: false},
		{name: "disabled while paused", idle: time.Second, enabled: false, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newEnv(t)
			e.setWhileWatching(t, true)
			_, err := e.watch(t, 2)
			require.NoError(t, err)
			e.leave(t, tenbanA())
			e.setWhileWatching(t, tt.enabled)
			e.clk.Advance(tt.idle)
			extended, err := timeshift.ExtendWatch(t.Context(), e.pool, e.clk, grService(2))
			require.NoError(t, err)
			assert.Equal(t, tt.want, extended)

			// 延ばさなければ終わっている時刻でも、延ばしていれば続いている。
			e.clk.Advance(timeshift.WatchLease - time.Second)
			rows, err := e.q.ListWatchedTimeshiftChannels(t.Context(), e.clk.Now())
			require.NoError(t, err)
			viewed, err := e.q.ListViewedTimeshiftServices(t.Context(), e.clk.Now())
			require.NoError(t, err)
			assert.Empty(t, viewed, "一時停止している間は、配信を流しているとみなさない")
			if tt.want {
				require.Len(t, rows, 1)
				assert.Equal(t, grService(2), rows[0].ServiceID)

				return
			}
			assert.Empty(t, rows)
		})
	}
}

// TestExtendWatchWithoutViewing は、誰も見ていないサービスを、録り始めさせないことを確認する (#3381)。
func TestExtendWatchWithoutViewing(t *testing.T) {
	t.Parallel()

	e := newEnv(t)
	e.setWhileWatching(t, true)
	extended, err := timeshift.ExtendWatch(t.Context(), e.pool, e.clk, grService(2))
	require.NoError(t, err)
	assert.False(t, extended)
}
