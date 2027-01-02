package match_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"

	"github.com/SlashNephy/kotatsu/internal/domain/match"
)

const (
	// largestPattern は、命令の数の見積もりが 4,000 の正規表現。1 つの上限 (5,000) には収まり、25 個で合計の上限 (100,000) にちょうど達する。
	largestPattern = ".{0,1000}.{0,1000}"
	// oversizedPattern は、命令の数の見積もりが 6,000 で、1 つの上限を超える正規表現。
	oversizedPattern = largestPattern + ".{0,1000}"
)

// patterns は、番組名を見る正規表現 pattern のキーワードを、n 個並べて返す。
func patterns(n int, pattern string) []*match.Keyword {
	return slices.Repeat([]*match.Keyword{{Text: pattern, Regexp: true, CaseSensitive: false, Fields: []match.Field{match.FieldName}}}, n)
}

// emptyNest は、1,000 回と 0 回の繰り返しを、交互に depth 回ずつ入れ子にした正規表現を返す。展開すると空になる。
// 0 回の繰り返しの中は、syntax.Parse が回数の積の上限 (1,000) に数えない。
func emptyNest(depth int) string {
	return strings.Repeat("(?:(?:", depth) + "a" + strings.Repeat("){1000}){0}", depth)
}

// wordList は、違う語を「|」で並べた、index ごとに違う 1,000 文字以内の正規表現を返す。
func wordList(index int) string {
	const length = 142
	words := make([]string, 0, length)
	for i := range length {
		words = append(words, fmt.Sprintf("%c%c番組%02d", 'あ'+rune(i%80), 'ア'+rune((i+index)%80), i%100))
	}

	return strings.Join(words, "|")
}

// TestValidateInputLimitsRegexpSize は、利用者が送った条件の、大きすぎる正規表現の行を拒むことを確認する (設計書 3.5)。
func TestValidateInputLimitsRegexpSize(t *testing.T) {
	t.Parallel()

	const firstRow = "keywords[0]"
	wordLists := make([]*match.Keyword, 0, 32)
	for i := range 32 {
		wordLists = append(wordLists, patterns(1, wordList(i))...)
	}
	literals := slices.Repeat([]*match.Keyword{{Text: strings.Repeat(".{0,1000}", 111), Regexp: false, CaseSensitive: false, Fields: []match.Field{match.FieldName}}}, 32)

	tests := []struct {
		name     string
		keywords []*match.Keyword
		exclude  []*match.Keyword
		// want は、誤りとして返す行。
		want []string
	}{
		{name: "正規表現がない", keywords: []*match.Keyword{}, exclude: []*match.Keyword{}, want: []string{}},
		{name: "1 つの上限に収まる", keywords: patterns(1, largestPattern), exclude: []*match.Keyword{}, want: []string{}},
		{name: "1 つの上限を超える", keywords: patterns(1, oversizedPattern), exclude: []*match.Keyword{}, want: []string{firstRow}},
		{name: "除外するキーワードも数える", keywords: []*match.Keyword{}, exclude: patterns(1, oversizedPattern), want: []string{"excludeKeywords[0]"}},
		{name: "合計の上限にちょうど達する", keywords: patterns(25, largestPattern), exclude: []*match.Keyword{}, want: []string{}},
		{name: "合計の上限を超えた行だけを返す", keywords: patterns(27, largestPattern), exclude: []*match.Keyword{}, want: []string{"keywords[25]", "keywords[26]"}},
		{name: "含めるキーワードと除外するキーワードを合わせて数える", keywords: patterns(20, largestPattern), exclude: patterns(6, largestPattern), want: []string{"excludeKeywords[5]"}},
		{name: "1 つで超えた行は合計に数えない", keywords: slices.Concat(patterns(1, oversizedPattern), patterns(25, largestPattern)), exclude: []*match.Keyword{}, want: []string{firstRow}},
		{name: "読めない正規表現も一緒に返す", keywords: slices.Concat(patterns(1, oversizedPattern), patterns(1, "(")), exclude: []*match.Keyword{}, want: []string{firstRow, "keywords[1]"}},
		{name: "桁があふれるほど入れ子にした繰り返し", keywords: patterns(1, "(?:(?:(?:(?:(?:(?:a{1000}){1000}){1000}){1000}){1000}){1000}){5}"), exclude: []*match.Keyword{}, want: []string{firstRow}},
		{name: "0 回の繰り返しを挟んで入れ子にし、桁をあふれさせる", keywords: patterns(1, emptyNest(7)+strings.Repeat(".{0,1000}", 20)), exclude: []*match.Keyword{}, want: []string{firstRow}},
		{name: "0 回の繰り返しは、入れ子にしても大きくならない", keywords: patterns(1, emptyNest(2)), exclude: []*match.Keyword{}, want: []string{}},
		{name: "正規表現でないキーワードは数えない", keywords: literals, exclude: literals, want: []string{}},
		{name: "語を並べただけの正規表現は、上限まで並べても通る", keywords: wordLists, exclude: wordLists, want: []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := fullConditions()
			c.Keywords, c.ExcludeKeywords = tt.keywords, tt.exclude
			assert.Equal(t, tt.want, invalidRows(t, c.ValidateInput()))
		})
	}
}

