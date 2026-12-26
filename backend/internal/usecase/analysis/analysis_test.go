package analysis_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/analysis"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
	"github.com/SlashNephy/kotatsu/internal/usecase/thumbnail"
)

const (
	poolID    = "main"
	serviceID = 3273601024
	// segmentName は、テストの録画のセグメントの、プール内の相対パス。
	segmentName = "anime/録画.m2ts"
	// videoPID は、testdata/ts/test.ts の映像の PID。scripts/generate-test-ts.sh で作るときに指定している。
	videoPID = 0x0111
	// completed と completedWithErrors は、録画を終えた録画の状態。
	completed           = "completed"
	completedWithErrors = "completed_with_errors"
)

// wantIFramePTS は、testdata/ts/test.ts の I フレームの PTS。internal/lib/ts のインデックスのテストと同じ値。
func wantIFramePTS() []int64 {
	return []int64{129003, 174048, 219093, 264138, 309183, 354228, 399273, 444318, 489363, 534408, 579453, 624498}
}

type fixture struct {
	pool  *pgxpool.Pool
	clock *clocktest.Fake
	dir   string
	// dataRoot は、データディレクトリ。
	dataRoot string
	store    *kago.Store
	inserter *jobs.Client
	// preview は、プレビュー画像を作る設定かどうか。既定は true。
	preview bool
}

// segmentID は、録画 recordingID の、プール内の相対パスが path のセグメントのファイルの ID を返す。
func (f *fixture) segmentID(t *testing.T, recordingID uuid.UUID, path string) uuid.UUID {
	t.Helper()

	var id uuid.UUID
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT id FROM recording_files WHERE recording_id = $1 AND path = $2", recordingID, path).Scan(&id))

	return id
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	inserter, err := jobs.NewClient(pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
	require.NoError(t, err)
	clk := clocktest.NewFake(time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC))
	_, err = pool.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES ($1, 32736, 1024, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', $2, $2)`, serviceID, clk.Now())
	require.NoError(t, err)
	dir := t.TempDir()

	dataRoot := t.TempDir()

	return &fixture{
		pool: pool, clock: clk, dir: dir, dataRoot: dataRoot, store: kago.New(map[string]string{poolID: dir}, nil).WithDataDir(dataRoot), inserter: inserter,
		preview: true,
	}
}

// segmentNames は、テストの録画のセグメントの、プール内の相対パス。n 番目のセグメントは segmentNames()[n] に置く。
func segmentNames() []string {
	return []string{segmentName, "anime/録画-2.m2ts"}
}

// recording は、EPGStation からインポートしたときと同じく、インデックスのないセグメントの録画を作る。セグメントの内容は segments の順に置く。
// 録画の集計は、EPGStation からインポートした値 (ドロップ 2、エラー 1、スクランブル 3) にする。
// EPGStation からインポートした録画では、どのセグメントも番組の始まりを始まりとして記録する。
func (f *fixture) recording(t *testing.T, state string, segments ...[]byte) uuid.UUID {
	t.Helper()

	recordingID := id.New()
	startAt := f.clock.Now().Add(-time.Hour)
	endAt := startAt.Add(30 * time.Minute)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, protected, drops, errors, scrambled, recorded_from, recorded_until, created_at, updated_at)
		VALUES ($1, NULL, $2, NULL, '録画', '', $3, $4, $5, false, 2, 1, 3, $3, $4, $3, $3)`, recordingID, serviceID, startAt, endAt, state)
	require.NoError(t, err)
	for i, data := range segments {
		name := segmentNames()[i]
		require.NoError(t, os.MkdirAll(filepath.Join(f.dir, filepath.Dir(name)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, name), data, 0o600))
		_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
			VALUES ($1, $2, 'segment', $3, $4, $5, $6, $7, $6)`, id.New(), recordingID, poolID, name, len(data), startAt, endAt)
		require.NoError(t, err)
	}

	return recordingID
}

// analyze は、インポートした録画の解析として (優先度 4)、録画 recordingID を解析する。
func (f *fixture) analyze(t *testing.T, recordingID uuid.UUID) error {
	t.Helper()

	return f.analyzeWithPriority(t, recordingID, jobs.PriorityImported)
}

// analyzeWithPriority は、優先度 priority で投入された解析のジョブとして、録画 recordingID を解析する。
func (f *fixture) analyzeWithPriority(t *testing.T, recordingID uuid.UUID, priority int) error {
	t.Helper()

	worker := f.worker()
	job := &river.Job[analysis.AnalyzeArgs]{JobRow: &rivertype.JobRow{Priority: priority}, Args: analysis.AnalyzeArgs{RecordingID: recordingID}}

	return worker.Work(t.Context(), job)
}

// worker は、テストの設定で AnalyzeWorker を作る。
func (f *fixture) worker() *analysis.AnalyzeWorker {
	return analysis.NewAnalyzeWorker(f.pool, f.store, f.clock, f.inserter, func(context.Context) (bool, error) { return f.preview, nil }, f.finalizing)
}

// finalizing は、録画 recordingID の、つないだファイルへの置き換えが終わっていないかを返す。本体の配線 (cli の newAnalyzeWorker) と同じく、segjoin.FinalizePending で確認する。
func (f *fixture) finalizing(ctx context.Context, recordingID uuid.UUID) (bool, error) {
	return segjoin.FinalizePending(ctx, f.pool, recordingID)
}

func loadTestTS(t *testing.T) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "ts", "test.ts"))
	require.NoError(t, err)

	return data
}

// singleTestTS は、テスト用の TS だけをセグメントに持つ録画の内容を返す。
func singleTestTS(t *testing.T) [][]byte {
	t.Helper()

	return [][]byte{loadTestTS(t)}
}

// captionPID は、withCaptionDrop で PMT に足す字幕の ES の PID。
const captionPID = 0x130

