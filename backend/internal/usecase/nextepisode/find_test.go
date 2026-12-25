package nextepisode_test

import (
	"context"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
	"github.com/SlashNephy/kotatsu/internal/usecase/history"
	"github.com/SlashNephy/kotatsu/internal/usecase/nextepisode"
)

const (
	// モックのチューナーサーバーの、地上波 (こたつテスト1、こたつテスト3) と BS のネットワークとサービス。
	fakeGRNetwork  = 0x7FE0
	fakeGRService  = 0x0400
	fakeGR3Network = 0x7FE0 + 2
	fakeGR3Service = 0x0410
	fakeBSNetwork  = 4
	fakeBSService  = 101
	// animeTID は、しょぼいカレンダーの作品のテストの TID。
	animeTID = 7001
)

func findNow() time.Time {
	return time.Date(2026, 11, 16, 3, 0, 0, 0, time.UTC)
}

// fakeProgram は、findNow から offset 後に始まる、30 分の番組。
func fakeProgram(networkID, serviceID, eventID int, offset time.Duration, name string) *faketuner.Program {
	return &faketuner.Program{
		ID: faketuner.ProgramID(networkID, serviceID, eventID), EventID: eventID, ServiceID: serviceID, NetworkID: networkID,
		StartAt: findNow().Add(offset).UnixMilli(), Duration: (30 * time.Minute).Milliseconds(), IsFree: true, Name: name, Description: "",
		RelatedItems: []*faketuner.RelatedItem{},
	}
}

type findFixture struct {
	pool       *pgxpool.Pool
	reconciler *epg.Reconciler
}

func newFindFixture(t *testing.T, programs []*faketuner.Program) *findFixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	opts := faketuner.DefaultOptions(findNow(), nil)
	opts.Programs = append(opts.Programs, programs...)
	tuner := httptest.NewServer(faketuner.New(opts))
	t.Cleanup(tuner.Close)
	client, err := mirakurun.New(&mirakurun.Options{URL: tuner.URL})
	require.NoError(t, err)
	reconciler := epg.NewReconciler(pool, client, clocktest.NewFake(findNow()), func(context.Context, pgx.Tx) error { return nil })
	_, err = reconciler.SyncAll(t.Context())
	require.NoError(t, err)

	return &findFixture{pool: pool, reconciler: reconciler}
}

func (f *findFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), sql, args...)
	require.NoError(t, err)
}

// addRecording は、2 日前に地上波で録った、番組名 name の録画を足し、その ID を返す。
func (f *findFixture) addRecording(t *testing.T, name string) uuid.UUID {
	t.Helper()

	recordingID := id.New()
	start := findNow().Add(-48 * time.Hour)
	f.exec(t, `INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
		VALUES ($1, $2, $3, '', $4, $5, 'completed', $4, $4, $4)`,
		recordingID, faketuner.ServiceItemID(fakeGRNetwork, fakeGRService), name, start, start.Add(30*time.Minute))

	return recordingID
}

// addHistory は、番組名 name の録画履歴を足す。シリーズ名は、録画履歴を書くときと同じく、番組名から読む。
func (f *findFixture) addHistory(t *testing.T, name, series string, tid *int32, count *float64) {
	t.Helper()

	start := findNow().Add(-24 * time.Hour)
	f.exec(t, `INSERT INTO recording_history (id, service_id, title_key, name, series, syobocal_tid, anime_count, start_at, end_at, created_at)
		VALUES ($1, $2, $3, $3, $4, $5, $6, $7, $8, $7)`,
		id.New(), faketuner.ServiceItemID(fakeGRNetwork, fakeGRService), name, series, tid, count, start, start.Add(30*time.Minute))
}

