package captionkeyword_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/captionkeyword"
)

const (
	// serviceA と serviceB は、テストのサービスの ID。
	serviceA = 3273601024
	serviceB = 3273601025
	// wordOrange は、テストで登録する語。
	wordOrange = "みかん"
	// firstOrange は、wordOrange を含む字幕の文。
	firstOrange = "みかん1"
	// secondOrange は、wordOrange を含む、2 つ目の字幕の文。
	secondOrange = "みかん2"
	// thirdOrange は、wordOrange を含む、3 つ目の字幕の文。
	thirdOrange = "みかん3"
	// tableARIB と tableAuto は、録画の字幕のテーブル。
	tableARIB = "recording_arib_captions"
	tableAuto = "recording_auto_captions"
	// retention は、タイムシフトの保持時間。
	retention = 2 * time.Hour
)

type fixture struct {
	pool   *pgxpool.Pool
	clock  *clocktest.Fake
	userID uuid.UUID
}

// newFixture は、2 つのサービスをタイムシフトで録っていて、ユーザーが 1 人いる DB を作る。
func newFixture(t *testing.T) *fixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	f := &fixture{pool: pool, clock: clocktest.NewFake(time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)), userID: uuid.Nil()}
	f.exec(t, "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	for _, serviceID := range []int64{serviceA, serviceB} {
		f.exec(t, `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
			VALUES ($1, 32736, $2, 'こたつテスト', 'こたつテスト', 1, 'GR', '27', $3, $3)`, serviceID, serviceID%100000, f.clock.Now())
		f.exec(t, "INSERT INTO timeshift_channels (service_id, retention_seconds, created_at, updated_at) VALUES ($1, $2, $3, $3)", serviceID, int(retention.Seconds()), f.clock.Now())
	}
	f.userID = f.user(t, "alice")

	return f
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), sql, args...)
	require.NoError(t, err)
}

func (f *fixture) user(t *testing.T, name string) uuid.UUID {
	t.Helper()

	userID := id.New()
	f.exec(t, "INSERT INTO users (id, username, display_name, role, created_at, updated_at) VALUES ($1, $2, $2, 'viewer', $3, $3)", userID, name, f.clock.Now())

	return userID
}

// keyword は、ユーザー userID の、語が text で対象が serviceIDs の字幕キーワードを作る。
func (f *fixture) keyword(t *testing.T, userID uuid.UUID, text string, serviceIDs ...int64) *captionkeyword.Keyword {
	t.Helper()

	keyword, err := captionkeyword.Create(t.Context(), f.pool, f.clock, userID, inputOf(text, serviceIDs...))
	require.NoError(t, err)

	return keyword
}

func inputOf(text string, serviceIDs ...int64) *captionkeyword.Input {
	return &captionkeyword.Input{Text: text, Regexp: false, CaseSensitive: false, ServiceIDs: serviceIDs}
}

// cuesJSON は、1 秒ごとに始まる字幕を、DB に残す形で返す。
func cuesJSON(t *testing.T, texts ...string) []byte {
	t.Helper()

	stored := make([]map[string]any, 0, len(texts))
	for i, text := range texts {
		stored = append(stored, map[string]any{"startMs": i * 1000, "endMs": (i + 1) * 1000, "text": text})
	}
	data, err := json.Marshal(stored)
	require.NoError(t, err)

	return data
}

// recording は、ago 前から 30 分録った録画を作る。
func (f *fixture) recording(t *testing.T, ago time.Duration) uuid.UUID {
	t.Helper()

	recordingID, from := id.New(), f.clock.Now().Add(-ago)
	f.exec(t, `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, protected, drops, errors, scrambled, recorded_from, recorded_until, created_at, updated_at)
		VALUES ($1, NULL, $2, NULL, '録画', '', $3, $4, 'completed', false, 0, 0, 0, $3, $4, $3, $3)`, recordingID, serviceA, from, from.Add(30*time.Minute))

	return recordingID
}

