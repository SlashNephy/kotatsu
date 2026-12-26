package ts_test

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

const (
	// videoPID と audioPID は、testdata/ts/test.ts の映像と音声の PID。scripts/generate-test-ts.sh で作るときに指定している。
	videoPID = 0x0111
	audioPID = 0x0112
)

// loadTestTS は、scripts/generate-test-ts.sh で作ったテスト用の TS (test.ts) を読む。
func loadTestTS(t *testing.T) []byte {
	t.Helper()

	return loadTestTSFile(t, "test.ts")
}

// loadTestTSFile は、scripts/generate-test-ts.sh で作ったテスト用の TS のうち、name のファイルを読む。
func loadTestTSFile(t *testing.T, name string) []byte {
	t.Helper()

	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "ts", name))
	require.NoError(t, err)
	require.Zero(t, len(b)%ts.PacketSize)

	return b
}

// packets は、TS をパケットに分ける。各パケットは複製なので、書き換えても元の TS は変わらない。
func packets(b []byte) [][]byte {
	out := [][]byte{}
	for offset := 0; offset < len(b); offset += ts.PacketSize {
		out = append(out, slices.Clone(b[offset:offset+ts.PacketSize]))
	}

	return out
}

func pidOf(p []byte) uint16 {
	return uint16(p[1]&0x1F)<<8 | uint16(p[2])
}

// nthOfPID は、pid の n 番目 (0 始まり) のパケットの、全体での位置を返す。
func nthOfPID(t *testing.T, pkts [][]byte, pid uint16, n int) int {
	t.Helper()

	count := 0
	for i, p := range pkts {
		if pidOf(p) == pid {
			if count == n {
				return i
			}
			count++
		}
	}
	require.FailNow(t, "packet not found", "PID 0x%04X has fewer than %d packets", pid, n+1)

	return -1
}

func join(pkts [][]byte) []byte {
	return slices.Concat(pkts...)
}

func statsOf(stats *ts.Stats, pid uint16) ts.PIDStats {
	for _, s := range stats.PIDs {
		if s.PID == pid {
			return *s
		}
	}

	return ts.PIDStats{PID: pid}
}

