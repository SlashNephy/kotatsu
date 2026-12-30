package dramarecord_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/testutil/simkltest"
	"github.com/SlashNephy/kotatsu/internal/usecase/dramalibrary"
	"github.com/SlashNephy/kotatsu/internal/usecase/dramarecord"
)

// thirdRecorded、thirdFailed、thirdPending は、シーズン 1 第 3 話の記録の状態。
const (
	thirdRecorded = "1:3:recorded"
	thirdFailed   = "1:3:failed"
	thirdPending  = "1:3:pending"
)

// TestRecord は、ドラマの番組を、見たと判定する割合まで見たら、結びついたエピソードを Simkl の /sync/history に TMDB の ID で送り、
// 結果を見たユーザーに通知することを確認する (#1649)。
func TestRecord(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		prepare func(s *simkltest.Server)
		// last は、最後の試行かどうか。
		last         bool
		wantRetry    bool
		wantRecords  []string
		wantHistory  int
		wantNotified []string
	}{
		{
			name: "records the watched episode", prepare: func(*simkltest.Server) {},
			wantRecords: []string{thirdRecorded}, wantHistory: 1,
			wantNotified: []string{"drama_recorded:シーズン1 第3話:"},
		},
		{
			name: "an episode unknown to Simkl fails without retrying", prepare: func(s *simkltest.Server) { s.UnknownEpisodes = []string{"S1E3"} },
			wantRecords: []string{thirdFailed}, wantHistory: 0,
			wantNotified: []string{"drama_record_failed:シーズン1 第3話:Simkl にエピソードが見つかりません"},
		},
		{
			name: "a series unknown to Simkl fails without retrying", prepare: func(s *simkltest.Server) { s.UnknownSeries = []string{"9001"} },
			wantRecords: []string{thirdFailed}, wantHistory: 0,
			wantNotified: []string{"drama_record_failed:シーズン1 第3話:Simkl にエピソードが見つかりません"},
		},
		{
			name: "a server error is retried", prepare: func(s *simkltest.Server) { s.FailNext = http.StatusInternalServerError },
			wantRetry: true, wantRecords: []string{thirdPending}, wantHistory: 0, wantNotified: []string{},
		},
		{
			name: "a server error on the last attempt gives up", prepare: func(s *simkltest.Server) { s.FailNext = http.StatusServiceUnavailable },
			last: true, wantRecords: []string{thirdFailed}, wantHistory: 0,
			wantNotified: []string{"drama_record_failed:シーズン1 第3話:/sync/history returned 503"},
		},
		{
			name: "rate limiting is retried", prepare: func(s *simkltest.Server) { s.FailNext = http.StatusTooManyRequests },
			wantRetry: true, wantRecords: []string{thirdPending}, wantHistory: 0, wantNotified: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.link(t, 12, 0, series, 3)
			f.connect(t, f.alice)
			f.simkl.Lock()
			tt.prepare(f.simkl)
			f.simkl.Unlock()

			f.watch(t, f.alice, 0, at(12, 7))
			jobs := f.inserter.takeRecords()
			require.Len(t, jobs, 1)
			err := f.service.Record(t.Context(), f.pool, &jobs[0], tt.last)
			if tt.wantRetry {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantRecords, f.records(t, f.alice.UserID))
			f.simkl.Lock()
			history := append([]*simkltest.Watched{}, f.simkl.History...)
			f.simkl.Unlock()
			require.Len(t, history, tt.wantHistory)
			if tt.wantHistory > 0 {
				assert.Equal(t, &simkltest.Watched{TMDBID: "9001", Season: 1, Episode: 3, WatchedAt: testNow().Format(time.RFC3339)}, history[0],
					"the episode is sent by its TMDB ID, with the time it was judged as watched")
			}
			assert.Equal(t, tt.wantNotified, f.notifications(t))
		})
	}
}

// TestRecordGivesUpWhenCancelledOnLastAttempt は、最後の試行でジョブの期限が来るか、プロセスが止まるときも、送れなかったエピソードを
// 記録できなかったことにすることを確認する。最後でなければ、送る前のまま残し、再試行に回す。
func TestRecordGivesUpWhenCancelledOnLastAttempt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		last bool
		want []string
	}{
		{name: "最後の試行", last: true, want: []string{thirdFailed}},
		{name: "最後でない試行", last: false, want: []string{thirdPending}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.link(t, 12, 0, series, 3)
			f.connect(t, f.alice)
			f.watch(t, f.alice, 0, at(12, 7))
			jobs := f.inserter.takeRecords()
			require.Len(t, jobs, 1)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()

			err := f.service.Record(ctx, f.pool, &jobs[0], tt.last)

			if tt.last {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, context.Canceled)
			}
			assert.Equal(t, tt.want, f.records(t, f.alice.UserID))
		})
	}
}

