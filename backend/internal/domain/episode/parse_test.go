package episode_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/episode"
)

// テストで繰り返し使う番組名。
const (
	work        = "灯台の地図"
	ep3         = work + " #3"
	ep3Subtitle = work + " #3「霧笛」"
	ep3Guest    = work + " #3 ▽ゲスト登場"
	ep4         = work + " #4"
	harborEp3   = work + " 霧の港編 #3"
	remasterEp3 = work + "リマスター #3"
	news        = "夜のニュース"
	// serial51 と serial52 は、回数を括弧で書き、その週のサブタイトルを添える帯ドラマの番組名。
	serial51 = "【帯ドラマ】灯台の地図物語（５１）第１１週「冬の灯」[解][字][デ]"
	serial52 = "【帯ドラマ】灯台の地図物語（５２）第１１週「冬の灯」[解][字][デ]"
)

// longSummary は、概要の指紋に使える長さの概要。
const longSummary = "主人公の少年は、古い灯台で見つけた地図を手がかりに、仲間と一緒に島の奥へ向かう。そこで待っていたのは、思いもよらない再会だった。"

func TestParse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		src  *episode.Source
		want *episode.Episode
	}{
		{
			name: "a season, an episode, a subtitle and trailing frames",
			src:  &episode.Source{Name: "🈟アニメ・" + work + "　第２期　＃３「始まりの朝」【アニメの時間】"},
			want: &episode.Episode{
				Series: work + "第2期", Work: work, Arc: "第2期", HasSeason: true, Core: work,
				Number: 3, Subtitle: "始まりの朝", Key: "アニメ・" + work + "第2期#3「始まりの朝」【アニメの時間】",
			},
		},
		{
			name: "a leading frame name",
			src:  &episode.Source{Name: "＜深夜アニメ枠＞" + work + "　＃５"},
			want: &episode.Episode{Series: work, Work: work, Core: work, Number: 5, Key: "<深夜アニメ枠>" + work + "#5"},
		},
		{
			// 局によっては、# の代わりに音楽のシャープ (U+266F) で話数を書く。
			name: "a music sharp before the episode number",
			src:  &episode.Source{Name: "🈟" + work + "　♯０１【深夜アニメ枠】"},
			want: &episode.Episode{Series: work, Work: work, Core: work, Number: 1, Key: work + "#01【深夜アニメ枠】"},
		},
		{
			name: "a music sharp before the episode number in the summary",
			src:  &episode.Source{Name: work, Description: "♯６「潮騒」"},
			want: &episode.Episode{Series: work, Work: work, Core: work, Number: 6, Subtitle: "潮騒", Key: work},
		},
		{
			name: "a kanji number",
			src:  &episode.Source{Name: work + "🈡　第十話"},
			want: &episode.Episode{Series: work, Work: work, Core: work, Number: 10, Key: work + "第10話"},
		},
		{
			name: "a kanji number after a kanji season",
			src:  &episode.Source{Name: work + "（第四期）　第四十九話「霧笛」"},
			want: &episode.Episode{
				Series: work + "第4期", Work: work, Arc: "第4期", HasSeason: true, Core: work, Number: 49, Subtitle: "霧笛",
				Key: work + "(第四期)第49話「霧笛」",
			},
		},
		{
			// 催しの名前は「第N回」を漢数字で書くので、話数としない。
			name: "a kanji count of an event is not an episode",
			src:  &episode.Source{Name: "第二十回" + work},
			want: &episode.Episode{Series: "第二十回" + work, Work: "第二十回" + work, Core: "第二十回" + work, Key: "第二十回" + work},
		},
		{
			name: "several kanji numbers",
			src:  &episode.Source{Name: work + " 第三話・第四話"},
			want: &episode.Episode{
				Series: work, Work: work, Core: work, Numbering: "3,4", Several: true, Special: true, Key: work + "第3話・第4話",
			},
		},
		{
			name: "a long kanji number is not an episode",
			src:  &episode.Source{Name: work + " 第一二三四五六話"},
			want: &episode.Episode{Series: work + "第一二三四五六話", Work: work + "第一二三四五六話", Core: "第一二三四五六話", Key: work + "第一二三四五六話"},
		},
		{
			name: "a kanji zero is not an episode",
			src:  &episode.Source{Name: work + " 第〇話"},
			want: &episode.Episode{Series: work + "第〇話", Work: work + "第〇話", Core: work, Key: work + "第〇話"},
		},
		{
			name: "a kanji number in a quoted subtitle is kept",
			src:  &episode.Source{Name: work + " ＃３「第三話」"},
			want: &episode.Episode{Series: work, Work: work, Core: work, Number: 3, Subtitle: "第三話", Key: work + "#3「第三話」"},
		},
		{
			name: "a quoted work followed by an arc",
			src:  &episode.Source{Name: "『" + work + "』霧の港編　第３話"},
			want: &episode.Episode{
				Series: work + "霧の港編", Work: work, Arc: "霧の港編", Core: work, Number: 3,
				Key: "『" + work + "』霧の港編第3話",
			},
		},
		{
			name: "a trailing arc",
			src:  &episode.Source{Name: work + " 霧の港編 #4"},
			want: &episode.Episode{Series: work + "霧の港編", Work: work, Arc: "霧の港編", Core: work, Number: 4, Key: work + "霧の港編#4"},
		},
		{
			name: "a recap is not an arc",
			src:  &episode.Source{Name: work + " 総集編"},
			want: &episode.Episode{Series: work + "総集編", Work: work + "総集編", Core: work, Key: work + "総集編", Special: true},
		},
		{
			name: "a subtitle without an episode",
			src:  &episode.Source{Name: work + "「始まりの朝」"},
			want: &episode.Episode{Series: work, Work: work, Core: work, Subtitle: "始まりの朝", Key: work + "「始まりの朝」"},
		},
		{
			name: "too many digits are not an episode",
			src:  &episode.Source{Name: work + " #12345"},
			want: &episode.Episode{Series: work + "#12345", Work: work + "#12345", Core: "#12345", Key: work + "#12345"},
		},
		{
			name: "an English episode",
			src:  &episode.Source{Name: work + " file.7"},
			want: &episode.Episode{Series: work, Work: work, Core: work, Number: 7, Key: work + "file.7"},
		},
		{
			name: "an English word followed by a year is not an episode",
			src:  &episode.Source{Name: work + " case2026年"},
			want: &episode.Episode{Series: work + "case2026年", Work: work + "case2026年", Core: "case2026年", Key: work + "case2026年"},
		},
		{
			name: "the series descriptor comes first",
			src:  &episode.Source{Name: work, SeriesEpisode: new(int32(7))},
			want: &episode.Episode{Series: work, Work: work, Core: work, Number: 7, Key: work},
		},
		{
			name: "a kanji season",
			src:  &episode.Source{Name: work + " 第二期"},
			want: &episode.Episode{Series: work + "第2期", Work: work, Arc: "第2期", HasSeason: true, Core: work, Key: work + "第二期"},
		},
		{
			name: "a season followed by other words is kept in the name",
			src:  &episode.Source{Name: work + " 第2期 特別版"},
			want: &episode.Episode{Series: work + "第2期特別版", Work: work + "第2期特別版", Core: work, Key: work + "第2期特別版", Special: true},
		},
		{
			name: "a quoted subtitle in the summary",
			src:  &episode.Source{Name: work, Description: "第十八話「決戦の灯」　嵐の夜、灯台に明かりがともる。"},
			want: &episode.Episode{Series: work, Work: work, Core: work, Number: 18, Subtitle: "決戦の灯", Key: work},
		},
		{
			name: "kanji digits without a positional",
			src:  &episode.Source{Name: work, Description: "第一〇話「霧笛」"},
			want: &episode.Episode{Series: work, Work: work, Core: work, Number: 10, Subtitle: "霧笛", Key: work},
		},
		{
			name: "a plain episode at the start of a line in the summary",
			src:  &episode.Source{Name: work, Description: "【＃４】 雨の日の約束▽出演者"},
			want: &episode.Episode{Series: work, Work: work, Core: work, Number: 4, Subtitle: "雨の日の約束", UncertainSubtitle: true, Key: work},
		},
		{
			name: "an episode in running text is not read",
			src:  &episode.Source{Name: work, Description: "今年#1ヒットの曲が流れる。第3話から登場した仲間も。"},
			want: &episode.Episode{Series: work, Work: work, Core: work, Key: work},
		},
		{
			name: "the previous episode is not read",
			src:  &episode.Source{Name: work, Description: "前回の#3「霧笛」では、少年が島へ渡った。"},
			want: &episode.Episode{Series: work, Work: work, Core: work, Key: work},
		},
		{
			name: "an uncertain subtitle is replaced by the summary",
			src:  &episode.Source{Name: ep3Guest, Description: "#3「霧笛」"},
			want: &episode.Episode{Series: work, Work: work, Core: work, Number: 3, Subtitle: "霧笛", UncertainSubtitle: true, Key: work + "#3▽ゲスト登場"},
		},
		{
			name: "a summary with another episode does not replace the subtitle",
			src:  &episode.Source{Name: ep3Guest, Description: "#4「霧笛」"},
			want: &episode.Episode{Series: work, Work: work, Core: work, Number: 3, Subtitle: "▽ゲスト登場", UncertainSubtitle: true, Key: work + "#3▽ゲスト登場"},
		},
		{
			name: "the extended text is read when the summary is empty",
			src:  &episode.Source{Name: work, Extended: "番組内容\n#6「潮騒」\n"},
			want: &episode.Episode{Series: work, Work: work, Core: work, Number: 6, Subtitle: "潮騒", Key: work},
		},
		{
			name: "a long summary is a fingerprint",
			src:  &episode.Source{Name: work + " #2", Description: longSummary},
			want: &episode.Episode{
				Series: work, Work: work, Core: work, Number: 2, Key: work + "#2",
				Fingerprint: "主人公の少年は、古い灯台で見つけた地図を手がかりに、仲間と一緒に島の奥へ向かう。そこで待っていたのは、思いもよらない再会だった。",
			},
		},
		{
			name: "SP as a word is a special",
			src:  &episode.Source{Name: work + " SP"},
			want: &episode.Episode{Series: work + "sp", Work: work + "sp", Core: work, Key: work + "sp", Special: true},
		},
		{
			name: "SP inside a word is not a special",
			src:  &episode.Source{Name: work + " SPY"},
			want: &episode.Episode{Series: work + "spy", Work: work + "spy", Core: work, Key: work + "spy"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, episode.Parse(tt.src))
		})
	}
}

