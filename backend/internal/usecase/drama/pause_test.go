package drama_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/drama"
)

// TestMatchRequestedDuringRateLimit は、変更の記録の照合が TMDB に 429 で拒否され、問い合わせを控えている間に、管理者が照合の条件を変えたら、
// 控え終えてから、変えた後の条件で照合することを確認する (設計書 3.9)。
func TestMatchRequestedDuringRateLimit(t *testing.T) {
	t.Parallel()

	const title = "もうパパ！　＃７"
	endedAt, upcomingAt := jst(15, 22, 15), jst(18, 22, 15)
	tests := []struct {
		name string
		// request は、管理者の操作と同じく、照合の条件を変えて、照合のジョブを入れる。
		request    func(t *testing.T, f *fixture, client *jobs.Client)
		wantSeries int32
	}{
		{
			name: "override is changed",
			request: func(t *testing.T, f *fixture, client *jobs.Client) {
				t.Helper()
				overrides := drama.NewOverrides(f.clk, audit.NewRecorder(f.clk), client)
				require.NoError(t, overrides.Update(t.Context(), f.db, audit.System("test"), drama.TitleKeyOf(title),
					&drama.OverrideChange{SeriesID: new(int32(banshaku)), Exclude: false, Reset: false}))
			},
			wantSeries: banshaku,
		},
		{
			name: "linking is enabled again",
			request: func(t *testing.T, f *fixture, client *jobs.Client) {
				t.Helper()
				_, err := f.db.Exec(t.Context(), `UPDATE system_settings SET drama_linking_enabled = false`)
				require.NoError(t, err)
				enable(t, f.db, f.clk)
				require.NoError(t, drama.EnqueueStart(t.Context(), f.db, client))
			},
			wantSeries: moPapa,
		},
		{
			name: "token is entered again",
			request: func(t *testing.T, f *fixture, client *jobs.Client) {
				t.Helper()
				setToken(t, f.db, newTokens(t, f.clk), testTMDBKey)
				require.NoError(t, drama.EnqueueStart(t.Context(), f.db, client))
			},
			wantSeries: moPapa,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, 0)
			f.clk.Advance(23*time.Hour + 30*time.Minute)
			insertProgram(t, f.db, grService, 1, endedAt, jst(15, 23, 9), title, genreDrama)
			insertProgram(t, f.db, grService, 2, upcomingAt, jst(18, 23, 9), title, genreDrama)
			client := startMatchJobs(t, f)

			// 初めての照合は、今のバージョンを保存するだけなので、その後で EPG を変える。
			insertMatchJob(t, f, client, drama.MatchModeChanges)
			waitMatchJobs(t, f, isCompleted)
			insertProgram(t, f.db, grService, 3, jst(16, 16, 0), jst(16, 17, 0), "スケバン刑事Ⅱ　少女鉄仮面伝説　★第２６話🈞", genreDrama)
			_, err := f.db.Exec(t.Context(), `INSERT INTO epg_changes (version, service_id, start_at, end_at, created_at) VALUES (1, $1, $2, $3, now())`,
				grService, jst(16, 16, 0), jst(16, 17, 0))
			require.NoError(t, err)
			_, err = f.db.Exec(t.Context(), `INSERT INTO change_versions (channel, version, updated_at) VALUES ('epg', 1, now())
				ON CONFLICT (channel) DO UPDATE SET version = 1`)
			require.NoError(t, err)
			f.fake.setLimited(true)
			insertMatchJob(t, f, client, drama.MatchModeChanges)
			waitMatchJobs(t, f, isCompleted)
			require.Len(t, f.fake.takeRequests(), 1, "the changes job is rejected with a 429")
			f.fake.setLimited(false)

			// 控え終える 1 秒前に、条件を変える。
			f.clk.Advance(59 * time.Second)
			tt.request(t, f, client)
			waitMatchJobs(t, f, func(job *matchJob) bool { return isCompleted(job) || job.Snoozes > 0 })
			assert.Empty(t, f.fake.takeRequests(), "no requests while TMDB asks to wait")

			f.clk.Advance(time.Second)
			waitMatchJobs(t, f, isCompleted)
			for _, startAt := range []time.Time{endedAt, upcomingAt} {
				got, found := matchOf(t, f.db, grService, startAt)
				if assert.True(t, found, "the program at %s is matched after the wait", startAt) {
					assert.Equal(t, new(tt.wantSeries), got.SeriesID)
					assert.Equal(t, startAt.Equal(endedAt), got.Finalized)
				}
			}
		})
	}
}

