package anime_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
)

// libraryProgramName は、照合する放送の番組名。しょぼいカレンダーで引ける放送は、番組名を使わない。
const libraryProgramName = "テスト"

// libraryEpisodes は、ライブラリのファイルの放送に結びついたエピソードの TID と話数を、放送の順に返す。ファイルの放送を照合していなければ、
// matched は false。
func libraryEpisodes(t *testing.T, db *pgxpool.Pool, serviceID int64, start time.Time) ([][2]float64, bool) {
	t.Helper()

	episodes, match, err := anime.LibraryEpisodes(t.Context(), db, serviceID, start)
	require.NoError(t, err)
	result := make([][2]float64, 0, len(episodes))
	for _, episode := range episodes {
		tid, count := 0.0, 0.0
		if episode.TID != nil {
			tid = float64(*episode.TID)
		}
		if episode.CountStart != nil {
			count = *episode.CountStart
		}
		result = append(result, [2]float64{tid, count})
	}

	return result, match == anime.LibraryMatched
}

// TestMatchLibrary は、ライブラリのファイルの放送を照合し、番組表と過去の番組にない放送でも結びつきを残すことを確認する (#2930)。
func TestMatchLibrary(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// broadcast は、照合する放送。
		broadcast *anime.LibraryBroadcast
		// fail なら、しょぼいカレンダーへの問い合わせが失敗する。
		fail bool
		// matchProgram なら、照合の前に、番組表の番組を照合し、結びつきを確定させておく。
		matchProgram bool
		wantMatched  bool
		wantEpisodes [][2]float64
		wantLookups  int
	}{
		{
			name: "番組表にない放送も、しょぼいカレンダーで照合する",
			broadcast: &anime.LibraryBroadcast{
				ServiceID: grService, StartAt: jst(2, 1, 0), EndAt: jst(2, 1, 30), Name: libraryProgramName,
			},
			wantMatched: true, wantEpisodes: [][2]float64{{11, 2}}, wantLookups: 1,
		},
		{
			name: "同じ放送の番組の結びつきを確定させていれば、問い合わせずにコピーする",
			broadcast: &anime.LibraryBroadcast{
				ServiceID: grService, StartAt: jst(2, 0, 0), EndAt: jst(2, 0, 30), Name: libraryProgramName,
			},
			matchProgram: true, wantMatched: true, wantEpisodes: [][2]float64{{10, 5}}, wantLookups: 0,
		},
		{
			name: "Kotatsu のサービスがない局の放送は、問い合わせずに番組名で照合する",
			broadcast: &anime.LibraryBroadcast{
				ServiceID: 32_000*100_000 + 1024, StartAt: jst(2, 0, 0), EndAt: jst(2, 0, 30), Name: "ニュース",
			},
			wantMatched: true, wantEpisodes: [][2]float64{}, wantLookups: 0,
		},
		{
			name: "しょぼいカレンダーに問い合わせられなければ、照合したことにしない",
			broadcast: &anime.LibraryBroadcast{
				ServiceID: grService, StartAt: jst(2, 1, 0), EndAt: jst(2, 1, 30), Name: libraryProgramName,
			},
			fail: true, wantMatched: false, wantEpisodes: [][2]float64{}, wantLookups: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db, _, client, matcher := newMatchFixture(t)
			if tt.matchProgram {
				_, err := matcher.MatchHorizon(t.Context())
				require.NoError(t, err)
				_, err = db.Exec(t.Context(), `UPDATE program_anime_matches SET finalized_at = matched_at`)
				require.NoError(t, err)
				client.takeCalls()
			}
			client.set(defaultSyobocal().programs, tt.fail)
			_, err := matcher.MatchLibrary(t.Context(), tt.broadcast)
			require.NoError(t, err)
			assert.Len(t, client.takeCalls(), tt.wantLookups)
			if tt.matchProgram {
				// 番組が番組表と過去の番組から消え、番組の結びつきが消えても、ファイルの放送の結びつきは残る。
				_, err := db.Exec(t.Context(), `DELETE FROM programs`)
				require.NoError(t, err)
				_, err = db.Exec(t.Context(), `DELETE FROM program_anime_matches`)
				require.NoError(t, err)
			}
			episodes, matched := libraryEpisodes(t, db, tt.broadcast.ServiceID, tt.broadcast.StartAt)
			assert.Equal(t, tt.wantMatched, matched)
			assert.Equal(t, tt.wantEpisodes, episodes)

			// 照合した放送は、もう一度照合しない。
			_, err = matcher.MatchLibrary(t.Context(), tt.broadcast)
			require.NoError(t, err)
			if tt.wantMatched {
				assert.Empty(t, client.takeCalls())
			}
		})
	}
}
