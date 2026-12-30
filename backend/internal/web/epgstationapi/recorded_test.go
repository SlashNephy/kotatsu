package epgstationapi_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/web/epgstationapi"
)

type recorded struct {
	ID          int64  `json:"id"`
	ChannelID   int64  `json:"channelId"`
	Name        string `json:"name"`
	Extended    string `json:"extended"`
	IsRecording bool   `json:"isRecording"`
	VideoFiles  []struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
		Size int64  `json:"size"`
	} `json:"videoFiles"`
	Thumbnails []int64 `json:"thumbnails"`
}

type recordedList struct {
	Records []recorded `json:"records"`
	Total   int64      `json:"total"`
}

// addRecording は、録画を足し、その整数の ID を返す。segments が 0 なら、再生できない録画にする。
// thumbnail なら、データディレクトリ dataRoot の、最初のセグメントのディレクトリに代表画像を置く。
func addRecording(
	t *testing.T, pool *pgxpool.Pool, dataRoot, name, state string, recordedFrom time.Time, segments int, thumbnail bool,
) (uuid.UUID, int64) {
	t.Helper()

	id := uuid.New()
	exec(t, pool, `INSERT INTO recordings (id, service_id, name, name_normalized, description, start_at, end_at, state, recorded_from, created_at, updated_at)
		VALUES ($1, $2, $3, $7, '', $4, $5, $6, $4, $4, $4)`, id, grService, name, recordedFrom, recordedFrom.Add(time.Hour), state, domain.Normalize(name))
	for i := range segments {
		segmentID := uuid.New()
		exec(t, pool, `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, created_at)
			VALUES ($1, $2, 'segment', 'default', $3, 1000, $4, $4)`, segmentID, id, uuid.New().String(), recordedFrom.Add(time.Duration(i)*time.Minute))
		if thumbnail && i == 0 {
			image := kago.DataLocation(segmentID, "thumbnail.jpg")
			require.NoError(t, os.MkdirAll(filepath.Join(dataRoot, filepath.Dir(image.Path)), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(dataRoot, image.Path), []byte("jpeg"), 0o600))
		}
	}
	var apiID int64
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT api_id FROM recordings WHERE id = $1", id).Scan(&apiID))

	return id, apiID
}

// TestRecorded は、再生できる録画を、新しい順に、件数と番組名で区切って返すことを確認する (#431)。
func TestRecorded(t *testing.T) {
	t.Parallel()

	h, pool, dataRoot := newHandler(t)
	now := testNow()
	_, oldest := addRecording(t, pool, dataRoot, "こたつ特集", "completed", now.Add(-3*time.Hour), 1, false)
	_, middle := addRecording(t, pool, dataRoot, "ねこの番組２", "completed", now.Add(-2*time.Hour), 2, true)
	_, newest := addRecording(t, pool, dataRoot, "こたつとねこ", "recording", now.Add(-time.Hour), 1, false)
	_, failed := addRecording(t, pool, dataRoot, "失敗した録画", "failed", now, 0, false)

	tests := []struct {
		name      string
		query     string
		wantIDs   []int64
		wantTotal int64
	}{
		{name: "すべて", query: "", wantIDs: []int64{newest, middle, oldest}, wantTotal: 3},
		{name: "区切る", query: "?offset=1&limit=1", wantIDs: []int64{middle}, wantTotal: 3},
		{name: "番組名", query: "?keyword=こたつ", wantIDs: []int64{newest, oldest}, wantTotal: 2},
		// 画面の検索と同じく、キーワードも番組名も正規化して比較する。% と _ は、文字そのものとして探す (#1726)。
		{name: "全角と半角", query: "?keyword=" + url.QueryEscape("番組2"), wantIDs: []int64{middle}, wantTotal: 1},
		{name: "ワイルドカードの文字", query: "?keyword=" + url.QueryEscape("%"), wantIDs: []int64{}, wantTotal: 0},
		{name: "1 文字のワイルドカードの文字", query: "?keyword=" + url.QueryEscape("こたつ_"), wantIDs: []int64{}, wantTotal: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got recordedList
			require.Equal(t, http.StatusOK, get(t, h.Recorded, "/api/recorded"+tt.query, &got))
			ids := make([]int64, 0, len(got.Records))
			for _, r := range got.Records {
				ids = append(ids, r.ID)
			}
			assert.Equal(t, tt.wantIDs, ids)
			assert.Equal(t, tt.wantTotal, got.Total)
		})
	}
	assert.Equal(t, http.StatusBadRequest, get(t, h.Recorded, "/api/recorded?limit=-1", nil))

	var item recorded
	require.Equal(t, http.StatusOK, getItem(t, h.RecordedItem, middle, &item))
	assert.Equal(t, middle, item.ID)
	assert.Equal(t, grService, item.ChannelID)
	assert.False(t, item.IsRecording)
	require.Len(t, item.VideoFiles, 1)
	assert.Equal(t, middle, item.VideoFiles[0].ID)
	assert.Equal(t, int64(2000), item.VideoFiles[0].Size)
	assert.Equal(t, []int64{middle}, item.Thumbnails)
	assert.Equal(t, http.StatusNotFound, getItem(t, h.RecordedItem, 999999, nil))
	// セグメントのない録画は、再生できないので返さない。
	assert.Equal(t, http.StatusNotFound, getItem(t, h.RecordedItem, failed, nil))

	// isHalfWidth なら、番組名の全角の英数字を半角にする。
	var half recordedList
	require.Equal(t, http.StatusOK, get(t, h.Recorded, "/api/recorded?keyword=ねこの&isHalfWidth=true", &half))
	require.Len(t, half.Records, 1)
	assert.Equal(t, "ねこの番組2", half.Records[0].Name)
}

