package streamapi_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/web/streamapi"
)

const (
	poolID = "main"
	// recordingPattern は、録画の再生のパス。
	recordingPattern = "GET /internal/streams/recordings/{id}"
	// rangesInProgressPath は、録画中でも Range に答える配信 (EPGStation 互換の API) のパス。後ろに録画の ID が付く。
	rangesInProgressPath = "/ranges-in-progress/"
	// pollInterval は、追っかけ再生のテストで、ファイルが伸びるのを確認する間隔。
	pollInterval = 10 * time.Millisecond
)

// wantIFramePTS は、testdata/ts/test.ts の I フレームの PTS。internal/lib/ts のインデックスのテストと同じ値で、0.5005 秒 (45045 ティック) ごとに並ぶ。
func wantIFramePTS() []int64 {
	return []int64{129003, 174048, 219093, 264138, 309183, 354228, 399273, 444318, 489363, 534408, 579453, 624498}
}

// downloadQuery は、録画を 1 本のファイルとして保存させるクエリ。
const downloadQuery = "?download=1"

// downloadGate は、管理者が録画のダウンロードを有効にしているかを、テストの途中で変えられる (#1762)。
type downloadGate struct {
	disabled atomic.Bool
	// err は、設定を読めなかったことを表す。nil なら読める。
	err error
}

func (g *downloadGate) RecordingDownloadsEnabled(context.Context) (bool, error) {
	return !g.disabled.Load(), g.err
}

type recordingFixture struct {
	// downloads は、録画のダウンロードを有効にしているか。既定では有効にする。
	downloads downloadGate
	pool      *pgxpool.Pool
	pools     map[string]string
	clock     *clocktest.Fake
	dir       string
	server    *httptest.Server
	startedAt time.Time
}

func newRecordingFixture(t *testing.T, pools map[string]string) *recordingFixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	clk := clocktest.NewFake(time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC))
	_, err = pool.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES ($1, 32736, 1024, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', $2, $2)`, serviceID, clk.Now())
	require.NoError(t, err)
	dir := t.TempDir()
	if pools == nil {
		pools = map[string]string{poolID: dir}
	}
	f := &recordingFixture{pool: pool, pools: pools, clock: clk, dir: dir, server: nil, startedAt: clk.Now().Add(-time.Hour)}
	f.server = f.serve(t, pool)

	return f
}

// serve は、db で録画を取得するハンドラーのサーバーを立てる。
func (f *recordingFixture) serve(t *testing.T, db *pgxpool.Pool) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	handler := streamapi.NewRecordingHandler(db, kago.New(f.pools, nil).WithDataDir(f.dir), &f.downloads, slog.New(slog.DiscardHandler), pollInterval)
	mux.Handle(recordingPattern, handler)
	mux.Handle("GET "+rangesInProgressPath+"{id}", handler.WithRangesInProgress())
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	return server
}

// recording は、録画の行を作る。
func (f *recordingFixture) recording(t *testing.T, state string) uuid.UUID {
	t.Helper()

	recordingID := id.New()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, protected, recorded_from, created_at, updated_at)
		VALUES ($1, NULL, $2, NULL, '録画', '', $3, $3, $4, false, $3, $3, $3)`, recordingID, serviceID, f.startedAt, state)
	require.NoError(t, err)

	return recordingID
}

// segment は、data のセグメントと、ts.Analyzer で作ったインデックスを、録画ファイルとして置く。
// セグメントの始まりは、録画の始まりから offset 後にする。open なら、書いている途中のセグメントにする。
func (f *recordingFixture) segment(t *testing.T, recordingID uuid.UUID, name string, data []byte, offset time.Duration, open bool) uuid.UUID {
	t.Helper()

	var index bytes.Buffer
	writer, err := ts.NewIndexWriter(&index)
	require.NoError(t, err)
	analyzer := ts.NewAnalyzer(&ts.AnalyzerOptions{Index: writer})
	_, err = analyzer.Write(data)
	require.NoError(t, err)
	segmentID := id.New()
	indexLocation := kago.IndexLocation(segmentID)
	require.NoError(t, os.MkdirAll(filepath.Join(f.dir, segmentID.String()), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, indexLocation.Path), index.Bytes(), 0o600))
	f.insertSegment(t, recordingID, segmentID, name, data, offset, open)

	return segmentID
}

// unindexedSegment は書き終えた data のセグメントを、インデックスを作れなかった録画ファイルとして置く。
// 流している間に足したセグメントは、DB に足した直後に読まれることがある。後からインデックスを消すのでは間に合わない。
func (f *recordingFixture) unindexedSegment(t *testing.T, recordingID uuid.UUID, name string, data []byte, offset time.Duration) {
	t.Helper()

	f.insertSegment(t, recordingID, id.New(), name, data, offset, false)
}

// insertSegment は data をファイルに書いてから、録画ファイルの行を作る。インデックスのファイルは呼ぶ前に置いておく。
func (f *recordingFixture) insertSegment(t *testing.T, recordingID, segmentID uuid.UUID, name string, data []byte, offset time.Duration, open bool) {
	t.Helper()

	require.NoError(t, os.WriteFile(filepath.Join(f.dir, name), data, 0o600))
	startedAt := f.startedAt.Add(offset)
	var endedAt *time.Time
	if !open {
		endedAt = new(startedAt.Add(time.Minute))
	}
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'segment', $3, $4, 0, $5, $6, $5)`,
		segmentID, recordingID, poolID, name, startedAt, endedAt)
	require.NoError(t, err)
}

