package episode_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/domain/episode"
)

func TestAlternatives(t *testing.T) {
	t.Parallel()

	const (
		weekly = "灯台守の少女が、古い地図に描かれた航路をたどり、消えた船の行方を探す。"
		title  = "霧の灯台 #3"
		news   = "ニュース"
		daily  = "作品「あさの霧笛」"
	)
	type candidate struct {
		broadcast

		anime *episode.Anime
		// self は、対象の放送そのものかどうか。
		self bool
	}
	tests := []struct {
		name       string
		target     candidate
		candidates []candidate
		// want は、別の放送とする候補の添字。
		want []int
	}{
		{
			name:       "候補がなければ空",
			target:     candidate{broadcast: broadcast{name: title, serviceID: 1}},
			candidates: []candidate{},
			want:       []int{},
		},
		{
			name:   "シリーズと話数が同じ放送を、局と日が違っても、渡した順に返す",
			target: candidate{broadcast: broadcast{name: title, serviceID: 1}},
			candidates: []candidate{
				{name: "霧の灯台 #3[再]", serviceID: 1, startHour: 72},
				{name: "霧の灯台 #4", serviceID: 2, startHour: 24},
				{name: "[字]霧の灯台 第3話", serviceID: 2, startHour: 24},
				{name: "砂の灯台 #3", serviceID: 3, startHour: 24},
			},
			want: []int{0, 2},
		},
		{
			name:   "対象の放送そのものは返さず、その後ろの同じエピソードの放送は返す",
			target: candidate{broadcast: broadcast{name: title, serviceID: 1}},
			candidates: []candidate{
				{name: title, serviceID: 1, self: true},
				{name: title, serviceID: 2, startHour: 24},
			},
			want: []int{1},
		},
		{
			name:   "話数もサブタイトルも読めない番組は、同じ番組名で同時に流れていても返さない",
			target: candidate{broadcast: broadcast{name: news, serviceID: 1}},
			candidates: []candidate{
				{name: news, serviceID: 2},
				{name: news, serviceID: 1, startHour: 24},
			},
			want: []int{},
		},
		{
			name:   "サブタイトルだけが一致する放送は、時間が重なるときだけ返す",
			target: candidate{broadcast: broadcast{name: daily, serviceID: 1}},
			candidates: []candidate{
				{name: daily, serviceID: 2, startMinute: 15},
				{name: daily, serviceID: 2, startMinute: 30},
				{name: daily, serviceID: 1, startHour: 24},
			},
			want: []int{0},
		},
		{
			name:   "シリーズ名の片方がもう片方を含み、話数と概要が一致すれば返す",
			target: candidate{broadcast: broadcast{name: title, description: weekly, serviceID: 1}},
			candidates: []candidate{
				{name: "夜の霧の灯台 #3", description: weekly, serviceID: 2, startHour: 24},
			},
			want: []int{0},
		},
		{
			name:   "毎週同じ概要は、同じエピソードの根拠にしない",
			target: candidate{broadcast: broadcast{name: title, description: weekly, serviceID: 1}},
			candidates: []candidate{
				{name: "夜の霧の灯台 #3", description: weekly, serviceID: 2, startHour: 24},
				{name: "霧の灯台 #4", description: weekly, serviceID: 1, startHour: 168},
			},
			want: []int{},
		},
		{
			name:   "しょぼいカレンダーの作品と話数が両方にあれば、番組名によらず決める",
			target: candidate{broadcast: broadcast{name: title, serviceID: 1}, anime: &episode.Anime{TID: 7001, Count: 3}},
			candidates: []candidate{
				{name: "FOG LIGHT", serviceID: 2, startHour: 24, anime: &episode.Anime{TID: 7001, Count: 3}},
				{name: title, serviceID: 3, startHour: 24, anime: &episode.Anime{TID: 7002, Count: 3}},
				{name: title, serviceID: 4, startHour: 24, anime: nil},
			},
			want: []int{0, 2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			build := func(c *candidate) *episode.Broadcast {
				b := c.build()
				b.Episode = episode.Parse(&episode.Source{Name: c.name, Description: c.description, Anime: c.anime})

				return b
			}
			candidates := make([]*episode.Broadcast, 0, len(tt.candidates))
			for i := range tt.candidates {
				candidate := build(&tt.candidates[i])
				// 対象の eventId は 1 なので、ほかの放送には 2 から振る。
				if !tt.candidates[i].self {
					candidate.EventID = int64(i + 2)
				}
				candidates = append(candidates, candidate)
			}
			want := make([]*episode.Broadcast, 0, len(tt.want))
			for _, i := range tt.want {
				want = append(want, candidates[i])
			}
			// 同じエピソードかの判定が指紋を書き換えるので、want は値ではなく、どの候補を指すかで比較する。
			got := episode.Alternatives(build(&tt.target), candidates)
			if assert.Len(t, got, len(want)) {
				for i := range want {
					assert.Same(t, want[i], got[i])
				}
			}
		})
	}
}