// withCaptionDrop は、data の PMT に字幕の ES (stream_type 0x06) を足し、PMT の後ごとに字幕のパケットを 1 つずつ挟んだ TS を返す。
// 字幕のパケットの continuity counter は、3 つ目で 1 つ飛ばす。BS4K の録画の、字幕の PID だけのドロップに見立てる。
func withCaptionDrop(t *testing.T, data []byte) []byte {
	t.Helper()

	out := make([]byte, 0, len(data)+len(data)/10)
	counters := []byte{0, 1, 3}
	inserted := 0
	for offset := 0; offset+ts.PacketSize <= len(data); offset += ts.PacketSize {
		packet := bytes.Clone(data[offset : offset+ts.PacketSize])
		pid := uint16(packet[1]&0x1F)<<8 | uint16(packet[2])
		if pid != pmtPID || packet[1]&0x40 == 0 {
			out = append(out, packet...)

			continue
		}
		out = append(out, withCaptionStream(t, packet)...)
		if inserted < len(counters) {
			caption := bytes.Repeat([]byte{0xFF}, ts.PacketSize)
			caption[0], caption[3] = 0x47, 0x10|counters[inserted]
			binary.BigEndian.PutUint16(caption[1:3], captionPID)
			out = append(out, caption...)
			inserted++
		}
	}
	require.Equal(t, len(counters), inserted, "the caption packets must be inserted")

	return out
}

// pmtPID は、テスト用の TS の PMT の PID。
const pmtPID = 0x1F0

// withCaptionStream は、1 つのパケットに収まる PMT のセクションの末尾に、字幕の ES を足したパケットを返す。
func withCaptionStream(t *testing.T, packet []byte) []byte {
	t.Helper()

	start := 5 + int(packet[4])
	length := binary.BigEndian.Uint16(packet[start+1:start+3]) & 0x0FFF
	// CRC の前までをコピーし、ES を足して、長さと CRC を書き直す。
	section := bytes.Clone(packet[start : start+3+int(length)-4])
	section = append(section, 0x06)
	section = binary.BigEndian.AppendUint16(section, 0xE000|captionPID)
	section = append(section, 0xF0, 0x00)
	binary.BigEndian.PutUint16(section[1:3], binary.BigEndian.Uint16(section[1:3])&0xF000|(length+5))
	section = binary.BigEndian.AppendUint32(section, mpegCRC32(section))
	require.LessOrEqual(t, start+len(section), ts.PacketSize, "the PMT must fit in a packet")

	out := bytes.Repeat([]byte{0xFF}, ts.PacketSize)
	copy(out, packet[:start])
	copy(out[start:], section)

	return out
}

// mpegCRC32 は、PSI のセクションの CRC_32 (多項式 0x04C11DB7、反転なし) を返す。
func mpegCRC32(data []byte) uint32 {
	crc := uint32(0xFFFFFFFF)
	for _, b := range data {
		crc ^= uint32(b) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04C11DB7
			} else {
				crc <<= 1
			}
		}
	}

	return crc
}

// withoutVideoPackets は、data から、映像の n 番目 (0 から数える) のパケットを抜いた TS を返す。
func withoutVideoPackets(t *testing.T, data []byte, ns ...int) []byte {
	t.Helper()

	drop := map[int]bool{}
	for _, n := range ns {
		drop[n] = true
	}
	out := make([]byte, 0, len(data))
	video := 0
	for offset := 0; offset+ts.PacketSize <= len(data); offset += ts.PacketSize {
		packet := data[offset : offset+ts.PacketSize]
		if pid := uint16(packet[1]&0x1F)<<8 | uint16(packet[2]); pid == videoPID {
			video++
			if drop[video-1] {
				continue
			}
		}
		out = append(out, packet...)
	}
	require.Less(t, len(out), len(data), "some packets must be dropped")

	return out
}

// withFlaggedVideoPackets は、data の映像の n 番目 (0 から数える) のパケットに、flag でマークを付けた TS を返す。
func withFlaggedVideoPackets(t *testing.T, data []byte, flag func(packet []byte), ns ...int) []byte {
	t.Helper()

	out := bytes.Clone(data)
	targets := map[int]bool{}
	for _, n := range ns {
		targets[n] = true
	}
	video, flagged := 0, 0
	for offset := 0; offset+ts.PacketSize <= len(out); offset += ts.PacketSize {
		packet := out[offset : offset+ts.PacketSize]
		if pid := uint16(packet[1]&0x1F)<<8 | uint16(packet[2]); pid == videoPID {
			if targets[video] {
				flag(packet)
				flagged++
			}
			video++
		}
	}
	require.Len(t, ns, flagged, "every packet must be flagged")

	return out
}

// transportError は、パケットの transport_error_indicator を立てる。
func transportError(packet []byte) { packet[1] |= 0x80 }

// scrambled は、パケットの transport_scrambling_control を 0 以外にする。
func scrambled(packet []byte) { packet[3] |= 0x80 }

