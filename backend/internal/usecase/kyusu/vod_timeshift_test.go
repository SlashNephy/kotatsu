package kyusu_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
)

// TestFormatTimeshiftID は、タイムシフトのバッファの仮想 HLS のパスの {id} を、サービス ID と起点の時刻に読み戻せることを確認する。
func TestFormatTimeshiftID(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 10, 29, 9, 47, 29, 439652000, time.UTC)
	timeshiftID := kyusu.FormatTimeshiftID(serviceID, from)
	assert.Equal(t, "3273601024-"+strconv.FormatInt(from.UnixMicro(), 10), timeshiftID)
	gotService, gotFrom, ok := kyusu.ParseTimeshiftID(timeshiftID)
	require.True(t, ok)
	assert.Equal(t, int64(serviceID), gotService)
	assert.True(t, from.Equal(gotFrom))

	for _, invalid := range []string{"3273601024", "abc-1", "1-abc", ""} {
		_, _, ok := kyusu.ParseTimeshiftID(invalid)
		assert.False(t, ok, invalid)
	}
}

// bufferChunk は、data のチャンクとインデックスを置き、サービスをタイムシフトで録るチャンネルにする。チャンクは startedAt に始まり、書いている途中。
func (f *vodFixture) bufferChunk(t *testing.T, data []byte, startedAt time.Time) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), `INSERT INTO timeshift_channels (service_id, retention_seconds, created_at, updated_at)
		VALUES ($1, 7200, $2, $2) ON CONFLICT DO NOTHING`, serviceID, startedAt)
	require.NoError(t, err)
	path := strconv.Itoa(serviceID) + "/" + strconv.FormatInt(startedAt.Unix(), 10) + ".m2ts"
	require.NoError(t, os.MkdirAll(filepath.Join(f.bufferDir, strconv.Itoa(serviceID)), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(f.bufferDir, path), data, 0o600))
	var index bytes.Buffer
	writer, err := ts.NewIndexWriter(&index)
	require.NoError(t, err)
	analyzer := ts.NewAnalyzer(&ts.AnalyzerOptions{Index: writer})
	_, err = analyzer.Write(data)
	require.NoError(t, err)
	chunkID := id.New()
	require.NoError(t, os.MkdirAll(filepath.Join(f.dir, chunkID.String()), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, kago.IndexLocation(chunkID).Path), index.Bytes(), 0o600))
	_, err = f.pool.Exec(t.Context(), `INSERT INTO timeshift_chunks (id, service_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, $3, $4, $5, NULL, $5)`, chunkID, serviceID, path, len(data), startedAt)
	require.NoError(t, err)
}

// getTimeshift は、トークンを付けて、タイムシフトのバッファの {id} の file を取得する。
func (f *vodFixture) getTimeshift(t *testing.T, timeshiftID, file string) (int, string) {
	t.Helper()

	return f.getTimeshiftPreset(t, timeshiftID, "360p", file)
}

// getTimeshiftPreset は、getTimeshift と同じことを、preset のプリセットでする。
func (f *vodFixture) getTimeshiftPreset(t *testing.T, timeshiftID, preset, file string) (int, string) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+kyusu.TimeshiftPathPrefix+timeshiftID+"/"+preset+"/1/"+file, nil)
	require.NoError(t, err)
	f.token.Authorize(req)
	resp, err := httpclienttest.New(t).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return resp.StatusCode, string(body)
}

