package query_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
)

// syncNow は、偽チューナーの EPG を取り込む時刻。番組は 11:00 から 30 分ごとに 14 個で、eventId n は 10:30 + 30n 分に始まる。
func syncNow() time.Time {
	return time.Date(2026, 10, 10, 12, 10, 0, 0, time.UTC)
}

func at(hour, minute int) time.Time {
	return time.Date(2026, 10, 10, hour, minute, 0, 0, time.UTC)
}

// TestListCurrentAndUpcomingPrograms は、放送中の番組とこれからの番組を返し、終わった番組を返さないことを確認する。
// 終了時刻が未定の番組は、始まってから時間が経っても、放送中として返す (#2322、設計書 9.8)。
func TestListCurrentAndUpcomingPrograms(t *testing.T) {
	t.Parallel()

	serviceID := faketuner.ServiceItemID(0x7FE0, 0x0400)
	tests := []struct {
		name string
		// undecided は、終了時刻を未定にする番組の eventId。
		undecided []int64
		now, to   time.Time
		want      []int64
	}{
		{
			name: "放送中とこれからの番組を返し、終わった番組は返さない",
			now:  at(12, 40), to: at(12, 40).Add(7 * 24 * time.Hour),
			want: []int64{4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14},
		},
		{
			name:      "終了時刻が未定の番組は、始まってから 1 時間を過ぎても返す",
			undecided: []int64{2},
			now:       at(12, 40), to: at(12, 40).Add(7 * 24 * time.Hour),
			want: []int64{2, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14},
		},
		{
			name:      "to より後に始まる番組は、終了時刻が未定でも返さない",
			undecided: []int64{6},
			now:       at(12, 40), to: at(13, 30),
			want: []int64{4, 5},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
			require.NoError(t, err)
			t.Cleanup(pool.Close)
			server := httptest.NewServer(faketuner.New(faketuner.DefaultOptions(syncNow(), nil)))
			t.Cleanup(server.Close)
			client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
			require.NoError(t, err)
			_, err = epg.NewReconciler(pool, client, clocktest.NewFake(syncNow()), func(context.Context, pgx.Tx) error { return nil }).SyncAll(t.Context())
			require.NoError(t, err)
			for _, eventID := range tt.undecided {
				// EPG の取り込みと同じく、終了時刻が未定の番組は、終わりを始まりと同じ時刻で保存する。
				_, err := pool.Exec(t.Context(), `UPDATE programs SET end_undecided = true, end_at = start_at WHERE service_id = $1 AND event_id = $2`,
					serviceID, eventID)
				require.NoError(t, err)
			}

			programs, err := query.New(pool).ListCurrentAndUpcomingPrograms(t.Context(), query.ListCurrentAndUpcomingProgramsParams{
				ServiceIDs: []int64{serviceID}, Now: tt.now, ToAt: tt.to,
			})
			require.NoError(t, err)
			got := make([]int64, 0, len(programs))
			for i := range programs {
				got = append(got, programs[i].EventID)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestSearchProgramCandidatesPlansPerArguments は、番組の検索が同じ接続で繰り返しても、引数の値ごとに計画を作ることを確認する
// (設計書 3.5)。PostgreSQL は、プリペアドステートメントを 5 回実行した後は、引数の値を見ない汎用の計画に替えることがある。
func TestSearchProgramCandidatesPlansPerArguments(t *testing.T) {
	t.Parallel()

	const searches = 10
	tests := []struct {
		name string
		// statement は、実行するプリペアドステートメントの、sqlc の問い合わせの名前。
		statement string
		params    query.SearchProgramCandidatesParams
	}{
		{
			name:      "放送前の番組だけを探す",
			statement: "SearchProgramCandidates",
			params:    query.SearchProgramCandidatesParams{},
		},
		{
			name:      "過去の番組も探す",
			statement: "SearchProgramCandidates",
			params:    query.SearchProgramCandidatesParams{IncludeArchive: true, ArchiveFrom: at(0, 0), ArchiveTo: syncNow()},
		},
		{
			name:      "gram で絞る",
			statement: "SearchProgramCandidatesByGrams",
			params:    query.SearchProgramCandidatesParams{RequiredGrams: []string{"番"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := databasetest.NewMigrated(t)
			pool, err := database.Open(t.Context(), cfg)
			require.NoError(t, err)
			t.Cleanup(pool.Close)
			// プリペアドステートメントは接続ごとに持つので、1 本の接続だけで繰り返す。
			poolConfig := pool.Config()
			poolConfig.MaxConns = 1
			single, err := pgxpool.NewWithConfig(t.Context(), poolConfig)
			require.NoError(t, err)
			t.Cleanup(single.Close)

			// 接続の既定を汎用の計画にし、番組の検索が自分で計画の作り方を選ばなければ、必ず汎用の計画になるようにする。
			_, err = single.Exec(t.Context(), "SET plan_cache_mode = force_generic_plan")
			require.NoError(t, err)

			params := tt.params
			// 絞り込まない条件には、使う側と同じく空のスライスを渡す。nil は NULL になり、条件の全体が偽とみなされて、番組を読まない計画になる。
			params.ChannelTypes, params.ExcludedChannelTypes = []string{}, []string{}
			params.ServiceIDs, params.ExcludedServiceIDs = []int64{}, []int64{}
			params.GenreLv1s, params.ExcludedGenreLv1s = []int64{}, []int64{}
			params.KeywordPatterns, params.KeywordInName, params.KeywordInDescription = []string{}, []bool{}, []bool{}
			params.MediaServiceTypes = domain.MediaServiceTypes()
			params.Now = syncNow()
			params.AfterStartAt = time.Unix(0, 0).UTC()
			params.BatchSize = 500
			queries := query.New(single)
			for range searches {
				_, err := queries.SearchProgramCandidates(t.Context(), params)
				require.NoError(t, err)
			}

			var generic, custom int64
			require.NoError(t, single.QueryRow(t.Context(),
				`SELECT generic_plans, custom_plans FROM pg_prepared_statements WHERE starts_with(statement, '-- name: ' || $1::text || ' ')`,
				tt.statement).Scan(&generic, &custom))
			assert.Zero(t, generic, "generic plans")
			assert.EqualValues(t, searches, custom, "custom plans")
		})
	}
}