// TestRecordedKeyword は、キーワードを空白で区切り、番組名か概要のどちらか一方に、すべての語がある録画を返すことを確認する (#3350)。
func TestRecordedKeyword(t *testing.T) {
	t.Parallel()

	h, pool, dataRoot := newHandler(t)
	now := testNow()
	inName, name := addRecording(t, pool, dataRoot, "朝のニュース　天気", "completed", now.Add(-2*time.Hour), 1, false)
	describe(t, pool, inName, "ＮＨＫの番組")
	inDescription, description := addRecording(t, pool, dataRoot, "昼のドラマ", "completed", now.Add(-time.Hour), 1, false)
	describe(t, pool, inDescription, "天気と朝の物語")
	// 正規化したカラムを足す前の録画は、番組名と概要をそのまま比較する。
	old, unnormalized := addRecording(t, pool, dataRoot, "夜の番組", "completed", now, 1, false)
	exec(t, pool, "UPDATE recordings SET name_normalized = NULL, description_normalized = NULL, description = '星空' WHERE id = $1", old)

	tests := []struct {
		name    string
		keyword string
		want    []int64
	}{
		{name: "語の順を問わない", keyword: "天気 ニュース", want: []int64{name}},
		{name: "全角の空白でも区切る", keyword: "天気　朝の", want: []int64{description, name}},
		{name: "概要だけにある語", keyword: "nhk", want: []int64{name}},
		{name: "番組名と概要に分かれた語は一致しない", keyword: "ニュース nhk", want: []int64{}},
		{name: "続いた空白と前後の空白", keyword: "  天気   物語 ", want: []int64{description}},
		{name: "空白だけなら絞らない", keyword: " 　", want: []int64{unnormalized, description, name}},
		{name: "ワイルドカードの文字を含む語", keyword: "天気 %", want: []int64{}},
		{name: "正規化していない録画", keyword: "星空", want: []int64{unnormalized}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assertRecorded(t, h, "?keyword="+url.QueryEscape(tt.keyword), tt.want, int64(len(tt.want)))
		})
	}
}

