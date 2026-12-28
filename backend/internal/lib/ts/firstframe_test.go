package ts_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/testutil/tstest"
)

// TestAnalyzerFirstFrameAtPrograms は、別の番組の PMT と PCR が先に届いても、最初の映像の番組の PCR だけから、
// 最初の I フレームの放送時刻を求めることを確認する。番組ごとに PCR の基準が違うことがあるからである。
func TestAnalyzerFirstFrameAtPrograms(t *testing.T) {
	t.Parallel()

	const (
		second   = 90_000
		otherPID = 0x0222
	)
	tot := time.Date(2026, 12, 17, 21, 0, 0, 0, time.FixedZone("JST", 9*60*60))
	var cc byte
	pat := psiPackets(0x0000, &cc, patSection(1, map[uint16]uint16{1: 0x01F0, 2: 0x01F1}))
	cc = 0
	other := psiPackets(0x01F1, &cc, section(0x02, 2, 0, []byte{0xE2, 0x22, 0xF0, 0x00, 0x02, 0xE2, 0x22, 0xF0, 0x00}))
	// tstest の先頭の PAT は、番組 1 だけのものなので除く。
	first := tstest.NewStream(1).TDT(tot).PCR(10 * second).Keyframe(11 * second).Frame(12 * second).
		PCR(13 * second).TDT(tot.Add(5 * time.Second)).Bytes()[ts.PacketSize:]

	analyzer := ts.NewAnalyzer(&ts.AnalyzerOptions{OnTOT: func(time.Time) {}})
	for _, chunk := range [][]byte{join(pat), join(other), pcrAt(otherPID, 20*second), first} {
		_, err := analyzer.Write(chunk)
		require.NoError(t, err)
	}
	// 最後のパケットは、次のパケットの先頭を確認するまで読まないので、null パケットを足す。
	_, err := analyzer.Write(tstest.NewStream(1).Bytes()[:ts.PacketSize])
	require.NoError(t, err)

	got := analyzer.Stats().FirstFrameAt
	require.NotNil(t, got)
	assert.Equal(t, tot.Add(3*time.Second).String(), got.String())
}