func TestCaptioned(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want bool
	}{
		{name: "an enclosed mark", in: work + " #3🈑", want: true},
		{name: "a bracketed mark", in: work + " #3【字】", want: true},
		{name: "a full-width bracket", in: work + " #3［字］", want: true},
		{name: "no mark", in: ep3, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, episode.Captioned(tt.in))
		})
	}
}

func TestParseDashVariants(t *testing.T) {
	t.Parallel()

	// hyphenated は、ハイフンマイナスで書いた番組名。ほかの書き方は、これに揃う。
	const hyphenated = "灯台の地図-霧笛の夜-　＃３"

	tests := []struct {
		name  string
		a, b  string
		equal bool
	}{
		{name: "波ダッシュと全角チルダ", a: "灯台の地図〜霧笛の夜〜　＃３", b: "灯台の地図～霧笛の夜～　＃３", equal: true},
		{name: "波ダッシュと半角チルダ", a: "灯台の地図〜霧笛の夜〜 #3", b: "灯台の地図~霧笛の夜~ #3", equal: true},
		{name: "全角ハイフンマイナスとマイナス記号", a: "灯台の地図－霧笛の夜－　＃３", b: "灯台の地図－霧笛の夜−　＃３", equal: true},
		{name: "全角ダッシュとハイフン", a: "灯台の地図—霧笛の夜—　＃３", b: hyphenated, equal: true},
		{name: "ホリゾンタルバーとエンダッシュ", a: "灯台の地図―霧笛の夜―　＃３", b: "灯台の地図–霧笛の夜–　＃３", equal: true},
		{name: "ハイフンとノンブレークハイフン", a: "灯台の地図‐霧笛の夜‐　＃３", b: "灯台の地図‑霧笛の夜‑　＃３", equal: true},
		{name: "フィギュアダッシュとハイフンマイナス", a: "灯台の地図‒霧笛の夜‒　＃３", b: hyphenated, equal: true},
		{name: "ダッシュの代わりに書いた長音符", a: "灯台の地図　ー霧笛の夜ー　＃３", b: "灯台の地図 -霧笛の夜-　＃３", equal: true},
		{name: "長音符と全角ダッシュ", a: "灯台の地図ー霧笛の夜　＃３", b: "灯台の地図—霧笛の夜　＃３", equal: true},
		{name: "ほかの語とは揃えない", a: "灯台の地図ー霧笛の夜　＃３", b: "灯台の地図~霧笛の夜　＃３", equal: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := episode.Parse(&episode.Source{Name: tt.a})
			b := episode.Parse(&episode.Source{Name: tt.b})
			assert.Equal(t, 3, a.Number)
			assert.Equal(t, tt.equal, a.Series == b.Series, "%q and %q", a.Series, b.Series)
			assert.Equal(t, tt.equal, a.Key == b.Key, "%q and %q", a.Key, b.Key)
		})
	}
}

