package animerecord_test

import (
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/animerecord"
)

const (
	// firstTID と secondTID は、作品の TID。
	firstTID  = 100
	secondTID = 200
	// titleFromAnnict と titleFromAniList は、記録先が示した作品名。
	titleFromAnnict  = "Annict の作品名"
	titleFromAniList = "AniList の作品名"
)

// annictEntry は、見たいリストの、Annict の作品 1 を返す。
func annictEntry(modify ...func(e *sqlc.AnimeWishlistEntry)) sqlc.AnimeWishlistEntry {
	return wishlistEntry(animerecord.DestinationAnnict, 1, titleFromAnnict, modify)
}

// aniListEntry は、見たいリストの、AniList の作品 workID を返す。
func aniListEntry(workID int32, modify ...func(e *sqlc.AnimeWishlistEntry)) sqlc.AnimeWishlistEntry {
	return wishlistEntry(animerecord.DestinationAniList, workID, titleFromAniList, modify)
}

func wishlistEntry(destination string, workID int32, title string, modify []func(e *sqlc.AnimeWishlistEntry)) sqlc.AnimeWishlistEntry {
	entry := sqlc.AnimeWishlistEntry{Destination: destination, WorkID: workID, Title: title, Status: animerecord.WishlistWatching}
	for _, m := range modify {
		m(&entry)
	}

	return entry
}

// mapping は、作品 tid の、Annict の作品 ID と AniList の ID の対応を返す。0 なら対応がない。
func mapping(tid, annict, aniList int32) sqlc.ListAnimeWorksByExternalIDsRow {
	row := sqlc.ListAnimeWorksByExternalIDsRow{SyobocalTid: tid, AnnictWorkID: nil, AnilistID: nil}
	if annict != 0 {
		row.AnnictWorkID = &annict
	}
	if aniList != 0 {
		row.AnilistID = &aniList
	}

	return row
}

