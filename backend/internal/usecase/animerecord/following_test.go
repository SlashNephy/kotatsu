package animerecord_test

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/riverqueue/river"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/usecase/animerecord"
)

const (
	listCompleted = "COMPLETED"
	stateWatched  = "WATCHED"
	// フォロー中のユーザーのユーザー名。
	userCurrent = "cur"
	userPlan    = "plan"
	userTwo     = "two"
	userOne     = "someone"
)

// followingRow は、視聴状況を比較しやすい形にしたもの。
type followingRow struct {
	Username string
	Name     string
	Avatar   string
	Status   string
	Progress *int32
	Episodes *int32
	Score    *float64
	Notes    string
}

func followingRows(viewings []*animerecord.FollowingViewing) []followingRow {
	rows := make([]followingRow, 0, len(viewings))
	for _, v := range viewings {
		rows = append(rows, followingRow{
			Username: v.Username, Name: v.Name, Avatar: v.AvatarURL, Status: v.Status,
			Progress: v.Progress, Episodes: v.EpisodesCount, Score: v.Score, Notes: v.Notes,
		})
	}

	return rows
}

// TestImportFollowing は、記録先の視聴状況を、ページをたどって取得し、状態の順に、1 人 1 件で返すことを確認する (#1372)。
func TestImportFollowing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		destination  string
		following    []fakeFollowing
		pageSize     int
		extraWork    bool
		want         []followingRow
		wantRequests int
	}{
		{
			name:        "Annict, following the pages and leaving out the people without a status",
			destination: animerecord.DestinationAnnict,
			following: []fakeFollowing{
				{Username: "wanna", Name: "見たい人", Avatar: "https://example.com/a.png", WorkID: annictWorkID, Status: stateWannaWatch},
				{Username: "none", Name: "状態なし", WorkID: 999_999, Status: stateWatching},
				{Username: "done", Name: "見た人", WorkID: annictWorkID, Status: stateWatched},
			},
			pageSize: 1,
			want: []followingRow{
				{Username: "done", Name: "見た人", Status: animerecord.FollowingWatched},
				{Username: "wanna", Name: "見たい人", Avatar: "https://example.com/a.png", Status: animerecord.FollowingWannaWatch},
			},
			wantRequests: 3,
		},
		{
			name:        "AniList, with the progress, the score and the notes",
			destination: animerecord.DestinationAniList,
			following: []fakeFollowing{
				{Username: userCurrent, WorkID: aniListID, Status: listCurrent, Progress: 3, Score: 7.5, Notes: "メモ", Episodes: 12},
				{Username: userPlan, WorkID: aniListID, Status: listPlanning},
				{Username: "re", WorkID: aniListID, Status: "REPEATING"},
			},
			pageSize: 2,
			want: []followingRow{
				{Username: userCurrent, Name: userCurrent, Status: animerecord.FollowingWatching, Progress: new(int32(3)), Episodes: new(int32(12)), Score: new(7.5), Notes: "メモ"},
				{Username: "re", Name: "re", Status: animerecord.FollowingRepeating},
				{Username: userPlan, Name: userPlan, Status: animerecord.FollowingWannaWatch},
			},
			wantRequests: 2,
		},
		{
			name:        "one person on two works of the TID is merged into the earliest status",
			destination: animerecord.DestinationAniList,
			following: []fakeFollowing{
				{Username: userTwo, WorkID: aniListID, Status: listPlanning},
				{Username: userTwo, WorkID: aniListID + 1, Status: listCompleted},
			},
			extraWork: true,
			want:      []followingRow{{Username: userTwo, Name: userTwo, Status: animerecord.FollowingWatched}},
			// 作品を 1 つずつ引く。
			wantRequests: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRecordFixture(t)
			f.connect(t, f.alice, tt.destination)
			if tt.extraWork {
				_, err := f.pool.Exec(t.Context(), `INSERT INTO anime_works (source, syobocal_tid, position, annict_work_id, anilist_id, mal_id) VALUES ('arm', $1, 1, NULL, $2, NULL)`, testTID, aniListID+1)
				require.NoError(t, err)
			}
			fake := f.annict
			if tt.destination == animerecord.DestinationAniList {
				fake = f.anilist
			}
			fake.setFollowing(tt.following, tt.pageSize)

			before, err := f.service.FollowingViewings(t.Context(), f.pool, f.alice.UserID, testTID)
			require.NoError(t, err)
			assert.True(t, before.Enabled)
			assert.True(t, before.NeedsRefresh)

			require.NoError(t, f.service.ImportFollowing(t.Context(), f.pool, f.alice.UserID, testTID))

			got, err := f.service.FollowingViewings(t.Context(), f.pool, f.alice.UserID, testTID)
			require.NoError(t, err)
			assert.False(t, got.NeedsRefresh)
			assert.False(t, got.Failed)
			assert.Equal(t, tt.want, followingRows(got.Viewings))
			assert.Equal(t, tt.wantRequests, fake.followingCount())

			other, err := f.service.FollowingViewings(t.Context(), f.pool, f.bob.UserID, testTID)
			require.NoError(t, err)
			assert.False(t, other.Enabled, "a user who is not connected cannot see it")
			assert.Empty(t, other.Viewings)
		})
	}
}