func TestParseDashVariantsInSummary(t *testing.T) {
	t.Parallel()

	// 概要のサブタイトルと指紋も、波ダッシュとダッシュの書き方によらず一致する (#2039)。
	const summary = "第３話「霧笛の夜〜港の灯—」主人公の少年は、古い灯台で見つけた地図を手がかりに、仲間と一緒に島の奥へ向かう。そこで待っていたのは、思いもよらない再会だった。"
	tests := []struct {
		name string
		src  *episode.Source
	}{
		{name: "概要", src: &episode.Source{Name: work, Description: strings.NewReplacer("〜", "～", "—", "―").Replace(summary)}},
		{name: "詳細", src: &episode.Source{Name: work, Extended: strings.NewReplacer("〜", "～", "—", "−").Replace(summary)}},
	}
	want := episode.Parse(&episode.Source{Name: work, Description: summary})
	require.NotEmpty(t, want.Subtitle)
	require.NotEmpty(t, want.Fingerprint)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := episode.Parse(tt.src)
			assert.Equal(t, want.Subtitle, got.Subtitle)
			if tt.src.Description != "" {
				assert.Equal(t, want.Fingerprint, got.Fingerprint)
			}
		})
	}
}

func TestParseSeasonWithLongVowel(t *testing.T) {
	t.Parallel()

	// 長音符は比較する値でだけ揃えるので、「シーズン」の期の表記は、揃える前の番組名から読む (#2039)。
	ep := episode.Parse(&episode.Source{Name: "灯台の地図　第２シーズン　＃３"})
	assert.True(t, ep.HasSeason)
	assert.Equal(t, 3, ep.Number)
}

