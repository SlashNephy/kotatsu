package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

// TestVideoContentType は、MP4、WebM、Matroska、TS だけを動画とみなすことを確認する (設計書 6.3)。
func TestVideoContentType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		path string
		want string
	}{
		{path: "番組.720p.mp4", want: "video/mp4"},
		{path: "番組.M4V", want: "video/mp4"},
		{path: "dir.d/番組.webm", want: "video/webm"},
		{path: "番組.mkv", want: "video/x-matroska"},
		{path: "番組.ts", want: "video/mp2t"},
		{path: "番組.M2TS", want: "video/mp2t"},
		{path: "chapters/番組.chapter", want: ""},
		{path: "番組.srt", want: ""},
		{path: "番組.html", want: ""},
		{path: "番組.mp4.jpg", want: ""},
		{path: "番組.mp4/thumbnail", want: ""},
		{path: "mp4", want: ""},
		{path: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			t.Parallel()

			got, ok := domain.VideoContentType(tt.path)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.want != "", ok)
		})
	}
}