// captions は、録画の字幕を、今書いたものとして table に書く。既にあれば書き直す。照合したことを残すカラムには触れない。
func (f *fixture) captions(t *testing.T, table string, recordingID uuid.UUID, cues []byte) {
	t.Helper()

	switch table {
	case tableARIB:
		f.exec(t, `INSERT INTO recording_arib_captions (recording_id, extractor_version, extracted_at, cues, search_grams) VALUES ($1, 1, $2, $3, '{}')
			ON CONFLICT (recording_id) DO UPDATE SET extracted_at = excluded.extracted_at, cues = excluded.cues`, recordingID, f.clock.Now(), cues)
	case tableAuto:
		f.exec(t, `INSERT INTO recording_auto_captions (recording_id, model, generator_version, generated_at, cues) VALUES ($1, 'm', 1, $2, $3)
			ON CONFLICT (recording_id) DO UPDATE SET generated_at = excluded.generated_at, cues = excluded.cues`, recordingID, f.clock.Now(), cues)
	default:
		require.Fail(t, "unknown table", table)
	}
}

// chunk は、サービス serviceID の、ago 前から 10 分のチャンクと、その字幕を作る。番組は作らない。
func (f *fixture) chunk(t *testing.T, serviceID int64, ago time.Duration, cues []byte) {
	t.Helper()

	chunkID, started := id.New(), f.clock.Now().Add(-ago)
	f.exec(t, "INSERT INTO timeshift_chunks (id, service_id, path, size, started_at, ended_at, created_at) VALUES ($1, $2, $3, 1, $4, $5, $4)",
		chunkID, serviceID, strconv.FormatInt(serviceID, 10)+"/"+chunkID.String(), started, started.Add(10*time.Minute))
	f.exec(t, "INSERT INTO timeshift_arib_captions (chunk_id, extracted_at, cues) VALUES ($1, $2, $3)", chunkID, f.clock.Now(), cues)
}

// program は、サービス serviceID の、1 時間前から 10 分の番組の記録を作る。
func (f *fixture) program(t *testing.T, serviceID int64) {
	t.Helper()

	started := f.clock.Now().Add(-time.Hour)
	f.exec(t, "INSERT INTO timeshift_programs (service_id, started_at, event_id, name, ended_at) VALUES ($1, $2, 1, '番組', $3)",
		serviceID, started, started.Add(10*time.Minute))
}

func (f *fixture) match(t *testing.T) {
	t.Helper()

	require.NoError(t, captionkeyword.NewWorker(f.pool, f.clock, slog.New(slog.DiscardHandler), playURL).RunOnce(t.Context()))
}

// scenes は、ユーザー userID の場面を、放送の新しい順にすべて返す。
func (f *fixture) scenes(t *testing.T, userID uuid.UUID) []*captionkeyword.Found {
	t.Helper()

	return f.query(t, userID, &captionkeyword.Query{KeywordID: nil, Before: nil, Limit: 100, WithTimeshift: true})
}

func (f *fixture) query(t *testing.T, userID uuid.UUID, query *captionkeyword.Query) []*captionkeyword.Found {
	t.Helper()

	found, err := captionkeyword.Scenes(t.Context(), f.pool, userID, query, f.clock.Now())
	require.NoError(t, err)

	return found
}

func textsOf(scenes []*captionkeyword.Found) []string {
	texts := make([]string, 0, len(scenes))
	for _, scene := range scenes {
		texts = append(texts, scene.Text)
	}

	return texts
}