// unnumberedTitle は、話数の後ろに、別の話数か小数が続く番組名。1 つの話数としては読めない。
type unnumberedTitle struct {
	name string
	// comparable は、書いてある話数をすべて読み取れ、同じ話数を書いた放送どうしを比較できるかどうか。
	comparable bool
}

func unnumberedTitles() []unnumberedTitle {
	return []unnumberedTitle{
		{name: work + "　＃１・＃２", comparable: true},
		{name: work + "　＃１・２", comparable: true},
		{name: work + "　＃１～＃３", comparable: true},
		{name: work + "　＃１〜３", comparable: true},
		{name: work + "　＃１～＃３【一挙放送】", comparable: true},
		{name: work + "　＃１～３話", comparable: true},
		{name: work + "　＃１～３一挙放送", comparable: false},
		{name: work + "　＃１－３", comparable: true},
		{name: work + "　＃１～３　～一挙放送～", comparable: true},
		{name: work + "　＃１－２　－前後編－", comparable: true},
		{name: work + "　＃１ー３", comparable: true},
		{name: work + " #1 - 3", comparable: true},
		{name: work + " #1 ~ #3", comparable: true},
		{name: work + " #1#2", comparable: true},
		{name: work + " #1 #2", comparable: true},
		{name: work + " #1,2", comparable: true},
		{name: work + " #1、#2", comparable: true},
		{name: work + " #1&2", comparable: true},
		{name: work + " #1+2", comparable: true},
		{name: work + " #1/2", comparable: true},
		{name: work + " #1と#2", comparable: true},
		{name: work + "　第１話～第３話", comparable: true},
		{name: work + "　第１話・第２話", comparable: true},
		{name: work + "　第１話、２話", comparable: true},
		{name: work + "　第１話第２話", comparable: true},
		{name: work + "　第１回から第３回", comparable: true},
		{name: work + "　第１回から３回", comparable: true},
		// 最初の話数が 1000 以上なら、西暦に当たる数字も話数とみなす。
		{name: work + " #1000~1999", comparable: true},
		{name: work + "　＃１「始まりの朝」＃２「霧笛」", comparable: true},
		{name: work + "　第１話「始まりの朝」・第２話「霧笛」", comparable: true},
		{name: work + " episode.1~3", comparable: true},
		{name: work + "　＃１．５", comparable: true},
		{name: work + "　＃１．５「総集編」", comparable: true},
		{name: work + " #1・#2・#3", comparable: true},
		{name: work + " #1 霧笛 #2 潮騒", comparable: false},
		{name: work + " #1 - 2 - 3", comparable: true},
		{name: work + " #1 ~ 3一挙放送", comparable: false},
		{name: work + "　＃１－２　－ 前後編 －", comparable: true},
		{name: work + "　＃１～３　～ 一挙放送 ～", comparable: true},
		{name: work + "　＃１ー２　ー 前後編 ー", comparable: true},
		{name: work + " #1-2 -前後編 -", comparable: true},
		{name: work + " #1-2 - 前後編-", comparable: true},
		{name: work + " #1-2 - 前後編", comparable: true},
		{name: work + " #1-2- 前後編 -", comparable: true},
		{name: work + " #1-2- 前後編", comparable: true},
		{name: work + " #1 - 2 - 前後編 -", comparable: true},
		{name: work + " #1 -2- 前後編 -", comparable: true},
		{name: work + " #1-2 -「霧笛」-", comparable: true},
		{name: work + " #1 - 2ー前後編ー", comparable: true},
		{name: work + " #1-2 -", comparable: true},
		{name: work + " #12~#1", comparable: true},
		{name: work + " #12~#1一挙放送", comparable: false},
		{name: work + " #12~#1スペシャル", comparable: false},
		{name: work + " #1.5~#2", comparable: true},
		{name: work + " #1~#2.5", comparable: true},
		{name: work + "　＃１２．５・＃１３", comparable: true},
		{name: work + " #12.5話", comparable: true},
		{name: work + "　第１２．５話", comparable: true},
		{name: work + "　第１２．５回", comparable: true},
		{name: work + " #12.5倍返し", comparable: false},
		{name: work + "　＃１「霧笛」・２「潮騒」", comparable: true},
		{name: work + "　第１話「霧笛」・２話「潮騒」", comparable: true},
		{name: work + " #1~#3【第1回記念】", comparable: true},
		{name: work + " #1~#3 STEP2", comparable: true},
		{name: work + " EP1・EP2", comparable: true},
		// 続きの話数の前に、通しの話数や、話数でない語があっても、続きの話数を見落とさない。
		{name: work + " #1(#14) #2(#15)", comparable: false},
		{name: work + " EP1(EP14) EP2(EP15)", comparable: false},
		{name: work + " EP1 STEP2 EP3", comparable: false},
		{name: work + " file.1 file2026年 file.2", comparable: false},
	}
}

