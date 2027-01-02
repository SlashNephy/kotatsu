package anime_test

import (
	"log/slog"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/SlashNephy/kotatsu/internal/infra/syobocal"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
)

// testTitle は、番組名の解析のテストに使う作品名。
const testTitle = "テスト作品"

// TestParseTitle は、番組名から作品名と話数を読み取ることを確認する。
func TestParseTitle(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want *anime.ParsedTitle
	}{
		{
			name: "single episode",
			in:   "テスト作品 #12",
			want: &anime.ParsedTitle{Title: testTitle, CountStart: 12, CountEnd: 12, Subtitle: ""},
		},
		{
			name: "full-width marks and subtitle",
			in:   "[無]テスト作品　＃５「はじまりの日」[字]",
			want: &anime.ParsedTitle{Title: testTitle, CountStart: 5, CountEnd: 5, Subtitle: "はじまりの日"},
		},
		{
			name: "enclosed marks",
			in:   "🈟テスト作品 #1",
			want: &anime.ParsedTitle{Title: testTitle, CountStart: 1, CountEnd: 1, Subtitle: ""},
		},
		{
			name: "a music sharp before the episode number",
			in:   "🈟テスト作品　♯０１【深夜アニメ枠】",
			want: &anime.ParsedTitle{Title: testTitle, CountStart: 1, CountEnd: 1, Subtitle: ""},
		},
		{
			name: "a music sharp in the title",
			in:   "♯テスト作品 #2",
			want: &anime.ParsedTitle{Title: "♯" + testTitle, CountStart: 2, CountEnd: 2, Subtitle: ""},
		},
		{
			name: "a kanji number",
			in:   "テスト作品　第二十一話「始まり」",
			want: &anime.ParsedTitle{Title: testTitle, CountStart: 21, CountEnd: 21, Subtitle: "始まり"},
		},
		{
			name: "multiple episodes with kanji numbers",
			in:   "テスト作品 第三話・第四話",
			want: &anime.ParsedTitle{Title: testTitle, CountStart: 3, CountEnd: 4, Subtitle: ""},
		},
		{
			name: "multiple episodes with music sharps",
			in:   "テスト作品 ♯3-♯4",
			want: &anime.ParsedTitle{Title: testTitle, CountStart: 3, CountEnd: 4, Subtitle: ""},
		},
		{
			name: "multiple episodes",
			in:   "テスト作品 #3-#4",
			want: &anime.ParsedTitle{Title: testTitle, CountStart: 3, CountEnd: 4, Subtitle: ""},
		},
		{
			name: "multiple episodes with a middle dot",
			in:   "テスト作品 #3・4",
			want: &anime.ParsedTitle{Title: testTitle, CountStart: 3, CountEnd: 4, Subtitle: ""},
		},
		{
			name: "episode number in kanji style",
			in:   "テスト作品 第7話「つづき」",
			want: &anime.ParsedTitle{Title: testTitle, CountStart: 7, CountEnd: 7, Subtitle: "つづき"},
		},
		{
			name: "half episode",
			in:   "テスト作品 #12.5",
			want: &anime.ParsedTitle{Title: testTitle, CountStart: 12.5, CountEnd: 12.5, Subtitle: ""},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := anime.ParseTitle(tt.in)
			require.True(t, ok)
			assert.Equal(t, tt.want, got)
		})
	}

	// 「#」を省いた後ろの数字を話数の範囲とみなすのは、範囲だと分かるときだけ。サブタイトルの数字まで読むと、見ていないエピソードを記録する。
	ranges := []struct {
		name       string
		in         string
		start, end float64
	}{
		{name: "a subtitle enclosed in wave dashes", in: "テスト作品 #5 ～10年目の約束～", start: 5, end: 5},
		{name: "a subtitle attached to the episode", in: "テスト作品 #5～10年目の約束～", start: 5, end: 5},
		{name: "a subtitle in the other wave dashes", in: "テスト作品 #5 〜10年目の約束〜", start: 5, end: 5},
		{name: "a subtitle after a hyphen", in: "テスト作品 #5 - 10年目の約束", start: 5, end: 5},
		{name: "a duration after a middle dot", in: "テスト作品 #1・2時間スペシャル", start: 1, end: 1},
		{name: "a subtitle with a space after the number", in: "テスト作品 #5 ～10 years～", start: 5, end: 5},
		{name: "a spaced subtitle in hyphens", in: "テスト作品 #5 - 24 hours -", start: 5, end: 5},
		{name: "a subtitle with a space and no closing dash", in: "テスト作品 #5 ～10 years", start: 5, end: 5},
		{name: "a subtitle that is only a number", in: "テスト作品 #5 ～24～[終]", start: 5, end: 5},
		{name: "a percentage", in: "テスト作品 #5 -100%の恋", start: 5, end: 5},
		{name: "a time of day", in: "テスト作品 #5 -10:30の電車", start: 5, end: 5},
		{name: "a large number", in: "テスト作品 #5 -10,000回の嘘", start: 5, end: 5},
		{name: "an ordinal", in: "テスト作品 #1 ～3回目のキス", start: 1, end: 1},
		{name: "an enclosed subtitle with quotes", in: "テスト作品 #5 ～10「約束」～", start: 5, end: 5},
		{name: "an enclosed subtitle with parentheses", in: "テスト作品 #5 ～10 (前編)～", start: 5, end: 5},
		{name: "an enclosed subtitle with a dash in quotes", in: "テスト作品 #5 ～10「東～西」～", start: 5, end: 5},
		{name: "a class name", in: "テスト作品 #1 ～3-Bの秘密", start: 1, end: 1},
		{name: "a countdown in hyphens", in: "テスト作品 #1 - 3-2-1", start: 1, end: 1},
		{name: "a countdown in middle dots", in: "テスト作品 #1 - 3・2・1", start: 1, end: 1},
		{name: "a countdown in commas", in: "テスト作品 #1 - 3、2、1", start: 1, end: 1},
		{name: "a price", in: "テスト作品 #1 - 100￥の旅", start: 1, end: 1},
		{name: "a range at the end", in: "テスト作品 #1～3", start: 1, end: 3},
		{name: "a range before a word with a digit", in: "テスト作品 #1-2 F-15", start: 1, end: 2},
		{name: "a range before a star", in: "テスト作品 #1～3★一挙放送", start: 1, end: 3},
		{name: "a spaced range with the episode counter", in: "テスト作品 #1 ～ 3話 はじまりの日", start: 1, end: 3},
		{name: "a range attached to an enclosed subtitle", in: "テスト作品 #1～3～はじまりの日～", start: 1, end: 3},
		{name: "a spaced range at the end", in: "テスト作品 #1 ～ 3", start: 1, end: 3},
		{name: "a range before a mark", in: "テスト作品 #1-2[終]", start: 1, end: 2},
		{name: "a range before a bracket", in: "テスト作品 #1～3【一挙放送】", start: 1, end: 3},
		{name: "a range before a bracketed subtitle with a dash", in: "テスト作品 #1～2「東～西」", start: 1, end: 2},
		{name: "a range before a subtitle", in: "テスト作品 #1-2 はじまりの日", start: 1, end: 2},
		{name: "a range before a hyphenated word", in: "テスト作品 #1-2 A-BOY", start: 1, end: 2},
		{name: "a range before an enclosed subtitle", in: "テスト作品 #1～3 ～はじまりの日～", start: 1, end: 3},
		{name: "a range before a subtitle in hyphens", in: "テスト作品 #1-2 - 前後編 -", start: 1, end: 2},
		{name: "a range with the episode counter", in: "テスト作品 #1～3話", start: 1, end: 3},
		{name: "a range with the episode counter and a word", in: "テスト作品 #1～3話連続放送", start: 1, end: 3},
		{name: "a marathon", in: "テスト作品 #1～3一挙放送", start: 1, end: 3},
		{name: "a spaced marathon", in: "テスト作品 #1 ～ 3 一挙放送", start: 1, end: 3},
		{name: "a range with the number sign", in: "テスト作品 #1～#3はじまりの日", start: 1, end: 3},
		{name: "a range in kanji style", in: "テスト作品 第5話 - 第10話", start: 5, end: 10},
	}
	for _, tt := range ranges {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := anime.ParseTitle(tt.in)
			require.True(t, ok)
			assert.Equal(t, testTitle, got.Title)
			assert.Equal(t, []float64{tt.start, tt.end}, []float64{got.CountStart, got.CountEnd})
		})
	}

	for _, in := range []string{"テスト作品", "#12", "ニュース 7"} {
		_, ok := anime.ParseTitle(in)
		assert.False(t, ok, in)
	}
}