// TestVODTimeshift は、タイムシフトのバッファを、起点からの仮想 HLS のプレイリストにすることを確認する (設計書 5.7、7.3)。
// バッファは伸び続け、古いチャンクを破棄すると前のセグメントが消えるので、種類も終わりのマークも付けない。起点より前の I フレームは載せない。
func TestVODTimeshift(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	f := newVODFixture(t, nil)
	origin := f.clock.Now().Add(-time.Hour)
	f.bufferChunk(t, data, origin)

	status, whole := f.getTimeshift(t, kyusu.FormatTimeshiftID(serviceID, origin), kyusu.PlaylistName)
	require.Equal(t, http.StatusOK, status, whole)
	assert.NotContains(t, whole, "#EXT-X-PLAYLIST-TYPE")
	assert.Contains(t, whole, "#EXT-X-MEDIA-SEQUENCE:0\n")
	assert.NotContains(t, whole, "#EXT-X-ENDLIST")
	// testdata/ts/test.ts の I フレームは、6 秒ほど並ぶ。書き終えた 2 秒ずつのセグメントだけを載せる。
	assert.Equal(t, 3, strings.Count(whole, "#EXTINF:"))

	// 起点を 2 秒後にすると、起点より前の I フレームを載せないので、セグメントが 1 つ減る。
	status, later := f.getTimeshift(t, kyusu.FormatTimeshiftID(serviceID, origin.Add(2*time.Second)), kyusu.PlaylistName)
	require.Equal(t, http.StatusOK, status, later)
	assert.Equal(t, 2, strings.Count(later, "#EXTINF:"))

	tests := []struct {
		name        string
		timeshiftID string
		want        int
	}{
		{name: "読めない ID", timeshiftID: "abc", want: http.StatusBadRequest},
		{name: "タイムシフトで録っていないサービス", timeshiftID: kyusu.FormatTimeshiftID(serviceID+1, origin), want: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			status, body := f.getTimeshift(t, tt.timeshiftID, kyusu.PlaylistName)
			assert.Equal(t, tt.want, status, body)
		})
	}
}

// bufferGOP は、keyframedChunk で置くチャンクの I フレームの間隔。
const bufferGOP = 500 * time.Millisecond

// keyframedChunk は、起点 origin の from 後から length だけ続く、書いている途中のチャンクを置き、チャンクの ID を返す。I フレームは
// bufferGOP ごとで、その先頭に origin からの時間 (ミリ秒) を書く。
func (f *vodFixture) keyframedChunk(t *testing.T, origin time.Time, from, length time.Duration) uuid.UUID {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), `INSERT INTO timeshift_channels (service_id, retention_seconds, created_at, updated_at)
		VALUES ($1, 7200, $2, $2) ON CONFLICT DO NOTHING`, serviceID, origin)
	require.NoError(t, err)
	var data, index bytes.Buffer
	writer, err := ts.NewIndexWriter(&index)
	require.NoError(t, err)
	for at := from; at < from+length; at += bufferGOP {
		require.NoError(t, writer.Append(ts.IndexEntry{Offset: int64(data.Len()), PTS: at.Milliseconds() * ts.PTSClock / 1000}))
		block := make([]byte, keyframeBytes)
		copy(block, strconv.FormatInt(at.Milliseconds(), 10))
		data.Write(block)
	}
	startedAt := origin.Add(from)
	path := strconv.Itoa(serviceID) + "/" + strconv.FormatInt(startedAt.UnixMilli(), 10) + ".m2ts"
	require.NoError(t, os.MkdirAll(filepath.Join(f.bufferDir, strconv.Itoa(serviceID)), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(f.bufferDir, path), data.Bytes(), 0o600))
	chunkID := id.New()
	require.NoError(t, os.MkdirAll(filepath.Join(f.dir, chunkID.String()), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, kago.IndexLocation(chunkID).Path), index.Bytes(), 0o600))
	_, err = f.pool.Exec(t.Context(), `INSERT INTO timeshift_chunks (id, service_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, $3, $4, $5, NULL, $5)`, chunkID, serviceID, path, data.Len(), startedAt)
	require.NoError(t, err)

	return chunkID
}

// pruneBuffer は、origin から length だけのチャンクを破棄したことを記録する。
func (f *vodFixture) pruneBuffer(t *testing.T, origin time.Time, length time.Duration) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), `INSERT INTO timeshift_pruned_chunks (id, service_id, started_at, ended_at)
		VALUES ($1, $2, $3, $4)`, id.New(), serviceID, origin, origin.Add(length))
	require.NoError(t, err)
}