// TestAnalyzeWorker は、インポートした録画のセグメントを読み直し、生成ファイルのディレクトリにインデックスを作り、
// ドロップ、エラー、スクランブルを数え直して状態を決め直すことを確認する (設計書 6.1)。
// 何度実行しても、インデックスの行は増えない。
func TestAnalyzeWorker(t *testing.T) {
	t.Parallel()

	type stats struct {
		State       string
		Drops       int64
		JudgedDrops int64
		Errors      int64
		Scrambled   int64
	}
	tests := []struct {
		name  string
		state string
		data  func(t *testing.T) [][]byte
		want  stats
	}{
		{
			name: "ドロップがなければ、EPGStation の集計を 0 にし、完了にする", state: completedWithErrors,
			data: singleTestTS,
			want: stats{State: completed, Drops: 0, JudgedDrops: 0, Errors: 0, Scrambled: 0},
		},
		{
			name: "映像のパケットが抜けていれば、ドロップを数え、「ドロップあり」にする", state: completed,
			data: func(t *testing.T) [][]byte {
				t.Helper()

				return [][]byte{withoutVideoPackets(t, loadTestTS(t), 100, 300)}
			},
			want: stats{State: completedWithErrors, Drops: 2, JudgedDrops: 2, Errors: 0, Scrambled: 0},
		},
		{
			name: "エラーとスクランブルを数えるが、ドロップがなければ完了にする", state: completedWithErrors,
			data: func(t *testing.T) [][]byte {
				t.Helper()

				data := withFlaggedVideoPackets(t, loadTestTS(t), transportError, 50)

				return [][]byte{withFlaggedVideoPackets(t, data, scrambled, 200, 400)}
			},
			want: stats{State: completed, Drops: 0, JudgedDrops: 0, Errors: 1, Scrambled: 2},
		},
		{
			name: "セグメントが 2 つあれば、それぞれに索引を作り、集計を合わせる", state: completed,
			data: func(t *testing.T) [][]byte {
				t.Helper()

				return [][]byte{withoutVideoPackets(t, loadTestTS(t), 100), withoutVideoPackets(t, loadTestTS(t), 200, 400)}
			},
			want: stats{State: completedWithErrors, Drops: 3, JudgedDrops: 3, Errors: 0, Scrambled: 0},
		},
		{
			// BS4K の録画は、番組の境目で字幕の PID だけにドロップが出る。映像と音声は欠けていないので、完了にする (設計書 5.5)。
			name: "字幕の PID だけのドロップは、判定対象にせず、完了にする", state: completedWithErrors,
			data: func(t *testing.T) [][]byte {
				t.Helper()

				return [][]byte{withCaptionDrop(t, loadTestTS(t))}
			},
			want: stats{State: completed, Drops: 1, JudgedDrops: 0, Errors: 0, Scrambled: 0},
		},
		{
			name: "途中で失敗した録画は、状態を変えない", state: "partial",
			data: singleTestTS,
			want: stats{State: "partial", Drops: 0, JudgedDrops: 0, Errors: 0, Scrambled: 0},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			segments := tt.data(t)
			recordingID := f.recording(t, tt.state, segments...)
			for range 2 {
				require.NoError(t, f.analyze(t, recordingID))
			}

			var got stats
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT state, drops, judged_drops, errors, scrambled FROM recordings WHERE id = $1", recordingID).
				Scan(&got.State, &got.Drops, &got.JudgedDrops, &got.Errors, &got.Scrambled))
			assert.Equal(t, tt.want, got)

			// インデックスは、録画中に作るものと同じく、I フレームの位置と PTS を並べる。DB には記録せず、データディレクトリに置く。
			for i := range segments {
				name := segmentNames()[i]
				index, err := os.ReadFile(filepath.Join(f.dataRoot, kago.IndexLocation(f.segmentID(t, recordingID, name)).Path))
				require.NoError(t, err)
				entries, err := ts.ReadIndex(bytes.NewReader(index))
				require.NoError(t, err)
				pts := make([]int64, 0, len(entries))
				for _, entry := range entries {
					assert.Zero(t, entry.Offset%ts.PacketSize, "the offset must point at a packet")
					pts = append(pts, entry.PTS)
				}
				assert.Equal(t, wantIFramePTS(), pts, name)
			}

			// 代表画像とプレビュー画像を作るジョブを、重いジョブのキューに 1 つだけ投入する。
			// インポートした録画の解析なので、画像も同じく優先度を下げる (#551)。
			rows, err := f.pool.Query(t.Context(),
				"SELECT queue || ' ' || priority || ' ' || (args->>'recordingId') FROM river_job WHERE kind = 'thumbnail_generate'")
			require.NoError(t, err)
			queued, err := pgx.CollectRows(rows, pgx.RowTo[string])
			require.NoError(t, err)
			assert.Equal(t, []string{jobs.QueueMedia + " 4 " + recordingID.String()}, queued)
		})
	}
}

