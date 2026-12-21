package epg_test

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
)

const (
	bs4k = "BS4K"
	ext1 = "EXT1"
	ext2 = "EXT2"
)

// TestEnsureChannelTypeSortOrder は、同期で見つけた順に種別を足したときの並び順の既定値を確認する。
func TestEnsureChannelTypeSortOrder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// existing は、先に入っている種別と並び順 (管理者が変えたものを含む)。
		existing map[string]int32
		// found は、同期で見つけた種別。この順に足す。
		found []string
		want  map[string]int32
	}{
		{
			name:  "SKY は CS の次、BS4K はその次に並べる",
			found: []string{bs4k, "SKY", "CS", "BS", "GR"},
			want:  map[string]int32{"GR": 10, "BS": 20, "CS": 30, "SKY": 40, bs4k: 50},
		},
		{
			name:  "既定値の無い種別は、100 から見つけた順に 10 ずつ後ろに並べる",
			found: []string{"GR", ext2, bs4k, ext1, "EXT3"},
			want:  map[string]int32{"GR": 10, ext2: 100, bs4k: 50, ext1: 110, "EXT3": 120},
		},
		{
			name:     "管理者が変えた並び順は変えず、既定値の無い種別はその後ろに並べる",
			existing: map[string]int32{"GR": 300, ext1: 150},
			found:    []string{"GR", ext1, ext2},
			want:     map[string]int32{"GR": 300, ext1: 150, ext2: 310},
		},
		{
			name:     "並び順の上限を超えない",
			existing: map[string]int32{ext1: 10000},
			found:    []string{ext2},
			want:     map[string]int32{ext1: 10000, ext2: 10000},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pool, err := database.Open(t.Context(), databasetest.New(t))
			require.NoError(t, err)
			t.Cleanup(pool.Close)
			require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))
			q := sqlc.New(pool)

			for channelType, order := range tt.existing {
				require.NoError(t, q.EnsureChannelType(t.Context(), sqlc.EnsureChannelTypeParams{
					Type: channelType, DisplayName: channelType, SortOrder: new(order),
				}))
			}
			for _, channelType := range tt.found {
				require.NoError(t, q.EnsureChannelType(t.Context(), epg.ChannelTypeParams(channelType)))
			}

			rows, err := pool.Query(t.Context(), "SELECT type, sort_order FROM channel_types")
			require.NoError(t, err)
			got := map[string]int32{}
			for rows.Next() {
				var channelType string
				var order int32
				require.NoError(t, rows.Scan(&channelType, &order))
				got[channelType] = order
			}
			require.NoError(t, rows.Err())
			assert.Equal(t, tt.want, got)
		})
	}
}