// TestRecordedFilters は、ルール、サービス、ジャンルでの絞り込みと、古い順の並びと、件数の区切り方が、EPGStation と同じことを確認する (#3350)。
func TestRecordedFilters(t *testing.T) {
	t.Parallel()

	h, pool, dataRoot := newHandler(t)
	now := testNow()
	manualID, manual := addRecording(t, pool, dataRoot, "番組予約", "completed", now.Add(-3*time.Hour), 1, false)
	exec(t, pool, `UPDATE recordings SET genres = '[{"lv1":7,"lv2":0,"un1":15,"un2":15},{"lv1":3,"lv2":1,"un1":15,"un2":15}]' WHERE id = $1`, manualID)
	importedID, imported := addRecording(t, pool, dataRoot, "インポートしたルール", "completed", now.Add(-2*time.Hour), 1, false)
	exec(t, pool, "UPDATE recordings SET rule_id = $1, service_id = $2 WHERE id = $3", addRule(t, pool, new(int64(12))), bsService, importedID)
	ownID, own := addRecording(t, pool, dataRoot, "画面で作ったルール", "recording", now.Add(-time.Hour), 1, false)
	exec(t, pool, `UPDATE recordings SET rule_id = $1, genres = '[{"lv1":0,"lv2":3,"un1":15,"un2":15}]' WHERE id = $2`, addRule(t, pool, nil), ownID)

	all := []int64{own, imported, manual}
	tests := []struct {
		name      string
		query     string
		want      []int64
		wantTotal int64
	}{
		{name: "古い順", query: "isReverse=true", want: []int64{manual, imported, own}, wantTotal: 3},
		{name: "古い順で区切る", query: "isReverse=true&offset=1&limit=1", want: []int64{imported}, wantTotal: 3},
		{name: "新しい順", query: "isReverse=false", want: all, wantTotal: 3},
		{name: "ルールによらない録画", query: "ruleId=0", want: []int64{manual}, wantTotal: 1},
		{name: "インポート元のルールの ID", query: "ruleId=12", want: []int64{imported}, wantTotal: 1},
		{name: "ないルール", query: "ruleId=13", want: []int64{}, wantTotal: 0},
		{name: "サービス", query: "channelId=" + strconv.FormatInt(bsService, 10), want: []int64{imported}, wantTotal: 1},
		{name: "ないサービス", query: "channelId=1", want: []int64{}, wantTotal: 0},
		{name: "0 番のジャンル", query: "genre=0", want: []int64{own}, wantTotal: 1},
		{name: "2 つ目のジャンル", query: "genre=3", want: []int64{manual}, wantTotal: 1},
		{name: "条件を重ねる", query: "genre=3&ruleId=12", want: []int64{}, wantTotal: 0},
		{name: "条件とキーワードを重ねて古い順", query: "isReverse=true&keyword=" + url.QueryEscape("ルール") + "&limit=1", want: []int64{imported}, wantTotal: 2},
		// 返す録画には、必ず放送の TS がある。
		{name: "放送の TS がある録画", query: "hasOriginalFile=true", want: all, wantTotal: 3},
		{name: "上限なし", query: "limit=0", want: all, wantTotal: 3},
		{name: "上限なしで途中から", query: "limit=0&offset=2", want: []int64{manual}, wantTotal: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assertRecorded(t, h, "?"+tt.query, tt.want, tt.wantTotal)
		})
	}
	for _, query := range []string{"ruleId=x", "channelId=x", "genre=x", "offset=x", "limit=-1"} {
		assert.Equal(t, http.StatusBadRequest, get(t, h.Recorded, "/api/recorded?"+query, nil), query)
	}
}

// TestRecordedLimit は、100 件を超える limit でも、その件数まで返すことを確認する (#3350)。
func TestRecordedLimit(t *testing.T) {
	t.Parallel()

	h, pool, dataRoot := newHandler(t)
	const count = 105
	for i := range count {
		addRecording(t, pool, dataRoot, "番組", "completed", testNow().Add(time.Duration(i)*time.Minute), 1, false)
	}
	for query, want := range map[string]int{"": 24, "?limit=101": 101, "?limit=1000": count} {
		var got recordedList
		require.Equal(t, http.StatusOK, get(t, h.Recorded, "/api/recorded"+query, &got))
		assert.Len(t, got.Records, want, query)
		assert.Equal(t, int64(count), got.Total, query)
	}
}

func assertRecorded(t *testing.T, h *epgstationapi.Handler, query string, want []int64, wantTotal int64) {
	t.Helper()

	var got recordedList
	require.Equal(t, http.StatusOK, get(t, h.Recorded, "/api/recorded"+query, &got))
	ids := make([]int64, 0, len(got.Records))
	for _, r := range got.Records {
		ids = append(ids, r.ID)
	}
	assert.Equal(t, want, ids)
	assert.Equal(t, wantTotal, got.Total)
}