// TestRecordNotifiesAfterFailedNotification は、通知を書けずにジョブが失敗しても、やり直したジョブが、前に送った結果を 1 件にまとめて
// 通知することを確認する (#3295)。通知した結果は、もう一度は通知しない。
func TestRecordNotifiesAfterFailedNotification(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		unknown []string
		want    []string
	}{
		{name: "すべて送れた", unknown: []string{}, want: []string{"drama_recorded:シーズン1 第3話、シーズン1 第4話:"}},
		{
			name: "送れなかったエピソードがある", unknown: []string{"S1E4"},
			want: []string{"drama_record_failed:シーズン1 第4話:Simkl にエピソードが見つかりません", "drama_recorded:シーズン1 第3話:"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.link(t, 12, 0, series, 3)
			f.connect(t, f.alice)
			f.watch(t, f.alice, 0, at(12, 7))
			jobs := f.inserter.takeRecords()
			require.Len(t, jobs, 1)
			// 同じ番組の、もう 1 話。
			f.exec(t, `INSERT INTO drama_records (id, user_id, service_id, start_at, destination, tmdb_series_id, season_number, episode_number,
				program_name, watched_at, state, created_at, updated_at)
				SELECT gen_random_uuid(), user_id, service_id, start_at, destination, tmdb_series_id, season_number, 4,
					program_name, watched_at, state, created_at, updated_at FROM drama_records`)
			f.simkl.Lock()
			f.simkl.UnknownEpisodes = tt.unknown
			f.simkl.Unlock()
			f.exec(t, `ALTER TABLE notification_events ADD CONSTRAINT injected CHECK (false) NOT VALID`)

			require.Error(t, f.service.Record(t.Context(), f.pool, &jobs[0], false))
			f.exec(t, `ALTER TABLE notification_events DROP CONSTRAINT injected`)
			assert.Empty(t, f.notifications(t))
			require.NoError(t, f.service.Record(t.Context(), f.pool, &jobs[0], false))
			assert.ElementsMatch(t, tt.want, f.notifications(t))
			require.NoError(t, f.service.Record(t.Context(), f.pool, &jobs[0], false))
			assert.ElementsMatch(t, tt.want, f.notifications(t), "the results are notified only once")
		})
	}
}

// TestRecordOnce は、同じユーザー、番組、エピソード、記録先の組を 1 回だけ記録することを確認する。見続けても、見直しても、見たエピソードを取り消してから見直しても
// 送り直さない。連携していないユーザーの番組は、記録しない。
func TestRecordOnce(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.link(t, 12, 0, series, 3)
	f.connect(t, f.alice)

	f.watch(t, f.bob, 0, at(12, 10))
	assert.Empty(t, f.inserter.takeRecords(), "bob is not connected")
	f.watch(t, f.alice, 0, at(12, 3))
	assert.Empty(t, f.inserter.takeRecords(), "3 minutes do not reach 20%")
	f.watch(t, f.alice, 3, at(12, 7))
	f.runRecords(t)
	f.watch(t, f.alice, 7, at(12, 10))
	f.watch(t, f.alice, 0, at(12, 10))
	assert.Empty(t, f.inserter.takeRecords(), "watching more does not record again")
	// 見たエピソードを取り消すと、見た区間は初めから数え直すが、もう一度割合まで見ても送り直さない (設計書 3.9)。
	episode := &dramalibrary.Episode{SeriesID: series, Season: 1, Number: 3}
	require.NoError(t, dramalibrary.SetWatched(t.Context(), f.pool, f.alice.UserID, episode, false, f.clock.Now()))
	f.watch(t, f.alice, 0, at(12, 10))
	watched, err := dramalibrary.Watched(t.Context(), f.pool, f.alice.UserID, episode)
	require.NoError(t, err)
	assert.True(t, watched)
	assert.Empty(t, f.inserter.takeRecords(), "watching again after unmarking does not record again")
	f.simkl.Lock()
	sent := len(f.simkl.History)
	f.simkl.Unlock()
	assert.Equal(t, 1, sent)
	assert.Equal(t, []string{thirdRecorded}, f.records(t, f.alice.UserID))
}

