package graph_test

import (
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// TestUnknownDRCS は、視聴の画面が送った、置き換えられなかった外字を集め、管理者だけが一覧を読め、登録したら一覧から消えることを
// 確認する (#2926)。MD5 は、画面の値でなく、サーバーが画素の並びから求める。
func TestUnknownDRCS(t *testing.T) {
	t.Parallel()

	const (
		report = `mutation($glyphs: [DrcsGlyphInput!]!) { reportUnknownDrcs(glyphs: $glyphs) }`
		list   = `{ unknownDrcs { md5 width height depth pattern occurrences firstRecordingId } }`
		update = `mutation($input: SystemSettingsInput!) { updateSystemSettings(input: $input) { drcsReplacements { md5 text } } }`
		// fieldText は、外字の置き換えの文字の項目の名前。
		fieldText = "text"
	)
	type collected struct {
		MD5              string  `json:"md5"`
		Width            int     `json:"width"`
		Height           int     `json:"height"`
		Depth            int     `json:"depth"`
		Pattern          string  `json:"pattern"`
		Occurrences      int     `json:"occurrences"`
		FirstRecordingID *string `json:"firstRecordingId"`
	}
	type listed struct {
		UnknownDrcs []collected `json:"unknownDrcs"`
	}
	pattern := []byte{0x12, 0x34}
	encoded := base64.StdEncoding.EncodeToString(pattern)
	md5 := ts.DRCSDigests(pattern, 4, 4, 2)[0]
	glyphs := func(items ...map[string]any) map[string]any { return map[string]any{"glyphs": items} }
	glyph := map[string]any{"width": 4, "height": 4, "depth": 2, "pattern": encoded}

	f := newFixture(t, nil)
	viewerFixture := f.as(t, "viewer", domain.RoleViewer)
	require.Empty(t, viewerFixture.query(t, report, glyphs(glyph), nil), "viewers can report")
	require.Empty(t, viewerFixture.query(t, report, glyphs(glyph), nil))
	assert.Equal(t, []string{codeBadUserInput}, viewerFixture.query(t, report, glyphs(map[string]any{
		"width": 4, "height": 4, "depth": 2, "pattern": base64.StdEncoding.EncodeToString([]byte{0x12}),
	}), nil), "the pattern length must match the size")
	tooMany := make([]map[string]any, 21)
	for i := range tooMany {
		tooMany[i] = glyph
	}
	assert.Equal(t, []string{codeBadUserInput}, viewerFixture.query(t, report, glyphs(tooMany...), nil), "at most 20 glyphs at once")
	assert.Equal(t, []string{codeForbidden}, viewerFixture.query(t, list, nil, nil), "only administrators can read the list")

	admin := f.as(t, adminName, domain.RoleAdmin)
	var got listed
	require.Empty(t, admin.query(t, list, nil, &got))
	assert.Equal(t, []collected{{MD5: md5, Width: 4, Height: 4, Depth: 2, Pattern: encoded, Occurrences: 2, FirstRecordingID: nil}}, got.UnknownDrcs)

	// 登録した外字は、一覧から消える。
	require.Empty(t, admin.query(t, update, map[string]any{varInput: map[string]any{
		"drcsReplacements": []map[string]any{{"md5": md5, fieldText: "★"}},
	}}, nil))
	require.Empty(t, admin.query(t, list, nil, &got))
	assert.Empty(t, got.UnknownDrcs)
	// 登録した外字は、画面が送っても集めない。
	require.Empty(t, viewerFixture.query(t, report, glyphs(glyph), nil))
	require.Empty(t, admin.query(t, list, nil, &got))
	assert.Empty(t, got.UnknownDrcs)
}