// fetched は、取得した応答。
type fetched struct {
	status      int
	contentType string
	disposition string
	// start は、流し始めた位置を返すヘッダー (X-Kotatsu-Start)。
	start string
	body  []byte
}

// get は、録画を、クエリ query の位置から最後まで取得する。
func (f *recordingFixture) get(t *testing.T, recordingID uuid.UUID, query string) *fetched {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+"/internal/streams/recordings/"+recordingID.String()+query, nil)
	require.NoError(t, err)
	resp, err := httpclienttest.New(t).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return &fetched{
		status: resp.StatusCode, contentType: resp.Header.Get("Content-Type"), disposition: resp.Header.Get("Content-Disposition"),
		start: resp.Header.Get(streamapi.StartHeader), body: body,
	}
}

// iframes は、TS を解析し、I フレームの PTS を順に返す。
func iframes(t *testing.T, data []byte) []int64 {
	t.Helper()

	var index bytes.Buffer
	writer, err := ts.NewIndexWriter(&index)
	require.NoError(t, err)
	analyzer := ts.NewAnalyzer(&ts.AnalyzerOptions{Index: writer})
	_, err = analyzer.Write(data)
	require.NoError(t, err)
	entries, err := ts.ReadIndex(&index)
	require.NoError(t, err)
	pts := make([]int64, 0, len(entries))
	for _, entry := range entries {
		pts = append(pts, entry.PTS)
	}

	return pts
}

// pidOf は、パケットの PID を返す。
func pidOf(packet []byte) uint16 {
	return uint16(packet[1]&0x1F)<<8 | uint16(packet[2])
}

// packetAligned は、offset 以下で最も近いパケットの境目を返す。
func packetAligned(offset int) int {
	return offset / ts.PacketSize * ts.PacketSize
}

// TestRecordingHandler は、録画を、指定した位置の手前の I フレームから流し、引き継ぎで重なった区間を切り詰めることを確認する。
// 流した TS を解析し直して、I フレームが重複も欠落もなく並ぶことを確認する (設計書 5.4、7.2)。
func TestRecordingHandler(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	// 引き継ぎを再現する。前のセグメントは 500000 バイト目 (6 個目の I フレームの後) まで、
	// 後のセグメントは 200000 バイト目 (2 個目と 3 個目の I フレームの間) から始まり、その間が重なる。
	first := data[:packetAligned(500000)]
	second := data[packetAligned(200000):]
	tests := []struct {
		name     string
		handover bool
		query    string
		want     []int64
		// wantStart は、流し始めた位置として返す秒。開始位置を指定しなければ、1 本のファイルとして返すので、返さない。
		wantStart string
	}{
		{name: "最初から流す", handover: false, query: "", want: wantIFramePTS(), wantStart: ""},
		{name: "2.01 秒の位置は、2.002 秒の I フレームから流す", handover: false, query: "?start=2.01", want: wantIFramePTS()[4:], wantStart: "2.002"},
		{name: "I フレームの間の位置は、手前の I フレームに丸める", handover: false, query: "?start=2", want: wantIFramePTS()[3:], wantStart: "1.502"},
		{name: "引き継ぎで重なった区間を切り詰める", handover: true, query: "", want: wantIFramePTS(), wantStart: ""},
		{name: "後のセグメントの位置から流す", handover: true, query: "?start=1.01", want: wantIFramePTS()[2:], wantStart: "1.001"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newRecordingFixture(t, nil)
			recordingID := f.recording(t, "completed")
			if tt.handover {
				f.segment(t, recordingID, "a.m2ts", first, 0, false)
				// 後のセグメントは、前のセグメントの 1 秒後に始まった。最初の I フレームは、前のセグメントの 3 個目と同じ。
				f.segment(t, recordingID, "b.m2ts", second, time.Second, false)
			} else {
				f.segment(t, recordingID, "a.m2ts", data, 0, false)
			}

			got := f.get(t, recordingID, tt.query)
			require.Equal(t, http.StatusOK, got.status, string(got.body))
			assert.Equal(t, "video/mp2t", got.contentType)
			assert.Zero(t, len(got.body)%ts.PacketSize, "the body must consist of whole packets")
			assert.Equal(t, tt.want, iframes(t, got.body))
			assert.Equal(t, tt.wantStart, got.start)
		})
	}
}

// getRange は、録画を、Range ヘッダー rangeHeader を付けて取得する。応答のヘッダーも返す。
func (f *recordingFixture) getRange(t *testing.T, recordingID uuid.UUID, rangeHeader string) (*fetched, http.Header) {
	t.Helper()

	return f.requestRange(t, http.MethodGet, "/internal/streams/recordings/"+recordingID.String(), rangeHeader)
}