// TestTitleKey は、作品名を、全角と半角、空白、大文字と小文字によらずに引けるようにすることを確認する。
func TestTitleKey(t *testing.T) {
	t.Parallel()

	assert.Equal(t, anime.TitleKey("リピート 作品 ABC"), anime.TitleKey("リピート作品　ａｂｃ"))
	assert.NotEqual(t, anime.TitleKey("リピート作品"), anime.TitleKey("リピート作品2"))
}

// TestImportTitles は、しょぼいカレンダーのタイトルの一覧を、2 回目からは前に取り込んだ後の更新だけ引くことを確認する。
func TestImportTitles(t *testing.T) {
	t.Parallel()

	db := newDB(t)
	clk := clocktest.NewFake(testNow())
	enable(t, db, clk)
	titles := NewMockTitleFetcher(gomock.NewController(t))
	// 1 回目はすべてのタイトルを取得し、2 回目は前に取り込んだ後の更新だけを取得する。
	previous := time.Date(2026, 9, 30, 1, 0, 0, 0, time.UTC)
	gomock.InOrder(
		titles.EXPECT().
			TitleLookup(gomock.Any(), gomock.Cond(func(since time.Time) bool { return since.IsZero() })).
			DoAndReturn(lookupTitlesSince),
		titles.EXPECT().
			TitleLookup(gomock.Any(), gomock.Cond(func(since time.Time) bool { return since.Equal(previous) })).
			DoAndReturn(lookupTitlesSince),
	)
	importer := anime.NewImporter(db, clk, newFakeFetcher(), titles, nil, slog.New(slog.DiscardHandler))
	_, err := importer.Import(t.Context(), false)
	require.NoError(t, err)
	_, err = importer.Import(t.Context(), true)
	require.NoError(t, err)
}