func TestAnalyzerMutations(t *testing.T) {
	t.Parallel()

	original := loadTestTS(t)

	tests := []struct {
		name string
		// mutate は、パケットの並びを書き換える。
		mutate        func(t *testing.T, pkts [][]byte) [][]byte
		wantVideo     ts.PIDStats
		wantAudioDrop int64
	}{
		{
			name:      "unmodified",
			mutate:    func(_ *testing.T, pkts [][]byte) [][]byte { return pkts },
			wantVideo: ts.PIDStats{Drops: 0, Errors: 0, Scrambled: 0},
		},
		{
			name: "one video packet dropped",
			mutate: func(t *testing.T, pkts [][]byte) [][]byte {
				t.Helper()

				i := nthOfPID(t, pkts, videoPID, 100)

				return slices.Delete(pkts, i, i+1)
			},
			wantVideo: ts.PIDStats{Drops: 1},
		},
		{
			name: "three separate video packets dropped",
			mutate: func(t *testing.T, pkts [][]byte) [][]byte {
				t.Helper()

				for _, n := range []int{300, 200, 100} {
					i := nthOfPID(t, pkts, videoPID, n)
					pkts = slices.Delete(pkts, i, i+1)
				}

				return pkts
			},
			wantVideo: ts.PIDStats{Drops: 3},
		},
		{
			name: "five consecutive video packets dropped count as one drop",
			mutate: func(t *testing.T, pkts [][]byte) [][]byte {
				t.Helper()

				for range 5 {
					i := nthOfPID(t, pkts, videoPID, 100)
					pkts = slices.Delete(pkts, i, i+1)
				}

				return pkts
			},
			wantVideo: ts.PIDStats{Drops: 1},
		},
		{
			name: "a packet dropped from both video and audio",
			mutate: func(t *testing.T, pkts [][]byte) [][]byte {
				t.Helper()

				i := nthOfPID(t, pkts, videoPID, 100)
				pkts = slices.Delete(pkts, i, i+1)
				j := nthOfPID(t, pkts, audioPID, 10)

				return slices.Delete(pkts, j, j+1)
			},
			wantVideo:     ts.PIDStats{Drops: 1},
			wantAudioDrop: 1,
		},
		{
			name: "a duplicated packet is not a drop",
			mutate: func(t *testing.T, pkts [][]byte) [][]byte {
				t.Helper()

				i := nthOfPID(t, pkts, videoPID, 100)

				return slices.Insert(pkts, i+1, slices.Clone(pkts[i]))
			},
			wantVideo: ts.PIDStats{Drops: 0},
		},
		{
			name: "a packet sent three times is a drop",
			mutate: func(t *testing.T, pkts [][]byte) [][]byte {
				t.Helper()

				i := nthOfPID(t, pkts, videoPID, 100)

				return slices.Insert(pkts, i+1, slices.Clone(pkts[i]), slices.Clone(pkts[i]))
			},
			wantVideo: ts.PIDStats{Drops: 1},
		},
		{
			name: "transport error",
			mutate: func(t *testing.T, pkts [][]byte) [][]byte {
				t.Helper()

				pkts[nthOfPID(t, pkts, videoPID, 100)][1] |= 0x80

				return pkts
			},
			wantVideo: ts.PIDStats{Errors: 1, Drops: 0},
		},
		{
			name: "scrambled",
			mutate: func(t *testing.T, pkts [][]byte) [][]byte {
				t.Helper()

				for _, n := range []int{100, 101} {
					pkts[nthOfPID(t, pkts, videoPID, n)][3] |= 0x80
				}

				return pkts
			},
			wantVideo: ts.PIDStats{Scrambled: 2, Drops: 0},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			input := join(tt.mutate(t, packets(original)))
			analyzer := ts.NewAnalyzer(nil)
			n, err := analyzer.Write(input)
			require.NoError(t, err)
			assert.Equal(t, len(input), n)

			stats := analyzer.Stats()
			assert.Equal(t, int64(len(input)), stats.Bytes)
			assert.Equal(t, int64(len(input)/ts.PacketSize), stats.Packets)
			assert.Zero(t, stats.SyncLosses)

			video := statsOf(stats, videoPID)
			assert.Equal(t, tt.wantVideo.Drops, video.Drops, "video drops")
			assert.Equal(t, tt.wantVideo.Errors, video.Errors, "video errors")
			assert.Equal(t, tt.wantVideo.Scrambled, video.Scrambled, "video scrambled")
			assert.Equal(t, tt.wantAudioDrop, statsOf(stats, audioPID).Drops, "audio drops")
			for _, s := range stats.PIDs {
				assert.NotEqual(t, uint16(ts.NullPID), s.PID, "null packets are not counted per PID")
				if s.PID != videoPID && s.PID != audioPID {
					assert.Zero(t, s.Drops, "PID 0x%04X", s.PID)
				}
			}
		})
	}
}

func TestAnalyzerChunkedWrites(t *testing.T) {
	t.Parallel()

	input := loadTestTS(t)
	whole := ts.NewAnalyzer(nil)
	_, err := whole.Write(input)
	require.NoError(t, err)
	want := whole.Stats()
	require.Positive(t, statsOf(want, videoPID).Packets)

	// パケットの大きさで割り切れない単位で、パケットを途中で区切って書く。
	for _, size := range []int{1, 100, 187, 189, 4096, 65_536} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			t.Parallel()

			analyzer := ts.NewAnalyzer(nil)
			for chunk := range slices.Chunk(input, size) {
				_, err := analyzer.Write(chunk)
				require.NoError(t, err)
			}
			assert.Equal(t, want, analyzer.Stats())
		})
	}
}