// TestFollowingAvailability は、管理者が連携を無効にしたときと、作品を引けないときに、出さないことを確認する (#1372)。
func TestFollowingAvailability(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		tid     int32
		linking bool
	}{
		{name: "anime linking is disabled", tid: testTID, linking: false},
		{name: "the work is not mapped", tid: 999_999, linking: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRecordFixture(t)
			f.connect(t, f.alice, animerecord.DestinationAnnict)
			setLinking(t, f, tt.linking)

			got, err := f.service.FollowingViewings(t.Context(), f.pool, f.alice.UserID, tt.tid)
			require.NoError(t, err)
			assert.False(t, got.Enabled)
			assert.False(t, got.NeedsRefresh)

			enqueued, err := f.service.RefreshFollowing(t.Context(), f.pool, f.inserter, f.alice.UserID, tt.tid)
			require.NoError(t, err)
			assert.False(t, enqueued)
			require.NoError(t, f.service.ImportFollowing(t.Context(), f.pool, f.alice.UserID, tt.tid))
			assert.Zero(t, f.annict.followingCount())
		})
	}
}

// TestRefreshFollowing は、問い合わせる時期が来たときだけジョブを入れることを確認する (#1372)。
func TestRefreshFollowing(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	require.NoError(t, jobs.Migrate(t.Context(), slog.New(slog.DiscardHandler), f.pool))

	enqueued, err := f.service.RefreshFollowing(t.Context(), f.pool, f.inserter, f.alice.UserID, testTID)
	require.NoError(t, err)
	assert.True(t, enqueued)
	f.inserter.mu.Lock()
	require.Len(t, f.inserter.followings, 1)
	assert.Equal(t, animerecord.FollowingArgs{UserID: f.alice.UserID, TID: testTID}, f.inserter.followings[0])
	f.inserter.mu.Unlock()

	require.NoError(t, f.service.ImportFollowing(t.Context(), f.pool, f.alice.UserID, testTID))
	enqueued, err = f.service.RefreshFollowing(t.Context(), f.pool, f.inserter, f.alice.UserID, testTID)
	require.NoError(t, err)
	assert.False(t, enqueued, "a fresh result is not fetched again")

	f.clock.Advance(animerecord.FollowingRefreshInterval)
	enqueued, err = f.service.RefreshFollowing(t.Context(), f.pool, f.inserter, f.alice.UserID, testTID)
	require.NoError(t, err)
	assert.True(t, enqueued)
}

// followingRecorder は、動いたジョブを worked に送り、onWork を呼んでから、本物の FollowingWorker に渡す。
type followingRecorder struct {
	river.WorkerDefaults[animerecord.FollowingArgs]

	worker *animerecord.FollowingWorker
	onWork func(args animerecord.FollowingArgs)
	worked chan animerecord.FollowingArgs
}

