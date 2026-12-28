package drama_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/drama"
)

// countingDB は、DB に問い合わせた回数を数える。
type countingDB struct {
	*pgxpool.Pool

	queries atomic.Int32
}

var _ sqlc.DBTX = new(countingDB)

func (c *countingDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	c.queries.Add(1)

	return c.Pool.Query(ctx, sql, args...)
}

func (c *countingDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	c.queries.Add(1)

	return c.Pool.QueryRow(ctx, sql, args...)
}

// TestListEpisodes は、番組と録画に結びついた作品とエピソードを、件数によらず結びつき、作品、シーズンの 1 回ずつの問い合わせで読み、
// 渡した順に分けることを確認する (#2828)。
func TestListEpisodes(t *testing.T) {
	t.Parallel()

	const (
		cached  = int32(100)
		expired = int32(200)
	)
	pool := newDB(t)
	start := jst(15, 22, 0)
	later := start.Add(time.Hour)
	starts := []time.Time{start, later, later.Add(time.Hour), later.Add(2 * time.Hour), later.Add(3 * time.Hour)}
	recordings := make([]uuid.UUID, 0, len(starts))
	for _, at := range starts {
		recordings = append(recordings, insertRecording(t, pool, grService, at, at.Add(time.Hour)))
	}
	// 1 件目と 2 件目は同じシーズンの別のエピソード、3 件目はキャッシュのない作品、4 件目はエピソードの決まらない番組、5 件目は作品に結びつかない番組。
	for i, columns := range [][]any{
		{new(cached), new(int32(1)), new(int32(1)), new(drama.SeriesSourceSearch), new(drama.EpisodeSourceAirDate)},
		{new(cached), new(int32(1)), new(int32(2)), new(drama.SeriesSourceSearch), new(drama.EpisodeSourceAirDate)},
		{new(expired), new(int32(3)), new(int32(4)), new(drama.SeriesSourceSearch), new(drama.EpisodeSourceAirDate)},
		{new(cached), nil, nil, new(drama.SeriesSourceSearch), nil},
		{nil, nil, nil, nil, nil},
	} {
		_, err := pool.Exec(t.Context(), `INSERT INTO program_drama_matches (service_id, start_at, event_id, title_key, tmdb_series_id, season_number,
			episode_number, series_source, episode_source, matched_at) VALUES ($1, $2, $3, 'key', $4, $5, $6, $7, $8, now())`,
			append([]any{grService, starts[i], i + 1}, columns...)...)
		require.NoError(t, err)
		_, err = pool.Exec(t.Context(), `INSERT INTO recording_drama_matches (recording_id, tmdb_series_id, season_number,
			episode_number, series_source, episode_source, matched_at) VALUES ($1, $2, $3, $4, $5, $6, now())`,
			append([]any{recordings[i]}, columns...)...)
		require.NoError(t, err)
	}
	_, err := pool.Exec(t.Context(), `INSERT INTO tmdb_series (id, name, original_name, seasons, fetched_at) VALUES ($1, '作品', '', '[]', now())`, cached)
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO tmdb_seasons (series_id, season_number, episodes, fetched_at)
		VALUES ($1, 1, '[{"episodeNumber": 1, "name": "はじまり"}, {"episodeNumber": 2, "name": "つづき"}]', now())`, cached)
	require.NoError(t, err)

	episode := func(seriesID int32, seriesName *string, season, number int32, name *string) *drama.LinkedEpisode {
		return &drama.LinkedEpisode{
			SeriesID: seriesID, SeriesName: seriesName, SeriesOriginalName: nil, SeasonNumber: &season, EpisodeNumber: &number, EpisodeName: name,
			SeriesSource: drama.SeriesSourceSearch, EpisodeSource: drama.EpisodeSourceAirDate,
		}
	}
	first := episode(cached, new("作品"), 1, 1, new("はじまり"))
	second := episode(cached, new("作品"), 1, 2, new("つづき"))
	unnamed := episode(expired, nil, 3, 4, nil)
	seriesOnly := &drama.LinkedEpisode{
		SeriesID: cached, SeriesName: new("作品"), SeriesOriginalName: nil, SeasonNumber: nil, EpisodeNumber: nil, EpisodeName: nil,
		SeriesSource: drama.SeriesSourceSearch, EpisodeSource: "",
	}

	tests := []struct {
		name string
		// indexes は、読む番組と録画の、starts と recordings の番号。-1 なら、結びつきの行がないもの。
		indexes []int
		want    []*drama.LinkedEpisode
		// wantQueries は、DB に問い合わせる回数。件数によらない。
		wantQueries int32
	}{
		{
			name:    "結びつき、作品、シーズンを 1 回ずつ問い合わせて、渡した順に分ける",
			indexes: []int{4, 2, 1, -1, 0, 3}, want: []*drama.LinkedEpisode{nil, unnamed, second, nil, first, seriesOnly}, wantQueries: 3,
		},
		{name: "エピソードが決まっていなければ、シーズンを問い合わせない", indexes: []int{3}, want: []*drama.LinkedEpisode{seriesOnly}, wantQueries: 2},
		{name: "作品に結びつかなければ、作品を問い合わせない", indexes: []int{4, -1}, want: []*drama.LinkedEpisode{nil, nil}, wantQueries: 1},
		{name: "空なら問い合わせない", indexes: []int{}, want: []*drama.LinkedEpisode{}, wantQueries: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			programs := make([]drama.ProgramStart, 0, len(tt.indexes))
			recordingIDs := make([]uuid.UUID, 0, len(tt.indexes))
			for _, i := range tt.indexes {
				if i < 0 {
					programs = append(programs, drama.ProgramStart{ServiceID: grService, StartAt: start.Add(-time.Hour)})
					recordingIDs = append(recordingIDs, uuid.New())

					continue
				}
				// 開始時刻のタイムゾーンが DB から読んだ値と違っても、同じ番組として分ける。
				programs = append(programs, drama.ProgramStart{ServiceID: grService, StartAt: starts[i].UTC()})
				recordingIDs = append(recordingIDs, recordings[i])
			}

			db := &countingDB{Pool: pool, queries: atomic.Int32{}}
			got, err := drama.ListProgramEpisodes(t.Context(), db, programs)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantQueries, db.queries.Load())

			db = &countingDB{Pool: pool, queries: atomic.Int32{}}
			got, err = drama.ListRecordingEpisodes(t.Context(), db, recordingIDs)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantQueries, db.queries.Load())
		})
	}
}