// requestRange は、パス path を、Range ヘッダー rangeHeader を付けて要求する。応答のヘッダーも返す。
func (f *recordingFixture) requestRange(t *testing.T, method, path, rangeHeader string) (*fetched, http.Header) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), method, f.server.URL+path, nil)
	require.NoError(t, err)
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	resp, err := httpclienttest.New(t).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return &fetched{status: resp.StatusCode, contentType: resp.Header.Get("Content-Type"), disposition: resp.Header.Get("Content-Disposition"), body: body}, resp.Header
}

// TestRecordingHandlerServesRanges は、録画を終えた録画に、長さを返し、Range に 206 で答えることを確認する (#535)。
// 外部プレイヤーは ?start= を知らず、HTTP の Range でシークする。範囲は、引き継ぎで切り詰めた後の流れの中のバイト位置とする。
func TestRecordingHandlerServesRanges(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	f := newRecordingFixture(t, nil)
	recordingID := f.recording(t, "completed")
	// 3 つのセグメントが、前後のセグメントと重なる。
	f.segment(t, recordingID, "a.m2ts", data[:packetAligned(500000)], 0, false)
	f.segment(t, recordingID, "b.m2ts", data[packetAligned(200000):packetAligned(800000)], time.Second, false)
	f.segment(t, recordingID, "c.m2ts", data[packetAligned(600000):], 2*time.Second, false)

	whole, header := f.getRange(t, recordingID, "")
	require.Equal(t, http.StatusOK, whole.status)
	assert.Equal(t, wantIFramePTS(), iframes(t, whole.body))
	assert.Equal(t, "bytes", header.Get("Accept-Ranges"))
	assert.Equal(t, strconv.Itoa(len(whole.body)), header.Get("Content-Length"))
	assert.Equal(t, "video/mp2t", whole.contentType)
	// ?start= を付けて流したときと、同じバイト列になる。
	assert.Equal(t, f.get(t, recordingID, "?start=0").body, whole.body)

	tests := []struct {
		name     string
		header   string
		from, to int
	}{
		{name: "セグメントの境目をまたぐ範囲", header: "bytes=400000-650000", from: 400000, to: 650001},
		{name: "終わりからの範囲", header: "bytes=-188", from: len(whole.body) - 188, to: len(whole.body)},
		{name: "途中から終わりまで", header: "bytes=700000-", from: 700000, to: len(whole.body)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, header := f.getRange(t, recordingID, tt.header)
			require.Equal(t, http.StatusPartialContent, got.status)
			assert.Equal(t, fmt.Sprintf("bytes %d-%d/%d", tt.from, tt.to-1, len(whole.body)), header.Get("Content-Range"))
			assert.Equal(t, whole.body[tt.from:tt.to], got.body)
		})
	}

	// 終わりより先から始まる範囲は、満たせない範囲として拒否し、全体の長さを返す (#2350)。
	got, header := f.getRange(t, recordingID, fmt.Sprintf("bytes=%d-", len(whole.body)))
	assert.Equal(t, http.StatusRequestedRangeNotSatisfiable, got.status)
	assert.Equal(t, fmt.Sprintf("bytes */%d", len(whole.body)), header.Get("Content-Range"))
}

// TestRecordingHandlerDownloads は、download を付けたら、録画を終えた録画を、録画ファイルの名前で保存させることを確認する (#474)。
// 録画中の録画は、長さが決まらないので、保存させない。
func TestRecordingHandlerDownloads(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	f := newRecordingFixture(t, nil)
	finished := f.recording(t, "completed")
	f.segment(t, finished, "こたつ特集.m2ts", data, 0, false)
	recording := f.recording(t, "recording")
	f.segment(t, recording, "録画中.m2ts", data, 0, true)

	tests := []struct {
		name            string
		recordingID     uuid.UUID
		query           string
		wantStatus      int
		wantDisposition string
	}{
		{
			name: "録画を終えた録画を、録画ファイルの名前で保存させる", recordingID: finished, query: downloadQuery,
			wantStatus: http.StatusOK, wantDisposition: "attachment; filename*=utf-8''%E3%81%93%E3%81%9F%E3%81%A4%E7%89%B9%E9%9B%86.m2ts",
		},
		{name: "録画中の録画は保存させない", recordingID: recording, query: downloadQuery, wantStatus: http.StatusConflict},
		{name: "開始位置とは併せられない", recordingID: finished, query: "?download=1&start=10", wantStatus: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := f.get(t, tt.recordingID, tt.query)
			assert.Equal(t, tt.wantStatus, got.status)
			if tt.wantStatus != http.StatusOK {
				return
			}
			assert.Equal(t, data, got.body)
			assert.Equal(t, tt.wantDisposition, got.disposition)
		})
	}
}