var _ river.Worker[animerecord.FollowingArgs] = new(followingRecorder)

func (r *followingRecorder) Work(ctx context.Context, job *river.Job[animerecord.FollowingArgs]) error {
	r.worked <- job.Args
	r.onWork(job.Args)

	return r.worker.Work(ctx, job)
}

// take は、count 件のジョブが動くのを待ち、動いた順に返す。
func (r *followingRecorder) take(t *testing.T, count int) []animerecord.FollowingArgs {
	t.Helper()
	taken := make([]animerecord.FollowingArgs, 0, count)
	for range count {
		select {
		case args := <-r.worked:
			taken = append(taken, args)
		case <-time.After(30 * time.Second):
			t.Fatalf("the jobs stopped after %v", taken)
		}
	}

	return taken
}

// followingJob は、ユーザーの名前と TID で表した、視聴状況を取得するジョブ。
type followingJob struct {
	User string
	TID  int32
}

// addAnnictWorks は、TID が 1 から count までの、Annict で引ける作品を足す。
func addAnnictWorks(t *testing.T, f *recordFixture, count int) {
	t.Helper()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO anime_works (source, syobocal_tid, position, annict_work_id, anilist_id, mal_id)
		SELECT 'arm', tid, 0, 1000 + tid, NULL, NULL FROM generate_series(1, $1::integer) AS tid`, count)
	require.NoError(t, err)
}

// TestFollowingJobsTakeTurns は、1 人が多くの作品を頼んでも、ほかのユーザーのジョブを長く待たせず、
// 頼んだジョブを拒否せず、後回しにし続けないことを、本物の River のクライアントで動いた順から確認する。
func TestFollowingJobsTakeTurns(t *testing.T) {
	t.Parallel()

	// titles は、ユーザー user の、TID が from から to までのジョブを表す。
	titles := func(user string, from, to int32) []followingJob {
		result := make([]followingJob, 0, to-from+1)
		for tid := from; tid <= to; tid++ {
			result = append(result, followingJob{User: user, TID: tid})
		}

		return result
	}
	tests := []struct {
		name string
		// requests は、クライアントを動かす前に頼む作品。more は、alice のジョブが 1 つ動くたびに、1 つずつ続けて頼む作品。
		requests []followingJob
		more     []followingJob
		want     []followingJob
	}{
		{
			name:     "a flood does not hold back the other user, who may also ask for more than the front jobs",
			requests: slices.Concat(titles("alice", 1, 12), titles("bob", 1, 7)),
			want: slices.Concat(
				titles("alice", 1, 5), titles("bob", 1, 5), titles("alice", 6, 10), titles("bob", 6, 7), titles("alice", 11, 12),
			),
		},
		{
			name:     "a steady stream of new jobs does not starve a waiting job",
			requests: slices.Concat(titles("bob", 1, 6), titles("alice", 1, 4)),
			more:     titles("alice", 5, 10),
			want:     slices.Concat(titles("bob", 1, 5), titles("alice", 1, 4), titles("bob", 6, 6), titles("alice", 5, 10)),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRecordFixture(t)
			f.connect(t, f.alice, animerecord.DestinationAnnict)
			f.connect(t, f.bob, animerecord.DestinationAnnict)
			require.NoError(t, jobs.Migrate(t.Context(), slog.New(slog.DiscardHandler), f.pool))
			addAnnictWorks(t, f, len(tt.want))
			users := map[string]uuid.UUID{"alice": f.alice.UserID, "bob": f.bob.UserID}

			recorder := &followingRecorder{worker: animerecord.NewFollowingWorker(f.service, f.pool), worked: make(chan animerecord.FollowingArgs, 1)}
			workers := river.NewWorkers()
			river.AddWorker(workers, recorder)
			client, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{Workers: workers})
			require.NoError(t, err)
			request := func(job followingJob) {
				enqueued, err := f.service.RefreshFollowing(t.Context(), f.pool, client, users[job.User], job.TID)
				if assert.NoError(t, err) {
					assert.True(t, enqueued, "%v is not refused", job)
				}
			}
			more := tt.more
			recorder.onWork = func(args animerecord.FollowingArgs) {
				if args.UserID == f.alice.UserID && len(more) > 0 {
					request(more[0])
					more = more[1:]
				}
			}
			// 待っている作品をもう一度頼んでも、ジョブは増えず、順も変わらない。
			for _, job := range slices.Concat(tt.requests, tt.requests) {
				request(job)
			}

			require.NoError(t, client.Start(t.Context()))
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
				defer cancel()
				assert.NoError(t, client.Stop(ctx))
			})
			want := make([]animerecord.FollowingArgs, 0, len(tt.want))
			for _, job := range tt.want {
				want = append(want, animerecord.FollowingArgs{UserID: users[job.User], TID: job.TID})
			}
			assert.Equal(t, want, recorder.take(t, len(want)))
		})
	}
}

// TestRefreshFollowingInParallel は、1 人が同時に頼んでも、優先して待つジョブが 5 つを超えないことを確認する。
func TestRefreshFollowingInParallel(t *testing.T) {
	t.Parallel()
	const requests = 20
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	require.NoError(t, jobs.Migrate(t.Context(), slog.New(slog.DiscardHandler), f.pool))
	addAnnictWorks(t, f, requests)
	client, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{Workers: nil})
	require.NoError(t, err)

	var group sync.WaitGroup
	for tid := int32(1); tid <= requests; tid++ {
		group.Go(func() {
			enqueued, err := f.service.RefreshFollowing(t.Context(), f.pool, client, f.alice.UserID, tid)
			if assert.NoError(t, err) {
				assert.True(t, enqueued)
			}
		})
	}
	group.Wait()

	var front, all int
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE priority = 1), count(*) FROM river_job WHERE queue = 'anime_following'`).Scan(&front, &all))
	assert.Equal(t, 5, front)
	assert.Equal(t, requests, all)
}

