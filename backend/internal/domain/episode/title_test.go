package episode_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/episode"
)

// TestTitleOf は、作品名がルールのキーワードに使え、元の番組名に一致することを確認する (#3276)。
func TestTitleOf(t *testing.T) {
	t.Parallel()

	tests := []struct{ name, want string }{
		{"毛布の国 #12「湯気の向こう」", "毛布の国"},
		{"アニメ　縁側の午後　第3期　＃１２🈡", "縁側の午後"},
		{"ニュース7", "ニュース7"},
		{"🈟ドキュメント 山の暮らし🈑", "ドキュメント 山の暮らし"},
		{"みかん日和🈑湯気の向こう", "みかん日和"},
		{"猫と暮らす[字] 湯気の向こう", "猫と暮らす"},
		{"縁側の午後〜湯気の謎〜 #3", "縁側の午後~湯気の謎~"},
		{"ＡＢＣ劇場「夏のうた」第3話", "ABC劇場「夏のうた」"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := episode.TitleOf(tt.name)
			assert.Equal(t, tt.want, got)
			assert.Contains(t, domain.Normalize(tt.name), domain.Normalize(got), "the title must match the program name as a keyword")
		})
	}
	assert.Empty(t, episode.TitleOf(""))
}