// TestRecordingHandlerDownloadsWhileDisabled は、管理者が録画のダウンロードを有効にしていなければ、download を拒否し、
// download を付けない配信 (ブラウザ内の再生と、端末に保存) は今までどおり流すことを確認する (#1762)。
func TestRecordingHandlerDownloadsWhileDisabled(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	f := newRecordingFixture(t, nil)
	f.downloads.disabled.Store(true)
	finished := f.recording(t, "completed")
	f.segment(t, finished, "こたつ特集.m2ts", data, 0, false)

	tests := []struct {
		name       string
		query      string
		wantStatus int
	}{
		{name: "ダウンロードは拒否する", query: downloadQuery, wantStatus: http.StatusForbidden},
		{name: "再生と端末に保存は流す", query: "", wantStatus: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := f.get(t, finished, tt.query)
			assert.Equal(t, tt.wantStatus, got.status)
			if tt.wantStatus == http.StatusOK {
				assert.Equal(t, data, got.body)
				assert.Empty(t, got.disposition)
			}
		})
	}
}

// TestRecordingHandlerDownloadsWithoutSettings は、録画のダウンロードを有効にしているかを読めなければ、download を拒否することを確認する (#1762)。
// DB に届かず、キャッシュした設定もなければ 503、そのほかの誤りなら 500 を返す。
func TestRecordingHandlerDownloadsWithoutSettings(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	tests := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{name: "DB に届かない", err: fmt.Errorf("lookup: %w", settings.ErrDatabaseUnavailable), wantStatus: http.StatusServiceUnavailable},
		{name: "そのほかの誤り", err: errors.New("broken"), wantStatus: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newRecordingFixture(t, nil)
			f.downloads.err = tt.err
			finished := f.recording(t, "completed")
			f.segment(t, finished, "こたつ特集.m2ts", data, 0, false)
			assert.Equal(t, tt.wantStatus, f.get(t, finished, downloadQuery).status)
		})
	}
}

// TestRecordingHandlerStreamsRecordingInProgress は、録画中の録画には、長さが決まらないので Range に答えず、
// 今までどおり 200 で流し続けることを確認する (#535)。
func TestRecordingHandlerStreamsRecordingInProgress(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	f := newRecordingFixture(t, nil)
	recordingID := f.recording(t, "recording")
	f.segment(t, recordingID, "a.m2ts", data, 0, false)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+"/internal/streams/recordings/"+recordingID.String(), nil)
	require.NoError(t, err)
	req.Header.Set("Range", "bytes=1000-1999")
	resp, err := httpclienttest.New(t).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Empty(t, resp.Header.Get("Accept-Ranges"))
	// 録画が終わるまで流し続けるので、先頭だけ読んで閉じる。
	head := make([]byte, ts.PacketSize)
	_, err = io.ReadFull(resp.Body, head)
	require.NoError(t, err)
	assert.Equal(t, data[:ts.PacketSize], head)
}