// TestImportFollowingFailure は、取得できなければ、前の視聴状況を残し、問い合わせ直す日時まで待つことを確認する (#1372)。
func TestImportFollowingFailure(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	f.annict.setFollowing([]fakeFollowing{{Username: userOne, Name: "人", WorkID: annictWorkID, Status: stateWatching}}, 0)
	require.NoError(t, f.service.ImportFollowing(t.Context(), f.pool, f.alice.UserID, testTID))

	f.clock.Advance(animerecord.FollowingRefreshInterval)
	f.annict.setFollowing([]fakeFollowing{}, 0)
	f.annict.failNext(opFollowing, http.StatusInternalServerError, 2)
	require.NoError(t, f.service.ImportFollowing(t.Context(), f.pool, f.alice.UserID, testTID))

	got, err := f.service.FollowingViewings(t.Context(), f.pool, f.alice.UserID, testTID)
	require.NoError(t, err)
	assert.True(t, got.Failed)
	assert.False(t, got.NeedsRefresh, "it waits until the retry time")
	assert.Len(t, got.Viewings, 1, "the previous result stays")

	f.clock.Advance(animerecord.WishlistRetryInterval)
	got, err = f.service.FollowingViewings(t.Context(), f.pool, f.alice.UserID, testTID)
	require.NoError(t, err)
	assert.True(t, got.NeedsRefresh)

	require.NoError(t, f.service.ImportFollowing(t.Context(), f.pool, f.alice.UserID, testTID))
	f.clock.Advance(animerecord.WishlistRetryInterval)
	require.NoError(t, f.service.ImportFollowing(t.Context(), f.pool, f.alice.UserID, testTID))
	got, err = f.service.FollowingViewings(t.Context(), f.pool, f.alice.UserID, testTID)
	require.NoError(t, err)
	assert.False(t, got.Failed)
	assert.Empty(t, got.Viewings, "a successful fetch replaces the previous result")
}

