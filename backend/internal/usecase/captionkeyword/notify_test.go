package captionkeyword_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/captionkeyword"
)

// playURL は、テストの再生の画面のパス。サービスと放送の時刻を渡していることを確認できるようにする。
func playURL(serviceID int64, at time.Time) string {
	return "/at/" + strconv.FormatInt(serviceID, 10) + "/" + at.UTC().Format(time.RFC3339)
}

// notified は、記録した字幕キーワードの通知 1 つ。
type notified struct {
	audience []uuid.UUID
	payload  map[string]any
}

// notifications は、記録した通知を、古い順に返す。
func (f *fixture) notifications(t *testing.T) []notified {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT audience, payload FROM notification_events WHERE kind = 'caption_keyword_found' ORDER BY id")
	require.NoError(t, err)
	defer rows.Close()
	found := []notified{}
	for rows.Next() {
		var (
			event notified
			raw   []byte
		)
		require.NoError(t, rows.Scan(&event.audience, &raw))
		require.NoError(t, json.Unmarshal(raw, &event.payload))
		found = append(found, event)
	}
	require.NoError(t, rows.Err())

	return found
}

// guide は、番組表に、ago 前から length の番組を入れる。length が 0 なら、終わりを未定にする。
func (f *fixture) guide(t *testing.T, eventID int64, name string, ago, length time.Duration) {
	t.Helper()

	start := f.clock.Now().Add(-ago)
	f.exec(t, `INSERT INTO programs (service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
		name_normalized, description_normalized, extended, genres, related_items, created_at, updated_at)
		VALUES ($1, $2, $2, $3, $4, $5, true, $6, '', $6, '', '{}', '[]', '[]', $3, $3)`,
		serviceA, eventID, start, start.Add(max(length, time.Millisecond)), length == 0, name)
}

// history は、タイムシフトの番組の履歴に、ago 前から length の行を入れる。length が 0 なら、放送中にする。イベント ID と番組名は、どれも同じにする。
func (f *fixture) history(t *testing.T, ago, length time.Duration) {
	t.Helper()

	start := f.clock.Now().Add(-ago)
	var end *time.Time
	if length > 0 {
		end = new(start.Add(length))
	}
	f.exec(t, "INSERT INTO timeshift_programs (service_id, started_at, event_id, name, ended_at) VALUES ($1, $2, 1, 'こたつ', $3)", serviceA, start, end)
}

// TestNotify は、場面を新しく残したら、登録したユーザーだけに、語、字幕の文、放送の時刻と、その場面から再生する画面を通知することを確認する (設計書 6.6)。
func TestNotify(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	bob := f.user(t, "bob")
	keyword := f.keyword(t, f.userID, wordOrange)
	f.keyword(t, bob, "お茶")
	f.guide(t, 1, "こたつ", time.Hour, 30*time.Minute)
	f.chunk(t, serviceA, time.Hour, cuesJSON(t, "こんばんは", "甘い\nみかん", "みかん"))
	f.match(t)

	events := f.notifications(t)
	require.Len(t, events, 1)
	assert.Equal(t, []uuid.UUID{f.userID}, events[0].audience)
	at := f.clock.Now().Add(-time.Hour + time.Second)
	assert.Equal(t, map[string]any{
		"keywordId": keyword.ID.String(), "keyword": wordOrange, "caption": "甘い みかん",
		"serviceId": float64(serviceA), "serviceName": "こたつテスト", "name": "こたつ",
		"broadcastAt": at.Format(time.RFC3339Nano), "url": playURL(serviceA, at),
	}, events[0].payload)
}

// TestNotifyTruncates は、長い語と字幕の文の先頭だけを通知に載せることを確認する (設計書 付録 A)。
func TestNotifyTruncates(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.keyword(t, f.userID, strings.Repeat("茶", 51))
	f.keyword(t, f.userID, strings.Repeat("茶", 50))
	f.chunk(t, serviceA, time.Hour, cuesJSON(t, strings.Repeat("茶", 101)))
	f.chunk(t, serviceB, time.Hour, cuesJSON(t, strings.Repeat("茶", 100)))
	f.match(t)

	events := f.notifications(t)
	keywords, captions := make([]any, 0, len(events)), make([]any, 0, len(events))
	for _, event := range events {
		keywords, captions = append(keywords, event.payload["keyword"]), append(captions, event.payload["caption"])
	}
	long, full := strings.Repeat("茶", 50)+"…", strings.Repeat("茶", 50)
	assert.ElementsMatch(t, []any{long, long, full, full}, keywords)
	assert.ElementsMatch(t, []any{strings.Repeat("茶", 100) + "…", strings.Repeat("茶", 100) + "…", strings.Repeat("茶", 100), strings.Repeat("茶", 100)}, captions)
}