// TestAnalyzeWorkerExcludesHandoverOverlap は、引き継ぎで重ねて録ったセグメントでは、重なった区間のドロップを、
// 後のセグメントだけで数えることを確認する (#525)。前のセグメントは test.ts の全体、後のセグメントは 6 つ目の I フレーム
// (映像の 2168 番目のパケット、PTS 354228) からで、前のセグメントの重なった区間のドロップは、後のセグメントでも録っている。
func TestAnalyzeWorkerExcludesHandoverOverlap(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// handover は、後のセグメントを、前のセグメントを書いている間に始めたかどうか。
		handover  bool
		wantDrops int64
	}{
		// 前のセグメントの 100 番目 (重なりの前) と、後のセグメントの 300 番目のドロップだけを数える。
		{name: "引き継ぎで重なった区間は、前のセグメントでは数えない", handover: true, wantDrops: 2},
		// インポートした録画のように、どのセグメントも同じ時刻に始まったなら、重なりとはせず、すべて数える。
		{name: "同じ時刻に始まったセグメントは、重なりとしない", handover: false, wantDrops: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			data := loadTestTS(t)
			const successorOffset = 468308
			earlier := withoutVideoPackets(t, data, 100, 3000)
			later := withoutVideoPackets(t, data[successorOffset:], 300)
			recordingID := f.recording(t, completed, earlier, later)
			if tt.handover {
				_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET started_at = started_at + interval '1 minute' WHERE recording_id = $1 AND path = $2",
					recordingID, segmentNames()[1])
				require.NoError(t, err)
			}
			require.NoError(t, f.analyze(t, recordingID))

			var drops int64
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT drops FROM recordings WHERE id = $1", recordingID).Scan(&drops))
			assert.Equal(t, tt.wantDrops, drops)
			// PID ごとの内訳も、重なった区間を除いて記録し直す。ドロップは映像の PID のものだけになる (#473)。
			var pidDrops int64
			var kinds []string
			require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT coalesce(sum((e->>'drops')::bigint), 0),
				coalesce(array_agg(DISTINCT e->>'kind') FILTER (WHERE (e->>'drops')::bigint > 0), '{}')
				FROM recording_files f, jsonb_array_elements(f.pid_stats) e WHERE f.recording_id = $1`, recordingID).Scan(&pidDrops, &kinds))
			assert.Equal(t, tt.wantDrops, pidDrops)
			assert.Equal(t, []string{ts.PIDKindVideo}, kinds)
		})
	}
}

// TestAnalyzeWorkerExcludesLongHandoverOverlap は、長く録ってから引き継いだ録画でも、重なりより前のドロップを前のセグメントで数え、
// 「ドロップあり」のままにすることを確認する。引き継ぎが PTS の半周 (約 13 時間 15 分) より後でも変わらない。
func TestAnalyzeWorkerExcludesLongHandoverOverlap(t *testing.T) {
	t.Parallel()

	const (
		hour     = int64(3600 * ts.PTSClock)
		halfWrap = int64(1) << 32
		firstPTS = 1000
	)
	tests := []struct {
		name string
		// handover は、前のセグメントの最初の I フレームから、後のセグメントの最初の I フレームまでのティックの数。
		handover int64
	}{
		{name: "12 時間", handover: 12 * hour},
		{name: "ちょうど半周", handover: halfWrap},
		{name: "半周を 1 ティック超える", handover: halfWrap + 1},
		{name: "20 時間", handover: 20 * hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			// PAT や PMT は test.ts のものを使い、映像だけを、離れた I フレームに置き換える。
			tables := []byte{}
			for packet := range slices.Chunk(loadTestTS(t), ts.PacketSize) {
				if int(packet[1]&0x1F)<<8|int(packet[2]) != videoPID {
					tables = append(tables, packet...)
				}
			}
			earlier := slices.Clone(tables)
			var cc byte
			for at := int64(0); at < tt.handover; at += hour {
				earlier = append(earlier, iframePacket(cc, firstPTS+at)...)
				// 次の I フレームの前で 1 パケット落とす。重なりの前のドロップは最初の 1 つだけにする。
				if cc++; at == 0 {
					cc++
				}
			}
			earlier = append(earlier, iframePacket(cc, firstPTS+tt.handover)...)
			// 重なった区間のドロップは数えない。
			earlier = append(earlier, iframePacket(cc+2, firstPTS+tt.handover+ts.PTSClock)...)
			later := slices.Concat(tables, iframePacket(0, firstPTS+tt.handover), iframePacket(1, firstPTS+tt.handover+ts.PTSClock))
			recordingID := f.recording(t, completedWithErrors, earlier, later)
			_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET started_at = started_at + interval '1 minute' WHERE recording_id = $1 AND path = $2",
				recordingID, segmentNames()[1])
			require.NoError(t, err)
			require.NoError(t, f.analyze(t, recordingID))

			var drops int64
			var state string
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT drops, state FROM recordings WHERE id = $1", recordingID).Scan(&drops, &state))
			assert.Equal(t, int64(1), drops)
			assert.Equal(t, completedWithErrors, state)
		})
	}
}

// iframePacket は、continuity_counter が cc で、PTS が pts の MPEG-2 の I フレームが始まる、映像の PID のパケットを作る。
func iframePacket(cc byte, pts int64) []byte {
	packet := bytes.Repeat([]byte{0xFF}, ts.PacketSize)
	copy(packet, []byte{
		0x47, 0x40 | videoPID>>8, videoPID & 0xFF, 0x10 | cc&0x0F,
		0x00, 0x00, 0x01, 0xE0, 0x00, 0x00, 0x80, 0x80, 0x05,
		0x21 | byte(pts>>30&0x07)<<1, byte(pts >> 22 & 0xFF), byte(pts>>15&0x7F)<<1 | 1, byte(pts >> 7 & 0xFF), byte(pts&0x7F)<<1 | 1,
		0x00, 0x00, 0x01, 0x00, 0x00, 1 << 3,
	})

	return packet
}

// TestAnalyzeWorkerWaitsForJoin は、同じ録画のセグメントをほかでつないでいる間は、読まずに後でやり直すことを確認する (#476)。
func TestAnalyzeWorkerWaitsForJoin(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, completedWithErrors, singleTestTS(t)...)
	// セグメントをつなぐジョブが、録画のロックを持っている。
	conn, err := f.pool.Acquire(t.Context())
	require.NoError(t, err)
	defer conn.Release()
	locked, err := sqlc.New(conn).TryLockRecordingJoin(t.Context(), recordingID.String())
	require.NoError(t, err)
	require.True(t, locked)

	var snooze *river.JobSnoozeError
	require.ErrorAs(t, f.analyze(t, recordingID), &snooze)
	var drops int64
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT drops FROM recordings WHERE id = $1", recordingID).Scan(&drops))
	assert.Equal(t, int64(2), drops, "the stats stay as imported")

	// つなぎ終えたら、解析できる。
	_, err = sqlc.New(conn).UnlockRecordingJoin(t.Context(), recordingID.String())
	require.NoError(t, err)
	require.NoError(t, f.analyze(t, recordingID))
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT drops FROM recordings WHERE id = $1", recordingID).Scan(&drops))
	assert.Zero(t, drops)
}

// TestAnalyzeWorkerWaitsForFinalize は、セグメントをつないだ後、つないだファイルに置き換え終えるまでは、
// つなぐ前の最初のセグメントを読まずに後でやり直すことを確認する (#2319)。
func TestAnalyzeWorkerWaitsForFinalize(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, completedWithErrors, singleTestTS(t)...)
	// つないだファイルに置き換えるジョブが、まだ残っている。
	var inserted []*rivertype.JobInsertResult
	require.NoError(t, pgx.BeginFunc(t.Context(), f.pool, func(tx pgx.Tx) error {
		var err error
		inserted, err = f.inserter.InsertManyTx(t.Context(), tx, []river.InsertManyParams{{
			Args:       segjoin.FinalizeArgs{RecordingID: recordingID, FileID: f.segmentID(t, recordingID, segmentName), PoolID: poolID, Path: segmentName, Removed: []segjoin.File{}},
			InsertOpts: nil,
		}})

		return err
	}))
	require.Len(t, inserted, 1)

	var snooze *river.JobSnoozeError
	require.ErrorAs(t, f.analyze(t, recordingID), &snooze)
	assert.Equal(t, time.Minute, snooze.Duration, "the replacement finishes soon, so it retries shortly")
	var drops int64
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT drops FROM recordings WHERE id = $1", recordingID).Scan(&drops))
	assert.Equal(t, int64(2), drops, "the stats stay as imported")
	assert.NoFileExists(t, filepath.Join(f.dataRoot, kago.IndexLocation(f.segmentID(t, recordingID, segmentName)).Path), "the index is not written from the segment before the join")

	// 置き換え終えたら、解析できる。
	_, err := f.pool.Exec(t.Context(), "UPDATE river_job SET state = 'completed', finalized_at = now() WHERE id = $1", inserted[0].Job.ID)
	require.NoError(t, err)
	require.NoError(t, f.analyze(t, recordingID))
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT drops FROM recordings WHERE id = $1", recordingID).Scan(&drops))
	assert.Zero(t, drops)
}

// TestAnalyzeWorkerCancels は、録画が消されたか、録画中か、読めるセグメントがなければ、送り直さずに取りやめることを確認する。
func TestAnalyzeWorkerCancels(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		state   string
		prepare func(t *testing.T, f *fixture, recordingID uuid.UUID) uuid.UUID
		wantErr string
	}{
		{
			name: "録画が消された", state: completed,
			prepare: func(*testing.T, *fixture, uuid.UUID) uuid.UUID { return id.New() },
			wantErr: "the recording no longer exists",
		},
		{
			name: "録画中", state: "recording",
			prepare: func(_ *testing.T, _ *fixture, recordingID uuid.UUID) uuid.UUID { return recordingID },
			wantErr: "the recording is still being recorded",
		},
		{
			name: "プールがこのインスタンスにマウントされていない", state: completed,
			prepare: func(t *testing.T, f *fixture, recordingID uuid.UUID) uuid.UUID {
				t.Helper()

				f.store = kago.New(map[string]string{"sub": f.dir}, nil).WithDataDir(f.dataRoot)

				return recordingID
			},
			wantErr: "the recording has no segment on the mounted pools",
		},
		{
			name: "一部のセグメントのプールがこのインスタンスにマウントされていない", state: completed,
			prepare: func(t *testing.T, f *fixture, recordingID uuid.UUID) uuid.UUID {
				t.Helper()

				_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
					VALUES ($1, $2, 'segment', 'sub', 'b.m2ts', 1, $3, $3, $3)`, id.New(), recordingID, f.clock.Now())
				require.NoError(t, err)

				return recordingID
			},
			wantErr: "some segments of the recording are on pools that are not mounted: 1 of 2 segments",
		},
		{
			name: "TS のセグメントがない", state: completed,
			prepare: func(t *testing.T, f *fixture, recordingID uuid.UUID) uuid.UUID {
				t.Helper()

				_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET kind = 'other' WHERE recording_id = $1", recordingID)
				require.NoError(t, err)

				return recordingID
			},
			wantErr: "the recording has no segment on the mounted pools",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			target := tt.prepare(t, f, f.recording(t, tt.state, loadTestTS(t)))
			err := f.analyze(t, target)
			var cancel *rivertype.JobCancelError
			require.ErrorAs(t, err, &cancel)
			require.ErrorContains(t, err, tt.wantErr)
			var queued int
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM river_job").Scan(&queued))
			assert.Zero(t, queued)
		})
	}
}

