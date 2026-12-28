package drama_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/tmdb"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/drama"
)

// TestOverrideDuringMatch は、照合のジョブが TMDB に問い合わせている間に、管理者が作品の上書きを変えたときも、変えた後の作品に結びつけることを
// 確認する (設計書 3.9)。実行中のジョブと同じ種類の照合も、改めて動かす。
func TestOverrideDuringMatch(t *testing.T) {
	t.Parallel()

	const title = "もうパパ！　＃７"
	startAt := jst(15, 22, 15)
	tests := []struct {
		mode string
		now  time.Time
		// wantFinalized は、照合した後に、結びつきが確定しているかどうか。
		wantFinalized bool
	}{
		{mode: drama.MatchModeFinalize, now: jst(15, 23, 30), wantFinalized: true},
		{mode: drama.MatchModeHorizon, now: jst(15, 21, 0), wantFinalized: false},
	}
	for _, tt := range tests {
		t.Run(tt.mode, func(t *testing.T) {
			t.Parallel()

			db := newDB(t)
			logger := slog.New(slog.DiscardHandler)
			require.NoError(t, jobs.Migrate(t.Context(), logger, db))
			clk := clocktest.NewFake(tt.now)
			enable(t, db, clk)
			tokens := newTokens(t, clk)
			setToken(t, db, tokens, testTMDBKey)
			insertProgram(t, db, grService, 1, startAt, jst(15, 23, 9), title, genreDrama)
			inserter, err := jobs.NewClient(db, logger, &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
			require.NoError(t, err)
			overrides := drama.NewOverrides(clk, audit.NewRecorder(clk), inserter)

			// 初めての問い合わせに答える前に、上書きを決める。
			fake := newFakeTMDB()
			var updated atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !updated.Swap(true) {
					assert.NoError(t, overrides.Update(r.Context(), db, audit.System("test"), drama.TitleKeyOf(title),
						&drama.OverrideChange{SeriesID: new(int32(banshaku)), Exclude: false, Reset: false}))
				}
				fake.ServeHTTP(w, r)
			}))
			t.Cleanup(server.Close)
			client := tmdb.NewClient(&tmdb.Options{HTTPClient: tmdb.NewHTTPClient(nil), URL: server.URL, Interval: time.Millisecond})
			workers := river.NewWorkers()
			river.AddWorker(workers, drama.NewMatchWorker(drama.NewMatcher(db, clk, client, tokens, logger, 0)))
			runner, err := jobs.NewClient(db, logger, &jobs.Options{PollOnly: false, Workers: workers, PeriodicJobs: nil})
			require.NoError(t, err)
			require.NoError(t, pgx.BeginFunc(t.Context(), db, func(tx pgx.Tx) error {
				_, err := inserter.InsertManyTx(t.Context(), tx, []river.InsertManyParams{{Args: drama.MatchArgs{Mode: tt.mode, Request: ""}, InsertOpts: nil}})

				return err
			}))
			require.NoError(t, runner.Start(t.Context()))
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
				defer cancel()
				assert.NoError(t, runner.Stop(ctx))
			})

			// 先に入れたジョブと、上書きで入れた 2 つのジョブが終わるのを待つ。
			require.EventuallyWithT(t, func(c *assert.CollectT) {
				var completed, left int
				assert.NoError(c, db.QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE state = 'completed'),
					count(*) FILTER (WHERE state <> 'completed') FROM river_job`).Scan(&completed, &left))
				assert.Equal(c, 3, completed)
				assert.Zero(c, left)
			}, 20*time.Second, 20*time.Millisecond)

			got, found := matchOf(t, db, grService, startAt)
			require.True(t, found)
			assert.Equal(t, new(int32(banshaku)), got.SeriesID)
			assert.Equal(t, new(drama.SeriesSourceOverride), got.SeriesSource)
			assert.Equal(t, tt.wantFinalized, got.Finalized)
		})
	}
}

// TestMatchDiscardsStaleOverride は、照合している間に作品の上書きが変わったら、前の上書きで決めた結果を書かず、確定もさせないことを
// 確認する。上書きで入れたジョブが先に終わっていても、前の結果で書き戻さないためである。
func TestMatchDiscardsStaleOverride(t *testing.T) {
	t.Parallel()

	const title = "もうパパ！　＃７"
	startAt := jst(15, 22, 15)
	db := newDB(t)
	clk := clocktest.NewFake(jst(15, 23, 30))
	enable(t, db, clk)
	tokens := newTokens(t, clk)
	setToken(t, db, tokens, testTMDBKey)
	insertProgram(t, db, grService, 1, startAt, jst(15, 23, 9), title, genreDrama)
	overrides := drama.NewOverrides(clk, audit.NewRecorder(clk), nil)
	fake := newFakeTMDB()
	var updated atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !updated.Swap(true) {
			assert.NoError(t, overrides.Update(r.Context(), db, audit.System("test"), drama.TitleKeyOf(title),
				&drama.OverrideChange{SeriesID: nil, Exclude: true, Reset: false}))
		}
		fake.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	client := tmdb.NewClient(&tmdb.Options{HTTPClient: tmdb.NewHTTPClient(nil), URL: server.URL, Interval: time.Millisecond})
	matcher := drama.NewMatcher(db, clk, client, tokens, slog.New(slog.DiscardHandler), 0)

	result, err := matcher.Finalize(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 0, result.Finalized)
	assert.Equal(t, 1, result.Deferred)
	_, found := matchOf(t, db, grService, startAt)
	assert.False(t, found)

	result, err = matcher.Finalize(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, result.Finalized)
	got, found := matchOf(t, db, grService, startAt)
	require.True(t, found)
	assert.Nil(t, got.SeriesID)
	assert.True(t, got.Finalized)
}
