package captionkeyword_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/usecase/aribcaption"
	"github.com/SlashNephy/kotatsu/internal/usecase/captionkeyword"
)

// cuesOf は、1 秒ごとに始まり、次の字幕まで出ている字幕を返す。
func cuesOf(texts ...string) []aribcaption.Cue {
	cues := make([]aribcaption.Cue, 0, len(texts))
	for i, text := range texts {
		cues = append(cues, aribcaption.Cue{Start: time.Duration(i) * time.Second, End: time.Duration(i+1) * time.Second, Text: text})
	}

	return cues
}

// TestFindScenes は、語を含む字幕を、前後の字幕の文と一緒に、始まりの順に返すことを確認する (設計書 6.6)。
func TestFindScenes(t *testing.T) {
	t.Parallel()

	scene := func(i int, before, text, after string) captionkeyword.Scene {
		return captionkeyword.Scene{Start: time.Duration(i) * time.Second, End: time.Duration(i+1) * time.Second, Text: text, Before: before, After: after}
	}
	for _, tt := range []struct {
		name    string
		keyword match.TextKeyword
		cues    []aribcaption.Cue
		want    []captionkeyword.Scene
	}{
		{name: "字幕がない", keyword: match.TextKeyword{Text: wordOrange}, cues: cuesOf(), want: []captionkeyword.Scene{}},
		{name: "どの字幕も含まない", keyword: match.TextKeyword{Text: wordOrange}, cues: cuesOf("りんご"), want: []captionkeyword.Scene{}},
		{name: "前後の字幕を添える", keyword: match.TextKeyword{Text: wordOrange}, cues: cuesOf("次は", "みかんの話題", "です"), want: []captionkeyword.Scene{scene(1, "次は", "みかんの話題", "です")}},
		{name: "最初と最後の字幕では、ない側を空にする", keyword: match.TextKeyword{Text: wordOrange}, cues: cuesOf(wordOrange, "みかん畑"), want: []captionkeyword.Scene{
			scene(0, "", wordOrange, "みかん畑"), scene(1, wordOrange, "みかん畑", ""),
		}},
		{name: "2 つの字幕にまたがる語には一致しない", keyword: match.TextKeyword{Text: wordOrange}, cues: cuesOf("みか", "ん"), want: []captionkeyword.Scene{}},
		{name: "全角と半角をそろえて照らし、文は元のまま返す", keyword: match.TextKeyword{Text: "abc"}, cues: cuesOf("ＡＢＣ"), want: []captionkeyword.Scene{scene(0, "", "ＡＢＣ", "")}},
		{name: "大文字と小文字を区別する", keyword: match.TextKeyword{Text: "abc", CaseSensitive: true}, cues: cuesOf("ABC"), want: []captionkeyword.Scene{}},
		{name: "正規表現として照らす", keyword: match.TextKeyword{Text: "み.ん", Regexp: true}, cues: cuesOf(wordOrange), want: []captionkeyword.Scene{scene(0, "", wordOrange, "")}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			matcher, err := match.CompileText([]*match.TextKeyword{&tt.keyword}, match.KeywordMatchAll)
			require.NoError(t, err)
			assert.Equal(t, tt.want, captionkeyword.FindScenes(matcher, tt.cues))
		})
	}
}

// TestFindScenesLimit は、よく出る語でも、始まりの順に 20 件までにすることを確認する (付録 A)。
func TestFindScenesLimit(t *testing.T) {
	t.Parallel()

	texts := make([]string, 0, 21)
	for range 21 {
		texts = append(texts, wordOrange)
	}
	matcher, err := match.CompileText([]*match.TextKeyword{{Text: wordOrange, Regexp: false, CaseSensitive: false}}, match.KeywordMatchAll)
	require.NoError(t, err)
	scenes := captionkeyword.FindScenes(matcher, cuesOf(texts...))
	require.Len(t, scenes, 20)
	assert.Equal(t, 19*time.Second, scenes[19].Start)
}