// TestRecordRefreshesTokens は、アクセストークンが切れていたら更新してから送り、拒否されたら更新して 1 回だけ送り直すことを確認する。
// 更新のトークンが拒否されたら、連携し直すまで送らない。
func TestRecordRefreshesTokens(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// advance は、連携してから記録するまでに進める時間。
		advance time.Duration
		// expire なら、Kotatsu の知る期限によらず、Simkl でアクセストークンを切らす。
		expire        bool
		rejectRefresh bool
		wantRecords   []string
		wantRefreshes int
		wantReauth    bool
	}{
		{name: "a fresh token is used as is", wantRecords: []string{thirdRecorded}, wantRefreshes: 0},
		{name: "a token close to its expiry is refreshed first", advance: 6*24*time.Hour + time.Hour, wantRecords: []string{thirdRecorded}, wantRefreshes: 1},
		{name: "a rejected token is refreshed and retried once", expire: true, wantRecords: []string{thirdRecorded}, wantRefreshes: 1},
		{
			name: "a rejected refresh token requires authorizing again", expire: true, rejectRefresh: true,
			wantRecords: []string{thirdFailed}, wantRefreshes: 0, wantReauth: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.link(t, 12, 0, series, 3)
			f.connect(t, f.alice)
			f.watch(t, f.alice, 0, at(12, 7))
			f.clock.Advance(tt.advance)
			if tt.expire {
				f.simkl.ExpireAccessTokens()
			}
			f.simkl.Lock()
			f.simkl.RejectRefresh = tt.rejectRefresh
			f.simkl.Unlock()
			f.runRecords(t)
			assert.Equal(t, tt.wantRecords, f.records(t, f.alice.UserID))
			f.simkl.Lock()
			refreshes := f.simkl.Refreshes
			f.simkl.Unlock()
			assert.Equal(t, tt.wantRefreshes, refreshes)
			connections, err := f.service.Connections(t.Context(), f.pool, f.alice.UserID)
			require.NoError(t, err)
			require.Len(t, connections, 1)
			assert.Equal(t, tt.wantReauth, connections[0].ReauthorizationRequired)
			if tt.wantReauth {
				assert.Equal(t, []string{"drama_record_failed:シーズン1 第3話:連携し直してください"}, f.notifications(t))
			}
		})
	}
}

// TestRecordedSeriesIsNotImported は、Kotatsu から記録したことで Simkl が作品を「見ている」に入れても、次の取り込みで、
// 見ただけの作品を見ている作品に足さないことを確認する (設計書 3.9 の、見ている作品に入れていない作品のエピソードも見たエピソードにする決まり)。
// Simkl の「見たい」からコピーして、そのまま残っている作品は、「見ている」に変える。
func TestRecordedSeriesIsNotImported(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// status は、記録する前の Simkl のウォッチリストの状態。空なら、ウォッチリストに入れていない。
		status string
		// remove なら、記録する前に、Kotatsu で見ている作品から外す。
		remove bool
		want   []string
	}{
		{name: "a work not on the Simkl watchlist", want: []string{}},
		{name: "a work on hold on Simkl", status: dramarecord.StatusHold, want: []string{}},
		{name: "a work dropped on Simkl", status: dramarecord.StatusDropped, want: []string{}},
		{name: "a planned work removed in Kotatsu", status: dramarecord.StatusPlanToWatch, remove: true, want: []string{}},
		{name: "a planned work still in Kotatsu starts being watched", status: dramarecord.StatusPlanToWatch, want: []string{seriesWatching}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.link(t, 12, 0, series, 3)
			f.connect(t, f.alice)
			if tt.status != "" {
				f.setItems([]*simklItem{{SimklID: 1, TMDBID: series, Status: tt.status}}, false)
			}
			f.importOnce(t)
			if tt.remove {
				require.NoError(t, dramalibrary.SetStatus(t.Context(), f.pool, f.alice.UserID, series, "", f.clock.Now()))
			}
			f.clock.Advance(time.Minute)
			f.watch(t, f.alice, 0, at(12, 7))
			f.runRecords(t)
			// Simkl は、記録した作品を「見ている」に入れる。
			f.setItems([]*simklItem{{SimklID: 1, TMDBID: series, Status: dramarecord.StatusWatching}}, false)
			f.importOnce(t)
			assert.Equal(t, tt.want, f.entries(t, f.alice.UserID))
		})
	}
}

// TestRecordedSeriesFollowsSimkl は、Kotatsu で見ている作品にした作品でも、見て記録した後に Simkl で見終えたら、見ている作品から
// 外すことを確認する (設計書 3.9。ウォッチリストは Simkl を正とする)。
func TestRecordedSeriesFollowsSimkl(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.link(t, 12, 0, series, 3)
	f.connect(t, f.alice)
	require.NoError(t, dramalibrary.SetStatus(t.Context(), f.pool, f.alice.UserID, series, dramalibrary.StatusWatching, f.clock.Now()))
	f.watch(t, f.alice, 0, at(12, 7))
	f.runRecords(t)
	f.setItems([]*simklItem{{SimklID: 1, TMDBID: series, Status: dramarecord.StatusCompleted}}, false)
	f.importOnce(t)
	assert.Empty(t, f.entries(t, f.alice.UserID))
}