// TestRecordingHandlerServesRangesInProgress は、WithRangesInProgress のハンドラーが、録画中の録画でも、要求を受けた時点の
// 末尾までの範囲に答えることを確認する (#3348)。ファイルが伸びても、録画を終えても、同じ位置から同じ内容を返す。
func TestRecordingHandlerServesRangesInProgress(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	size := packetAligned(700000)
	f := newRecordingFixture(t, nil)
	recordingID := f.recording(t, "recording")
	segmentID := f.segment(t, recordingID, "a.m2ts", data, 0, true)
	file := filepath.Join(f.dir, "a.m2ts")
	require.NoError(t, os.Truncate(file, int64(size)))
	path := rangesInProgressPath + recordingID.String()

	// 書いている途中の PES は、書き終えるまで含めないので、末尾は、ファイルの大きさより少し手前になる。
	first, header := f.requestRange(t, http.MethodGet, path, "bytes=0-")
	require.Equal(t, http.StatusPartialContent, first.status)
	total := len(first.body)
	assert.LessOrEqual(t, total, size)
	assert.Greater(t, total, size-100*ts.PacketSize)
	assert.Equal(t, data[:total], first.body)
	assert.Equal(t, "video/mp2t", first.contentType)
	assert.Equal(t, "bytes", header.Get("Accept-Ranges"))

	tests := []struct {
		name        string
		method      string
		rangeHeader string
		wantStatus  int
		wantRange   string
		wantBody    []byte
	}{
		{
			name: "範囲の指定", method: http.MethodGet, rangeHeader: "bytes=1000-1015",
			wantStatus: http.StatusPartialContent, wantRange: fmt.Sprintf("bytes 1000-1015/%d", total), wantBody: data[1000:1016],
		},
		{
			name: "途中から末尾まで", method: http.MethodGet, rangeHeader: "bytes=500000-",
			wantStatus: http.StatusPartialContent, wantRange: fmt.Sprintf("bytes 500000-%d/%d", total-1, total), wantBody: data[500000:total],
		},
		{
			name: "末尾より先で終わる範囲は、末尾まで", method: http.MethodGet, rangeHeader: "bytes=500000-99999999",
			wantStatus: http.StatusPartialContent, wantRange: fmt.Sprintf("bytes 500000-%d/%d", total-1, total), wantBody: data[500000:total],
		},
		{
			name: "HEAD", method: http.MethodHead, rangeHeader: "bytes=1000-1015",
			wantStatus: http.StatusPartialContent, wantRange: fmt.Sprintf("bytes 1000-1015/%d", total), wantBody: []byte{},
		},
		{
			name: "録画済みの範囲の外", method: http.MethodGet, rangeHeader: fmt.Sprintf("bytes=%d-", total),
			wantStatus: http.StatusRequestedRangeNotSatisfiable, wantRange: fmt.Sprintf("bytes */%d", total), wantBody: nil,
		},
	}
	for _, tt := range tests {
		got, header := f.requestRange(t, tt.method, path, tt.rangeHeader)
		assert.Equal(t, tt.wantStatus, got.status, tt.name)
		assert.Equal(t, tt.wantRange, header.Get("Content-Range"), tt.name)
		if tt.wantBody != nil {
			assert.Equal(t, tt.wantBody, got.body, tt.name)
		}
	}

	// 開始位置を指定した要求には、Range があっても、その位置から流す。録画中の録画は、Range があっても保存させない。
	started, header := f.requestRange(t, http.MethodHead, path+"?start=0", "bytes=0-15")
	assert.Equal(t, http.StatusOK, started.status)
	assert.Equal(t, "0.000", header.Get(streamapi.StartHeader))
	download, _ := f.requestRange(t, http.MethodGet, path+downloadQuery, "bytes=0-15")
	assert.Equal(t, http.StatusConflict, download.status)

	// ファイルが伸びたら、前の末尾の続きを読める。
	require.NoError(t, os.WriteFile(file, data, 0o600))
	rest, _ := f.requestRange(t, http.MethodGet, path, fmt.Sprintf("bytes=%d-", total))
	require.Equal(t, http.StatusPartialContent, rest.status)
	assert.Equal(t, data[total:total+len(rest.body)], rest.body)
	assert.NotEmpty(t, rest.body)

	// 録画を終えても、位置は変わらない。
	_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET ended_at = $1, size = $2 WHERE id = $3", f.clock.Now(), len(data), segmentID)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET state = 'completed' WHERE id = $1", recordingID)
	require.NoError(t, err)
	finished, _ := f.requestRange(t, http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, finished.status)
	assert.Equal(t, append(append([]byte{}, first.body...), rest.body...), finished.body[:total+len(rest.body)])
}

// TestRecordingHandlerFollowsWithoutRange は、WithRangesInProgress のハンドラーでも、Range のない要求には、
// 今までどおり、録画が終わるまで流し続けることを確認する (#3348)。
func TestRecordingHandlerFollowsWithoutRange(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	half := packetAligned(len(data) / 2)
	f := newRecordingFixture(t, nil)
	recordingID := f.recording(t, "recording")
	f.segment(t, recordingID, "a.m2ts", data[:half], 0, true)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+rangesInProgressPath+recordingID.String(), nil)
	require.NoError(t, err)
	resp, err := httpclienttest.New(t).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, int64(-1), resp.ContentLength)
	_, err = io.ReadFull(resp.Body, make([]byte, half))
	require.NoError(t, err)
	// 末尾まで読んだ後に書いた分も届く。
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "a.m2ts"), data, 0o600))
	next := make([]byte, ts.PacketSize)
	_, err = io.ReadFull(resp.Body, next)
	require.NoError(t, err)
	assert.Equal(t, data[half:half+ts.PacketSize], next)
}

// TestRecordingHandlerRejectsRangeBeforeFirstWrite は、録画を始めた直後で、まだ何も書いていない録画への Range に、
// 空の 200 ではなく 416 を返すことを確認する (#3348)。
func TestRecordingHandlerRejectsRangeBeforeFirstWrite(t *testing.T) {
	t.Parallel()

	f := newRecordingFixture(t, nil)
	recordingID := f.recording(t, "recording")
	f.segment(t, recordingID, "a.m2ts", []byte{}, 0, true)

	got, header := f.requestRange(t, http.MethodGet, rangesInProgressPath+recordingID.String(), "bytes=0-")
	assert.Equal(t, http.StatusRequestedRangeNotSatisfiable, got.status)
	assert.Equal(t, "bytes */0", header.Get("Content-Range"))
}

// TestRecordingHandlerStartsAtIndexedOffset は、指定した位置から流すとき、インデックスが指す I フレームのパケットから流すことを確認する。
func TestRecordingHandlerStartsAtIndexedOffset(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	f := newRecordingFixture(t, nil)
	recordingID := f.recording(t, "completed")
	f.segment(t, recordingID, "a.m2ts", data, 0, false)

	body := f.get(t, recordingID, "?start=2.01").body
	// 5 個目の I フレーム (2.002 秒の位置) は、386340 バイト目から始まる。その手前に、プレイヤーが番組の構成を知るための PAT と PMT を 1 つずつ足す。
	require.Len(t, body, 2*ts.PacketSize+len(data)-386340)
	assert.Equal(t, data[386340:], body[2*ts.PacketSize:])
	prelude := body[:2*ts.PacketSize]
	assert.Equal(t, []uint16{0x0000, 0x01F0}, []uint16{pidOf(prelude[:ts.PacketSize]), pidOf(prelude[ts.PacketSize:])}, "PAT and PMT")
}