// TestMatchTitleFallback は、しょぼいカレンダーで引けない番組を、番組名を解析してエピソードに結びつけることを確認する。
// ChID のないサービスの番組 (アニメ専門チャンネルのリピート放送など) も、しょぼいカレンダーに問い合わせずに結びつける。
// 作品名が 1 つのタイトルだけに一致すれば TID を付け、複数に一致すれば付けない。
func TestMatchTitleFallback(t *testing.T) {
	t.Parallel()

	db, _, client, matcher := newMatchFixture(t)
	insertNamedProgram(t, db, csService, 1, jst(2, 3, 0), jst(2, 3, 30), "[字][再]リピート作品 #12「おわり」")
	insertNamedProgram(t, db, grService, 9, jst(2, 4, 0), jst(2, 4, 30), "同名作品 #3")
	// 囲み文字の 🈞 も、再放送のマークとして読む。
	insertNamedProgram(t, db, csService, 2, jst(2, 5, 0), jst(2, 5, 30), "🈞リピート作品 #13")
	_, err := matcher.MatchHorizon(t.Context())
	require.NoError(t, err)
	for _, call := range client.takeCalls() {
		assert.NotContains(t, call.channelIDs, int32(0), "services without a channel ID are not looked up")
	}

	assert.Equal(t, []episodeRow{
		{Position: 0, TID: new(int32(30)), CountStart: new(12.0), CountEnd: new(12.0), Subtitle: new("おわり"), First: false, Last: false, Rerun: true},
	}, episodesOfProgram(t, db, csService, jst(2, 3, 0)), "the rerun mark is read from the name")
	assert.Equal(t, []episodeRow{
		{Position: 0, TID: nil, CountStart: new(3.0), CountEnd: new(3.0), Subtitle: nil, First: false, Last: false},
	}, episodesOfProgram(t, db, grService, jst(2, 4, 0)), "an ambiguous title gets no TID")
	assert.Equal(t, []episodeRow{
		{Position: 0, TID: new(int32(30)), CountStart: new(13.0), CountEnd: new(13.0), Subtitle: nil, First: false, Last: false, Rerun: true},
	}, episodesOfProgram(t, db, csService, jst(2, 5, 0)), "the enclosed rerun mark is read")
	var source string
	require.NoError(t, db.QueryRow(t.Context(), `SELECT source FROM program_anime_episodes WHERE service_id = $1`, csService).Scan(&source))
	assert.Equal(t, anime.SourceTitle, source)
}