// TestRetryRecord は、記録できなかったエピソードを、画面から送り直せることを確認する (#3266)。
func TestRetryRecord(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.link(t, 12, 0, series, 3)
	f.connect(t, f.alice)
	f.watch(t, f.alice, 0, at(12, 10))
	require.Len(t, f.inserter.takeRecords(), 1)
	failed := func() []*dramarecord.FailedRecord {
		t.Helper()
		records, err := f.service.FailedRecords(t.Context(), f.pool, f.alice.UserID, dramarecord.DestinationSimkl)
		require.NoError(t, err)

		return records
	}
	assert.Empty(t, failed(), "a pending record is not failed")
	_, err := f.pool.Exec(t.Context(), `UPDATE drama_records SET state = 'failed', error = 'test'`)
	require.NoError(t, err)

	listed := failed()
	require.Len(t, listed, 1)
	assert.Equal(t, int32(3), listed[0].Number)
	assert.Equal(t, "test", listed[0].Reason)
	require.ErrorIs(t, f.service.RetryRecord(t.Context(), f.pool, f.inserter, f.bob.UserID, listed[0].ID), dramarecord.ErrRecordNotFailed,
		"another user cannot retry the record")

	require.NoError(t, f.service.RetryRecord(t.Context(), f.pool, f.inserter, f.alice.UserID, listed[0].ID))
	assert.Empty(t, failed())
	f.runRecords(t)
	assert.Equal(t, []string{thirdRecorded}, f.records(t, f.alice.UserID))
	require.ErrorIs(t, f.service.RetryRecord(t.Context(), f.pool, f.inserter, f.alice.UserID, listed[0].ID), dramarecord.ErrRecordNotFailed,
		"a recorded episode is not sent again")
	assert.Empty(t, f.inserter.takeRecords())
}

// TestFailedRecordsPeriod は、30 日より前に見たエピソードを、送り直せるものとして返さないことを確認する (#3266)。
func TestFailedRecordsPeriod(t *testing.T) {
	t.Parallel()

	const day = 24 * time.Hour
	tests := []struct {
		name string
		age  time.Duration
		want int
	}{
		{name: "ちょうど 30 日前", age: 30 * day, want: 1},
		{name: "30 日より前", age: 30*day + time.Second, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.link(t, 12, 0, series, 3)
			f.connect(t, f.alice)
			f.watch(t, f.alice, 0, at(12, 10))
			_, err := f.pool.Exec(t.Context(), `UPDATE drama_records SET state = 'failed', watched_at = $1`, f.clock.Now().Add(-tt.age))
			require.NoError(t, err)
			records, err := f.service.FailedRecords(t.Context(), f.pool, f.alice.UserID, dramarecord.DestinationSimkl)
			require.NoError(t, err)
			assert.Len(t, records, tt.want)
		})
	}
}

// TestRetryRecordRefused は、送り直せないときに、記録できなかったまま、理由とともに残すことを確認する (#3266)。
// 送る前に戻すと、送るジョブのないまま、画面からも消える。
func TestRetryRecordRefused(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		query     string
		duplicate rivertype.JobState
		want      error
	}{
		{name: "連携を外した", query: `DELETE FROM drama_record_connections`, duplicate: "", want: dramarecord.ErrNotConnected},
		{
			name: "連携し直す必要がある", query: `UPDATE drama_record_connections SET reauthorization_required = true`, duplicate: "",
			want: dramarecord.ErrReauthorizationRequired,
		},
		{name: "同じ番組の記録を送っている", query: "", duplicate: rivertype.JobStateRunning, want: dramarecord.ErrRecordBusy},
		{name: "同じ番組の記録を送るジョブが始まるのを待っている", query: "", duplicate: rivertype.JobStateRetryable, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.link(t, 12, 0, series, 3)
			f.connect(t, f.alice)
			f.watch(t, f.alice, 0, at(12, 10))
			f.inserter.takeRecords()
			_, err := f.pool.Exec(t.Context(), `UPDATE drama_records SET state = 'failed', error = 'test'`)
			require.NoError(t, err)
			listed, err := f.service.FailedRecords(t.Context(), f.pool, f.alice.UserID, dramarecord.DestinationSimkl)
			require.NoError(t, err)
			require.Len(t, listed, 1)
			if tt.query != "" {
				_, err = f.pool.Exec(t.Context(), tt.query)
				require.NoError(t, err)
			}
			f.inserter.duplicate = tt.duplicate

			require.ErrorIs(t, f.service.RetryRecord(t.Context(), f.pool, f.inserter, f.alice.UserID, listed[0].ID), tt.want)
			assert.Empty(t, f.inserter.takeRecords())
			var state string
			var reason *string
			require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT state, error FROM drama_records`).Scan(&state, &reason))
			if tt.want == nil {
				assert.Equal(t, "pending", state)

				return
			}
			assert.Equal(t, "failed", state)
			assert.Equal(t, new("test"), reason)
		})
	}
}
