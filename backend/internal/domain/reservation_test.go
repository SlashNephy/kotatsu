package domain_test

import (
	"path"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

func TestMergeOverrides(t *testing.T) {
	const (
		priority4 = `{"priority":4}`
		priority2 = `{"priority":2}`
	)

	t.Parallel()

	tests := []struct {
		name    string
		base    string
		top     string
		want    string
		wantErr bool
	}{
		{name: "両方の項目を残す", base: priority4, top: `{"startMarginSeconds":30}`, want: `{"priority":4,"startMarginSeconds":30}`},
		{name: "同じ項目は top の値を取る", base: `{"priority":4,"poolId":"a"}`, top: priority2, want: `{"priority":2,"poolId":"a"}`},
		{name: "base が空でも top を残す", base: `{}`, top: priority2, want: priority2},
		{name: "top が空なら base のまま", base: priority4, top: `{}`, want: priority4},
		{name: "空の文字列は上書きとして重ねる", base: `{"transcodePreset":"720p"}`, top: `{"transcodePreset":""}`, want: `{"transcodePreset":""}`},
		{name: "top の null は base の値を残す", base: priority4, top: `{"priority":null}`, want: priority4},
		{name: "知らない項目も残す", base: `{"future":1}`, top: `{"other":true}`, want: `{"future":1,"other":true}`},
		{name: "base がオブジェクトでなければ誤り", base: `[]`, top: `{}`, wantErr: true},
		{name: "top がオブジェクトでなければ誤り", base: `{}`, top: `[]`, wantErr: true},
		{name: "base が null なら誤り", base: `null`, top: priority2, wantErr: true},
		{name: "top が null なら誤り", base: priority4, top: `null`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := domain.MergeOverrides([]byte(tt.base), []byte(tt.top))
			if tt.wantErr {
				assert.Error(t, err)

				return
			}
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(got))
		})
	}
}

// TestTranscodedPath は、変換した MP4 の名前を長さの上限 (255 バイト) に収め、切り詰めても、文字の途中で切らず、
// ほかの録画の名前と重ならないことを確認する。
func TestTranscodedPath(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "anime/foo.720p.mp4", domain.TranscodedPath("anime/foo.m2ts", "720p"))
	// 240 バイトに .1080p-hevc.mp4 (15 バイト) を足して、ちょうど上限になる。上限を超えなければ切り詰めない。
	fits := strings.Repeat("a", 240)
	assert.Equal(t, fits+".1080p-hevc.mp4", domain.TranscodedPath(fits+".m2ts", "1080p-hevc"))

	// 先頭の 1 バイトで、上限の位置を 3 バイトの文字の途中にずらす。
	long := "anime/a" + strings.Repeat("あ", 80)
	first, second := domain.TranscodedPath(long+" (2).m2ts", "1080p-hevc"), domain.TranscodedPath(long+" (3).m2ts", "1080p-hevc")
	assert.NotEqual(t, first, second)
	for _, p := range []string{first, second} {
		dir, name := path.Split(p)
		assert.Equal(t, "anime/", dir)
		// 足す値と拡張子で 24 バイト使うので、残りは 231 バイト。先頭の 1 バイトと、3 バイトの文字 76 個 (229 バイト) まで残す。
		assert.True(t, strings.HasPrefix(name, "a"+strings.Repeat("あ", 76)+"~"), name)
		assert.Len(t, name, 253)
		assert.True(t, strings.HasSuffix(name, ".1080p-hevc.mp4"), name)
	}
	assert.Equal(t, first, domain.TranscodedPath(long+" (2).m2ts", "1080p-hevc"))
}