// TestAnalyzeWorkerStopsWhenCancelled は、nekonote を止めたら、インポートした集計を残したまま何も記録せず、送り直しに任せることを確認する。
func TestAnalyzeWorkerStopsWhenCancelled(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, completedWithErrors, loadTestTS(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	worker := f.worker()
	err := worker.Work(ctx, &river.Job[analysis.AnalyzeArgs]{JobRow: new(rivertype.JobRow), Args: analysis.AnalyzeArgs{RecordingID: recordingID}})
	require.ErrorIs(t, err, context.Canceled)
	var cancelErr *rivertype.JobCancelError
	assert.NotErrorAs(t, err, &cancelErr, "the job is retried")

	var drops int64
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT drops FROM recordings WHERE id = $1", recordingID).Scan(&drops))
	assert.Equal(t, int64(2), drops, "the imported stats are kept")
	// 書きかけのインデックスは残さない。
	var segmentID uuid.UUID
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT id FROM recording_files WHERE recording_id = $1", recordingID).Scan(&segmentID))
	assert.NoFileExists(t, filepath.Join(f.dataRoot, kago.IndexLocation(segmentID).Path))
	assert.NoFileExists(t, filepath.Join(f.dataRoot, kago.IndexLocation(segmentID).Path+".tmp"))
}

// TestAnalyzeWorkerQueuesThumbnailAtJobPriority は、解析の後に作る画像を、解析のジョブと同じ優先度で投入することを確認する。
// 頼まれてやり直す録画と、セグメントをつないだ録画の画像は、インポートした録画の画像の後ろで待たせない。
func TestAnalyzeWorkerQueuesThumbnailAtJobPriority(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		priority int
	}{
		{name: "インポートした録画", priority: jobs.PriorityImported},
		{name: "頼まれてやり直す録画と、セグメントをつないだ録画", priority: jobs.PriorityDefault},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.recording(t, completed, singleTestTS(t)...)
			require.NoError(t, f.analyzeWithPriority(t, recordingID, tt.priority))

			var priority int
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT priority FROM river_job WHERE kind = 'thumbnail_generate'").Scan(&priority))
			assert.Equal(t, tt.priority, priority)
		})
	}
}