// TestWorkerMatchesEverySource は、録画の 2 種類の字幕とタイムシフトの字幕のどれも照合し、放送の時刻と、元の録画か番組を返すことを確認する (設計書 6.6)。
func TestWorkerMatchesEverySource(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	keyword := f.keyword(t, f.userID, wordOrange)
	arib, auto := f.recording(t, 10*time.Hour), f.recording(t, 5*time.Hour)
	f.captions(t, tableARIB, arib, cuesJSON(t, "次は", firstOrange, "です"))
	f.captions(t, tableAuto, auto, cuesJSON(t, secondOrange))
	f.program(t, serviceB)
	f.chunk(t, serviceB, time.Hour, cuesJSON(t, thirdOrange))
	f.match(t)

	scenes := f.scenes(t, f.userID)
	require.Equal(t, []string{thirdOrange, secondOrange, firstOrange}, textsOf(scenes))
	now := f.clock.Now()

	shifted := scenes[0]
	assert.Equal(t, keyword.ID, shifted.KeywordID)
	assert.Equal(t, int64(serviceB), shifted.ServiceID)
	assert.Equal(t, now.Add(-time.Hour), shifted.From)
	assert.Nil(t, shifted.RecordingID)
	require.NotNil(t, shifted.Program)
	assert.Equal(t, "番組", shifted.Program.Name)
	assert.Equal(t, new(now.Add(-50*time.Minute).Add(retention)), shifted.ExpiresAt)

	assert.Equal(t, &auto, scenes[1].RecordingID)
	assert.True(t, scenes[1].Auto)
	assert.Nil(t, scenes[1].ExpiresAt)

	assert.Equal(t, &arib, scenes[2].RecordingID)
	assert.False(t, scenes[2].Auto)
	assert.Equal(t, now.Add(-10*time.Hour+time.Second), scenes[2].From)
	assert.Equal(t, now.Add(-10*time.Hour+2*time.Second), scenes[2].To)
	assert.Equal(t, "次は", scenes[2].Before)
	assert.Equal(t, "です", scenes[2].After)
}

// TestWorkerSelectsKeywords は、字幕キーワードの対象のサービスと登録した日時で、照合する字幕を選ぶことを確認する (設計書 6.6)。
func TestWorkerSelectsKeywords(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name       string
		serviceIDs []int64
		// wait は、字幕を書いてから字幕キーワードを登録するまでの時間。負なら、先に登録する。
		wait time.Duration
		want []string
	}{
		{name: "対象を選ばなければ、すべてのサービス", serviceIDs: []int64{}, wait: -time.Minute, want: []string{wordOrange}},
		{name: "対象のサービス", serviceIDs: []int64{serviceB, serviceA}, wait: -time.Minute, want: []string{wordOrange}},
		{name: "対象でないサービス", serviceIDs: []int64{serviceB}, wait: -time.Minute, want: []string{}},
		{name: "登録と同じ時刻に書いた字幕", serviceIDs: []int64{}, wait: 0, want: []string{wordOrange}},
		{name: "登録する前に書いた字幕", serviceIDs: []int64{}, wait: time.Second, want: []string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.recording(t, time.Hour)
			if tt.wait < 0 {
				f.keyword(t, f.userID, wordOrange, tt.serviceIDs...)
				f.clock.Advance(-tt.wait)
			}
			f.captions(t, tableARIB, recordingID, cuesJSON(t, wordOrange))
			if tt.wait >= 0 {
				f.clock.Advance(tt.wait)
				f.keyword(t, f.userID, wordOrange, tt.serviceIDs...)
			}
			f.match(t)
			assert.Equal(t, tt.want, textsOf(f.scenes(t, f.userID)))
		})
	}
}

// TestWorkerReplaces は、同じ字幕を照合し直しても場面が増えず、字幕を書き直したら、その種類の字幕の場面だけを置き換えることを確認する (設計書 6.6)。
func TestWorkerReplaces(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.keyword(t, f.userID, wordOrange)
	recordingID := f.recording(t, time.Hour)
	f.captions(t, tableARIB, recordingID, cuesJSON(t, firstOrange))
	f.captions(t, tableAuto, recordingID, cuesJSON(t, "", secondOrange))
	f.match(t)
	first := f.scenes(t, f.userID)
	require.Equal(t, []string{secondOrange, firstOrange}, textsOf(first))

	f.match(t)
	assert.Equal(t, first, f.scenes(t, f.userID))

	f.clock.Advance(time.Minute)
	f.captions(t, tableARIB, recordingID, cuesJSON(t, "", "", thirdOrange))
	f.match(t)
	assert.Equal(t, []string{thirdOrange, secondOrange}, textsOf(f.scenes(t, f.userID)))
}