// TestGroupLibraryWorks は、記録先ごとの作品を TID ごとにまとめ、記録先で違う値からどれを選ぶかを確認する (#1231)。
func TestGroupLibraryWorks(t *testing.T) {
	t.Parallel()

	progress := func(n int32) func(e *sqlc.AnimeWishlistEntry) {
		return func(e *sqlc.AnimeWishlistEntry) { e.Progress = &n }
	}
	season := func(year int32, name string) func(e *sqlc.AnimeWishlistEntry) {
		return func(e *sqlc.AnimeWishlistEntry) { e.SeasonYear, e.SeasonName = &year, &name }
	}
	next := func(id string, number int32) func(e *sqlc.AnimeWishlistEntry) {
		return func(e *sqlc.AnimeWishlistEntry) { e.NextEpisodeID, e.NextEpisodeNumber = &id, &number }
	}
	image := func(url string) func(e *sqlc.AnimeWishlistEntry) {
		return func(e *sqlc.AnimeWishlistEntry) { e.ImageURL = &url }
	}
	both := []sqlc.ListAnimeWorksByExternalIDsRow{mapping(firstTID, 1, 2)}

	tests := []struct {
		name     string
		rows     []sqlc.AnimeWishlistEntry
		mappings []sqlc.ListAnimeWorksByExternalIDsRow
		check    func(t *testing.T, works []*animerecord.LibraryWork)
	}{
		{
			name: "見たいリストが空", rows: nil, mappings: nil,
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				assert.Equal(t, []*animerecord.LibraryWork{}, works)
			},
		},
		{
			name: "同じ TID の作品は 1 つにまとめ、作品名と記録先の並びは Annict を先にする",
			rows: []sqlc.AnimeWishlistEntry{aniListEntry(2), annictEntry()}, mappings: both,
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				require.Len(t, works, 1)
				assert.EqualValues(t, firstTID, *works[0].TID)
				assert.Equal(t, titleFromAnnict, works[0].Title)
				require.Len(t, works[0].Sources, 2)
				assert.Equal(t, animerecord.DestinationAnnict, works[0].Sources[0].Destination)
			},
		},
		{
			name: "Annict の作品名が空白なら、AniList の作品名を使う",
			rows: []sqlc.AnimeWishlistEntry{annictEntry(func(e *sqlc.AnimeWishlistEntry) { e.Title = " " }), aniListEntry(2)}, mappings: both,
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				assert.Equal(t, titleFromAniList, works[0].Title)
			},
		},
		{
			name: "分割して登録された作品は、どの TID の作品にも入れる",
			rows: []sqlc.AnimeWishlistEntry{annictEntry()}, mappings: []sqlc.ListAnimeWorksByExternalIDsRow{mapping(firstTID, 1, 0), mapping(secondTID, 1, 0)},
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				require.Len(t, works, 2)
				assert.EqualValues(t, firstTID, *works[0].TID)
				assert.EqualValues(t, secondTID, *works[1].TID)
			},
		},
		{
			name: "同じ TID の対応が何行あっても、記録先の作品は 1 つにする",
			rows: []sqlc.AnimeWishlistEntry{annictEntry()}, mappings: []sqlc.ListAnimeWorksByExternalIDsRow{mapping(firstTID, 1, 2), mapping(firstTID, 1, 3)},
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				require.Len(t, works, 1)
				assert.Len(t, works[0].Sources, 1)
			},
		},
		{
			name: "対応のない作品は、記録先の作品ごとに分ける",
			rows: []sqlc.AnimeWishlistEntry{annictEntry(), aniListEntry(1)}, mappings: nil,
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				require.Len(t, works, 2)
				assert.Nil(t, works[0].TID)
				assert.Nil(t, works[1].TID)
			},
		},
		{
			name: "見終えた話数は大きいほう。Annict の次のエピソードが見終えたものなら、続きの話数だけを持つ",
			rows: []sqlc.AnimeWishlistEntry{annictEntry(progress(2), next("E3", 3)), aniListEntry(2, progress(3))}, mappings: both,
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				assert.EqualValues(t, 3, *works[0].Progress)
				assert.Equal(t, &animerecord.WishlistEpisode{ID: "", Number: new(int32(4)), NumberText: "", Title: ""}, works[0].NextEpisode)
			},
		},
		{
			name: "すべてのエピソードを見終えていれば、次のエピソードはない",
			rows: []sqlc.AnimeWishlistEntry{aniListEntry(2, progress(12), func(e *sqlc.AnimeWishlistEntry) { e.EpisodesCount = new(int32(12)) })}, mappings: both,
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				assert.Nil(t, works[0].NextEpisode)
			},
		},
		{
			name: "放送の時期は、後から来ても Annict の値にする",
			rows: []sqlc.AnimeWishlistEntry{
				aniListEntry(2, season(2025, animerecord.SeasonWinter)), annictEntry(season(2026, animerecord.SeasonSpring)),
			},
			mappings: both,
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				assert.EqualValues(t, 2026, *works[0].SeasonYear)
				assert.Equal(t, animerecord.SeasonSpring, works[0].SeasonName)
			},
		},
		{
			name: "先に来た Annict の時期と AniList の画像は、後から来た値で上書きしない",
			rows: []sqlc.AnimeWishlistEntry{
				aniListEntry(2, image("https://anilist.example/b.png")),
				annictEntry(season(2026, animerecord.SeasonSpring), image("https://annict.example/a.png")),
				aniListEntry(3, season(2025, animerecord.SeasonWinter)),
			},
			mappings: []sqlc.ListAnimeWorksByExternalIDsRow{mapping(firstTID, 1, 2), mapping(firstTID, 0, 3)},
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				require.Len(t, works, 1)
				assert.EqualValues(t, 2026, *works[0].SeasonYear)
				assert.Equal(t, "https://anilist.example/b.png", works[0].Image.URL)
			},
		},
		{
			name: "画像は、先に来た Annict より AniList の画像を選ぶ",
			rows: []sqlc.AnimeWishlistEntry{annictEntry(image("https://annict.example/a.png")), aniListEntry(2, image("https://anilist.example/b.png"))}, mappings: both,
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				assert.Equal(t, "https://anilist.example/b.png", works[0].Image.URL)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tt.check(t, animerecord.GroupLibraryWorks(tt.rows, tt.mappings))
		})
	}
}