// TestAnalyzeWorkerJudgesScramble は、解析し直した内訳で、スクランブルされたまま録れたかを決め直すことを確認する (#1517)。
// 録画を終えたときに通知したので、解析し直しても通知は送らない。
func TestAnalyzeWorkerJudgesScramble(t *testing.T) {
	t.Parallel()

	// 判定に要る ES のパケットの数に届くよう、繰り返す。
	repeated := bytes.Repeat(loadTestTS(t), 8)
	tests := []struct {
		name        string
		data        []byte
		wantWarning bool
		wantRatio   float64
	}{
		{name: "decrypted", data: repeated, wantWarning: false, wantRatio: 0},
		{name: "still scrambled", data: faketuner.Scramble(repeated, videoPID, 0x0112), wantWarning: true, wantRatio: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.recording(t, "completed", tt.data)
			require.NoError(t, f.analyze(t, recordingID))

			var warning bool
			var ratio *float64
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT scramble_warning, scrambled_ratio FROM recordings WHERE id = $1", recordingID).
				Scan(&warning, &ratio))
			assert.Equal(t, tt.wantWarning, warning)
			require.NotNil(t, ratio)
			assert.InDelta(t, tt.wantRatio, *ratio, 1e-9)
			var events int
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM notification_events").Scan(&events))
			assert.Zero(t, events)
		})
	}
}

// TestAnalyzeWorkerResyncsHistory は、解析し直してスクランブルの警告が変わったら、録画履歴を合わせて直すことを確認する (設計書 4.4、#1517)。
// 警告が変わらなければ、インポートした録画のように終えたときに記録しなかった録画を、解析だけで記録し始めない。
func TestAnalyzeWorkerResyncsHistory(t *testing.T) {
	t.Parallel()

	clean := continuousRepeat(loadTestTS(t), 8)
	tests := []struct {
		name string
		data []byte
		// warned は、解析し直す前の警告のマーク。linked は、解析し直す前に、この録画から記録した録画履歴があるか。
		warned, linked bool
		// wantLinked は、解析し直した後の、この録画から記録した録画履歴の数。
		wantLinked int
	}{
		{name: "a warning appears", data: faketuner.Scramble(clean, videoPID, 0x0112), warned: false, linked: true, wantLinked: 0},
		{name: "the warning goes away", data: clean, warned: true, linked: false, wantLinked: 1},
		{name: "no warning before or after", data: clean, warned: false, linked: false, wantLinked: 0},
		{name: "still warned", data: faketuner.Scramble(clean, videoPID, 0x0112), warned: true, linked: false, wantLinked: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.recording(t, "completed", tt.data)
			ctx := t.Context()
			_, err := f.pool.Exec(ctx, "UPDATE recordings SET scramble_warning = $1 WHERE id = $2", tt.warned, recordingID)
			require.NoError(t, err)
			// EPGStation からインポートした履歴のように、録画と結びつかない履歴は、警告で消さない。
			_, err = f.pool.Exec(ctx, `INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at)
				VALUES ($1, $2, '録画', '録画', $3, $3, $3)`, id.New(), serviceID, f.clock.Now())
			require.NoError(t, err)
			if tt.linked {
				_, err = f.pool.Exec(ctx, `INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at, recording_id)
					VALUES ($1, $2, '録画', '録画', $3, $3, $3, $4)`, id.New(), serviceID, f.clock.Now(), recordingID)
				require.NoError(t, err)
			}
			require.NoError(t, f.analyze(t, recordingID))

			var linked, unlinked int
			require.NoError(t, f.pool.QueryRow(ctx, "SELECT count(*) FILTER (WHERE recording_id = $1), count(*) FILTER (WHERE recording_id IS NULL) FROM recording_history",
				recordingID).Scan(&linked, &unlinked))
			assert.Equal(t, tt.wantLinked, linked)
			assert.Equal(t, 1, unlinked)
		})
	}
}

// continuousRepeat は、TS data を n 回つなぎ、continuity_counter を PID ごとに通し番号に振り直す。つなぎ目でドロップを数えないようにする。
func continuousRepeat(data []byte, n int) []byte {
	repeated := bytes.Repeat(data, n)
	counters := map[uint16]byte{}
	for offset := 0; offset+188 <= len(repeated); offset += 188 {
		packet := repeated[offset : offset+188]
		if packet[3]&0x10 == 0 {
			continue
		}
		pid := uint16(packet[1]&0x1F)<<8 | uint16(packet[2])
		packet[3] = packet[3]&0xF0 | counters[pid]&0x0F
		counters[pid]++
	}

	return repeated
}

// TestAnalyzeWorkerRegeneratesImagesOnlyWhenNeeded は、解析し直した後、インデックスが前と変わったときか、
// 画像がデータディレクトリにないときだけ、画像を作るジョブを投入することを確認する (#2012)。
func TestAnalyzeWorkerRegeneratesImagesOnlyWhenNeeded(t *testing.T) {
	t.Parallel()

	allImages := []string{thumbnail.ThumbnailFileName, thumbnail.PreviewFileName, thumbnail.ManifestFileName}
	tests := []struct {
		name string
		// preview は、プレビュー画像を作る設定かどうか。
		preview bool
		// images は、解析し直す前に、データディレクトリに置く画像。
		images []string
		// staleIndex なら、解析し直す前に、インデックスを前のバージョンの内容 (違うインデックス) に置き換える。
		staleIndex bool
		want       int
	}{
		{name: "索引が変わらず、画像がそろっていれば、作り直さない", preview: true, images: allImages, staleIndex: false, want: 0},
		{name: "索引が変わったら、画像がそろっていても作り直す", preview: true, images: allImages, staleIndex: true, want: 1},
		{
			name: "代表画像がなければ作る", preview: true, images: []string{thumbnail.PreviewFileName, thumbnail.ManifestFileName},
			staleIndex: false, want: 1,
		},
		{
			name: "プレビュー画像を作る設定で、プレビュー画像の説明がなければ作る", preview: true,
			images: []string{thumbnail.ThumbnailFileName, thumbnail.PreviewFileName}, staleIndex: false, want: 1,
		},
		{
			name: "プレビュー画像を作らない設定なら、プレビュー画像がなくても作り直さない", preview: false,
			images: []string{thumbnail.ThumbnailFileName}, staleIndex: false, want: 0,
		},
		{name: "プレビュー画像を作らない設定でも、代表画像がなければ作る", preview: false, images: []string{}, staleIndex: false, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.preview = tt.preview
			recordingID, segmentID := f.analyzedRecording(t)
			if tt.staleIndex {
				f.writeStaleIndex(t, segmentID)
			}
			f.writeImages(t, segmentID, tt.images...)
			require.NoError(t, f.analyze(t, recordingID))

			assert.Equal(t, tt.want, f.thumbnailJobs(t))
		})
	}
}