// TestMatchJobsKeepRateLimited は、TMDB が 429 を返し続けても、控えている照合のジョブが、試行の回数を使わず、定期のジョブと重ならず、
// 待つたびに 1 回までしか問い合わせないことと、429 が止んだら照合を終えることを確認する。
func TestMatchJobsKeepRateLimited(t *testing.T) {
	t.Parallel()

	const cycles = 3
	modes := []string{drama.MatchModeHorizon, drama.MatchModeFinalize}
	f := newFixture(t, 0)
	f.clk.Advance(23*time.Hour + 30*time.Minute)
	insertProgram(t, f.db, grService, 1, jst(15, 22, 15), jst(15, 23, 9), "もうパパ！　＃７", genreDrama)
	insertProgram(t, f.db, grService, 2, jst(16, 16, 0), jst(16, 17, 0), "スケバン刑事Ⅱ　少女鉄仮面伝説　★第２６話🈞", genreDrama)
	f.fake.setLimited(true)
	_, err := f.matcher.MatchHorizon(t.Context())
	require.NoError(t, err)
	require.Len(t, f.fake.takeRequests(), 1)

	client := startMatchJobs(t, f)
	for _, mode := range modes {
		require.False(t, insertMatchJob(t, f, client, mode).UniqueSkippedAsDuplicate)
	}
	for cycle := 1; cycle <= cycles; cycle++ {
		found := waitMatchJobs(t, f, func(job *matchJob) bool { return job.Snoozes == cycle })
		require.Len(t, found, len(modes))
		for _, job := range found {
			assert.Equal(t, rivertype.JobStateScheduled, job.State)
			assert.Zero(t, job.Attempt, "waiting does not spend an attempt")
		}
		for _, mode := range modes {
			assert.True(t, insertMatchJob(t, f, client, mode).UniqueSkippedAsDuplicate, "a periodic job is not added next to the waiting one")
		}
		// 控え始めたときに止まっているので、初めは問い合わせない。その後は、同時に動いたジョブが、それぞれ 1 回まで問い合わせる。
		requests := f.fake.takeRequests()
		if cycle == 1 {
			assert.Empty(t, requests)
		} else {
			assert.NotEmpty(t, requests)
			assert.LessOrEqual(t, len(requests), len(modes))
		}

		if cycle == cycles {
			f.fake.setLimited(false)
		}
		f.clk.Advance(time.Minute)
		for _, job := range found {
			_, err := client.JobRetry(t.Context(), job.ID)
			require.NoError(t, err)
		}
	}
	assert.Len(t, waitMatchJobs(t, f, isCompleted), len(modes))
	got, found := matchOf(t, f.db, grService, jst(15, 22, 15))
	require.True(t, found)
	assert.True(t, got.Finalized)
	_, found = matchOf(t, f.db, grService, jst(16, 16, 0))
	assert.True(t, found)
}

// TestMatchJobsWithRejectedToken は、TMDB に 401 で拒否されたトークンでは、429 で控えている間でも、続きを待たずにジョブを終えることを確認する。
// 続きは、次の定期の照合に任せる (設計書 3.9)。
func TestMatchJobsWithRejectedToken(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		limited bool
	}{
		{name: "rejected", limited: false},
		{name: "rejected and rate limited", limited: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, 0)
			tokens := newTokens(t, f.clk)
			insertProgram(t, f.db, grService, 1, jst(15, 22, 15), jst(15, 23, 9), "もうパパ！　＃７", genreDrama)
			setToken(t, f.db, tokens, "wrong-token")
			_, err := f.matcher.MatchHorizon(t.Context())
			require.NoError(t, err)
			if tt.limited {
				// 入れ直したトークンが 429 で拒否された後に、拒否されたトークンに戻す。
				setToken(t, f.db, tokens, testTMDBKey)
				f.fake.setLimited(true)
				_, err := f.matcher.MatchHorizon(t.Context())
				require.NoError(t, err)
				setToken(t, f.db, tokens, "wrong-token")
			}
			require.NotEmpty(t, f.fake.takeRequests())

			client := startMatchJobs(t, f)
			insertMatchJob(t, f, client, drama.MatchModeHorizon)
			insertMatchJob(t, f, client, drama.MatchModeFinalize)
			for _, job := range waitMatchJobs(t, f, isCompleted) {
				assert.Zero(t, job.Snoozes)
			}
			assert.Empty(t, f.fake.takeRequests())
		})
	}
}

// matchJob は、照合のジョブの行。
type matchJob struct {
	ID      int64
	State   rivertype.JobState
	Attempt int
	Snoozes int
}

func isCompleted(job *matchJob) bool { return job.State == rivertype.JobStateCompleted }

// startMatchJobs は、f の Matcher で照合のジョブを実行するクライアントを動かす。定期のジョブは入れない。
func startMatchJobs(t *testing.T, f *fixture) *jobs.Client {
	t.Helper()

	logger := slog.New(slog.DiscardHandler)
	require.NoError(t, jobs.Migrate(t.Context(), logger, f.db))
	workers := river.NewWorkers()
	river.AddWorker(workers, drama.NewMatchWorker(f.matcher))
	client, err := jobs.NewClient(f.db, logger, &jobs.Options{PollOnly: false, Workers: workers, PeriodicJobs: nil})
	require.NoError(t, err)
	require.NoError(t, client.Start(t.Context()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
		defer cancel()
		assert.NoError(t, client.Stop(ctx))
	})

	return client
}

// insertMatchJob は、定期のジョブと同じ引数で、照合のジョブを入れる。
func insertMatchJob(t *testing.T, f *fixture, client *jobs.Client, mode string) *rivertype.JobInsertResult {
	t.Helper()

	var results []*rivertype.JobInsertResult
	require.NoError(t, pgx.BeginFunc(t.Context(), f.db, func(tx pgx.Tx) error {
		var err error
		results, err = client.InsertManyTx(t.Context(), tx, []river.InsertManyParams{{Args: drama.MatchArgs{Mode: mode, Request: ""}, InsertOpts: nil}})

		return err
	}))
	require.Len(t, results, 1)

	return results[0]
}

// waitMatchJobs は、すべての照合のジョブが settled を満たすまで待ち、その行を返す。
func waitMatchJobs(t *testing.T, f *fixture, settled func(job *matchJob) bool) []*matchJob {
	t.Helper()

	found := []*matchJob{}
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		rows, err := f.db.Query(t.Context(), `SELECT id, state::text, attempt, coalesce((metadata->>'snoozes')::int, 0) FROM river_job ORDER BY id`)
		require.NoError(c, err)
		found, err = pgx.CollectRows(rows, pgx.RowToAddrOfStructByPos[matchJob])
		require.NoError(c, err)
		assert.NotEmpty(c, found)
		for _, job := range found {
			assert.True(c, settled(job), "job %+v", job)
		}
	}, 20*time.Second, 20*time.Millisecond)

	return found
}