// TestGroupWishlistSources は、見たいリストの作品を TID ごとにまとめ、対応のない作品を外すことを確認する (#928)。
func TestGroupWishlistSources(t *testing.T) {
	t.Parallel()

	annict := &animerecord.WishlistSource{Destination: animerecord.DestinationAnnict, WorkID: 1, Status: animerecord.WishlistWatching, Title: titleFromAnnict}
	aniList := &animerecord.WishlistSource{Destination: animerecord.DestinationAniList, WorkID: 2, Status: animerecord.WishlistWatching, Title: titleFromAniList}
	tests := []struct {
		name     string
		rows     []sqlc.AnimeWishlistEntry
		mappings []sqlc.ListAnimeWorksByExternalIDsRow
		want     map[int32][]*animerecord.WishlistSource
	}{
		{name: "見たいリストが空", want: map[int32][]*animerecord.WishlistSource{}},
		{
			name: "同じ TID にまとめ、Annict を先に並べる", rows: []sqlc.AnimeWishlistEntry{aniListEntry(2), annictEntry()},
			mappings: []sqlc.ListAnimeWorksByExternalIDsRow{mapping(firstTID, 0, 2), mapping(firstTID, 1, 0)},
			want:     map[int32][]*animerecord.WishlistSource{firstTID: {annict, aniList}},
		},
		{
			name: "同じ記録先の作品は、作品 ID の順に並べる", rows: []sqlc.AnimeWishlistEntry{aniListEntry(9), aniListEntry(2)},
			mappings: []sqlc.ListAnimeWorksByExternalIDsRow{mapping(firstTID, 0, 9), mapping(firstTID, 0, 2)},
			want: map[int32][]*animerecord.WishlistSource{firstTID: {
				aniList, {Destination: animerecord.DestinationAniList, WorkID: 9, Status: animerecord.WishlistWatching, Title: titleFromAniList},
			}},
		},
		{
			name: "対応のない作品と、見たいリストにない対応は外す", rows: []sqlc.AnimeWishlistEntry{annictEntry(), aniListEntry(9)},
			mappings: []sqlc.ListAnimeWorksByExternalIDsRow{mapping(firstTID, 1, 2)},
			want:     map[int32][]*animerecord.WishlistSource{firstTID: {annict}},
		},
		{
			name: "同じ TID の対応が何行あっても、記録先の作品は 1 つにする", rows: []sqlc.AnimeWishlistEntry{annictEntry()},
			mappings: []sqlc.ListAnimeWorksByExternalIDsRow{mapping(firstTID, 1, 2), mapping(firstTID, 1, 3), mapping(secondTID, 1, 0)},
			want:     map[int32][]*animerecord.WishlistSource{firstTID: {annict}, secondTID: {annict}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, animerecord.GroupWishlistSources(tt.rows, tt.mappings))
		})
	}
}