func TestAnalyzerResync(t *testing.T) {
	t.Parallel()

	pkts := packets(loadTestTS(t))

	tests := []struct {
		name    string
		garbage []byte
	}{
		{name: "garbage without a sync byte", garbage: []byte{0x00, 0x01, 0x02, 0x03, 0x04}},
		// ゴミの中の 0x47 を、パケットの先頭と取り違えない。
		{name: "garbage containing a sync byte", garbage: []byte{0x00, 0x47, 0x02, 0x47, 0x04}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			input := join(slices.Concat(pkts[:50], [][]byte{tt.garbage}, pkts[50:]))
			analyzer := ts.NewAnalyzer(nil)
			_, err := analyzer.Write(input)
			require.NoError(t, err)

			stats := analyzer.Stats()
			assert.Equal(t, int64(1), stats.SyncLosses)
			assert.Equal(t, int64(len(pkts)), stats.Packets)
			assert.Equal(t, int64(len(input)), stats.Bytes)
			for _, s := range stats.PIDs {
				assert.Zero(t, s.Drops, "PID 0x%04X", s.PID)
			}
		})
	}
}

// syntheticPID は、合成のパケットの PID。
const syntheticPID = 0x0100

// synthetic は、PID が syntheticPID で、ペイロードを持つ合成のパケットを作る。
func synthetic(cc byte, discontinuity bool) []byte {
	p := make([]byte, ts.PacketSize)
	p[0] = 0x47
	p[1] = syntheticPID >> 8
	p[2] = syntheticPID & 0xFF
	// アダプテーションフィールドとペイロードの両方を持つ。
	p[3] = 0x30 | cc&0x0F
	p[4] = 1
	if discontinuity {
		p[5] = 0x80
	}

	return p
}

func TestAnalyzerContinuityRules(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		sequence  [][]byte
		wantDrops int64
	}{
		{
			name:      "wraps from 15 to 0",
			sequence:  [][]byte{synthetic(14, false), synthetic(15, false), synthetic(0, false)},
			wantDrops: 0,
		},
		{
			name:      "discontinuity indicator",
			sequence:  [][]byte{synthetic(1, false), synthetic(9, true), synthetic(10, false)},
			wantDrops: 0,
		},
		{
			name:      "first packet of a PID is never a drop",
			sequence:  [][]byte{synthetic(7, false)},
			wantDrops: 0,
		},
		{
			name: "packets without payload do not advance the counter",
			sequence: func() [][]byte {
				adaptationOnly := synthetic(2, false)
				adaptationOnly[3] = 0x20 | 2

				return [][]byte{synthetic(2, false), adaptationOnly, synthetic(3, false)}
			}(),
			wantDrops: 0,
		},
		{
			name: "discontinuity indicator on a packet without payload",
			sequence: func() [][]byte {
				adaptationOnly := synthetic(2, true)
				adaptationOnly[3] = 0x20 | 2

				return [][]byte{synthetic(2, false), adaptationOnly, synthetic(9, false)}
			}(),
			wantDrops: 0,
		},
		{
			name: "a packet with a broken adaptation field restarts the check",
			sequence: func() [][]byte {
				broken := synthetic(5, false)
				broken[4] = 200

				return [][]byte{synthetic(2, false), broken, synthetic(9, false)}
			}(),
			wantDrops: 0,
		},
		{
			name:      "skipped value",
			sequence:  [][]byte{synthetic(1, false), synthetic(3, false)},
			wantDrops: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			analyzer := ts.NewAnalyzer(nil)
			_, err := analyzer.Write(join(tt.sequence))
			require.NoError(t, err)
			assert.Equal(t, tt.wantDrops, statsOf(analyzer.Stats(), syntheticPID).Drops)
		})
	}
}

