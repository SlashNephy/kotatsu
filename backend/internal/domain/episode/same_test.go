package episode_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/domain/episode"
)

func TestSame(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		a, b *episode.Source
		want bool
	}{
		{
			name: "one station writes the subtitle",
			a:    &episode.Source{Name: ep3Subtitle}, b: &episode.Source{Name: ep3},
			want: true,
		},
		{
			name: "different episodes",
			a:    &episode.Source{Name: ep3}, b: &episode.Source{Name: ep4},
			want: false,
		},
		{
			name: "one station writes the arc",
			a:    &episode.Source{Name: harborEp3}, b: &episode.Source{Name: ep3},
			want: true,
		},
		{
			name: "different arcs",
			a:    &episode.Source{Name: harborEp3}, b: &episode.Source{Name: work + " 星の丘編 #3"},
			want: false,
		},
		{
			// 期を書かない番組名は 1 期のエピソードかもしれないので、同じとみない。
			name: "one station writes the season",
			a:    &episode.Source{Name: work + " 第2期 #3"}, b: &episode.Source{Name: ep3},
			want: false,
		},
		{
			name: "a frame name before the work",
			a:    &episode.Source{Name: "アニメ・" + work + " #3「霧笛」"}, b: &episode.Source{Name: ep3Subtitle},
			want: true,
		},
		{
			name: "only the summaries match",
			a:    &episode.Source{Name: ep3, Description: longSummary},
			b:    &episode.Source{Name: remasterEp3, Description: longSummary},
			want: true,
		},
		{
			name: "different series without a matching summary",
			a:    &episode.Source{Name: ep3}, b: &episode.Source{Name: remasterEp3},
			want: false,
		},
		{
			// 曜日ごとの枠は同じ番組紹介を持つので、シリーズ名が違えば、概要が一致しても同じエピソードとみない。
			name: "weekday slots with the same summary",
			a:    &episode.Source{Name: work + " 月曜 #4", Description: longSummary},
			b:    &episode.Source{Name: work + " 火曜 #4", Description: longSummary},
			want: false,
		},
		{
			// 期の数字が違う別シリーズが、同じ番組紹介を持つことがある。
			name: "series with different numbers and the same summary",
			a:    &episode.Source{Name: work + "2 #4", Description: longSummary},
			b:    &episode.Source{Name: work + "2リマスター3 #4", Description: longSummary},
			want: false,
		},
		{
			name: "conflicting subtitles",
			a:    &episode.Source{Name: ep3Subtitle}, b: &episode.Source{Name: work + " #3「潮騒」"},
			want: false,
		},
		{
			name: "an uncertain subtitle conflicts",
			a:    &episode.Source{Name: ep3Subtitle}, b: &episode.Source{Name: ep3Guest},
			want: true,
		},
		{
			name: "the core is in the other series",
			a:    &episode.Source{Name: ep3Subtitle}, b: &episode.Source{Name: "夜の" + work + "劇場 #3「霧笛」"},
			want: true,
		},
		{
			name: "a short core is not relaxed",
			a:    &episode.Source{Name: "灯台 #3「霧笛」"}, b: &episode.Source{Name: "夜の灯台劇場 #3「霧笛」"},
			want: false,
		},
		{
			// 帯ドラマの回数は話数として読まないので、週のサブタイトルが同じ別の日の回は、シリーズ名の中の回数で見分ける。
			name: "daily episodes sharing the subtitle of the week",
			a:    &episode.Source{Name: serial51}, b: &episode.Source{Name: serial52},
			want: false,
		},
		{
			name: "parts sharing a subtitle",
			a:    &episode.Source{Name: "ドキュメント" + work + "（１）「霧笛」"}, b: &episode.Source{Name: "ドキュメント" + work + "（２）「霧笛」"},
			want: false,
		},
		{
			name: "the same daily episode with another frame name",
			a:    &episode.Source{Name: serial51}, b: &episode.Source{Name: "＜帯ドラマ＞灯台の地図物語（５１）第１１週「冬の灯」"},
			want: true,
		},
		{
			// 期の数字が同じなら、局ごとの飾りが違っても、サブタイトルの一致で同じエピソードとする。
			name: "the core is in the other series of the same season",
			a:    &episode.Source{Name: work + " 第2期 #3「霧笛」"}, b: &episode.Source{Name: "夜の" + work + "劇場 第二期 #3「霧笛」"},
			want: true,
		},
		{
			// 期を書かない番組名は 1 期のエピソードかもしれないので、サブタイトルが一致しても、1 本多く録るほうを選ぶ。
			name: "one station writes the season and both write the subtitle",
			a:    &episode.Source{Name: work + " 第2期 #1「始まりの朝」"}, b: &episode.Source{Name: work + " #1「始まりの朝」"},
			want: false,
		},
		{
			name: "anime episodes decide first",
			a:    &episode.Source{Name: ep3, Anime: &episode.Anime{TID: 100, Count: 3}},
			b:    &episode.Source{Name: work, Anime: &episode.Anime{TID: 100, Count: 3}},
			want: true,
		},
		{
			// 片方だけがエピソードに結びついた、話数もサブタイトルも読めない放送は、シリーズが同じだけでは同じエピソードとしない。
			name: "an anime episode without a title episode against one without the anime",
			a:    &episode.Source{Name: work, Anime: &episode.Anime{TID: 100, Count: 3}},
			b:    &episode.Source{Name: work + "「霧笛」"},
			want: false,
		},
		{
			name: "different anime works",
			a:    &episode.Source{Name: ep3, Anime: &episode.Anime{TID: 100, Count: 3}},
			b:    &episode.Source{Name: ep3, Anime: &episode.Anime{TID: 200, Count: 3}},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a, b := episode.Parse(tt.a), episode.Parse(tt.b)
			assert.Equal(t, tt.want, episode.Same(a, b))
			assert.Equal(t, tt.want, episode.Same(b, a))
		})
	}
}