// reserve は、番組 (networkID, serviceID, eventID) を予約する。
func (f *findFixture) reserve(t *testing.T, networkID, serviceID, eventID int, enabled bool) {
	t.Helper()

	f.exec(t, `INSERT INTO reservations (id, kind, service_id, event_id, start_at, end_at, name, description, extended, genres,
		enabled, follow_event_relay, settings, created_at, updated_at)
		SELECT $1, 'program', service_id, event_id, start_at, end_at, name, description, '{}', '[]', $2, false, '{}', $3, $3
		FROM programs WHERE service_id = $4 AND event_id = $5`,
		id.New(), enabled, findNow(), faketuner.ServiceItemID(networkID, serviceID), eventID)
}

func eventIDs(broadcasts []*nextepisode.Broadcast) []int64 {
	out := make([]int64, 0, len(broadcasts))
	for _, b := range broadcasts {
		out = append(out, b.EventID)
	}

	return out
}

// TestFindBySeries は、しょぼいカレンダーに結びつかない録画の続きの放送を、EPG の同期で書いたシリーズ名と話数で引き、
// 前のエピソード、別の期、予約のあるエピソード、録画済みのもの、1 週間より先の放送を外すことを確認する (#1564)。
func TestFindBySeries(t *testing.T) {
	t.Parallel()

	f := newFindFixture(t, []*faketuner.Program{
		fakeProgram(fakeGRNetwork, fakeGRService, 500, 2*time.Hour, "霧笛の港 #4"),
		// 全角で書いても、同じシリーズのエピソードとする。
		fakeProgram(fakeBSNetwork, fakeBSService, 501, 3*time.Hour, "霧笛の港　＃４🈑"),
		fakeProgram(fakeGRNetwork, fakeGRService, 502, 5*time.Hour, "霧笛の港 #2"),
		fakeProgram(fakeGR3Network, fakeGR3Service, 503, 6*time.Hour, "霧笛の港 #5"),
		fakeProgram(fakeBSNetwork, fakeBSService, 504, 8*time.Hour, "霧笛の港 #6"),
		fakeProgram(fakeGRNetwork, fakeGRService, 505, 10*time.Hour, "霧笛の港 第2期 #7"),
		fakeProgram(fakeGRNetwork, fakeGRService, 506, 8*24*time.Hour, "霧笛の港 #8"),
		fakeProgram(fakeGRNetwork, fakeGRService, 507, 11*time.Hour, "霧笛の港 #9"),
	})
	recording := f.addRecording(t, "霧笛の港 #3")
	f.reserve(t, fakeGR3Network, fakeGR3Service, 503, true)
	// 無効にした予約も、人が録らないと決めた放送なので外す。
	f.reserve(t, fakeGRNetwork, fakeGRService, 507, false)
	f.addHistory(t, "霧笛の港 #6", harbor, nil, nil)

	got, err := nextepisode.Find(t.Context(), f.pool, recording, findNow())
	require.NoError(t, err)

	assert.Equal(t, []int64{500, 501}, eventIDs(got))
	assert.InDelta(t, 4, got[0].Number, 0)
}

