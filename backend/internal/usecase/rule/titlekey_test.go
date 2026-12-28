package rule_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
)

// yurucamp は、記号を取り除いた後の番組名。
const (
	yurucamp        = "ゆるキャン△"
	yurucampSeason3 = "ゆるキャン△ SEASON3"
	titanicFirst    = "映画「タイタニック」[前]"
)

func TestTitleKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "ARIB enclosed marks", in: "🈟ゆるキャン△ 第1話🈑", want: "ゆるキャン△ 第1話"},
		{name: "bracketed marks", in: "[新]ゆるキャン△[字][デ]", want: yurucamp},
		{name: "lenticular brackets", in: "【再】ゆるキャン△　【終】", want: yurucamp},
		{name: "full-width letters and spaces", in: "ゆるキャン△　ＳＥＡＳＯＮ３", want: yurucampSeason3},
		{name: "episode numbers are kept", in: "ゆるキャン△ #2「ふじさん」[字]", want: "ゆるキャン△ #2「ふじさん」"},
		{name: "a 新 that is part of the title is kept", in: "新世界より", want: "新世界より"},
		{name: "unknown bracketed words are kept", in: "[特別編]ゆるキャン△", want: "[特別編]ゆるキャン△"},
		{name: "same key from different notations", in: "🈡ゆるキャン△　ＳＥＡＳＯＮ３ 第１話", want: "ゆるキャン△ SEASON3 第1話"},
		{name: "enclosed marks between words separate them like bracketed marks", in: "ゆるキャン△🈟SEASON3", want: yurucampSeason3},
		{name: "bracketed marks between words", in: "ゆるキャン△[新]SEASON3", want: yurucampSeason3},
		{name: "theatrical version is a different program", in: "[劇場版]ゆるキャン△", want: "[劇場版]ゆるキャン△"},
		{name: "first and second halves are different programs", in: titanicFirst, want: titanicFirst},
		{name: "the enclosed first half is kept like the bracketed one", in: "映画「タイタニック」🈜", want: titanicFirst},
		{name: "the enclosed second half is kept like the bracketed one", in: "映画「タイタニック」🈝", want: "映画「タイタニック」[後]"},
		{name: "the key mark outside the enclosed blocks", in: "⚿ゆるキャン△", want: yurucamp},
		{name: "bracketed video marks", in: "[4K][HDR]ゆるキャン△", want: yurucamp},
		{name: "bracketed marks of several letters", in: "[120P][Hi-Res][22.2]ゆるキャン△", want: yurucamp},
		{name: "(他) is also a mark", in: "ゆるキャン△(他)", want: yurucamp},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, rule.TitleKey(tt.in))
		})
	}
}

// TestTitleKeyEveryEnclosedCharacter は、テーブルのどの囲み文字も、囲み文字で書いても括弧で書いても、同じキーになることを確認する。
// テーブルに囲み文字を足したときに、TitleKey が取り除くマークの一覧から漏れないようにする。
// [前] と [後] は前編と後編を見分けるので、マークのない番組名とは別の、[前] や [後] の付いたキーになる。
func TestTitleKeyEveryEnclosedCharacter(t *testing.T) {
	t.Parallel()

	for _, c := range domain.EnclosedCharacters() {
		t.Run(c.Label, func(t *testing.T) {
			t.Parallel()

			want := yurucamp
			if c.Label == "前" || c.Label == "後" {
				want = fmt.Sprintf("[%s]%s", c.Label, yurucamp)
			}
			assert.Equal(t, want, rule.TitleKey(string(c.Character)+yurucamp), "enclosed")
			assert.Equal(t, want, rule.TitleKey(fmt.Sprintf("[%s]%s", c.Label, yurucamp)), "bracketed")
		})
	}
}

// TestReplacedProgramName は、予約を作ったときの番組名と録画の番組名が、囲み文字と書き方の違いを除いても違うときだけ、
// 本来の番組が録画されなかったとみなすことを確認する (#2908)。
func TestReplacedProgramName(t *testing.T) {
	t.Parallel()

	const replacedNews = "ニュース"

	tests := []struct {
		name         string
		reserved     *string
		recorded     string
		notBroadcast bool
		want         *string
	}{
		{name: "差し替わった", reserved: new("ドキュメンタリー"), recorded: replacedNews, want: new("ドキュメンタリー")},
		{name: "同じ番組名", reserved: new("ドキュメンタリー"), recorded: "ドキュメンタリー", want: nil},
		{name: "囲み文字だけが違う", reserved: new("アニメ　第1話[新]"), recorded: "アニメ　第1話", want: nil},
		{name: "全角と半角だけが違う", reserved: new("ＡＢＣ　ニュース"), recorded: "ABC ニュース", want: nil},
		{name: "予約を作ったときの番組名がない", reserved: nil, recorded: replacedNews, want: nil},
		{name: "予約を作ったときの番組名が空", reserved: new(""), recorded: replacedNews, want: nil},
		{name: "予約を作ったときの番組名が囲み文字だけ", reserved: new("[新]"), recorded: replacedNews, want: nil},
		{name: "放送されなかった録画", reserved: new("ドキュメンタリー"), recorded: replacedNews, notBroadcast: true, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, rule.ReplacedProgramName(tt.reserved, tt.recorded, tt.notBroadcast))
		})
	}
}
