package ts_test

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// pcrAt は、PCR の基準部が base (90 kHz) の、アダプテーションフィールドだけのパケットを作る。
func pcrAt(pid uint16, base uint64) []byte {
	p := bytes.Repeat([]byte{0xFF}, ts.PacketSize)
	p[0] = 0x47
	binary.BigEndian.PutUint16(p[1:3], pid&0x1FFF)
	p[3] = 0x20
	p[4] = ts.PacketSize - 5
	p[5] = 0x10
	// PCR は、基準部 33 ビット、予約 6 ビット (1)、拡張部 9 ビット (0) の 48 ビット。
	var pcr [8]byte
	binary.BigEndian.PutUint64(pcr[:], base<<15|0x3F<<9)
	copy(p[6:12], pcr[2:])

	return p
}

// at は、基準の時刻から seconds 秒後の時刻。
func at(seconds float64) time.Time {
	return time.Unix(1_763_000_000, 0).Add(time.Duration(seconds * float64(time.Second)))
}

// pcrSeconds は、秒を PCR の基準部にする。
func pcrSeconds(seconds float64) uint64 {
	return uint64(seconds * 90_000)
}

func TestPCRClock(t *testing.T) {
	t.Parallel()

	type feed struct {
		pcr        float64
		receivedAt float64
	}
	tests := []struct {
		name  string
		feeds []feed
		// wantPCR と wantReceivedAt は、使う組。wantPCR が負なら、組がない。
		wantPCR        float64
		wantReceivedAt float64
	}{
		{name: "no PCR yet", feeds: nil, wantPCR: -1, wantReceivedAt: 0},
		// 遅れて読んだ組 (受け取った時刻 − PCR が大きい) は採らない。
		{
			name:    "the pair read without delay wins",
			feeds:   []feed{{pcr: 10, receivedAt: 100}, {pcr: 10.2, receivedAt: 100.9}, {pcr: 11, receivedAt: 100.8}},
			wantPCR: 11, wantReceivedAt: 100.8,
		},
		// 区切ってすぐに、遅れた組しかなくても、1 つ前の区切りの最小の組を使う。
		{
			name:    "the previous window is kept",
			feeds:   []feed{{pcr: 10, receivedAt: 100}, {pcr: 41, receivedAt: 131.5}},
			wantPCR: 10, wantReceivedAt: 100,
		},
		// 2 つ前の区切りの組は使わない。
		{
			name:    "an older window is dropped",
			feeds:   []feed{{pcr: 10, receivedAt: 100}, {pcr: 41, receivedAt: 131.5}, {pcr: 72, receivedAt: 162}},
			wantPCR: 72, wantReceivedAt: 162,
		},
		// 区切り 2 つ分より長く途切れたら、前の区切りの組も使わない。
		{
			name:    "a long gap drops the previous window",
			feeds:   []feed{{pcr: 10, receivedAt: 100}, {pcr: 80, receivedAt: 171}},
			wantPCR: 80, wantReceivedAt: 171,
		},
		// 選局で PCR が戻ったら、前の組を破棄して結び直す。
		{
			name:    "a rewind resyncs",
			feeds:   []feed{{pcr: 1000, receivedAt: 100}, {pcr: 500, receivedAt: 101}},
			wantPCR: 500, wantReceivedAt: 101,
		},
		// 一周の半分より先へ進んだら (選局で飛んだ)、前の組を破棄して結び直す。
		{
			name:    "a forward jump past half a cycle resyncs",
			feeds:   []feed{{pcr: 10, receivedAt: 100}, {pcr: 60_000, receivedAt: 101}},
			wantPCR: 60_000, wantReceivedAt: 101,
		},
		// 揺れほどの小さな戻りでは結び直さない。
		{
			name:    "a small jitter does not resync",
			feeds:   []feed{{pcr: 1000, receivedAt: 100}, {pcr: 999.5, receivedAt: 100.5}},
			wantPCR: 1000, wantReceivedAt: 100,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			clock := ts.NewPCRClock(programNum, 30*time.Second)
			for _, f := range tt.feeds {
				clock.Write(pcrAt(videoPID, pcrSeconds(f.pcr)), at(f.receivedAt))
			}
			pair, ok := clock.Pair()
			if tt.wantPCR < 0 {
				assert.False(t, ok)

				return
			}
			require.True(t, ok)
			assert.InDelta(t, tt.wantPCR, pair.PCR, 1e-6)
			assert.True(t, at(tt.wantReceivedAt).Equal(pair.ReceivedAt), "received at %v", pair.ReceivedAt)
		})
	}
}