// TestFindFillsProgramsWithoutSeries は、シリーズ名のカラムを足す前に書いた番組 (カラムが NULL) も、全量の照合で埋まり、
// 続きの放送に出ることを確認する (#1564)。
func TestFindFillsProgramsWithoutSeries(t *testing.T) {
	t.Parallel()

	f := newFindFixture(t, []*faketuner.Program{fakeProgram(fakeGRNetwork, fakeGRService, 500, 2*time.Hour, "霧笛の港 #4")})
	recording := f.addRecording(t, "霧笛の港 #3")
	f.exec(t, `UPDATE programs SET series = NULL, episode_number = NULL`)

	before, err := nextepisode.Find(t.Context(), f.pool, recording, findNow())
	require.NoError(t, err)
	assert.Empty(t, before)

	_, err = f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	after, err := nextepisode.Find(t.Context(), f.pool, recording, findNow())
	require.NoError(t, err)
	assert.Equal(t, []int64{500}, eventIDs(after))

	var unfilled int
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT count(*) FROM programs WHERE series IS NULL`).Scan(&unfilled))
	assert.Zero(t, unfilled)
}

// TestFindByAnime は、しょぼいカレンダーのエピソードに結びついた録画では、番組名でなく TID と話数で続きの放送を検索することを確認する (#1564)。
func TestFindByAnime(t *testing.T) {
	t.Parallel()

	f := newFindFixture(t, []*faketuner.Program{
		// 番組名が違っても、同じ TID の後のエピソードに結びついていれば出す。
		fakeProgram(fakeGRNetwork, fakeGRService, 600, 2*time.Hour, "アニメ・灯台の地図 第2話"),
		// 番組名のシリーズ名と話数が合っていても、TID に結びついていなければ出さない。
		fakeProgram(fakeBSNetwork, fakeBSService, 601, 3*time.Hour, "灯台の地図 #2"),
		// 録画済みの話数は外す。
		fakeProgram(fakeGRNetwork, fakeGRService, 602, 4*time.Hour, "灯台の地図 #3"),
		fakeProgram(fakeGRNetwork, fakeGRService, 603, 5*time.Hour, "灯台の地図 #4"),
	})
	recording := f.addRecording(t, "灯台の地図 #1")
	f.exec(t, `INSERT INTO recording_anime_matches (recording_id, matched_at) VALUES ($1, $2)`, recording, findNow())
	f.exec(t, `INSERT INTO recording_anime_episodes (recording_id, position, source, syobocal_tid, count_start, count_end, is_first, is_last)
		VALUES ($1, 0, 'syobocal', $2, 1, 1, false, false)`, recording, animeTID)
	for eventID, count := range map[int]float64{600: 2, 602: 3, 603: 4} {
		serviceID := faketuner.ServiceItemID(fakeGRNetwork, fakeGRService)
		f.exec(t, `INSERT INTO program_anime_matches (service_id, start_at, event_id, matched_at)
			SELECT service_id, start_at, event_id, $3 FROM programs WHERE service_id = $1 AND event_id = $2`, serviceID, eventID, findNow())
		f.exec(t, `INSERT INTO program_anime_episodes (service_id, start_at, position, source, syobocal_tid, count_start, count_end, is_first, is_last)
			SELECT service_id, start_at, 0, 'syobocal', $3, $4, $4, false, false FROM programs WHERE service_id = $1 AND event_id = $2`,
			serviceID, eventID, animeTID, count)
	}
	f.addHistory(t, "灯台の地図 #3", "灯台の地図", new(int32(animeTID)), new(float64(3)))

	got, err := nextepisode.Find(t.Context(), f.pool, recording, findNow())
	require.NoError(t, err)

	assert.Equal(t, []int64{600, 603}, eventIDs(got))
}

// TestFindWithoutEpisode は、話数を読めない録画 (ニュースなど) と、ない録画では、続きの放送を探さないことを確認する。
func TestFindWithoutEpisode(t *testing.T) {
	t.Parallel()

	f := newFindFixture(t, []*faketuner.Program{fakeProgram(fakeGRNetwork, fakeGRService, 700, 2*time.Hour, "ニュース7")})
	tests := []struct {
		name      string
		recording uuid.UUID
	}{
		{name: "話数を読めない録画", recording: f.addRecording(t, "ニュース7")},
		{name: "ない録画", recording: id.New()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := nextepisode.Find(t.Context(), f.pool, tt.recording, findNow())
			require.NoError(t, err)
			assert.Empty(t, got)
		})
	}
}

// TestFindReadsArchivedSeriesEpisode は、番組名に話数のない録画の話数を、録画の番組 (アーカイブ) の記述子の話数から読み、
// eventId を使い回した番組表の後の番組の記述子の話数では読まないことを確認する。
func TestFindReadsArchivedSeriesEpisode(t *testing.T) {
	t.Parallel()

	reused := fakeProgram(fakeGRNetwork, fakeGRService, 900, time.Hour, "別の番組")
	reused.Series = &faketuner.Series{ID: 1, Repeat: 0, Pattern: 0, ExpiresAt: 0, Episode: 9, LastEpisode: 0, Name: ""}
	f := newFindFixture(t, []*faketuner.Program{
		reused,
		fakeProgram(fakeGRNetwork, fakeGRService, 901, 2*time.Hour, "霧笛の港 #4"),
		fakeProgram(fakeGRNetwork, fakeGRService, 902, 3*time.Hour, "霧笛の港 #10"),
	})
	serviceID := faketuner.ServiceItemID(fakeGRNetwork, fakeGRService)
	start := findNow().Add(-48 * time.Hour)
	recording := id.New()
	f.exec(t, `INSERT INTO recordings (id, service_id, event_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
		VALUES ($1, $2, 900, '霧笛の港', '', $3, $4, 'completed', $3, $3, $3)`, recording, serviceID, start, start.Add(30*time.Minute))
	f.exec(t, `INSERT INTO program_archives (service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
		name_normalized, description_normalized, extended, genres, related_items, series_episode, created_at, updated_at, archived_at)
		VALUES ($1, 900, 0, $2, $3, false, true, '霧笛の港', '', '霧笛の港', '', '{}', '[]', '[]', 3, $2, $2, $2)`,
		serviceID, start, start.Add(30*time.Minute))

	got, err := nextepisode.Find(t.Context(), f.pool, recording, findNow())
	require.NoError(t, err)

	assert.Equal(t, []int64{901, 902}, eventIDs(got))
}

// reusedEventPrograms は、eventId 900 を別の番組に使い回した番組表。900 は別の作品のシリーズの記述子の第 99 話を持つ。
func reusedEventPrograms() []*faketuner.Program {
	reused := fakeProgram(fakeGRNetwork, fakeGRService, 900, time.Hour, "別の番組")
	reused.Series = &faketuner.Series{ID: 1, Repeat: 0, Pattern: 0, ExpiresAt: 0, Episode: 99, LastEpisode: 0, Name: ""}
	// 950 は、放送中の番組。録画と開始の時刻が同じなので、その録画の番組である。
	airing := fakeProgram(fakeGRNetwork, fakeGRService, 950, -10*time.Minute, harbor)
	airing.Series = &faketuner.Series{ID: 2, Repeat: 0, Pattern: 0, ExpiresAt: 0, Episode: 3, LastEpisode: 0, Name: ""}

	return []*faketuner.Program{
		reused, airing,
		fakeProgram(fakeGRNetwork, fakeGRService, 901, 2*time.Hour, "霧笛の港 #4"),
		fakeProgram(fakeGRNetwork, fakeGRService, 902, 3*time.Hour, "霧笛の港 #10"),
	}
}

// setEvent は、録画 recordingID の番組を、eventId eventID と開始の時刻 start の番組にする。
func (f *findFixture) setEvent(t *testing.T, recordingID uuid.UUID, eventID int, start time.Time) {
	t.Helper()

	f.exec(t, `UPDATE recordings SET event_id = $2, start_at = $3, end_at = $4 WHERE id = $1`,
		recordingID, eventID, start, start.Add(30*time.Minute))
}

// TestFindIgnoresReusedEvent は、録画の番組の eventId が別の番組に使い回されても、その番組のシリーズの記述子の話数を、
// 録画の話数に使わないことを確認する (#2381)。番組表の番組は、録画と開始の時刻が同じときだけ、録画の番組とみなす。
func TestFindIgnoresReusedEvent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		program string
		eventID int
		start   time.Time
		want    []int64
	}{
		{
			name: "アーカイブがなく、eventId が使い回されたら、番組名の話数を使う", program: harbor + " #3",
			eventID: 900, start: findNow().Add(-48 * time.Hour), want: []int64{901, 902},
		},
		{
			name: "開始の時刻が同じ番組表の番組なら、記述子の話数を使う", program: harbor,
			eventID: 950, start: findNow().Add(-10 * time.Minute), want: []int64{901, 902},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFindFixture(t, reusedEventPrograms())
			recording := f.addRecording(t, tt.program)
			f.setEvent(t, recording, tt.eventID, tt.start)

			got, err := nextepisode.Find(t.Context(), f.pool, recording, findNow())
			require.NoError(t, err)
			assert.Equal(t, tt.want, eventIDs(got))
		})
	}
}

// dramaSeries と otherDramaSeries は、TMDB の作品のテストの ID。
const (
	dramaSeries      = 9001
	otherDramaSeries = 9002
)

// matchDrama は、地上波の番組 eventID を、TMDB の作品 seriesID のシーズン season のエピソード episode に結びつける。
func (f *findFixture) matchDrama(t *testing.T, eventID int, seriesID, season, episode int32) {
	t.Helper()

	f.exec(t, `INSERT INTO program_drama_matches (service_id, start_at, event_id, title_key, tmdb_series_id, season_number, episode_number,
		series_source, episode_source, matched_at)
		SELECT service_id, start_at, event_id, name, $3, $4, $5, 'search', 'air_date', $6 FROM programs WHERE service_id = $1 AND event_id = $2`,
		faketuner.ServiceItemID(fakeGRNetwork, fakeGRService), eventID, seriesID, season, episode, findNow())
}

// linkDrama は、録画 recordingID を、TMDB の作品 seriesID のシーズン 1 のエピソード episode に結びつける。
func (f *findFixture) linkDrama(t *testing.T, recordingID uuid.UUID, seriesID, episode int32) {
	t.Helper()

	f.exec(t, `INSERT INTO recording_drama_matches (recording_id, tmdb_series_id, season_number, episode_number, series_source, episode_source,
		matched_at) VALUES ($1, $2, 1, $3, 'search', 'air_date', $4)`, recordingID, seriesID, episode, findNow())
}

// TestFindByDrama は、番組名から話数を読めないドラマの録画では、TMDB の作品とシーズンとエピソードの番号で続きの放送を引き、
// 前のエピソード、別のシーズン、別の作品、録画済みのエピソード、TMDB に結びつかない番組を外すことを確認する (#1564)。
func TestFindByDrama(t *testing.T) {
	t.Parallel()

	f := newFindFixture(t, []*faketuner.Program{
		fakeProgram(fakeGRNetwork, fakeGRService, 800, 2*time.Hour, "夜明けの診療所"),
		fakeProgram(fakeGRNetwork, fakeGRService, 801, 3*time.Hour, "夜明けの診療所"),
		fakeProgram(fakeGRNetwork, fakeGRService, 802, 4*time.Hour, "夜明けの診療所"),
		fakeProgram(fakeGRNetwork, fakeGRService, 803, 5*time.Hour, "夜明けの診療所"),
		fakeProgram(fakeGRNetwork, fakeGRService, 804, 6*time.Hour, "夜明けの診療所"),
		fakeProgram(fakeGRNetwork, fakeGRService, 805, 7*time.Hour, "夜明けの診療所"),
		// TMDB のエピソードに結びつかない番組は、番組名が同じでも出さない。
		fakeProgram(fakeGRNetwork, fakeGRService, 806, 8*time.Hour, "夜明けの診療所"),
	})
	f.matchDrama(t, 800, dramaSeries, 1, 4)
	f.matchDrama(t, 801, dramaSeries, 1, 2)
	f.matchDrama(t, 802, dramaSeries, 2, 5)
	f.matchDrama(t, 803, dramaSeries, 1, 5)
	f.matchDrama(t, 804, otherDramaSeries, 1, 6)
	f.matchDrama(t, 805, dramaSeries, 1, 6)
	recording := f.addRecording(t, "夜明けの診療所")
	f.linkDrama(t, recording, dramaSeries, 3)

	// 第 5 話を録り終えて録画履歴に書き、録画を消す。録画の結びつきは消えても、履歴にコピーしたエピソードで、録画済みとして外す。
	recorded := f.addRecording(t, "夜明けの診療所")
	f.linkDrama(t, recorded, dramaSeries, 5)
	q := sqlc.New(f.pool)
	row, err := q.GetRecording(t.Context(), recorded)
	require.NoError(t, err)
	require.NoError(t, history.Record(t.Context(), q, &row, findNow()))
	f.exec(t, `DELETE FROM recordings WHERE id = $1`, recorded)

	got, err := nextepisode.Find(t.Context(), f.pool, recording, findNow())
	require.NoError(t, err)

	assert.Equal(t, []int64{800, 805}, eventIDs(got))
	assert.InDelta(t, 4, got[0].Number, 0)
}

// dramaBroadcast は、TMDB のエピソードに結びつける地上波の放送。
type dramaBroadcast struct {
	eventID int
	offset  time.Duration
	season  int32
	episode int32
}

// addDramaHistory は、TMDB の作品 dramaSeries のシーズン season のエピソード episode を録った録画履歴を足す。
func (f *findFixture) addDramaHistory(t *testing.T, season, episode int32) {
	t.Helper()

	f.exec(t, `INSERT INTO recording_history (id, service_id, title_key, name, tmdb_series_id, tmdb_season_number, tmdb_episode_number,
		start_at, end_at, created_at) VALUES ($1, $2, '夜明けの診療所', '夜明けの診療所', $3, $4, $5, $6, $6, $6)`,
		id.New(), faketuner.ServiceItemID(fakeGRNetwork, fakeGRService), dramaSeries, season, episode, findNow().Add(-24*time.Hour))
}

// TestFindByDramaNextSeason は、TMDB の作品で探す録画で、今のシーズンの後のエピソードがこれから放送されないときだけ、
// 次のシーズンの第 1 話を続きの放送に出すことを確認する (#1564)。録画は、シーズン 1 の第 10 話。
func TestFindByDramaNextSeason(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		broadcasts []dramaBroadcast
		// reserved は、予約する放送。recordedFirst は、次のシーズンの第 1 話を録画履歴に書くか。
		reserved      []int
		recordedFirst bool
		want          []int64
	}{
		{
			name:       "今のシーズンの後のエピソードが放送されるなら、次のシーズンは出さない",
			broadcasts: []dramaBroadcast{{800, 2 * time.Hour, 1, 11}, {801, time.Hour, 2, 1}},
			reserved:   []int{},
			want:       []int64{800},
		},
		{
			name: "今のシーズンの後のエピソードがなければ、次のシーズンの第 1 話だけを出す",
			broadcasts: []dramaBroadcast{
				{800, time.Hour, 2, 1}, {801, 2 * time.Hour, 2, 2}, {802, 3 * time.Hour, 3, 1}, {803, 4 * time.Hour, 2, 1},
			},
			reserved: []int{},
			want:     []int64{800, 803},
		},
		{
			name:       "今のシーズンの後のエピソードが予約で外れても、放送されるので、次のシーズンは出さない",
			broadcasts: []dramaBroadcast{{800, 2 * time.Hour, 1, 11}, {801, time.Hour, 2, 1}},
			reserved:   []int{800},
			want:       []int64{},
		},
		{
			name:          "次のシーズンの第 1 話を録っていれば出さない",
			broadcasts:    []dramaBroadcast{{800, time.Hour, 2, 1}},
			reserved:      []int{},
			recordedFirst: true,
			want:          []int64{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			programs := make([]*faketuner.Program, 0, len(tt.broadcasts))
			for _, b := range tt.broadcasts {
				programs = append(programs, fakeProgram(fakeGRNetwork, fakeGRService, b.eventID, b.offset, "夜明けの診療所"))
			}
			f := newFindFixture(t, programs)
			for _, b := range tt.broadcasts {
				f.matchDrama(t, b.eventID, dramaSeries, b.season, b.episode)
			}
			for _, eventID := range tt.reserved {
				f.reserve(t, fakeGRNetwork, fakeGRService, eventID, true)
			}
			if tt.recordedFirst {
				f.addDramaHistory(t, 2, 1)
			}
			recording := f.addRecording(t, "夜明けの診療所")
			f.linkDrama(t, recording, dramaSeries, 10)

			got, err := nextepisode.Find(t.Context(), f.pool, recording, findNow())
			require.NoError(t, err)

			assert.Equal(t, tt.want, eventIDs(got))
		})
	}
}

// TestFindMergesSubtitledSeries は、録画の詳細の続きの放送でも、番組名にサブタイトルが入ってシリーズ名がエピソードごとに変わる作品を、
// サブタイトルを除いた作品名のシリーズにまとめることを確認する (#2031)。サブタイトルのないエピソードの録画では、録画そのものをサブタイトルのないエピソードとみなす。
func TestFindMergesSubtitledSeries(t *testing.T) {
	t.Parallel()

	programs := []*faketuner.Program{
		// 第 5 話の再放送は、サブタイトルのない番組名で放送される。
		fakeProgram(fakeGRNetwork, fakeGRService, 600, time.Hour, "港町の灯　＃０５🈞"),
		fakeProgram(fakeGRNetwork, fakeGRService, 601, 5*time.Hour, "港町の灯　六つ目の嵐　＃０６🈑🈓"),
		// シリーズ名が作品名で始まるだけの別の番組は、作品名を読み直して外す。
		fakeProgram(fakeGRNetwork, fakeGRService, 602, 90*time.Minute, "港町の灯台　＃０９"),
		// 枠の名前の後ろに作品名を書く番組は、サブタイトルのないエピソードがなければまとめない。
		fakeProgram(fakeGRNetwork, fakeGRService, 611, 3*time.Hour, "連続劇場　雪の峠　＃５"),
		// 作品名の後ろの語が期 (数字) なら、まとめない。
		fakeProgram(fakeGRNetwork, fakeGRService, 621, 6*time.Hour, "灯台守　４　＃１６"),
	}
	tests := []struct {
		name      string
		recording string
		want      []int64
	}{
		{name: "サブタイトルのあるエピソードの録画には、再放送を出さず、サブタイトルのある次のエピソードを出す", recording: "港町の灯　五つ目の約束　＃０５🈑🈓", want: []int64{601}},
		{name: "サブタイトルのないエピソードの録画には、サブタイトルのあるエピソードも出す", recording: "港町の灯　＃０４🈑🈓", want: []int64{600, 601}},
		{name: "サブタイトルに空白が入っても、サブタイトルのないエピソードのシリーズまでたどってまとめる", recording: "港町の灯　嵐の夜　その二　＃０５🈑🈓", want: []int64{601}},
		{name: "サブタイトルのないエピソードがなければ、枠の名前の後ろの作品をまとめない", recording: "連続劇場　霧の駅　＃３", want: []int64{}},
		{name: "期の表記の付いた番組を、期のないシリーズにまとめない", recording: "灯台守　＃１４", want: []int64{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFindFixture(t, programs)
			recording := f.addRecording(t, tt.recording)

			got, err := nextepisode.Find(t.Context(), f.pool, recording, findNow())
			require.NoError(t, err)
			assert.Equal(t, tt.want, eventIDs(got))
		})
	}
	t.Run("サブタイトルのないエピソードが録画履歴にだけあっても、まとめる", func(t *testing.T) {
		t.Parallel()

		f := newFindFixture(t, []*faketuner.Program{
			fakeProgram(fakeGRNetwork, fakeGRService, 701, 5*time.Hour, "汐見の窓　六つ目の嵐　＃０６"),
		})
		f.addHistory(t, "汐見の窓　＃０１", "汐見の窓", nil, nil)
		recording := f.addRecording(t, "汐見の窓　五つ目の約束　＃０５")

		got, err := nextepisode.Find(t.Context(), f.pool, recording, findNow())
		require.NoError(t, err)
		assert.Equal(t, []int64{701}, eventIDs(got))
	})
	t.Run("サブタイトルのないエピソードが長い作品名にも短い作品名にもあれば、長い方にまとめる", func(t *testing.T) {
		t.Parallel()

		f := newFindFixture(t, append(slices.Clone(programs),
			// 「港町の灯　嵐の夜」も、サブタイトルのないエピソードを持つ作品。
			fakeProgram(fakeGRNetwork, fakeGRService, 630, 2*time.Hour, "港町の灯　嵐の夜　＃０７"),
		))
		recording := f.addRecording(t, "港町の灯　嵐の夜　その二　＃０５🈑🈓")

		got, err := nextepisode.Find(t.Context(), f.pool, recording, findNow())
		require.NoError(t, err)
		assert.Equal(t, []int64{630}, eventIDs(got))
	})
	t.Run("サブタイトルのあるエピソードを録画済みなら出さない", func(t *testing.T) {
		t.Parallel()

		f := newFindFixture(t, programs)
		f.addHistory(t, "港町の灯　六つ目の嵐　＃０６🈑🈓", "港町の灯六つ目の嵐", nil, nil)
		recording := f.addRecording(t, "港町の灯　五つ目の約束　＃０５🈑🈓")

		got, err := nextepisode.Find(t.Context(), f.pool, recording, findNow())
		require.NoError(t, err)
		assert.Empty(t, got)
	})
}

// TestFindMergesMultiWordSubtitles は、続きの放送の候補と録画履歴の番組名のサブタイトルに空白が入っても、
// サブタイトルを除いた作品名のシリーズのエピソードとみなすことを確認する (#2323)。
func TestFindMergesMultiWordSubtitles(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		programs []*faketuner.Program
		// history は、録画履歴に足す番組名とシリーズ名。空なら足さない。
		history [2]string
		want    []int64
	}{
		{
			name: "候補のサブタイトルに空白が入っても出す",
			programs: []*faketuner.Program{
				fakeProgram(fakeGRNetwork, fakeGRService, 640, 5*time.Hour, "港町の灯　嵐の夜　その三　＃０６"),
			},
			want: []int64{640},
		},
		{
			name: "サブタイトルに空白が入ったエピソードを録画済みなら、同じ話数の放送を出さない",
			programs: []*faketuner.Program{
				fakeProgram(fakeGRNetwork, fakeGRService, 641, 5*time.Hour, "港町の灯　六つ目の嵐　＃０６"),
			},
			history: [2]string{"港町の灯　嵐の夜　その三　＃０６", "港町の灯嵐の夜その三"},
			want:    []int64{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFindFixture(t, tt.programs)
			if tt.history[0] != "" {
				f.addHistory(t, tt.history[0], tt.history[1], nil, nil)
			}
			// サブタイトルのないエピソードの録画なので、作品名のシリーズにまとめる。
			recording := f.addRecording(t, "港町の灯　＃０５")

			got, err := nextepisode.Find(t.Context(), f.pool, recording, findNow())
			require.NoError(t, err)
			assert.Equal(t, tt.want, eventIDs(got))
		})
	}
}

// TestFindOrdersSimultaneousBroadcastsByServiceOrder は、同じ時刻に始まる放送 (同時放送) を、サービス ID ではなく、番組表と同じ
// サービスの並び順 (チャンネル種別の並び順、管理者の上書きの順) で並べることを確認する (#2501)。
func TestFindOrdersSimultaneousBroadcastsByServiceOrder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// setup は、並び順を変える SQL。空なら既定の並び順 (地上波が BS より先) のまま。
		setup string
		want  []int64
	}{
		// BS のサービス ID は地上波より小さいが、チャンネル種別の並び順で地上波を先にする。
		{name: "the channel type order comes first", setup: "", want: []int64{600, 601}},
		{name: "a changed channel type order is followed", setup: "UPDATE channel_types SET sort_order = -1 WHERE type = 'BS'", want: []int64{601, 600}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFindFixture(t, []*faketuner.Program{
				fakeProgram(fakeGRNetwork, fakeGRService, 600, 2*time.Hour, "霧笛の港 #4"),
				fakeProgram(fakeBSNetwork, fakeBSService, 601, 2*time.Hour, "霧笛の港 #4"),
			})
			if tt.setup != "" {
				f.exec(t, tt.setup)
			}
			recording := f.addRecording(t, "霧笛の港 #3")

			got, err := nextepisode.Find(t.Context(), f.pool, recording, findNow())
			require.NoError(t, err)

			assert.Equal(t, tt.want, eventIDs(got))
		})
	}
}
