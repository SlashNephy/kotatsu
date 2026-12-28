package anime_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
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

// TestListProgramEpisodes は、番組ごとの結びついたエピソードを、番組の数によらずエピソードと作品で 1 回ずつの問い合わせで返し、
// 番組ごとに正しく分けることを確認する (設計書 3.8)。番組表の番組ごとに問い合わせると、番組の数だけ DB の接続を使う。
func TestListProgramEpisodes(t *testing.T) {
	t.Parallel()

	pool := newDB(t)
	start := testNow()
	later := start.Add(30 * time.Minute)
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{
			sql:  `INSERT INTO program_anime_matches (service_id, start_at, event_id, matched_at) VALUES ($1, $3, 1, now()), ($2, $3, 1, now()), ($2, $4, 2, now())`,
			args: []any{grService, bsService, start, later},
		},
		{
			sql: `INSERT INTO program_anime_episodes (service_id, start_at, position, source, syobocal_tid, count_start, count_end, subtitle, is_first, is_last)
				VALUES ($1, $3, 0, 'syobocal', 6776, 1, 1, 'はじまり', true, false), ($1, $3, 1, 'title', NULL, 2, 2, NULL, false, false),
				($2, $3, 0, 'syobocal', 6777, 12, 12, 'おわり', false, true), ($2, $4, 0, 'title', NULL, 3, 3, NULL, false, false)`,
			args: []any{grService, bsService, start, later},
		},
		{
			sql: `INSERT INTO anime_works (source, syobocal_tid, position, annict_work_id, anilist_id, mal_id)
				VALUES ('arm', 6776, 0, 10079, 154587, NULL), ('arm', 6777, 0, 20001, NULL, NULL), ('arm', 6777, 1, 20002, NULL, 30002)`,
			args: []any{},
		},
	} {
		_, err := pool.Exec(t.Context(), statement.sql, statement.args...)
		require.NoError(t, err)
	}

	first := &anime.LinkedEpisode{
		Episode: &anime.Episode{
			Source: "syobocal", TID: new(int32(6776)), PID: nil, CountStart: new(1.0), CountEnd: new(1.0),
			Subtitle: new("はじまり"), First: true, Last: false, Rerun: false,
		},
		Works: []*anime.Work{{AnnictWorkID: new(int32(10079)), AniListID: new(int32(154587)), MALID: nil}},
	}
	second := &anime.LinkedEpisode{
		Episode: &anime.Episode{
			Source: "title", TID: nil, PID: nil, CountStart: new(2.0), CountEnd: new(2.0), Subtitle: nil, First: false, Last: false, Rerun: false,
		},
		Works: []*anime.Work{},
	}
	last := &anime.LinkedEpisode{
		Episode: &anime.Episode{
			Source: "syobocal", TID: new(int32(6777)), PID: nil, CountStart: new(12.0), CountEnd: new(12.0),
			Subtitle: new("おわり"), First: false, Last: true, Rerun: false,
		},
		Works: []*anime.Work{
			{AnnictWorkID: new(int32(20001)), AniListID: nil, MALID: nil},
			{AnnictWorkID: new(int32(20002)), AniListID: nil, MALID: new(int32(30002))},
		},
	}
	untitled := &anime.LinkedEpisode{
		Episode: &anime.Episode{
			Source: "title", TID: nil, PID: nil, CountStart: new(3.0), CountEnd: new(3.0), Subtitle: nil, First: false, Last: false, Rerun: false,
		},
		Works: []*anime.Work{},
	}

	tests := []struct {
		name     string
		programs []anime.ProgramStart
		want     [][]*anime.LinkedEpisode
		// wantQueries は、DB に問い合わせる回数。番組の数によらない。
		wantQueries int32
	}{
		{
			// 開始時刻のタイムゾーンが DB から読んだ値と違っても、同じ番組として分ける。
			name: "splits the episodes and works by program with one query each",
			programs: []anime.ProgramStart{
				{ServiceID: grService, StartAt: start.In(time.FixedZone("JST", 9*60*60))},
				{ServiceID: grService, StartAt: later},
				{ServiceID: bsService, StartAt: start},
			},
			want:        [][]*anime.LinkedEpisode{{first, second}, {}, {last}},
			wantQueries: 2,
		},
		{
			name:        "does not query the works when no episode has a TID",
			programs:    []anime.ProgramStart{{ServiceID: bsService, StartAt: later}, {ServiceID: grService, StartAt: later}},
			want:        [][]*anime.LinkedEpisode{{untitled}, {}},
			wantQueries: 1,
		},
		{
			name:        "does not query for no programs",
			programs:    []anime.ProgramStart{},
			want:        [][]*anime.LinkedEpisode{},
			wantQueries: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := &countingDB{Pool: pool, queries: atomic.Int32{}}
			got, err := anime.ListProgramEpisodes(t.Context(), db, tt.programs)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantQueries, db.queries.Load())
		})
	}
}