// TestWorkerSkipsBrokenCaptions は、読めない字幕があっても、ほかの字幕を照合することを確認する。
func TestWorkerSkipsBrokenCaptions(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.keyword(t, f.userID, wordOrange)
	f.captions(t, tableARIB, f.recording(t, 2*time.Hour), []byte(`{}`))
	f.captions(t, tableARIB, f.recording(t, time.Hour), cuesJSON(t, wordOrange))
	f.match(t)
	assert.Equal(t, []string{wordOrange}, textsOf(f.scenes(t, f.userID)))
}

// TestScenesHidesTimeshiftInRecording は、同じ放送の場面が録画にもあれば、タイムシフトの場面を出さず、録画を消すとまた出すことを確認する (設計書 6.6)。
func TestScenesHidesTimeshiftInRecording(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.keyword(t, f.userID, wordOrange)
	f.keyword(t, f.userID, "こたつ")
	recordingID := f.recording(t, time.Hour)
	f.captions(t, tableARIB, recordingID, cuesJSON(t, "録画のみかん"))
	f.program(t, serviceA)
	f.program(t, serviceB)
	f.chunk(t, serviceA, time.Hour, cuesJSON(t, "チャンクのみかん", "", "チャンクのこたつ"))
	f.chunk(t, serviceB, time.Hour, cuesJSON(t, "", "", "", "ほかの局のみかん"))
	f.match(t)
	assert.Equal(t, []string{"ほかの局のみかん", "チャンクのこたつ", "録画のみかん"}, textsOf(f.scenes(t, f.userID)))

	f.exec(t, "DELETE FROM recordings WHERE id = $1", recordingID)
	assert.Equal(t, []string{"ほかの局のみかん", "チャンクのこたつ", "チャンクのみかん"}, textsOf(f.scenes(t, f.userID)))
}

// cancelOnLog は、ログを残したときに cancel を呼ぶ slog.Handler。照合の途中で止める場面を作る。
type cancelOnLog struct {
	slog.Handler

	cancel context.CancelFunc
}

func (h *cancelOnLog) Enabled(context.Context, slog.Level) bool { return true }

func (h *cancelOnLog) Handle(context.Context, slog.Record) error {
	h.cancel()

	return nil
}