// TestArrangeLibrary は、放送と録画を作品に足し、次に見るエピソードの放送を選び、次の放送の早い順に並べることを確認する (#1231)。
func TestArrangeLibrary(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	work := func(tid int32, title string, progress *int32) *animerecord.LibraryWork {
		return &animerecord.LibraryWork{TID: &tid, Title: title, Progress: progress}
	}
	broadcast := func(tid int32, hours int, episode float64) sqlc.ListAnimeLibraryProgramsRow {
		return sqlc.ListAnimeLibraryProgramsRow{SyobocalTid: tid, StartAt: start.Add(time.Duration(hours) * time.Hour), CountStart: episode, CountEnd: episode}
	}
	ids := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	recordings := []sqlc.ListAnimeLibraryRecordingsRow{
		{SyobocalTid: firstTID, CountStart: 1, CountEnd: 1, RecordingID: ids[0]},
		{SyobocalTid: firstTID, CountStart: 1, CountEnd: 1, RecordingID: ids[1]},
		{SyobocalTid: firstTID, CountStart: 1, CountEnd: 2, RecordingID: ids[2]},
	}

	tests := []struct {
		name       string
		works      []*animerecord.LibraryWork
		programs   []sqlc.ListAnimeLibraryProgramsRow
		recordings []sqlc.ListAnimeLibraryRecordingsRow
		recent     []sqlc.ListAnimeLibraryRecentBroadcastsRow
		check      func(t *testing.T, works []*animerecord.LibraryWork)
	}{
		{
			name: "見終えたエピソードの放送を飛ばして次の放送を選び、早い順に並べる",
			works: []*animerecord.LibraryWork{
				{Title: "い 対応なし"}, {Title: "あ 対応なし"}, work(firstTID, "後に放送", new(int32(3))), work(secondTID, "先に放送", nil),
			},
			// 話数のない放送は、クエリが -1 で返す。
			programs: []sqlc.ListAnimeLibraryProgramsRow{
				broadcast(firstTID, 0, 3), broadcast(firstTID, 1, -1), broadcast(secondTID, 2, 1), broadcast(firstTID, 3, 4), broadcast(999, 0, 1),
			},
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				titles := make([]string, 0, len(works))
				for _, w := range works {
					titles = append(titles, w.Title)
				}
				assert.Equal(t, []string{"先に放送", "後に放送", "あ 対応なし", "い 対応なし"}, titles)
				assert.Equal(t, start.Add(3*time.Hour), works[1].NextBroadcast.StartAt)
				assert.Nil(t, works[1].Broadcasts[1].CountEnd)
			},
		},
		{
			name:     "見終えたエピソードの放送しかなければ、最も早い放送を選ぶ",
			works:    []*animerecord.LibraryWork{work(firstTID, titleA, new(int32(9)))},
			programs: []sqlc.ListAnimeLibraryProgramsRow{broadcast(firstTID, 1, 3), broadcast(firstTID, 2, 4)},
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				assert.Equal(t, start.Add(time.Hour), works[0].NextBroadcast.StartAt)
			},
		},
		{
			name:       "同じエピソードの録画をまとめ、見終えた話数までのエピソードを見終えたことにする",
			works:      []*animerecord.LibraryWork{work(firstTID, titleA, new(int32(1)))},
			recordings: recordings,
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				require.Len(t, works[0].RecordedEpisodes, 2)
				assert.Equal(t, ids[:2], works[0].RecordedEpisodes[0].RecordingIDs)
				assert.Equal(t, new(true), works[0].RecordedEpisodes[0].Watched)
				assert.Equal(t, new(false), works[0].RecordedEpisodes[1].Watched, "the range ends after the watched episode")
			},
		},
		{
			name:       "見終えた話数が分からなければ、見終えたかどうかも分からない",
			works:      []*animerecord.LibraryWork{work(firstTID, titleA, nil)},
			recordings: recordings,
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				assert.Nil(t, works[0].RecordedEpisodes[0].Watched)
			},
		},
		{
			name:  "始まった放送を新しい順に並べ、話数のない放送があっても最も大きい話数を返す",
			works: []*animerecord.LibraryWork{work(firstTID, titleA, nil)},
			recent: []sqlc.ListAnimeLibraryRecentBroadcastsRow{
				{SyobocalTid: firstTID, StartAt: start, CountEnd: 5, MaxCountEnd: 5},
				{SyobocalTid: firstTID, StartAt: start.Add(time.Hour), CountEnd: -1, MaxCountEnd: 5},
			},
			check: func(t *testing.T, works []*animerecord.LibraryWork) {
				t.Helper()
				assert.Equal(t, []*animerecord.LibraryPastBroadcast{
					{StartAt: start.Add(time.Hour), CountEnd: nil}, {StartAt: start, CountEnd: new(5.0)},
				}, works[0].RecentBroadcasts)
				assert.Equal(t, new(5.0), works[0].RecentMaxEpisode)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tt.check(t, animerecord.ArrangeLibrary(tt.works, tt.programs, tt.recordings, tt.recent))
		})
	}
}
