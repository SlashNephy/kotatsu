package query_test

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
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

			pool, err := database.Open(t.Context(), databasetest.New(t))
			require.NoError(t, err)
			t.Cleanup(pool.Close)
			require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))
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