// TestWorkerStops は、照合の途中で止めるよう求められたら、その字幕を照合していないままにし、次の回に照合することを確認する。
func TestWorkerStops(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	// 1 つ目の字幕キーワードを読めない正規表現にし、それを飛ばすログで止める。照合は ID の順なので、2 つ目の語は照合しないまま終わる。
	broken := f.keyword(t, f.userID, "x")
	f.exec(t, "UPDATE caption_keywords SET text = '(', regexp = true WHERE id = $1", broken.ID)
	f.keyword(t, f.userID, wordOrange)
	f.captions(t, tableARIB, f.recording(t, time.Hour), cuesJSON(t, wordOrange))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := captionkeyword.NewWorker(f.pool, f.clock, slog.New(&cancelOnLog{Handler: slog.DiscardHandler, cancel: cancel}), playURL)
	require.ErrorIs(t, stopped.RunOnce(ctx), context.Canceled)
	assert.Empty(t, f.scenes(t, f.userID))

	// 取り消した ctx ではロールバックを送れず、接続を切るだけになる。PostgreSQL が切断に気づくまでは字幕の行のロックが残り、次の回はその字幕を飛ばす。
	require.Eventually(t, func() bool {
		var open int
		err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND backend_type = 'client backend' AND xact_start IS NOT NULL AND pid <> pg_backend_pid()`).Scan(&open)

		return err == nil && open == 0
	}, 30*time.Second, 10*time.Millisecond)
	f.match(t)
	assert.Equal(t, []string{wordOrange}, textsOf(f.scenes(t, f.userID)))
}

// TestScenesPages は、再生できない場面を飛ばした分を後ろから補い、続きを、重複も抜けもなく返すことを確認する (設計書 6.6)。
func TestScenesPages(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.keyword(t, f.userID, wordOrange)
	// 番組を記録していないチャンクは、再生できない。
	f.chunk(t, serviceA, 30*time.Minute, cuesJSON(t, "みかんA", "みかんB", "みかんC"))
	f.program(t, serviceB)
	f.chunk(t, serviceB, time.Hour, cuesJSON(t, firstOrange, secondOrange, thirdOrange))
	f.match(t)

	first := f.query(t, f.userID, &captionkeyword.Query{KeywordID: nil, Before: nil, Limit: 2, WithTimeshift: true})
	require.Equal(t, []string{thirdOrange, secondOrange}, textsOf(first))
	rest := f.query(t, f.userID, &captionkeyword.Query{KeywordID: nil, Before: &captionkeyword.Position{From: first[1].From, ID: first[1].ID}, Limit: 2, WithTimeshift: true})
	assert.Equal(t, []string{firstOrange}, textsOf(rest))
	assert.Empty(t, f.query(t, f.userID, &captionkeyword.Query{KeywordID: nil, Before: nil, Limit: 2, WithTimeshift: false}))
	assert.Empty(t, f.query(t, f.userID, &captionkeyword.Query{KeywordID: nil, Before: nil, Limit: 0, WithTimeshift: true}))

	// タイムシフトから外したサービスの場面は、破棄を待つだけで再生できない。
	f.exec(t, "DELETE FROM timeshift_channels WHERE service_id = $1", serviceB)
	assert.Empty(t, f.scenes(t, f.userID))
}

// TestUpdate は、語か照合のしかたを変えると前の場面を消し、対象のサービスだけを変えると残すことを確認する (設計書 6.6)。
func TestUpdate(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name  string
		input *captionkeyword.Input
		want  []string
	}{
		{name: "対象のサービス", input: inputOf(wordOrange, serviceB), want: []string{wordOrange}},
		{name: "語", input: inputOf("こたつ"), want: []string{}},
		{name: "正規表現", input: &captionkeyword.Input{Text: wordOrange, Regexp: true, CaseSensitive: false, ServiceIDs: []int64{}}, want: []string{}},
		{name: "大文字と小文字", input: &captionkeyword.Input{Text: wordOrange, Regexp: false, CaseSensitive: true, ServiceIDs: []int64{}}, want: []string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			keyword := f.keyword(t, f.userID, wordOrange)
			f.captions(t, tableARIB, f.recording(t, time.Hour), cuesJSON(t, wordOrange))
			f.match(t)
			_, err := captionkeyword.Update(t.Context(), f.pool, f.clock, f.userID, keyword.ID, tt.input)
			require.NoError(t, err)
			assert.Equal(t, tt.want, textsOf(f.scenes(t, f.userID)))
		})
	}
}

// TestKeywordsArePrivate は、ほかのユーザーの字幕キーワードと場面を、見ることも、変えることも、消すこともできないことを確認する (設計書 6.6)。
func TestKeywordsArePrivate(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	keyword := f.keyword(t, f.userID, wordOrange)
	f.captions(t, tableARIB, f.recording(t, time.Hour), cuesJSON(t, wordOrange))
	f.match(t)
	other := f.user(t, "bob")

	_, err := captionkeyword.Get(t.Context(), f.pool, other, keyword.ID)
	require.ErrorIs(t, err, captionkeyword.ErrNotFound)
	_, err = captionkeyword.Update(t.Context(), f.pool, f.clock, other, keyword.ID, inputOf("こたつ"))
	require.ErrorIs(t, err, captionkeyword.ErrNotFound)
	require.ErrorIs(t, captionkeyword.Delete(t.Context(), f.pool, f.clock, other, keyword.ID), captionkeyword.ErrNotFound)
	assert.Empty(t, f.scenes(t, other))
	assert.Empty(t, f.query(t, other, &captionkeyword.Query{KeywordID: &keyword.ID, Before: nil, Limit: 10, WithTimeshift: true}))
	assert.Equal(t, []string{wordOrange}, textsOf(f.scenes(t, f.userID)))
}

// TestCreateLimit は、1 ユーザーが持てる字幕キーワードを 50 個までにし、ほかのユーザーの分は数えないことを確認する (付録 A)。
func TestCreateLimit(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.keyword(t, f.user(t, "bob"), wordOrange)
	for i := range 50 {
		f.keyword(t, f.userID, strconv.Itoa(i))
	}
	_, err := captionkeyword.Create(t.Context(), f.pool, f.clock, f.userID, inputOf(wordOrange))
	require.ErrorIs(t, err, captionkeyword.ErrTooMany)
}

// TestRejects は、空の語と、正しくない正規表現と、照合に時間のかかる大きな正規表現と、多すぎるサービスを、作るときも変えるときも受け付けないことを確認する。
func TestRejects(t *testing.T) {
	t.Parallel()

	tests := map[string]*captionkeyword.Input{
		"空の語":      inputOf(""),
		"閉じていない括弧": {Text: "(", Regexp: true, CaseSensitive: false, ServiceIDs: []int64{}},
		"大きな繰り返しを並べた正規表現": {Text: strings.Repeat(".{0,1000}", 3) + wordOrange, Regexp: true, CaseSensitive: false, ServiceIDs: []int64{}},
		"上限を少し超える、組の繰り返し": {Text: "(みかんこたつねこいぬ鳥.{0,4}){250}", Regexp: true, CaseSensitive: false, ServiceIDs: []int64{}},
		"0 回の繰り返しを挟んだ入れ子": {Text: strings.Repeat("(?:(?:", 7) + "a" + strings.Repeat("){1000}){0}", 7) + strings.Repeat(".{0,1000}", 20), Regexp: true, CaseSensitive: false, ServiceIDs: []int64{}},
		"入れ子の繰り返し":        {Text: "((a{0,1000}){0,1000}){0,1000}", Regexp: true, CaseSensitive: false, ServiceIDs: []int64{}},
		"長すぎる正規表現":        {Text: strings.Repeat("あ", 1001), Regexp: true, CaseSensitive: false, ServiceIDs: []int64{}},
		"長すぎる語":           inputOf(strings.Repeat("あ", 1001)),
		"多すぎるサービス":        inputOf(wordOrange, make([]int64, 1001)...),
	}
	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			_, err := captionkeyword.Create(t.Context(), f.pool, f.clock, f.userID, input)
			require.ErrorIs(t, err, captionkeyword.ErrInvalid)

			created, err := captionkeyword.Create(t.Context(), f.pool, f.clock, f.userID, inputOf(wordOrange))
			require.NoError(t, err)
			_, err = captionkeyword.Update(t.Context(), f.pool, f.clock, f.userID, created.ID, input)
			require.ErrorIs(t, err, captionkeyword.ErrInvalid)
		})
	}
}

// TestCreateAcceptsPatterns は、離れた語を探す正規表現と、繰り返しの記号を含む、正規表現でない語を受け付けることを確認する。
func TestCreateAcceptsPatterns(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	for _, input := range []*captionkeyword.Input{
		{Text: wordOrange + ".{0,1000}こたつ.{0,1000}猫", Regexp: true, CaseSensitive: false, ServiceIDs: []int64{}},
		{Text: "(みかんこたつねこいぬ鳥.{0,4}){220}", Regexp: true, CaseSensitive: false, ServiceIDs: []int64{}},
		inputOf(strings.Repeat(".{0,1000}", 3)),
	} {
		_, err := captionkeyword.Create(t.Context(), f.pool, f.clock, f.userID, input)
		require.NoError(t, err)
	}
}
