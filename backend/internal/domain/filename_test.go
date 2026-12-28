package domain_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

// TestFitFileName は、接尾辞を付けた名前を 255 バイトに収め、収まる名前は変えず、文字の途中で切らないことを確認する。
func TestFitFileName(t *testing.T) {
	t.Parallel()

	const suffix = ".joining"
	tests := []struct {
		name string
		base string
		// wantLen は、名前の長さ。
		wantLen int
		// fits は、切り詰めずに収まるかどうか。
		fits bool
	}{
		{name: "空の名前", base: "", wantLen: 8, fits: true},
		{name: "ちょうど収まる", base: strings.Repeat("a", 247), wantLen: 255, fits: true},
		{name: "1 バイト超える", base: strings.Repeat("a", 248), wantLen: 255, fits: false},
		// 接尾辞と元の名前から求めた値で 17 バイト使うので、残りは 238 バイト。3 バイトの文字は 79 個 (237 バイト) まで入る。
		{name: "上限が文字の途中になる", base: strings.Repeat("あ", 83), wantLen: 254, fits: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := domain.FitFileName(tt.base, suffix)
			assert.Len(t, got, tt.wantLen)
			assert.True(t, utf8.ValidString(got))
			assert.True(t, strings.HasSuffix(got, suffix))
			assert.Equal(t, tt.fits, got == tt.base+suffix)
			assert.Equal(t, got, domain.FitFileName(tt.base, suffix))
			assert.NotEqual(t, got, domain.FitFileName(tt.base+"b", suffix), "names sharing the kept part differ")
		})
	}
}