// TestMatchSeriesFallback は、番組名に話数がなければ、シリーズの記述子の話数でエピソードに結びつけることを確認する (#1311)。
// 記述子の再放送のマークも読む。番組名に話数があれば、記述子の話数と食い違っても、番組名の話数を使う。
func TestMatchSeriesFallback(t *testing.T) {
	t.Parallel()

	db, _, _, matcher := newMatchFixture(t)
	insertNamedProgram(t, db, csService, 1, jst(2, 3, 0), jst(2, 3, 30), "[字]リピート作品")
	insertNamedProgram(t, db, csService, 2, jst(2, 4, 0), jst(2, 4, 30), "リピート作品 #12")
	insertNamedProgram(t, db, csService, 3, jst(2, 5, 0), jst(2, 5, 30), "リピート作品")
	for _, series := range []struct {
		eventID int64
		episode int32
		repeat  bool
	}{{eventID: 1, episode: 7, repeat: true}, {eventID: 2, episode: 99, repeat: false}} {
		_, err := db.Exec(t.Context(), `UPDATE programs SET series_episode = $1, series_repeat = $2 WHERE service_id = $3 AND event_id = $4`,
			series.episode, series.repeat, csService, series.eventID)
		require.NoError(t, err)
	}
	_, err := matcher.MatchHorizon(t.Context())
	require.NoError(t, err)

	assert.Equal(t, []episodeRow{
		{Position: 0, TID: new(int32(30)), CountStart: new(7.0), CountEnd: new(7.0), Subtitle: nil, First: false, Last: false, Rerun: true},
	}, episodesOfProgram(t, db, csService, jst(2, 3, 0)), "the episode and the rerun mark are read from the series descriptor")
	assert.Equal(t, []episodeRow{
		{Position: 0, TID: new(int32(30)), CountStart: new(12.0), CountEnd: new(12.0), Subtitle: nil, First: false, Last: false, Rerun: false},
	}, episodesOfProgram(t, db, csService, jst(2, 4, 0)), "the episode in the name wins")
	assert.Empty(t, episodesOfProgram(t, db, csService, jst(2, 5, 0)), "no episode without the name or the descriptor")
}

// insertNamedProgram は、番組名 name のアニメの番組を足す。
func insertNamedProgram(t *testing.T, db *pgxpool.Pool, serviceID, eventID int64, start, end time.Time, name string) {
	t.Helper()

	_, err := db.Exec(t.Context(), `INSERT INTO programs (service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free,
		name, description, name_normalized, description_normalized, extended, genres, related_items, created_at, updated_at)
		VALUES ($1, $2, $2, $3, $4, false, true, $5, '', $5, '', '{}', $6::jsonb, '[]', now(), now())`,
		serviceID, eventID, start, end, name, genreAnime)
	require.NoError(t, err)
}

// insertRecording は、録画を足す。同じサービスと開始時刻の番組が番組表にあれば、そのイベント ID を持たせて番組の録画にし、
// なければ、時刻予約の録画と同じくイベント ID を持たせない。imported なら、EPGStation からインポートした録画にする。
func insertRecording(t *testing.T, db *pgxpool.Pool, serviceID int64, start, end time.Time, imported bool) uuid.UUID {
	t.Helper()

	id := uuid.New()
	_, err := db.Exec(t.Context(), `INSERT INTO recordings (id, service_id, event_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
		VALUES ($1, $2, (SELECT event_id FROM programs WHERE service_id = $2 AND start_at = $3), 'テスト', '', $3, $4, 'completed', $3, now(), now())`,
		id, serviceID, start, end)
	require.NoError(t, err)
	if imported {
		_, err = db.Exec(t.Context(), `INSERT INTO import_sources (source, kind, source_id, target_id, created_at)
			VALUES ('epgstation', 'recorded', (SELECT count(*) FROM import_sources) + 1, $1, now())`, id)
		require.NoError(t, err)
	}

	return id
}