// TestAnalyzeWorkerRegeneratesImagesAfterRetry は、インデックスを置き換えた後に解析が失敗しても、やり直したときに画像を作ることを確認する (#2012)。
// 置き換えたインデックスは前のインデックスと同じ内容になるので、内容を比較するだけでは、画像が古いことを見落とす。
func TestAnalyzeWorkerRegeneratesImagesAfterRetry(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, segmentID := f.analyzedRecording(t)
	f.writeStaleIndex(t, segmentID)
	f.writeImages(t, segmentID, thumbnail.ThumbnailFileName, thumbnail.PreviewFileName, thumbnail.ManifestFileName)

	failing := analysis.NewAnalyzeWorker(f.pool, f.store, f.clock, failingInserter{}, func(context.Context) (bool, error) { return true, nil }, f.finalizing)
	job := &river.Job[analysis.AnalyzeArgs]{JobRow: &rivertype.JobRow{Priority: jobs.PriorityImported}, Args: analysis.AnalyzeArgs{RecordingID: recordingID}}
	require.ErrorIs(t, failing.Work(t.Context(), job), errInsert)
	require.Zero(t, f.thumbnailJobs(t))

	require.NoError(t, f.analyze(t, recordingID))
	assert.Equal(t, 1, f.thumbnailJobs(t))
}

// errInsert は、failingInserter が返すエラー。
var errInsert = errors.New("insert failed")

// failingInserter は、ジョブを投入しようとすると失敗する Inserter。
type failingInserter struct{}

var _ analysis.Inserter = failingInserter{}

func (failingInserter) InsertManyTx(context.Context, pgx.Tx, []river.InsertManyParams) ([]*rivertype.JobInsertResult, error) {
	return nil, errInsert
}

// analyzedRecording は、テスト用の TS を 1 度解析した録画を作り、録画とセグメントのファイルの ID を返す。
// 最初の解析は、インデックスがないので画像を作るジョブを入れる。そのジョブは消しておく。
func (f *fixture) analyzedRecording(t *testing.T) (uuid.UUID, uuid.UUID) {
	t.Helper()

	recordingID := f.recording(t, completed, singleTestTS(t)...)
	require.NoError(t, f.analyze(t, recordingID))
	require.Equal(t, 1, f.thumbnailJobs(t))
	_, err := f.pool.Exec(t.Context(), "DELETE FROM river_job WHERE kind = 'thumbnail_generate'")
	require.NoError(t, err)

	return recordingID, f.segmentID(t, recordingID, segmentName)
}

// writeStaleIndex は、セグメント segmentID のインデックスを、前のバージョンの内容 (違うインデックス) に置き換え、日時を 1 時間前にする。
func (f *fixture) writeStaleIndex(t *testing.T, segmentID uuid.UUID) {
	t.Helper()

	path := filepath.Join(f.dataRoot, kago.IndexLocation(segmentID).Path)
	require.NoError(t, os.WriteFile(path, []byte("stale"), 0o600))
	past := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(path, past, past))
}

// writeImages は、セグメント segmentID のデータディレクトリに、画像 names を置く。画像はインデックスより後に作ったものとする。
func (f *fixture) writeImages(t *testing.T, segmentID uuid.UUID, names ...string) {
	t.Helper()

	for _, name := range names {
		require.NoError(t, os.WriteFile(filepath.Join(f.dataRoot, kago.DataLocation(segmentID, name).Path), []byte("image"), 0o600))
	}
}

// thumbnailJobs は、投入された、画像を作るジョブの数を返す。
func (f *fixture) thumbnailJobs(t *testing.T) int {
	t.Helper()

	var n int
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM river_job WHERE kind = 'thumbnail_generate'").Scan(&n))

	return n
}

// totPID は、TDT と TOT の PID。
const totPID = 0x14

// withoutTOT は、data から、TDT と TOT のパケットを抜いた TS を返す。
func withoutTOT(t *testing.T, data []byte) []byte {
	t.Helper()

	out := make([]byte, 0, len(data))
	removed := 0
	for offset := 0; offset+ts.PacketSize <= len(data); offset += ts.PacketSize {
		packet := data[offset : offset+ts.PacketSize]
		if pid := uint16(packet[1]&0x1F)<<8 | uint16(packet[2]); pid == totPID {
			removed++

			continue
		}
		out = append(out, packet...)
	}
	require.Positive(t, removed)

	return out
}

