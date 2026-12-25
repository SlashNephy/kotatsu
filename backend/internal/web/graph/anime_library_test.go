package graph_test

import (
	"fmt"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const animeLibraryQuery = `{ animeLibrary { enabled imports { destination entryCount }
	works { id tid title status progress nextEpisode { number } sources { destination workId url progress }
		nextBroadcast { countStart countEnd program { name } }
		recordedEpisodes { countStart recordingCount watched recording { id name } recordings { id service { name } } } } } }`

type animeLibraryResult struct {
	AnimeLibrary struct {
		Enabled bool `json:"enabled"`
		Imports []struct {
			Destination string `json:"destination"`
			EntryCount  int    `json:"entryCount"`
		} `json:"imports"`
		Works []struct {
			ID          string `json:"id"`
			Tid         *int   `json:"tid"`
			Title       string `json:"title"`
			Status      string `json:"status"`
			Progress    *int   `json:"progress"`
			NextEpisode *struct {
				Number *int `json:"number"`
			} `json:"nextEpisode"`
			Sources []struct {
				Destination string `json:"destination"`
				WorkID      int    `json:"workId"`
				URL         string `json:"url"`
				Progress    *int   `json:"progress"`
			} `json:"sources"`
			NextBroadcast *struct {
				CountStart *float64 `json:"countStart"`
				CountEnd   *float64 `json:"countEnd"`
				Program    struct {
					Name string `json:"name"`
				} `json:"program"`
			} `json:"nextBroadcast"`
			RecordedEpisodes []struct {
				CountStart     float64 `json:"countStart"`
				RecordingCount int     `json:"recordingCount"`
				Watched        *bool   `json:"watched"`
				Recording      struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"recording"`
				Recordings []struct {
					ID      string `json:"id"`
					Service struct {
						Name string `json:"name"`
					} `json:"service"`
				} `json:"recordings"`
			} `json:"recordedEpisodes"`
		} `json:"works"`
	} `json:"animeLibrary"`
}

// TestAnimeLibrary は、視聴管理の画面の作品を、ユーザーごとに自分の分だけ、次の放送と録画のあるエピソードと一緒に返すことを確認する (#1231)。
func TestAnimeLibrary(t *testing.T) {
	t.Parallel()
	f := newFixture(t, nil)
	f.syncEPG(t)
	admin := f.as(t, adminName, domain.RoleAdmin)
	viewer := f.as(t, "viewer", domain.RoleViewer)
	other := f.as(t, "other", domain.RoleMember)
	linkWishlistProgram(t, f, 3273601024, time.Date(2026, 10, 10, 13, 0, 0, 0, time.UTC))
	_, err := f.pool.Exec(t.Context(), `INSERT INTO anime_works (source, syobocal_tid, position, annict_work_id, anilist_id, mal_id) VALUES ('arm', 6776, 0, 10, NULL, NULL)`)
	require.NoError(t, err)
	connectWishlist(t, f, viewer.userID)
	_, err = f.pool.Exec(t.Context(), `UPDATE anime_wishlist_entries SET status = 'watching', progress = 3 WHERE user_id = $1`, viewer.userID)
	require.NoError(t, err)
	// 番組表ではこたつテスト2 をこたつテスト1 より先に並べる。
	_, err = f.pool.Exec(t.Context(), `UPDATE services SET sort_order = CASE id WHEN 3273701032 THEN 1 ELSE 2 END WHERE id IN (3273601024, 3273701032)`)
	require.NoError(t, err)
	// 第 3 話と第 4 話の録画。第 4 話はこたつテスト1 で 2 回 (再放送も録った)、こたつテスト2 で 1 回録った。
	for i, recorded := range []struct {
		episode   float64
		serviceID int64
	}{{3, 3273601024}, {4, 3273601024}, {4, 3273701032}, {4, 3273601024}} {
		id := uuid.MustParse(fmt.Sprintf("0192f000-0000-7000-8000-%012d", i+1))
		episode := recorded.episode
		start := testNow().Add(-time.Duration(7-i) * 24 * time.Hour)
		_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
			VALUES ($1, $4, '作品A', '', $2, $3, 'completed', $2, now(), now())`, id, start, start.Add(30*time.Minute), recorded.serviceID)
		require.NoError(t, err)
		_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_anime_matches (recording_id, matched_at) VALUES ($1, now())`, id)
		require.NoError(t, err)
		_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_anime_episodes (recording_id, position, source, syobocal_tid, count_start, count_end, is_first, is_last)
			VALUES ($1, 0, 'syobocal', 6776, $2, $2, false, false)`, id, episode)
		require.NoError(t, err)
	}

	var got animeLibraryResult
	require.Empty(t, viewer.query(t, animeLibraryQuery, nil, &got))
	assert.False(t, got.AnimeLibrary.Enabled, "the linking is disabled by default")
	assert.Empty(t, got.AnimeLibrary.Works)
	require.Empty(t, admin.query(t, enableAnimeLinking, nil, nil))

	// 視聴者ロールのユーザーも、自分の作品は見られる。
	require.Empty(t, viewer.query(t, animeLibraryQuery, nil, &got))
	require.True(t, got.AnimeLibrary.Enabled)
	require.Len(t, got.AnimeLibrary.Imports, 1)
	assert.Equal(t, 1, got.AnimeLibrary.Imports[0].EntryCount)
	require.Len(t, got.AnimeLibrary.Works, 1)
	work := got.AnimeLibrary.Works[0]
	require.NotNil(t, work.Tid)
	assert.Equal(t, wishlistTID, *work.Tid)
	assert.NotEmpty(t, work.ID)
	assert.Equal(t, "作品A", work.Title)
	assert.Equal(t, "WATCHING", work.Status)
	require.NotNil(t, work.Progress)
	assert.Equal(t, 3, *work.Progress)
	require.NotNil(t, work.NextEpisode)
	require.NotNil(t, work.NextEpisode.Number)
	assert.Equal(t, 4, *work.NextEpisode.Number, "the next episode follows the progress")
	require.Len(t, work.Sources, 1)
	assert.Equal(t, "https://annict.com/works/10", work.Sources[0].URL)
	require.NotNil(t, work.NextBroadcast)
	assert.Equal(t, "作品A #5「話」", work.NextBroadcast.Program.Name)
	require.Len(t, work.RecordedEpisodes, 2)
	assert.InDelta(t, 3, work.RecordedEpisodes[0].CountStart, 0)
	assert.Equal(t, new(true), work.RecordedEpisodes[0].Watched)
	assert.InDelta(t, 4, work.RecordedEpisodes[1].CountStart, 0)
	assert.Equal(t, new(false), work.RecordedEpisodes[1].Watched)
	assert.Equal(t, 3, work.RecordedEpisodes[1].RecordingCount, "recordings of the same episode are grouped")
	assert.Equal(t, "作品A", work.RecordedEpisodes[1].Recording.Name)
	assert.Equal(t, graph.GlobalID("Recording", "0192f000-0000-7000-8000-000000000004"), work.RecordedEpisodes[1].Recording.ID, "the newest recording is the representative")
	// 局ごとに、最も新しく録ったものを 1 件ずつ、録った順ではなく、番組表と同じサービスの並び順で返す。
	require.Len(t, work.RecordedEpisodes[1].Recordings, 2)
	assert.Equal(t, graph.GlobalID("Recording", "0192f000-0000-7000-8000-000000000003"), work.RecordedEpisodes[1].Recordings[0].ID)
	assert.Equal(t, "こたつテスト2", work.RecordedEpisodes[1].Recordings[0].Service.Name)
	assert.Equal(t, graph.GlobalID("Recording", "0192f000-0000-7000-8000-000000000004"), work.RecordedEpisodes[1].Recordings[1].ID)
	assert.Equal(t, "こたつテスト1", work.RecordedEpisodes[1].Recordings[1].Service.Name)

	// ほかのユーザーの見たいリストは見えない。
	var others animeLibraryResult
	require.Empty(t, other.query(t, animeLibraryQuery, nil, &others))
	assert.True(t, others.AnimeLibrary.Enabled)
	assert.Empty(t, others.AnimeLibrary.Imports)
	assert.Empty(t, others.AnimeLibrary.Works)
}
