package domain_test

import (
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