// TestRecordingHandlerReportsStartOnHead は、HEAD でも、流し始める位置を返すことを確認する (#536)。
// 画面は、先に HEAD で位置を引いて、再生位置の起点にできる。
func TestRecordingHandlerReportsStartOnHead(t *testing.T) {
	t.Parallel()

	f := newRecordingFixture(t, nil)
	recordingID := f.recording(t, "completed")
	f.segment(t, recordingID, "a.m2ts", loadTestTS(t), 0, false)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, f.server.URL+"/internal/streams/recordings/"+recordingID.String()+"?start=2.01", nil)
	require.NoError(t, err)
	resp, err := httpclienttest.New(t).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "2.002", resp.Header.Get(streamapi.StartHeader))
	assert.Empty(t, body)
}

// TestRecordingHandlerFollowsGrowingFile は、録画中のファイルの末尾まで流した後も、ファイルが伸びるのを待って流し続け、
// 書き終えたら流し終えることを確認する (追っかけ再生)。
func TestRecordingHandlerFollowsGrowingFile(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	half := packetAligned(len(data) / 2)
	f := newRecordingFixture(t, nil)
	recordingID := f.recording(t, "recording")
	segmentID := f.segment(t, recordingID, "a.m2ts", data[:half], 0, true)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+"/internal/streams/recordings/"+recordingID.String(), nil)
	require.NoError(t, err)
	resp, err := httpclienttest.New(t).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	head := make([]byte, half)
	_, err = io.ReadFull(resp.Body, head)
	require.NoError(t, err)
	assert.Equal(t, data[:half], head)

	// 録画が続き、ファイルが伸びてから、書き終える。
	file, err := os.OpenFile(filepath.Join(f.dir, "a.m2ts"), os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = file.Write(data[half:])
	require.NoError(t, err)
	require.NoError(t, file.Close())
	_, err = f.pool.Exec(t.Context(), "UPDATE recording_files SET ended_at = $1 WHERE id = $2", f.clock.Now(), segmentID)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET state = 'completed' WHERE id = $1", recordingID)
	require.NoError(t, err)

	rest, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, data[half:], rest)
}

// TestRecordingHandlerFollowsGrowingFileWhileDatabaseIsUnreachable は、追っかけ再生の途中で DB に届かなくなっても、
// ファイルが伸びた分を流し続け、DB に届くようになってから、録画が終わったと分かって流し終えることを確認する (#1084)。
func TestRecordingHandlerFollowsGrowingFileWhileDatabaseIsUnreachable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		stop func(conn *databasetest.Switch)
	}{
		{name: "refused", stop: (*databasetest.Switch).Down},
		{name: "hangs", stop: (*databasetest.Switch).Hang},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			data := loadTestTS(t)
			half := packetAligned(len(data) / 2)
			f := newRecordingFixture(t, nil)
			recordingID := f.recording(t, "recording")
			segmentID := f.segment(t, recordingID, "a.m2ts", data[:half], 0, true)
			conn := databasetest.NewSwitch(t, f.pool)
			server := f.serve(t, conn.Pool)

			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/internal/streams/recordings/"+recordingID.String(), nil)
			require.NoError(t, err)
			resp, err := httpclienttest.New(t).Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()
			require.Equal(t, http.StatusOK, resp.StatusCode)
			head := make([]byte, half)
			_, err = io.ReadFull(resp.Body, head)
			require.NoError(t, err)

			// DB が止まっている間に、録画が続いてファイルが伸びても、伸びた分を流す。
			tt.stop(conn)
			file, err := os.OpenFile(filepath.Join(f.dir, "a.m2ts"), os.O_APPEND|os.O_WRONLY, 0o600)
			require.NoError(t, err)
			_, err = file.Write(data[half:])
			require.NoError(t, err)
			require.NoError(t, file.Close())
			rest := make([]byte, len(data)-half)
			_, err = io.ReadFull(resp.Body, rest)
			require.NoError(t, err)
			assert.Equal(t, data[half:], rest)

			// DB が戻ってから録画が終わったと分かれば、流し終える。
			_, err = f.pool.Exec(t.Context(), "UPDATE recording_files SET ended_at = $1 WHERE id = $2", f.clock.Now(), segmentID)
			require.NoError(t, err)
			_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET state = 'completed' WHERE id = $1", recordingID)
			require.NoError(t, err)
			conn.Up()
			trailing, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			assert.Empty(t, trailing)
		})
	}
}