// invalidRows は、条件の検証のエラー err が指すキーワードの行を返す。
func invalidRows(t *testing.T, err error) []string {
	t.Helper()

	rows := []string{}
	if err == nil {
		return rows
	}
	require.ErrorIs(t, err, match.ErrInvalidConditions)
	joined, ok := errors.AsType[interface {
		error
		Unwrap() []error
	}](err)
	require.True(t, ok)
	for _, e := range joined.Unwrap() {
		keyword, ok := errors.AsType[*match.KeywordError](e)
		require.True(t, ok, e)
		rows = append(rows, fmt.Sprintf("%s[%d]", keyword.List, keyword.Index))
	}

	return rows
}

// TestStoredOversizedRegexpKeepsMatching は、上限を付ける前に保存した大きな正規表現の条件を、読み直して照合できる形にできることを確認する。
// 照合で拒むと、更新しただけでルールが予約を作らなくなるため。新しく保存するときは拒む。
func TestStoredOversizedRegexpKeepsMatching(t *testing.T) {
	t.Parallel()

	c := fullConditions()
	c.Keywords = patterns(1, oversizedPattern+"最終回")
	_, err := match.Encode(c)
	require.ErrorIs(t, err, match.ErrInvalidConditions)

	stored, err := json.Marshal(map[string]any{"version": match.SchemaVersion, "conditions": c})
	require.NoError(t, err)
	decoded, err := match.Decode(stored)
	require.NoError(t, err)
	_, err = match.Compile(decoded, jst())
	require.NoError(t, err)
}

// TestPatternInstructionsProperty は、命令の数の見積もりが、実際の数を大きく下回らないことを確認する。下回ると、大きな正規表現が上限をすり抜ける。
// 実際の数には、どの正規表現にもある始まりと終わりの命令と、空の正規表現を通り過ぎる命令が足される。
func TestPatternInstructionsProperty(t *testing.T) {
	t.Parallel()

	// overhead は、正規表現の大きさによらず足される命令の数。
	const overhead = 3
	rapid.Check(t, func(t *rapid.T) {
		p := match.NewProgram(&match.ProgramInput{Name: drawText(t, "name", 0, 8)})
		for range trialsPerProgram {
			pattern := drawPattern(t, p, 3)
			if rapid.Bool().Draw(t, "repeat") {
				pattern = "(?:" + pattern + ")" + rapid.SampledFrom([]string{"{0,90}", "{90}", "{90,}", "{0}"}).Draw(t, "many")
			}
			if rapid.Bool().Draw(t, "empty") {
				pattern = emptyNest(rapid.IntRange(1, 9).Draw(t, "depth")) + pattern
			}
			estimated, actual, err := match.PatternInstructions(pattern)
			if err != nil {
				t.Fatalf("failed to compile %q: %v", pattern, err)
			}
			if estimated+overhead < actual {
				t.Fatalf("%q has %d instructions, but the estimate is %d", pattern, actual, estimated)
			}
		}
	})
}