// TestPCRClockUsesPCRPIDAfterPMT は、PMT を読むまではどの PID の PCR も受け付け、読んだ後は PCR_PID の PCR だけを使うことを確認する。
func TestPCRClockUsesPCRPIDAfterPMT(t *testing.T) {
	t.Parallel()

	clock := ts.NewPCRClock(programNum, 30*time.Second)
	clock.Write(pcrAt(audioPID, pcrSeconds(50)), at(100))
	pair, ok := clock.Pair()
	require.True(t, ok)
	assert.InDelta(t, 50, pair.PCR, 1e-6)

	for _, p := range psiHeader(0, 0x0100) {
		clock.Write(p, at(100))
	}
	// PCR_PID (videoPID) でない PID の PCR は、遅れずに読んだ組でも使わない。
	clock.Write(pcrAt(audioPID, pcrSeconds(60)), at(100.5))
	pair, ok = clock.Pair()
	require.True(t, ok)
	assert.InDelta(t, 50, pair.PCR, 1e-6)
	clock.Write(pcrAt(videoPID, pcrSeconds(60)), at(100.5))
	pair, ok = clock.Pair()
	require.True(t, ok)
	assert.InDelta(t, 60, pair.PCR, 1e-6)
}

// TestPCRClockSplitChunks は、パケットの境目で切れていないチャンクでも、PCR を読めることを確認する。
func TestPCRClockSplitChunks(t *testing.T) {
	t.Parallel()

	stream := append(pcrAt(videoPID, pcrSeconds(20)), pcrAt(videoPID, pcrSeconds(21))...)
	clock := ts.NewPCRClock(programNum, 30*time.Second)
	clock.Write(stream[:100], at(100))
	_, ok := clock.Pair()
	assert.False(t, ok)
	clock.Write(stream[100:300], at(100.1))
	clock.Write(stream[300:], at(100.2))
	pair, ok := clock.Pair()
	require.True(t, ok)
	// 2 つ目の PCR は、最後のチャンクで読めたので、そのチャンクの時刻と組にする。
	assert.InDelta(t, 21, pair.PCR, 1e-6)
	assert.True(t, at(100.2).Equal(pair.ReceivedAt))
}

// TestPCRClockResyncs は、パケットの境目でない所から始まるチャンクや、途中で切れたパケットがあっても、同期し直して PCR を読むことを確認する。
func TestPCRClockResyncs(t *testing.T) {
	t.Parallel()

	first := pcrAt(videoPID, pcrSeconds(30))
	second := pcrAt(videoPID, pcrSeconds(31))
	tests := []struct {
		name   string
		chunks [][]byte
	}{
		// 最初のチャンクが、パケットの途中から始まる。
		{name: "starts mid-packet", chunks: [][]byte{first[100:], second[:50], second[50:]}},
		// 途中で切れたパケットの後に、次のパケットが続く。
		{name: "a truncated packet", chunks: [][]byte{first[:120], second}},
		// 1 バイトずれたチャンクが続く。
		{name: "shifted by one byte", chunks: [][]byte{{0x00}, first, second[:187], second[187:]}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			clock := ts.NewPCRClock(programNum, 30*time.Second)
			for _, chunk := range tt.chunks {
				clock.Write(chunk, at(100))
			}
			pair, ok := clock.Pair()
			require.True(t, ok)
			assert.InDelta(t, 31, pair.PCR, 1e-6)
		})
	}
}

// TestPCRClockLastPCR は、LastPCR が、PMT を読んだ後に PCR_PID で読んだ PCR だけを返すことを確認する (#2665)。
// タイムシフトのバッファを I フレームから読むと、PMT より前に PCR が来ることがあり、その PCR は PCR_PID のものか分からない。
func TestPCRClockLastPCR(t *testing.T) {
	t.Parallel()

	clock := ts.NewPCRClock(programNum, 0)
	clock.Write(pcrAt(videoPID, pcrSeconds(10)), at(0))
	_, ok := clock.LastPCR()
	assert.False(t, ok, "a PCR before the PMT is not returned")

	for _, p := range psiHeader(0, 0x0100) {
		clock.Write(p, at(0))
	}
	_, ok = clock.LastPCR()
	assert.False(t, ok, "reading the PMT does not make the earlier PCR usable")

	clock.Write(pcrAt(audioPID, pcrSeconds(11)), at(1))
	_, ok = clock.LastPCR()
	assert.False(t, ok, "a PCR on another PID is not returned")

	clock.Write(pcrAt(videoPID, pcrSeconds(12)), at(2))
	pcr, ok := clock.LastPCR()
	require.True(t, ok)
	assert.Equal(t, int64(12*90_000), pcr)
}