func describe(t *testing.T, pool *pgxpool.Pool, id uuid.UUID, description string) {
	t.Helper()

	exec(t, pool, "UPDATE recordings SET description = $1, description_normalized = $2 WHERE id = $3", description, domain.Normalize(description), id)
}

// addRule は、ルールを足し、その ID を返す。sourceID が nil でなければ、EPGStation からインポートしたルールにする。
func addRule(t *testing.T, pool *pgxpool.Pool, sourceID *int64) uuid.UUID {
	t.Helper()

	id := uuid.New()
	exec(t, pool, `INSERT INTO rules (id, name, memo, enabled, conditions, settings, avoid_duplicates, follow_event_relay, created_at, updated_at)
		VALUES ($1, 'ルール', '', true, '{}', '{}', false, true, $2, $2)`, id, testNow())
	if sourceID != nil {
		exec(t, pool, "INSERT INTO import_sources (source, kind, source_id, target_id, created_at) VALUES ('epgstation', 'rule', $1, $2, $3)", *sourceID, id, testNow())
	}

	return id
}

func getItem(t *testing.T, handler http.HandlerFunc, id int64, out any) int {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/recorded/{id}", handler)

	return get(t, mux.ServeHTTP, "/api/recorded/"+strconv.FormatInt(id, 10), out)
}

// TestWithRecording は、動画とサムネイルの ID を、Kotatsu の録画の ID に読み替えてつなぐことを確認する。
func TestWithRecording(t *testing.T) {
	t.Parallel()

	h, pool, dataRoot := newHandler(t)
	recordingID, apiID := addRecording(t, pool, dataRoot, "こたつ特集", "completed", testNow(), 1, true)
	var gotID, gotFile string
	mux := http.NewServeMux()
	mux.Handle("GET /api/thumbnails/{id}", h.WithRecording(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotID, gotFile = r.PathValue("id"), r.PathValue("file")
		w.WriteHeader(http.StatusNoContent)
	}), "thumbnail.jpg"))

	tests := []struct {
		name string
		path string
		want int
	}{
		{name: "ある録画", path: "/api/thumbnails/" + strconv.FormatInt(apiID, 10), want: http.StatusNoContent},
		{name: "ない録画", path: "/api/thumbnails/999999", want: http.StatusNotFound},
		{name: "数でない ID", path: "/api/thumbnails/x", want: http.StatusBadRequest},
	}
	for _, tt := range tests {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.path, http.NoBody))
		assert.Equal(t, tt.want, rec.Code, tt.name)
	}
	assert.Equal(t, recordingID.String(), gotID)
	assert.Equal(t, "thumbnail.jpg", gotFile)
}

// TestRecordedOfRuleImportedTwice は、2 つの EPGStation から同じ ID のルールをインポートしていたら、先にインポートしたルールの録画に
// 絞ることを確認する (#3300)。
func TestRecordedOfRuleImportedTwice(t *testing.T) {
	t.Parallel()

	h, pool, dataRoot := newHandler(t)
	first, second := addRule(t, pool, new(int64(7))), addRule(t, pool, nil)
	exec(t, pool, `INSERT INTO import_sources (source, instance, kind, source_id, target_id, created_at)
		VALUES ('epgstation', 'living', 'rule', 7, $1, $2)`, second, testNow().Add(time.Hour))
	firstRecording, firstAPIID := addRecording(t, pool, dataRoot, "こたつ特集", "completed", testNow(), 1, true)
	secondRecording, _ := addRecording(t, pool, dataRoot, "みかん特集", "completed", testNow().Add(time.Hour), 1, true)
	exec(t, pool, "UPDATE recordings SET rule_id = $1 WHERE id = $2", first, firstRecording)
	exec(t, pool, "UPDATE recordings SET rule_id = $1 WHERE id = $2", second, secondRecording)

	assertRecorded(t, h, "?ruleId=7", []int64{firstAPIID}, 1)
	assertRecorded(t, h, "?ruleId=7&isReverse=true", []int64{firstAPIID}, 1)
}