// TestSameUnnumbered は、複数の話数か小数の話数を書いた番組名どうしを、書いてある話数とシリーズが同じときだけ、同じエピソードとすることを確認する。
func TestSameUnnumbered(t *testing.T) {
	t.Parallel()

	const (
		threeEpisodes = " #1~#3"
		twoEpisodes   = " #1・#2"
		halfEpisode   = " #12.5"
	)
	tests := []struct {
		name string
		a, b string
		want bool
	}{
		{name: "the same range", a: threeEpisodes, b: "　＃１〜３", want: true},
		{name: "a range in kanji", a: threeEpisodes, b: "　第１話～第３話", want: true},
		{name: "a range in words", a: threeEpisodes, b: "　第１回から第３回", want: true},
		{name: "a range with leading zeros", a: threeEpisodes, b: " #01~#03", want: true},
		{name: "a range with a trailing frame", a: threeEpisodes, b: " #1~#3【一挙放送】", want: true},
		{name: "a range with a note on one side", a: threeEpisodes, b: " #1~#3 一挙放送", want: true},
		{name: "the same list", a: twoEpisodes, b: "　第１話、２話", want: true},
		{name: "a list without a separator", a: twoEpisodes, b: " #1#2", want: true},
		{name: "a list with subtitles on one side", a: twoEpisodes, b: "　＃１「始まりの朝」＃２「霧笛」", want: true},
		{name: "the same decimal", a: halfEpisode, b: "　＃１２．５「総集編」", want: true},
		{name: "one station writes the arc", a: threeEpisodes, b: " 霧の港編 #1~#3", want: true},

		{name: "a single episode against a range", a: " #1", b: threeEpisodes, want: false},
		{name: "a single episode against a decimal", a: " #12", b: halfEpisode, want: false},
		{name: "a subtitle against a range", a: "「霧笛」", b: threeEpisodes, want: false},
		{name: "no episode against a range", a: "", b: threeEpisodes, want: false},
		{name: "ranges without a common episode", a: threeEpisodes, b: " #4~#6", want: false},
		{name: "ranges from the same episode", a: " #1~#2", b: threeEpisodes, want: false},
		{name: "a range against a list", a: threeEpisodes, b: " #1・#3", want: false},
		{name: "a longer list", a: twoEpisodes, b: " #1・#2・#3", want: false},
		{name: "a decimal against a list", a: " #1.5", b: " #1・5", want: false},
		{name: "different decimals", a: halfEpisode, b: " #12.6", want: false},
		// 「#1-2」は、1 話から 2 話までか、1 話の 2 本目か決められない。
		{name: "a dash against a wave dash", a: " #1-2", b: " #1~2", want: false},
		{name: "a subtitle starting with a digit", a: " #1~3", b: "　＃１～３人の旅", want: false},
		{name: "a decimal in kanji", a: halfEpisode, b: "　第１２．５話", want: true},
		{name: "a range from a decimal", a: " #1.5", b: " #1.5~#2", want: false},
		{name: "one station writes the season", a: threeEpisodes, b: " 第2期 #1~#3", want: false},
		{name: "different seasons", a: " 第3期 #1~#3", b: " 第2期 #1~#3", want: false},
		{name: "different arcs", a: " 霧の港編 #1~#3", b: " 星の丘編 #1~#3", want: false},
		{name: "different works", a: threeEpisodes, b: "リマスター #1~#3", want: false},
		// 後ろの文字が一致しても、「一挙放送」のような語はエピソードを見分けないので、シリーズ名の違いを緩めない。
		{name: "different works with the same note", a: " #1~#3 一挙放送", b: "リマスター #1~#3 一挙放送", want: false},
		{name: "different subtitles", a: " #1・#2「始まりの朝」", b: " #1・#2「霧笛」", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a, b := episode.Parse(&episode.Source{Name: work + tt.a}), episode.Parse(&episode.Source{Name: work + tt.b})
			assert.Equal(t, tt.want, episode.Same(a, b))
			assert.Equal(t, tt.want, episode.Same(b, a))
		})
	}
}

func TestSuppressWeeklySummaries(t *testing.T) {
	t.Parallel()

	// 話数の数字だけを差し替える紹介文。
	weekly := func(n string) string {
		return work + "は、霧の島を舞台にした冒険の物語。今週は第" + n + "話をお届けします。毎週金曜の夜にお楽しみに。"
	}
	tests := []struct {
		name    string
		sources []*episode.Source
		want    []bool
	}{
		{
			name: "the same summary for different episodes",
			sources: []*episode.Source{
				{Name: ep3, Description: weekly("3")},
				{Name: ep4, Description: weekly("4")},
				{Name: remasterEp3, Description: weekly("3")},
			},
			want: []bool{false, false, false},
		},
		{
			name: "the same summary for the same episode",
			sources: []*episode.Source{
				{Name: ep3, Description: weekly("3")},
				{Name: remasterEp3, Description: weekly("3")},
			},
			want: []bool{true, true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			episodes := make([]*episode.Episode, 0, len(tt.sources))
			for _, src := range tt.sources {
				episodes = append(episodes, episode.Parse(src))
			}
			episode.SuppressWeeklySummaries(episodes)
			got := make([]bool, 0, len(episodes))
			for _, ep := range episodes {
				got = append(got, ep.Fingerprint != "")
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