func TestParseUnnumbered(t *testing.T) {
	t.Parallel()

	for _, tt := range unnumberedTitles() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// 番組名で 1 つに決まらない話数を、記述子の話数や、概要の最初の話数で補わない。
			got := episode.Parse(&episode.Source{
				Name: tt.name, Description: "#1「始まりの朝」　少年が島に着く。", Extended: "第1話「始まりの朝」", SeriesEpisode: new(int32(1)),
			})
			assert.Zero(t, got.Number)
			assert.Equal(t, tt.comparable, got.Known())
			// シリーズ名は、1 話ずつの放送と同じ値にする。録画履歴のシリーズ名と食い違わせないため。
			assert.Equal(t, work, got.Series)
			assert.Equal(t, work, got.Work)
			assert.Empty(t, episode.Stem(tt.name))
		})
	}
}

// TestParseKeepsSubtitles は、記号や数字で始まるサブタイトルを、話数の続きと取り違えないことを確認する。
func TestParseKeepsSubtitles(t *testing.T) {
	t.Parallel()

	const dashed = "-3人の旅-"
	tests := []struct {
		name         string
		in           string
		wantNumber   int
		wantSubtitle string
	}{
		{name: "a counter after the episode", in: work + " #1 100万回の約束", wantNumber: 1, wantSubtitle: "100万回の約束"},
		{name: "a counter after the kanji episode", in: work + "　第３話　２人の夜", wantNumber: 3, wantSubtitle: "2人の夜"},
		{name: "a subtitle in dashes", in: work + "　＃５　－霧笛－", wantNumber: 5, wantSubtitle: "-霧笛-"},
		{name: "a subtitle in dashes starting with a digit", in: work + "　＃５　－３人の旅－", wantNumber: 5, wantSubtitle: dashed},
		{name: "a number in dashes", in: work + "　＃５　－２４－", wantNumber: 5, wantSubtitle: "-24-"},
		{name: "a subtitle in attached dashes", in: work + "　＃５－３人の旅－", wantNumber: 5, wantSubtitle: dashed},
		{name: "a subtitle in wave dashes", in: work + "　＃１０　～２つの灯～", wantNumber: 10, wantSubtitle: "~2つの灯~"},
		{name: "a subtitle after a spaced dash", in: work + " #5 - 3人の旅", wantNumber: 5, wantSubtitle: "-3人の旅"},
		{name: "an ordinal in the subtitle", in: work + "　＃５　～第２の人生～", wantNumber: 5, wantSubtitle: "~第2の人生~"},
		{name: "an episode mark in a quoted subtitle", in: work + "　＃３「＃１の謎」", wantNumber: 3, wantSubtitle: "#1の謎"},
		{name: "a match number in a quoted subtitle", in: work + "　第３話「第２回戦」", wantNumber: 3, wantSubtitle: "第2回戦"},
		{name: "the same episode written twice", in: work + "　＃３「霧笛」＃３", wantNumber: 3, wantSubtitle: "「霧笛」#3"},
		{name: "the number in the series and in the season", in: work + "　＃１３　第１話「霧笛」", wantNumber: 13, wantSubtitle: "第1話「霧笛」"},
		{name: "the number in the series and in the season with a separator", in: work + "　＃１３・第１話「霧笛」", wantNumber: 13, wantSubtitle: "・第1話「霧笛」"},
		{name: "the total number in parentheses", in: work + "　＃１（＃１４）「霧笛」", wantNumber: 1, wantSubtitle: "(#14)「霧笛」"},
		{name: "a number in dashes with spaces", in: work + " #5 - 24 -", wantNumber: 5, wantSubtitle: "-24-"},
		{name: "a subtitle in dashes with a space after the digit", in: work + "　＃１　－３　人の旅－", wantNumber: 1, wantSubtitle: dashed},
		{name: "a subtitle in dashes and a note", in: work + " #1 -24- 特別編集", wantNumber: 1, wantSubtitle: "-24-特別編集"},
		{name: "a subtitle in dashes and a note with another pair", in: work + " #1 -24- 特別編集 -前編-", wantNumber: 1, wantSubtitle: "-24-特別編集-前編-"},
		{name: "a counter in kana after a spaced dash", in: work + " #1 - 3びきの猫", wantNumber: 1, wantSubtitle: "-3びきの猫"},
		{name: "an attached number in dashes", in: work + "　＃５－３６－", wantNumber: 5, wantSubtitle: "-36-"},
		{name: "a number in dashes with a space on one side", in: work + " #5 -48 -", wantNumber: 5, wantSubtitle: "-48-"},
		{name: "a counter in spaced dashes and a note", in: work + " #5 - 3人の旅 - 特別編集", wantNumber: 5, wantSubtitle: "-3人の旅-特別編集"},
		{name: "a past episode after a dash", in: work + " #3 - #1の謎", wantNumber: 3, wantSubtitle: "-#1の謎"},
		{name: "a past episode in dashes", in: work + "　＃３　～＃１の約束～", wantNumber: 3, wantSubtitle: "~#1の約束~"},
		{name: "a past episode in words after a dash", in: work + " 第3話 - 第1話の真相", wantNumber: 3, wantSubtitle: "-第1話の真相"},
		{name: "a number in dashes after a spaced quote", in: work + " #1 「霧笛」 -2「潮騒」-", wantNumber: 1, wantSubtitle: "「霧笛」-2「潮騒」-"},
		{name: "a number in dashes after a quote", in: work + " #1「霧笛」 -2「潮騒」-", wantNumber: 1, wantSubtitle: "「霧笛」-2「潮騒」-"},
		{name: "a part of the episode", in: work + " #2-1", wantNumber: 2, wantSubtitle: "-1"},
		{name: "a counter after an attached separator", in: work + "　＃１～３人の旅", wantNumber: 1, wantSubtitle: "~3人の旅"},
		{name: "a length after an attached separator", in: work + "　＃１・２時間ＳＰ", wantNumber: 1, wantSubtitle: "・2時間sp"},
		{name: "a year after a separator", in: work + " #1 / 2026", wantNumber: 1, wantSubtitle: "/2026"},
		{name: "the first year after a separator", in: work + " #1 / 1900", wantNumber: 1, wantSubtitle: "/1900"},
		{name: "the last year after a separator", in: work + " #1 / 2099", wantNumber: 1, wantSubtitle: "/2099"},
		{name: "a counter after a quoted subtitle", in: work + " #1「霧笛」と2人の約束", wantNumber: 1, wantSubtitle: "「霧笛」と2人の約束"},
		{name: "years after a quoted subtitle", in: work + "　第１話「霧笛」から１０年", wantNumber: 1, wantSubtitle: "「霧笛」から10年"},
		{name: "a year after a quoted subtitle", in: work + " #1「霧笛」/ 2026", wantNumber: 1, wantSubtitle: "「霧笛」/2026"},
		{name: "a number after a quoted subtitle", in: work + " #1「霧笛」、2", wantNumber: 1, wantSubtitle: "「霧笛」、2"},
		{name: "an episode mark inside a word", in: work + " EP1 STEP2", wantNumber: 1, wantSubtitle: "step2"},
		{name: "an English word with a year", in: work + " file.1 file2026年", wantNumber: 1, wantSubtitle: "file2026年"},
		{name: "a round of the match", in: work + "　第３回　第１０回戦", wantNumber: 3, wantSubtitle: "第10回戦"},
		{name: "a round of the match without a mark", in: work + "　第１回・２回戦", wantNumber: 1, wantSubtitle: "・2回戦"},
		{name: "the name of the event", in: work + "　第３回　第１０回大会", wantNumber: 3, wantSubtitle: "第10回大会"},
		{name: "a past episode in the subtitle", in: work + "　＃３　＃１の謎", wantNumber: 3, wantSubtitle: "#1の謎"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			anime := &episode.Anime{TID: 100, Count: 1}
			got := episode.Parse(&episode.Source{Name: tt.in, Anime: anime})
			assert.Equal(t, tt.wantNumber, got.Number)
			assert.Empty(t, got.Numbering)
			assert.Equal(t, tt.wantSubtitle, got.Subtitle)
			assert.Equal(t, anime, got.Anime)
		})
	}
}