// TestNotifyOncePerBroadcast は、字幕キーワードと放送の組ごとに 1 回だけ通知することを確認する (設計書 6.6)。
// 場面は、どの場合も「みかん」が字幕に出たもの。
func TestNotifyOncePerBroadcast(t *testing.T) {
	t.Parallel()

	orange := func(t *testing.T) []byte {
		t.Helper()

		return cuesJSON(t, wordOrange)
	}
	tests := []struct {
		name string
		// steps は、1 つずつ行い、そのたびに照合する。
		steps []func(t *testing.T, f *fixture)
		want  int
	}{
		{
			name: "同じ番組の、続いたチャンク", want: 1,
			steps: []func(*testing.T, *fixture){
				func(t *testing.T, f *fixture) {
					t.Helper()
					f.guide(t, 1, "こたつ", time.Hour, 30*time.Minute)
					f.chunk(t, serviceA, time.Hour, orange(t))
				},
				func(t *testing.T, f *fixture) { t.Helper(); f.chunk(t, serviceA, 50*time.Minute, orange(t)) },
			},
		},
		{
			name: "次の番組", want: 2,
			steps: []func(*testing.T, *fixture){
				func(t *testing.T, f *fixture) {
					t.Helper()
					f.guide(t, 1, "こたつ", time.Hour, 10*time.Minute)
					f.guide(t, 2, "ねこ", 50*time.Minute, 10*time.Minute)
					f.chunk(t, serviceA, time.Hour, orange(t))
				},
				func(t *testing.T, f *fixture) { t.Helper(); f.chunk(t, serviceA, 50*time.Minute, orange(t)) },
			},
		},
		{
			name: "タイムシフトの後に、時刻予約で録った同じ放送の、2 種類の字幕", want: 1,
			steps: []func(*testing.T, *fixture){
				func(t *testing.T, f *fixture) {
					t.Helper()
					f.guide(t, 1, "こたつ", time.Hour, 30*time.Minute)
					f.chunk(t, serviceA, time.Hour, orange(t))
				},
				func(t *testing.T, f *fixture) {
					t.Helper()
					recordingID := f.recording(t, time.Hour)
					f.captions(t, tableARIB, recordingID, orange(t))
					f.captions(t, tableAuto, recordingID, orange(t))
				},
			},
		},
		{
			name: "録画の字幕の取り出し直し", want: 1,
			steps: []func(*testing.T, *fixture){
				func(t *testing.T, f *fixture) {
					t.Helper()
					f.captions(t, tableARIB, f.recording(t, time.Hour), orange(t))
				},
				func(t *testing.T, f *fixture) {
					t.Helper()
					f.clock.Advance(time.Minute)
					f.exec(t, "UPDATE recording_arib_captions SET extracted_at = $1", f.clock.Now())
				},
			},
		},
		{
			name: "終わりが未定の番組が終わった後", want: 1,
			steps: []func(*testing.T, *fixture){
				func(t *testing.T, f *fixture) {
					t.Helper()
					f.guide(t, 1, "こたつ", time.Hour, 0)
					f.chunk(t, serviceA, 30*time.Minute, orange(t))
				},
				func(t *testing.T, f *fixture) {
					t.Helper()
					f.exec(t, "UPDATE programs SET end_undecided = false, end_at = $1", f.clock.Now().Add(-10*time.Minute))
					f.chunk(t, serviceA, 20*time.Minute, orange(t))
				},
			},
		},
		{
			name: "番組表になく、録り直して履歴の行が分かれた番組", want: 1,
			steps: []func(*testing.T, *fixture){
				func(t *testing.T, f *fixture) {
					t.Helper()
					f.history(t, time.Hour, 20*time.Minute)
					f.chunk(t, serviceA, time.Hour, orange(t))
				},
				func(t *testing.T, f *fixture) {
					t.Helper()
					f.history(t, 30*time.Minute, 0)
					f.chunk(t, serviceA, 20*time.Minute, orange(t))
				},
			},
		},
		{
			name: "終わりが未定の番組と次の番組を、1 つの録画で録ったとき", want: 2,
			steps: []func(*testing.T, *fixture){
				func(t *testing.T, f *fixture) {
					t.Helper()
					f.guide(t, 1, "こたつ", 2*time.Hour, 0)
					f.guide(t, 2, "ねこ", time.Hour, 30*time.Minute)
					// 1 つ目の字幕は「こたつ」の終わりの 1 秒前、2 つ目は「ねこ」の始まりに出る。
					f.captions(t, tableARIB, f.recording(t, time.Hour+time.Second), cuesJSON(t, wordOrange, wordOrange))
				},
			},
		},
		{
			name: "番組表になく、12 時間を超えて続く番組", want: 1,
			steps: []func(*testing.T, *fixture){
				func(t *testing.T, f *fixture) {
					t.Helper()
					f.history(t, 20*time.Hour, 0)
					f.chunk(t, serviceA, 6*time.Hour, orange(t))
				},
				func(t *testing.T, f *fixture) { t.Helper(); f.chunk(t, serviceA, 3*time.Hour, orange(t)) },
			},
		},
		{
			name: "イベント ID を使い回した、別の日の番組", want: 2,
			steps: []func(*testing.T, *fixture){
				func(t *testing.T, f *fixture) {
					t.Helper()
					f.history(t, 23*time.Hour, 20*time.Minute)
					f.chunk(t, serviceA, 23*time.Hour, orange(t))
				},
				func(t *testing.T, f *fixture) {
					t.Helper()
					f.history(t, time.Hour, 20*time.Minute)
					f.chunk(t, serviceA, time.Hour, orange(t))
				},
			},
		},
		{
			name: "番組が分からない、1 時間未満しか離れていない場面", want: 1,
			steps: []func(*testing.T, *fixture){
				func(t *testing.T, f *fixture) { t.Helper(); f.chunk(t, serviceA, 2*time.Hour, orange(t)) },
				func(t *testing.T, f *fixture) { t.Helper(); f.chunk(t, serviceA, 61*time.Minute, orange(t)) },
			},
		},
		{
			name: "番組が分からない、1 時間より離れた場面", want: 2,
			steps: []func(*testing.T, *fixture){
				func(t *testing.T, f *fixture) { t.Helper(); f.chunk(t, serviceA, 2*time.Hour, orange(t)) },
				func(t *testing.T, f *fixture) { t.Helper(); f.chunk(t, serviceA, 59*time.Minute, orange(t)) },
			},
		},
		{
			name: "別のサービス", want: 2,
			steps: []func(*testing.T, *fixture){
				func(t *testing.T, f *fixture) { t.Helper(); f.chunk(t, serviceA, time.Hour, orange(t)) },
				func(t *testing.T, f *fixture) { t.Helper(); f.chunk(t, serviceB, time.Hour, orange(t)) },
			},
		},
		{
			name: "24 時間前ちょうどの場面", want: 1,
			steps: []func(*testing.T, *fixture){
				func(t *testing.T, f *fixture) {
					t.Helper()
					f.captions(t, tableAuto, f.recording(t, 24*time.Hour), orange(t))
				},
			},
		},
		{
			name: "24 時間より前の場面", want: 0,
			steps: []func(*testing.T, *fixture){
				func(t *testing.T, f *fixture) {
					t.Helper()
					f.captions(t, tableAuto, f.recording(t, 24*time.Hour+time.Second), orange(t))
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.keyword(t, f.userID, wordOrange)
			for _, step := range tt.steps {
				step(t, f)
				f.match(t)
			}

			assert.Len(t, f.notifications(t), tt.want)
			assert.NotEmpty(t, f.allScenes(t), "the scenes are recorded even if they are not notified")
		})
	}
}

// allScenes は、DB に残した場面の字幕の文を返す。再生できない場面も含める。
func (f *fixture) allScenes(t *testing.T) []string {
	t.Helper()

	var texts []string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT coalesce(array_agg(text), '{}') FROM caption_scenes").Scan(&texts))

	return texts
}

// TestNotificationsFollowKeyword は、語を変えるか字幕キーワードを消すと、その通知だけを消し、対象のサービスだけを変えたときは残すことを確認する (設計書 6.6)。
func TestNotificationsFollowKeyword(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(t *testing.T, f *fixture, keywordID uuid.UUID) error
		want   int
	}{
		{name: "語を変える", want: 1, change: func(t *testing.T, f *fixture, keywordID uuid.UUID) error {
			t.Helper()
			_, err := captionkeyword.Update(t.Context(), f.pool, f.clock, f.userID, keywordID, inputOf("こたつ"))

			return err
		}},
		{name: "対象のサービスだけを変える", want: 2, change: func(t *testing.T, f *fixture, keywordID uuid.UUID) error {
			t.Helper()
			_, err := captionkeyword.Update(t.Context(), f.pool, f.clock, f.userID, keywordID, inputOf(wordOrange, serviceB))

			return err
		}},
		{name: "消す", want: 1, change: func(t *testing.T, f *fixture, keywordID uuid.UUID) error {
			t.Helper()

			return captionkeyword.Delete(t.Context(), f.pool, f.clock, f.userID, keywordID)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			keyword := f.keyword(t, f.userID, wordOrange)
			f.keyword(t, f.user(t, "bob"), wordOrange)
			f.chunk(t, serviceA, time.Hour, cuesJSON(t, wordOrange))
			f.match(t)
			require.Len(t, f.notifications(t), 2)

			require.NoError(t, tt.change(t, f, keyword.ID))
			assert.Len(t, f.notifications(t), tt.want)
		})
	}
}