// TestRecordingHandlerEndsWhenSegmentClosesShort は、インデックスが指す位置までファイルが伸びないまま、
// 書いている途中のセグメントを閉じたら、待ち続けずに流し終えることを確認する。
func TestRecordingHandlerEndsWhenSegmentClosesShort(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	f := newRecordingFixture(t, nil)
	recordingID := f.recording(t, "recording")
	segmentID := f.segment(t, recordingID, "a.m2ts", data, 0, true)
	// インデックスは 386340 バイト目の I フレームを指すが、ファイルはその手前までしか書いていない。
	require.NoError(t, os.Truncate(filepath.Join(f.dir, "a.m2ts"), int64(packetAligned(386340/2))))

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.server.URL+"/internal/streams/recordings/"+recordingID.String()+"?start=2.01", nil)
	require.NoError(t, err)
	// 応答のヘッダーは、流し始めるまで返らないので、待っている間にセグメントを閉じる。
	type result struct {
		status int
		body   []byte
		err    error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := httpclienttest.New(t).Do(req)
		if err != nil {
			done <- result{err: err}

			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		done <- result{status: resp.StatusCode, body: body, err: err}
	}()
	// ファイルが伸びるのを待ち始めるまで待つ。
	time.Sleep(20 * pollInterval)

	// 書き込みに失敗するなどして、伸びないままセグメントを閉じ、録画を終える。
	_, err = f.pool.Exec(t.Context(), "UPDATE recording_files SET ended_at = $1 WHERE id = $2", f.clock.Now(), segmentID)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET state = 'completed' WHERE id = $1", recordingID)
	require.NoError(t, err)

	got := <-done
	require.NoError(t, got.err, "the stream should end instead of waiting for the file to grow")
	assert.Equal(t, http.StatusOK, got.status)
	rest := got.body
	assert.Empty(t, rest)
}

// TestRecordingHandlerErrors は、録画を流せない理由に応じた状態を返すことを確認する。
func TestRecordingHandlerErrors(t *testing.T) {
	t.Parallel()

	const invalidStart = "start must be a non-negative number of seconds"
	tests := []struct {
		name       string
		pools      map[string]string
		recording  bool
		segment    bool
		query      string
		wantStatus int
		wantBody   string
	}{
		{name: "録画がない", recording: false, segment: false, wantStatus: http.StatusNotFound, wantBody: "recording not found"},
		{name: "セグメントがない", recording: true, segment: false, wantStatus: http.StatusNotFound, wantBody: "the recording has no segment to play"},
		{
			name: "開始位置が負", recording: true, segment: true, query: "?start=-1",
			wantStatus: http.StatusBadRequest, wantBody: invalidStart,
		},
		{
			name: "開始位置が数でない", recording: true, segment: true, query: "?start=NaN",
			wantStatus: http.StatusBadRequest, wantBody: invalidStart,
		},
		{
			name: "開始位置が上限を超える", recording: true, segment: true, query: "?start=86400.1",
			wantStatus: http.StatusBadRequest, wantBody: invalidStart,
		},
		{
			name: "プールをマウントしていない", pools: map[string]string{"sub": os.TempDir()}, recording: true, segment: true,
			wantStatus: http.StatusServiceUnavailable, wantBody: "the recording is on a storage pool that this server does not mount",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newRecordingFixture(t, tt.pools)
			recordingID := id.New()
			if tt.recording {
				recordingID = f.recording(t, "completed")
			}
			if tt.segment {
				f.segment(t, recordingID, "a.m2ts", loadTestTS(t), 0, false)
			}

			got := f.get(t, recordingID, tt.query)
			assert.Equal(t, tt.wantStatus, got.status)
			assert.Equal(t, tt.wantBody, strings.TrimSpace(string(got.body)))
		})
	}
}

// TestRecordingHandlerFollowsHandover は、追っかけ再生の途中で引き継ぎが起きても、新しいセグメントを続けて流し、
// 重なった区間を、流し終えたセグメントの最後の I フレームより後から流すことを確認する (設計書 5.4)。
func TestRecordingHandlerFollowsHandover(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	first := data[:packetAligned(500000)]
	second := data[packetAligned(200000):]
	f := newRecordingFixture(t, nil)
	recordingID := f.recording(t, "recording")
	f.segment(t, recordingID, "a.m2ts", first, 0, false)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+"/internal/streams/recordings/"+recordingID.String(), nil)
	require.NoError(t, err)
	resp, err := httpclienttest.New(t).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var body bytes.Buffer
	_, err = io.CopyN(&body, resp.Body, int64(len(first)))
	require.NoError(t, err)

	// 新しい mikan が引き継ぎ、新しいセグメントを書き始める。流し始めたのを確認してから、録画を終える。
	segmentID := f.segment(t, recordingID, "b.m2ts", second, time.Second, true)
	_, err = io.CopyN(&body, resp.Body, ts.PacketSize)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE recording_files SET ended_at = $1 WHERE id = $2", f.clock.Now(), segmentID)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET state = 'completed' WHERE id = $1", recordingID)
	require.NoError(t, err)
	_, err = io.Copy(&body, resp.Body)
	require.NoError(t, err)

	assert.Equal(t, wantIFramePTS(), iframes(t, body.Bytes()))
}