// TestAnalyzeWorkerRecordsImportedGaps は、EPGStation からインポートした録画の解析で、ファイルの中の時刻 (TOT) が
// 録った範囲の端に届いていなければ、その間を途切れた区間に記録し、途切れありの録画にすることを確認する (#2680)。
// テスト用の TS の TOT は、2026-01-01 00:00:00 JST だけ。
func TestAnalyzeWorkerRecordsImportedGaps(t *testing.T) {
	t.Parallel()

	tot := time.Date(2025, 12, 31, 15, 0, 0, 0, time.UTC)
	const partial = "partial"
	stale := `[{"from": "2025-12-31T15:10:00Z", "to": "2025-12-31T15:20:00Z"}]`
	tests := []struct {
		name string
		// imported は、EPGStation からインポートした録画かどうか。
		imported bool
		// from と until は、録った範囲。ゼロ値なら、fixture の範囲 (TOT と重ならない) のままにする。
		from, until time.Time
		// state と gaps は、解析の前の状態と区間。
		state, gaps string
		// data は、セグメントの内容。nil なら、テスト用の TS の 1 本にする。
		data      func(t *testing.T) [][]byte
		wantState string
		wantGaps  string
	}{
		{
			name: "TOT が範囲の始まりより遅ければ、冒頭を途切れた区間にする", imported: true,
			from: tot.Add(-5 * time.Minute), until: tot.Add(5 * time.Second), state: completed, gaps: "[]",
			wantState: partial, wantGaps: `[{"from": "2025-12-31T14:55:00Z", "to": "2025-12-31T15:00:00Z"}]`,
		},
		{
			name: "TOT が範囲の終わりより早ければ、末尾を途切れた区間にする", imported: true,
			from: tot.Add(-5 * time.Second), until: tot.Add(25 * time.Minute), state: completedWithErrors, gaps: "[]",
			wantState: partial, wantGaps: `[{"from": "2025-12-31T15:00:00Z", "to": "2025-12-31T15:25:00Z"}]`,
		},
		{
			name: "両方の端に届いていなければ、冒頭と末尾を途切れた区間にする", imported: true,
			from: tot.Add(-time.Minute), until: tot.Add(time.Minute), state: completed, gaps: "[]",
			wantState: partial,
			wantGaps: `[{"from": "2025-12-31T14:59:00Z", "to": "2025-12-31T15:00:00Z"},
				{"from": "2025-12-31T15:00:00Z", "to": "2025-12-31T15:01:00Z"}]`,
		},
		{
			name: "端からのずれが 10 秒までなら、区間を空にし、完了に戻す", imported: true,
			from: tot.Add(-10 * time.Second), until: tot.Add(10 * time.Second), state: partial, gaps: stale,
			wantState: completed, wantGaps: "[]",
		},
		{
			name: "区間が空になった録画に、判定対象のドロップがあれば、「ドロップあり」に戻す", imported: true,
			from: tot.Add(-10 * time.Second), until: tot.Add(10 * time.Second), state: partial, gaps: stale,
			data: func(t *testing.T) [][]byte {
				t.Helper()

				return [][]byte{withoutVideoPackets(t, loadTestTS(t), 100, 300)}
			},
			wantState: completedWithErrors, wantGaps: "[]",
		},
		{
			name: "TOT を読めなければ、区間を書き換えない", imported: true,
			from: tot.Add(-5 * time.Minute), until: tot.Add(25 * time.Minute), state: partial, gaps: stale,
			data: func(t *testing.T) [][]byte {
				t.Helper()

				return [][]byte{withoutTOT(t, loadTestTS(t))}
			},
			wantState: partial, wantGaps: stale,
		},
		{
			name: "セグメントが 2 つあれば、区間を書き換えない", imported: true,
			from: tot.Add(-5 * time.Minute), until: tot.Add(25 * time.Minute), state: partial, gaps: stale,
			data: func(t *testing.T) [][]byte {
				t.Helper()

				return [][]byte{loadTestTS(t), loadTestTS(t)}
			},
			wantState: partial, wantGaps: stale,
		},
		{
			name: "TOT が範囲と重ならなければ、区間を書き換えない", imported: true,
			state: partial, gaps: stale, wantState: partial, wantGaps: stale,
		},
		{
			name: "Kotatsu が録った録画の区間は、書き換えない", imported: false,
			from: tot.Add(-5 * time.Minute), until: tot.Add(25 * time.Minute), state: partial, gaps: stale,
			wantState: partial, wantGaps: stale,
		},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			segments := singleTestTS(t)
			if tt.data != nil {
				segments = tt.data(t)
			}
			recordingID := f.recording(t, tt.state, segments...)
			_, err := f.pool.Exec(t.Context(), "UPDATE recordings SET gaps = $2 WHERE id = $1", recordingID, tt.gaps)
			require.NoError(t, err)
			if !tt.from.IsZero() {
				_, err := f.pool.Exec(t.Context(), "UPDATE recordings SET recorded_from = $2, recorded_until = $3 WHERE id = $1",
					recordingID, tt.from, tt.until)
				require.NoError(t, err)
			}
			if tt.imported {
				_, err := f.pool.Exec(t.Context(), `INSERT INTO import_sources (source, kind, source_id, target_id, created_at)
					VALUES ('epgstation', 'recorded', $1, $2, $3)`, i+1, recordingID, f.clock.Now())
				require.NoError(t, err)
			}

			// 2 回流しても、同じ結果になる。
			for range 2 {
				require.NoError(t, f.analyze(t, recordingID))

				var state, gaps string
				require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT state, gaps::text FROM recordings WHERE id = $1", recordingID).Scan(&state, &gaps))
				assert.Equal(t, tt.wantState, state)
				assert.JSONEq(t, tt.wantGaps, gaps)
			}
		})
	}
}

// TestAnalyzeWorkerRecordsStreamStructure は、解析で、録画した TS のストリームの構成を記録することを確認する (#2790)。
func TestAnalyzeWorkerRecordsStreamStructure(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, completed, singleTestTS(t)...)
	require.NoError(t, f.analyze(t, recordingID))

	var structure ts.StreamStructure
	var encoded []byte
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT stream_structure FROM recordings WHERE id = $1", recordingID).Scan(&encoded))
	require.NoError(t, json.Unmarshal(encoded, &structure))
	// test.ts の PMT は、映像 (0x0111、MPEG-2) と音声 (0x0112、AAC) を載せ、PCR を映像の PID で送る。
	assert.Equal(t, []*ts.StructureProgram{{
		Number: 0x0400, PMTPID: 0x01F0, PCRPID: 0x0111, CAs: []ts.StructureCA{},
		Streams: []*ts.StructureStream{{PID: 0x0111, StreamType: 0x02, ComponentTag: nil}, {PID: 0x0112, StreamType: 0x0F, ComponentTag: nil}},
	}}, structure.Programs)
}