// contentEncoder は、FFmpeg と同じく、入力の最初の Trim を切り落とし、残りを 2 秒ずつ StartNumber 番目から書く。
// 入力は keyframedChunk のチャンクで、セグメントには、その始まりの映像の、起点からの時間 (ミリ秒) を書く。
type contentEncoder struct{}

func (contentEncoder) RunVOD(_ context.Context, src io.Reader, _ *kyusu.Preset, _ kyusu.Audio, dir string, opts *kyusu.RunOptions) error {
	buf := make([]byte, keyframeBytes)
	for i := 0; ; i++ {
		if _, err := io.ReadFull(src, buf); errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil
		} else if err != nil {
			return err
		}
		out := time.Duration(i)*bufferGOP - opts.Trim
		if out < 0 || out%kyusu.VODSegmentDuration != 0 {
			continue
		}
		number := opts.StartNumber + int(out/kyusu.VODSegmentDuration)
		if err := writeFileAtomically(filepath.Join(dir, fmt.Sprintf("segment%05d.ts", number)), bytes.TrimRight(buf[:16], "\x00")); err != nil {
			return err
		}
	}
}

// TestVODTimeshiftAfterDroppingChunks は、起点からのチャンクを破棄したバッファで、残った最初の I フレームより前に始まるセグメントを
// プレイリストに載せずに 404 にし、残ったセグメントの内容が、要求の順番によらず、番号の時刻の映像になることを確認する (設計書 5.7、7.3)。
func TestVODTimeshiftAfterDroppingChunks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// pruned は、起点から破棄した長さ。
		pruned time.Duration
		// first は、残った最初のセグメントの番号。
		first    int
		requests []int
	}{
		{name: "残った範囲だけを要求する", pruned: 20 * time.Second, first: 10, requests: []int{11}},
		{name: "破棄した範囲の始まりから順に要求する", pruned: 20 * time.Second, first: 10, requests: []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}},
		{name: "破棄した範囲の終わりの近くを先に要求する", pruned: 20 * time.Second, first: 10, requests: []int{9, 11}},
		{name: "残った範囲を後ろから要求する", pruned: 20 * time.Second, first: 10, requests: []int{25, 11, 10}},
		{name: "セグメントの途中まで破棄し、その番号を先に要求する", pruned: 21500 * time.Millisecond, first: 11, requests: []int{10, 11, 12}},
		{name: "セグメントの途中まで破棄し、次の番号から要求する", pruned: 21500 * time.Millisecond, first: 11, requests: []int{11, 12}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newVODFixture(t, contentEncoder{})
			origin := f.clock.Now().Add(-time.Hour)
			f.pruneBuffer(t, origin, tt.pruned)
			f.keyframedChunk(t, origin, tt.pruned, time.Minute)
			timeshiftID := kyusu.FormatTimeshiftID(serviceID, origin)

			status, playlist := f.getTimeshift(t, timeshiftID, kyusu.PlaylistName)
			require.Equal(t, http.StatusOK, status, playlist)
			assert.Contains(t, playlist, fmt.Sprintf("#EXT-X-MEDIA-SEQUENCE:%d\n#EXT-X-INDEPENDENT-SEGMENTS\n#EXTINF:2.000,\nsegment%05d.ts\n", tt.first, tt.first))
			for _, number := range tt.requests {
				status, content := f.getTimeshift(t, timeshiftID, fmt.Sprintf("segment%05d.ts", number))
				if number < tt.first {
					assert.Equal(t, http.StatusNotFound, status, "segment %d", number)

					continue
				}
				require.Equal(t, http.StatusOK, status, content)
				assert.Equal(t, strconv.Itoa(number*2000), content, "segment %d", number)
			}
		})
	}
}