// TestRecordingHandlerAcrossHandovers は、追っかけ再生の途中で引き継ぎが重なって起き、録画が終わっても、
// 録画が終わる前にできたセグメントをすべて流し、セグメントどうしの重なりも切り詰めることを確認する (設計書 5.4)。
func TestRecordingHandlerAcrossHandovers(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	// 3 つのセグメントが、前後のセグメントと重なる。
	a := data[:packetAligned(500000)]
	b := data[packetAligned(200000):packetAligned(800000)]
	c := data[packetAligned(600000):]
	tests := []struct {
		name string
		// openA は、流し始めた時点で、最初のセグメントを書いている途中かどうか。
		openA bool
	}{
		{name: "最初のセグメントを書き終えた後に流し始める", openA: false},
		{name: "最初のセグメントを書いている間に流し始める", openA: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newRecordingFixture(t, nil)
			recordingID := f.recording(t, "recording")
			segmentA := f.segment(t, recordingID, "a.m2ts", a, 0, tt.openA)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+"/internal/streams/recordings/"+recordingID.String(), nil)
			require.NoError(t, err)
			resp, err := httpclienttest.New(t).Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()
			require.Equal(t, http.StatusOK, resp.StatusCode)

			// 流している間に、引き継ぎが 2 度起き、録画が終わる。
			f.segment(t, recordingID, "b.m2ts", b, time.Second, false)
			f.segment(t, recordingID, "c.m2ts", c, 2*time.Second, false)
			_, err = f.pool.Exec(t.Context(), "UPDATE recording_files SET ended_at = $1 WHERE id = $2", f.clock.Now(), segmentA)
			require.NoError(t, err)
			_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET state = 'completed' WHERE id = $1", recordingID)
			require.NoError(t, err)
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)

			assert.Equal(t, wantIFramePTS(), iframes(t, body))
		})
	}
}

// TestRecordingHandlerFollowsUnindexedSegment は、追っかけ再生の途中で、インデックスを作れなかったセグメントを書き終えたら、
// そのセグメントを始まりから流し、その後のセグメントも流し続けることを確認する (設計書 7.2、#2399)。
func TestRecordingHandlerFollowsUnindexedSegment(t *testing.T) {
	t.Parallel()

	// 再接続で分かれた 3 つのセグメントは重ならず、どれも I フレームの位置で分かれる。
	data := loadTestTS(t)
	var index bytes.Buffer
	writer, err := ts.NewIndexWriter(&index)
	require.NoError(t, err)
	_, err = ts.NewAnalyzer(&ts.AnalyzerOptions{Index: writer}).Write(data)
	require.NoError(t, err)
	entries, err := ts.ReadIndex(&index)
	require.NoError(t, err)
	second, third := entries[4].Offset, entries[8].Offset
	f := newRecordingFixture(t, nil)
	recordingID := f.recording(t, "recording")
	f.segment(t, recordingID, "a.m2ts", data[:second], 0, false)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+"/internal/streams/recordings/"+recordingID.String(), nil)
	require.NoError(t, err)
	resp, err := httpclienttest.New(t).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	// 流している間に、インデックスを作れなかったセグメントと、その後のセグメントを書き終え、録画が終わる。
	f.unindexedSegment(t, recordingID, "b.m2ts", data[second:third], 2*time.Minute)
	f.segment(t, recordingID, "c.m2ts", data[third:], 4*time.Minute, false)
	_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET state = 'completed' WHERE id = $1", recordingID)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	assert.Equal(t, wantIFramePTS(), iframes(t, body))
}

// TestRecordingHandlerTrimsOpenPredecessor は、引き継ぎの最中で、前後のセグメントをどちらも書いている途中でも、
// 前のセグメントを切り詰める位置で止めることを確認する。
func TestRecordingHandlerTrimsOpenPredecessor(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	f := newRecordingFixture(t, nil)
	recordingID := f.recording(t, "recording")
	segmentA := f.segment(t, recordingID, "a.m2ts", data[:packetAligned(500000)], 0, true)
	segmentB := f.segment(t, recordingID, "b.m2ts", data[packetAligned(200000):], time.Second, true)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+"/internal/streams/recordings/"+recordingID.String(), nil)
	require.NoError(t, err)
	resp, err := httpclienttest.New(t).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	// 後のセグメントを流し始めたのを確認してから、引き継ぎと録画を終える。
	var body bytes.Buffer
	_, err = io.CopyN(&body, resp.Body, 300000)
	require.NoError(t, err)
	for _, segmentID := range []uuid.UUID{segmentA, segmentB} {
		_, err = f.pool.Exec(t.Context(), "UPDATE recording_files SET ended_at = $1 WHERE id = $2", f.clock.Now(), segmentID)
		require.NoError(t, err)
	}
	_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET state = 'completed' WHERE id = $1", recordingID)
	require.NoError(t, err)
	_, err = io.Copy(&body, resp.Body)
	require.NoError(t, err)

	assert.Equal(t, wantIFramePTS(), iframes(t, body.Bytes()))
}