// recordingEpisodes は、録画に結びついたエピソードの、話数の始まりを並べて返す。照合していなければ nil を返す。
func recordingEpisodes(t *testing.T, db *pgxpool.Pool, recordingID uuid.UUID) []float64 {
	t.Helper()

	var matched bool
	require.NoError(t, db.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM recording_anime_matches WHERE recording_id = $1)`, recordingID).Scan(&matched))
	if !matched {
		return nil
	}
	rows, err := db.Query(t.Context(), `SELECT count_start FROM recording_anime_episodes WHERE recording_id = $1 ORDER BY position`, recordingID)
	require.NoError(t, err)
	defer rows.Close()
	counts := []float64{}
	for rows.Next() {
		var count float64
		require.NoError(t, rows.Scan(&count))
		counts = append(counts, count)
	}
	require.NoError(t, rows.Err())

	return counts
}

// TestCopyToRecording は、録画を始めたときに番組の結びつきをコピーし、放送が終わった後の確定で直った結びつきもコピーし直すことを確認する。
// 時刻予約の録画には、番組と同じ時刻に始まってもコピーしない。
func TestCopyToRecording(t *testing.T) {
	t.Parallel()

	db, clk, client, matcher := newMatchFixture(t)
	_, err := matcher.MatchHorizon(t.Context())
	require.NoError(t, err)
	recordingID := insertRecording(t, db, grService, jst(2, 0, 30), jst(2, 1, 30), false)
	require.NoError(t, anime.CopyToRecording(t.Context(), db, recordingID, grService, jst(2, 0, 30), clk.Now()))
	assert.Equal(t, []float64{1, 2}, recordingEpisodes(t, db, recordingID))

	// 再放送のマークもコピーする (#1233)。
	rerun := insertRecording(t, db, bsService, jst(2, 22, 0), jst(2, 23, 0), false)
	require.NoError(t, anime.CopyToRecording(t.Context(), db, rerun, bsService, jst(2, 22, 0), clk.Now()))
	var copied bool
	require.NoError(t, db.QueryRow(t.Context(), `SELECT bool_and(is_rerun) FROM recording_anime_episodes WHERE recording_id = $1`, rerun).Scan(&copied))
	assert.True(t, copied)

	// 照合していない番組の録画には、何もコピーしない。
	other := insertRecording(t, db, grService, jst(2, 1, 30), jst(2, 2, 0), false)
	require.NoError(t, anime.CopyToRecording(t.Context(), db, other, grService, jst(2, 1, 30), clk.Now()))
	assert.Nil(t, recordingEpisodes(t, db, other))

	timeRecording := insertRecording(t, db, grService, jst(2, 0, 30), jst(2, 1, 30), false)
	_, err = db.Exec(t.Context(), `UPDATE recordings SET event_id = NULL WHERE id = $1`, timeRecording)
	require.NoError(t, err)

	clk.Set(jst(2, 1, 40))
	client.set([]*syobocal.Program{
		syobocalProgram(101, 11, grChannel, jst(2, 0, 30), jst(2, 1, 0), "1", "", "", 0),
		syobocalProgram(102, 11, grChannel, jst(2, 1, 0), jst(2, 1, 30), "3", "", "", 0),
	}, false)
	_, err = matcher.Finalize(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []float64{1, 3}, recordingEpisodes(t, db, recordingID), "the corrected link is copied again")
	assert.Nil(t, recordingEpisodes(t, db, timeRecording), "the link is not copied to the time-reservation recording")
}

// TestMatchImported は、EPGStation からインポートした録画を、録画のサービスと開始時刻で照合し、照合した録画は照合し直さないことを確認する。
// 番組の結びつきを確定させていれば、しょぼいカレンダーに問い合わせずにコピーする。
func TestMatchImported(t *testing.T) {
	t.Parallel()

	db, clk, client, matcher := newMatchFixture(t)
	_, err := matcher.MatchHorizon(t.Context())
	require.NoError(t, err)
	_, err = db.Exec(t.Context(), `UPDATE program_anime_matches SET finalized_at = matched_at`)
	require.NoError(t, err)
	client.takeCalls()

	// 番組の結びつきを確定させた録画と、番組表にない古い録画。
	copied := insertRecording(t, db, grService, jst(2, 0, 0), jst(2, 0, 30), true)
	old := insertRecording(t, db, bsService, time.Date(2024, 4, 1, 13, 0, 0, 0, time.UTC), time.Date(2024, 4, 1, 13, 30, 0, 0, time.UTC), true)
	// コピーが入る前に Kotatsu で録った番組の録画も照合する (#1658)。時刻予約の録画 (event_id がない) は照合しない。
	recorded := insertRecording(t, db, bsService, time.Date(2024, 4, 1, 13, 0, 0, 0, time.UTC), time.Date(2024, 4, 1, 13, 30, 0, 0, time.UTC), false)
	_, err = db.Exec(t.Context(), `UPDATE recordings SET event_id = 1 WHERE id = $1`, recorded)
	require.NoError(t, err)
	timeRecording := insertRecording(t, db, bsService, time.Date(2024, 4, 1, 13, 0, 0, 0, time.UTC), time.Date(2024, 4, 1, 13, 30, 0, 0, time.UTC), false)
	client.set([]*syobocal.Program{
		syobocalProgram(300, 40, bsChannel, time.Date(2024, 4, 1, 13, 0, 0, 0, time.UTC), time.Date(2024, 4, 1, 13, 30, 0, 0, time.UTC), "8", "", "", 0),
	}, false)
	clk.Advance(time.Minute)
	result, err := matcher.MatchImported(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 3, result.Programs)
	calls := client.takeCalls()
	require.Len(t, calls, 1, "only the old recordings are looked up")
	assert.Equal(t, []int32{bsChannel}, calls[0].channelIDs)
	assert.Equal(t, []float64{5}, recordingEpisodes(t, db, copied))
	assert.Equal(t, []float64{8}, recordingEpisodes(t, db, old))
	assert.Equal(t, []float64{8}, recordingEpisodes(t, db, recorded))
	assert.Nil(t, recordingEpisodes(t, db, timeRecording), "time-reservation recordings are not matched")

	result, err = matcher.MatchImported(t.Context())
	require.NoError(t, err)
	assert.Zero(t, result.Programs, "matched recordings are not matched again")
	assert.Empty(t, client.takeCalls())
}

// TestMatchImportedLongRecording は、それだけで問い合わせの上限 (14 の ChID と日の組) を超える、インポートした 15 日以上にまたがる録画が
// 古い順の先頭にあっても、後の録画の照合を続けることを確認する (#1417)。そのような録画は、しょぼいカレンダーに問い合わせず、
// 番組名の解析で照合する。終わりが遠い未来の録画でも、問い合わせる日を並べない。
func TestMatchImportedLongRecording(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		end  time.Time
	}{
		{name: "20 日にまたがる録画", end: time.Date(2024, 3, 21, 13, 0, 0, 0, time.UTC)},
		{name: "終わりが遠い未来の録画", end: time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db, clk, client, matcher := newMatchFixture(t)
			_, err := matcher.MatchHorizon(t.Context())
			require.NoError(t, err)
			client.takeCalls()

			long := insertRecording(t, db, bsService, time.Date(2024, 3, 1, 13, 0, 0, 0, time.UTC), tt.end, true)
			later := insertRecording(t, db, bsService, time.Date(2024, 4, 1, 13, 0, 0, 0, time.UTC), time.Date(2024, 4, 1, 13, 30, 0, 0, time.UTC), true)
			client.set([]*syobocal.Program{
				syobocalProgram(300, 40, bsChannel, time.Date(2024, 4, 1, 13, 0, 0, 0, time.UTC), time.Date(2024, 4, 1, 13, 30, 0, 0, time.UTC), "8", "", "", 0),
			}, false)
			clk.Advance(time.Minute)

			result, err := matcher.MatchImported(t.Context())
			require.NoError(t, err)

			assert.Equal(t, 2, result.Programs, "both recordings are matched")
			calls := client.takeCalls()
			require.Len(t, calls, 1, "only the later recording is looked up")
			assert.Equal(t, []int32{bsChannel}, calls[0].channelIDs)
			assert.Equal(t, []float64{8}, recordingEpisodes(t, db, later))
			assert.NotNil(t, recordingEpisodes(t, db, long), "the long recording is matched by its title")
			result, err = matcher.MatchImported(t.Context())
			require.NoError(t, err)
			assert.Zero(t, result.Programs, "the long recording is not matched again")
		})
	}
}