// TestVODPassthroughTimeshiftAfterDroppingChunks は、映像を変換しないプリセットでは、残った最初の I フレームが 2 秒の枠の途中にあっても、
// その枠のセグメントを配信することを確認する (設計書 7.3)。
func TestVODPassthroughTimeshiftAfterDroppingChunks(t *testing.T) {
	t.Parallel()

	f := newVODFixture(t, contentEncoder{})
	origin := f.clock.Now().Add(-time.Hour)
	const pruned = 21500 * time.Millisecond
	f.pruneBuffer(t, origin, pruned)
	f.keyframedChunk(t, origin, pruned, time.Minute)
	timeshiftID := kyusu.FormatTimeshiftID(serviceID, origin)

	status, playlist := f.getTimeshiftPreset(t, timeshiftID, kyusu.PassthroughPreset, kyusu.PlaylistName)
	require.Equal(t, http.StatusOK, status, playlist)
	assert.Contains(t, playlist, "#EXT-X-MEDIA-SEQUENCE:10\n")
	status, content := f.getTimeshiftPreset(t, timeshiftID, kyusu.PassthroughPreset, "segment00010.ts")
	assert.Equal(t, http.StatusOK, status, content)
	assert.Equal(t, "21500", content)
	status, content = f.getTimeshiftPreset(t, timeshiftID, kyusu.PassthroughPreset, "segment00009.ts")
	assert.Equal(t, http.StatusNotFound, status, content)
}

// TestVODTimeshiftDroppingChunksWhileWatching は、見ている間に先頭のチャンクを破棄しても、プレイリストの残った番号と、
// その内容がずれないことを確認する (設計書 5.7)。
func TestVODTimeshiftDroppingChunksWhileWatching(t *testing.T) {
	t.Parallel()

	f := newVODFixture(t, contentEncoder{})
	origin := f.clock.Now().Add(-time.Hour)
	const pruned = 20 * time.Second
	chunkID := f.keyframedChunk(t, origin, 0, pruned)
	_, err := f.pool.Exec(t.Context(), "UPDATE timeshift_chunks SET ended_at = $1 WHERE id = $2", origin.Add(pruned), chunkID)
	require.NoError(t, err)
	f.keyframedChunk(t, origin, pruned, time.Minute)
	timeshiftID := kyusu.FormatTimeshiftID(serviceID, origin)
	segmentsOf := func(playlist string) string {
		_, segments, _ := strings.Cut(playlist, "#EXT-X-INDEPENDENT-SEGMENTS\n")

		return segments
	}

	status, before := f.getTimeshift(t, timeshiftID, kyusu.PlaylistName)
	require.Equal(t, http.StatusOK, status, before)
	status, content := f.getTimeshift(t, timeshiftID, "segment00012.ts")
	require.Equal(t, http.StatusOK, status, content)
	assert.Equal(t, "24000", content)

	_, err = f.pool.Exec(t.Context(), "DELETE FROM timeshift_chunks WHERE id = $1", chunkID)
	require.NoError(t, err)
	f.pruneBuffer(t, origin, pruned)

	status, after := f.getTimeshift(t, timeshiftID, kyusu.PlaylistName)
	require.Equal(t, http.StatusOK, status, after)
	assert.Contains(t, after, "#EXT-X-MEDIA-SEQUENCE:10\n")
	assert.Equal(t, strings.Index(segmentsOf(before), "#EXTINF:2.000,\nsegment00010.ts"), len(segmentsOf(before))-len(segmentsOf(after)))
	assert.True(t, strings.HasSuffix(segmentsOf(before), segmentsOf(after)), "the remaining segments must keep their numbers and lengths")
	// 見ていた続きと、残った最初の番号。
	for _, number := range []int{13, 10} {
		status, content = f.getTimeshift(t, timeshiftID, fmt.Sprintf("segment%05d.ts", number))
		require.Equal(t, http.StatusOK, status, content)
		assert.Equal(t, strconv.Itoa(number*2000), content, "segment %d", number)
	}
	status, content = f.getTimeshift(t, timeshiftID, "segment00005.ts")
	assert.Equal(t, http.StatusNotFound, status, content)
}