// TestImportFollowingCanceled は、ジョブが取り消されたら失敗として残さず、次に問い合わせ直せることを確認する (#1372)。
func TestImportFollowingCanceled(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.annict.mu.Lock()
	f.annict.hooks[opFollowing] = cancel
	f.annict.mu.Unlock()

	require.ErrorIs(t, f.service.ImportFollowing(ctx, f.pool, f.alice.UserID, testTID), context.Canceled)

	got, err := f.service.FollowingViewings(t.Context(), f.pool, f.alice.UserID, testTID)
	require.NoError(t, err)
	assert.False(t, got.Failed)
	assert.True(t, got.NeedsRefresh)
}

// TestImportFollowingSaveFailure は、取得できても保存できなければ、失敗として残し、すぐには問い合わせ直さないことを確認する (#1372)。
func TestImportFollowingSaveFailure(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAniList)
	// PostgreSQL の text は NUL を持てない。
	f.anilist.setFollowing([]fakeFollowing{{Username: userCurrent, WorkID: aniListID, Status: listCurrent, Notes: "a\x00b"}}, 0)

	require.NoError(t, f.service.ImportFollowing(t.Context(), f.pool, f.alice.UserID, testTID))

	got, err := f.service.FollowingViewings(t.Context(), f.pool, f.alice.UserID, testTID)
	require.NoError(t, err)
	assert.True(t, got.Failed)
	assert.False(t, got.NeedsRefresh)
}

// TestImportFollowingRateLimited は、429 を返した記録先には、示された長さの間、ほかのユーザーの分も問い合わせないことを確認する (#1372)。
func TestImportFollowingRateLimited(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	f.connect(t, f.bob, animerecord.DestinationAnnict)
	f.annict.mu.Lock()
	f.annict.retryAfter = "60"
	f.annict.mu.Unlock()
	f.annict.failNext(opFollowing, http.StatusTooManyRequests, 1)

	require.NoError(t, f.service.ImportFollowing(t.Context(), f.pool, f.alice.UserID, testTID))
	require.NoError(t, f.service.ImportFollowing(t.Context(), f.pool, f.bob.UserID, testTID))

	assert.Zero(t, f.annict.followingCount(), "the rate limited request is not answered and the next one is not sent")
	got, err := f.service.FollowingViewings(t.Context(), f.pool, f.bob.UserID, testTID)
	require.NoError(t, err)
	assert.True(t, got.Failed)
}

// TestFollowingRetention は、保持する期間を過ぎた視聴状況を返さず消すことと、連携を外すと消えることを確認する (#1372)。
func TestFollowingRetention(t *testing.T) {
	t.Parallel()

	count := func(t *testing.T, f *recordFixture) int {
		t.Helper()
		var rows int
		require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM anime_following_viewings) + (SELECT count(*) FROM anime_following_fetches)`).Scan(&rows))

		return rows
	}
	prepare := func(t *testing.T) *recordFixture {
		t.Helper()
		f := newRecordFixture(t)
		f.connect(t, f.alice, animerecord.DestinationAnnict)
		f.annict.setFollowing([]fakeFollowing{{Username: userOne, Name: "人", WorkID: annictWorkID, Status: stateWatching}}, 0)
		require.NoError(t, f.service.ImportFollowing(t.Context(), f.pool, f.alice.UserID, testTID))
		require.Equal(t, 2, count(t, f))

		return f
	}

	t.Run("expired rows are hidden and pruned", func(t *testing.T) {
		t.Parallel()
		f := prepare(t)
		f.clock.Advance(animerecord.FollowingRetention + time.Minute)

		got, err := f.service.FollowingViewings(t.Context(), f.pool, f.alice.UserID, testTID)
		require.NoError(t, err)
		assert.Empty(t, got.Viewings, "hidden before the prune job runs")

		require.NoError(t, animerecord.NewPruneWorker(f.service, f.pool).Work(t.Context(), nil))
		assert.Zero(t, count(t, f))
	})

	t.Run("disconnecting removes the rows", func(t *testing.T) {
		t.Parallel()
		f := prepare(t)
		_, err := f.pool.Exec(t.Context(), `DELETE FROM anime_record_connections WHERE user_id = $1`, f.alice.UserID)
		require.NoError(t, err)
		assert.Zero(t, count(t, f))
	})
}