// TestAnalyzerCutoff は、PTS が CutoffPTS に届いた I フレームの時点の統計を控えることを確認する (#525)。
// test.ts の I フレームの PTS は 129003 から 45045 ずつ増え、6 つ目 (354228) は映像の 2168 番目のパケットから始まる。
func TestAnalyzerCutoff(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		cutoff     *int64
		wantBefore *int64
	}{
		{name: "届いた I フレームより前のドロップだけを控える", cutoff: new(int64(354228)), wantBefore: new(int64(1))},
		{name: "I フレームの間の PTS なら、次の I フレームで控える", cutoff: new(int64(354228 - 1000)), wantBefore: new(int64(1))},
		{name: "届かなければ控えない", cutoff: new(int64(624498 + 45045)), wantBefore: nil},
		{name: "渡さなければ控えない", cutoff: nil, wantBefore: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pkts := packets(loadTestTS(t))
			// 後ろから消して、前の位置をずらさない。
			for _, n := range []int{3000, 100} {
				i := nthOfPID(t, pkts, videoPID, n)
				pkts = slices.Delete(pkts, i, i+1)
			}
			analyzer := ts.NewAnalyzer(&ts.AnalyzerOptions{Index: nil, CutoffPTS: tt.cutoff})
			_, err := analyzer.Write(join(pkts))
			require.NoError(t, err)
			stats := analyzer.Stats()

			assert.Equal(t, new(int64(129003)), stats.FirstPTS)
			assert.Equal(t, int64(2), statsOf(stats, videoPID).Drops)
			if tt.wantBefore == nil {
				assert.Nil(t, stats.PIDsBeforeCutoff)

				return
			}
			idx := slices.IndexFunc(stats.PIDsBeforeCutoff, func(s *ts.PIDStats) bool { return s.PID == videoPID })
			require.NotEqual(t, -1, idx)
			assert.Equal(t, *tt.wantBefore, stats.PIDsBeforeCutoff[idx].Drops)
		})
	}
}

