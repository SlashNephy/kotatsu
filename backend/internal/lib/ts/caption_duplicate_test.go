package ts_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// TestCaptionScannerDuplicatePackets は、同じ continuity_counter の同じ内容の再送 (ISO/IEC 13818-1 2.4.3.3) を 1 回だけ読み飛ばし、
// 欠けとみなして字幕を破棄したり、同じ字幕を 2 回出したりしないことを確認する (#2725)。
func TestCaptionScannerDuplicatePackets(t *testing.T) {
	t.Parallel()

	long := slices.Repeat([]byte(hiraganaA), 600)
	want := strings.TrimSuffix(strings.Repeat(strings.Repeat("あ", 24)+"\n", 25), "\n")
	tests := []struct {
		name string
		dup  func(mgmt, text [][]byte) [][]byte
		text []byte
		want []ts.Caption
	}{
		{
			name: "middle packet duplicated",
			text: long,
			dup: func(mgmt, text [][]byte) [][]byte {
				return slices.Concat(mgmt, text[:2], text[1:])
			},
			want: []ts.Caption{{PTS: 100, Text: "", Cleared: true}, {PTS: 200, Text: want, Cleared: false}},
		},
		{
			name: "single-packet PES duplicated",
			text: []byte(hiraganaA),
			dup: func(mgmt, text [][]byte) [][]byte {
				return slices.Concat(mgmt, text, text)
			},
			want: []ts.Caption{{PTS: 100, Text: "", Cleared: true}, {PTS: 200, Text: "あ", Cleared: false}},
		},
		{
			// 同じ continuity_counter でも内容の違う PES の始まり (16 個のパケットが欠けた) は、再送とみなさずに読む。
			name: "same CC but different payload",
			text: []byte(hiraganaA),
			dup: func(mgmt, text [][]byte) [][]byte {
				other := slices.Clone(text[0])
				other[3] = 0x10 | mgmt[len(mgmt)-1][3]&0x0F

				return slices.Concat(mgmt, [][]byte{other})
			},
			want: []ts.Caption{{PTS: 100, Text: "", Cleared: true}, {PTS: 200, Text: "あ", Cleared: false}},
		},
		{
			name: "adaptation-only packet with same CC in the middle",
			text: long,
			dup: func(mgmt, text [][]byte) [][]byte {
				af := slices.Clone(text[0])
				af[1] &^= 0x40
				af[3] = 0x20 | af[3]&0x0F
				af[4] = 183
				af[5] = 0x00

				return slices.Concat(mgmt, text[:1], [][]byte{af}, text[1:])
			},
			want: []ts.Caption{{PTS: 100, Text: "", Cleared: true}, {PTS: 200, Text: want, Cleared: false}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var cc byte
			mgmt := captionPESPackets(&cc, 100, captionMgmtA, captionManagementGroup())
			text := captionPESPackets(&cc, 200, captionTextA, captionStatementGroup(captionUnit(0x20, tt.text)))
			pkts := append(captionStream(), tt.dup(mgmt, text)...)
			scanner := ts.NewCaptionScanner(programNum, nil)
			_, err := scanner.Write(join(pkts))
			require.NoError(t, err)
			assert.Equal(t, tt.want, captionsOf(scanner))
		})
	}
}