// TestAnalyzerCutoffLongSegment は、統計を控える位置が、最初の I フレームから PTS の半周 (約 13 時間 15 分) を超えて離れていても、
// その位置に届いたときの統計を控えることを確認する。
func TestAnalyzerCutoffLongSegment(t *testing.T) {
	t.Parallel()

	const (
		hour     = int64(3600 * ts.PTSClock)
		wrap     = int64(1) << 33
		halfWrap = wrap / 2
	)
	// hourly は、最初の I フレームから 1 時間おきに end まで続け、end で終わる I フレームの、最初の I フレームからのティックの数を返す。
	hourly := func(end int64) []int64 {
		ticks := []int64{}
		for at := int64(0); at < end; at += hour {
			ticks = append(ticks, at)
		}

		return append(ticks, end)
	}
	tests := []struct {
		name string
		// first は、最初の I フレームの PTS。
		first int64
		// ticks は、I フレームごとの、最初の I フレームからのティックの数。2 つ目からの I フレームの直前で 1 パケットずつ落とすので、
		// ドロップの数は、控えた I フレームの番号 (0 から) と同じになる。
		ticks []int64
		// cutoff は、統計を控える位置の、最初の I フレームからのティックの数。
		cutoff int64
		// wantBefore は、控えた統計の、映像のドロップの数。nil なら控えない。
		wantBefore *int64
	}{
		{name: "12 時間", first: 1000, ticks: append(hourly(12*hour), 13*hour), cutoff: 12 * hour, wantBefore: new(int64(12))},
		{name: "ちょうど半周", first: 1000, ticks: append(hourly(halfWrap), halfWrap+hour), cutoff: halfWrap, wantBefore: new(int64(14))},
		{name: "半周を 1 ティック超える", first: 1000, ticks: append(hourly(halfWrap+1), halfWrap+hour), cutoff: halfWrap + 1, wantBefore: new(int64(14))},
		{name: "20 時間", first: 1000, ticks: append(hourly(20*hour), 21*hour), cutoff: 20 * hour, wantBefore: new(int64(20))},
		{name: "20 時間の間に PTS が一周する", first: wrap - 1000, ticks: append(hourly(20*hour), 21*hour), cutoff: 20 * hour, wantBefore: new(int64(20))},
		{name: "20 時間で、位置が I フレームの間なら、次の I フレームで控える", first: 1000, ticks: hourly(22 * hour), cutoff: 20*hour + hour/2, wantBefore: new(int64(21))},
		{name: "20 時間の間に一周し、位置が I フレームの間なら、次の I フレームで控える", first: wrap - 1000, ticks: hourly(22 * hour), cutoff: 20*hour + hour/2, wantBefore: new(int64(21))},
		{name: "20 時間で、位置に届かなければ控えない", first: 1000, ticks: hourly(20 * hour), cutoff: 20*hour + 1, wantBefore: nil},
		{name: "最初の I フレームが位置と同じなら、そこで控える", first: 1000, ticks: []int64{0, hour, 2 * hour}, cutoff: 0, wantBefore: new(int64(0))},
		{name: "最初の I フレームが位置の直後なら、そこで控える", first: 1000, ticks: []int64{0, hour, 2 * hour}, cutoff: -ts.PTSClock, wantBefore: new(int64(0))},
		{
			name: "PTS が途中で少し戻っても、位置に届いたときに控える", first: 1000,
			ticks: []int64{0, hour, 2 * hour, hour, 2 * hour, 3 * hour, 4 * hour}, cutoff: 3 * hour, wantBefore: new(int64(5)),
		},
		{
			name: "PTS が最初の I フレームより前に戻っても、戻った後の位置に届いたときに控える", first: 20 * hour,
			ticks: []int64{0, hour, -10 * hour, -9 * hour, -8 * hour, -7 * hour}, cutoff: -8 * hour, wantBefore: new(int64(4)),
		},
		{
			name: "PTS が戻った先が位置と同じなら、そこで控える", first: 20 * hour,
			ticks: []int64{0, hour, -10 * hour, -9 * hour}, cutoff: -10 * hour, wantBefore: new(int64(2)),
		},
		{
			name: "位置の反対側で PTS が少し戻っても、届いたとはみなさない", first: 1000,
			ticks: []int64{0, hour, 26*hour - halfWrap + 1, 26*hour - halfWrap - 1, halfWrap + hour, 26 * hour, 26*hour + 1}, cutoff: 26 * hour, wantBefore: new(int64(5)),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var patCC, pmtCC, videoCC byte
			pkts := psiPackets(0x0000, &patCC, patSection(0, map[uint16]uint16{programNum: pmtPID}))
			pkts = append(pkts, psiPackets(pmtPID, &pmtCC, pmtSection(0, esEntry{streamType: 0x02, pid: videoPID}))...)
			for i, ticks := range tt.ticks {
				if i > 0 {
					videoCC++
				}
				pts := (tt.first + ticks + wrap) % wrap
				header := pesHeader([5]byte{
					0x21 | byte(pts>>30&0x07)<<1, byte(pts >> 22), byte(pts>>15&0x7F)<<1 | 1, byte(pts >> 7), byte(pts&0x7F)<<1 | 1,
				})
				pkts = append(pkts, videoPacket(&videoCC, true, false, header, pictureHeader(1)))
			}
			analyzer := ts.NewAnalyzer(&ts.AnalyzerOptions{Index: nil, CutoffPTS: new((tt.first + tt.cutoff + wrap) % wrap)})
			_, err := analyzer.Write(join(pkts))
			require.NoError(t, err)
			stats := analyzer.Stats()

			assert.Equal(t, new(tt.first), stats.FirstPTS)
			assert.Equal(t, int64(len(tt.ticks)-1), statsOf(stats, videoPID).Drops)
			if tt.wantBefore == nil {
				assert.Nil(t, stats.PIDsBeforeCutoff)

				return
			}
			idx := slices.IndexFunc(stats.PIDsBeforeCutoff, func(s *ts.PIDStats) bool { return s.PID == videoPID })
			require.NotEqual(t, -1, idx)
			assert.Equal(t, *tt.wantBefore, stats.PIDsBeforeCutoff[idx].Drops)
		})
	}
}
