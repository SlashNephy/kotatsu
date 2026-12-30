package episode_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/domain/episode"
)

// base は、テストの放送の時刻の基準。
func base() time.Time {
	return time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
}

// broadcast は、base から startHour 時間と startMinute 分後に 30 分の放送を作る。
type broadcast struct {
	name, description string
	serviceID         int64
	startHour         int
	startMinute       int
	captioned         bool
	satellite         bool
	rejected          bool
}

func (b broadcast) build() *episode.Broadcast {
	start := base().Add(time.Duration(b.startHour)*time.Hour + time.Duration(b.startMinute)*time.Minute)

	return &episode.Broadcast{
		Episode:   episode.Parse(&episode.Source{Name: b.name, Description: b.description}),
		ServiceID: b.serviceID, EventID: 1, StartAt: start, EndAt: start.Add(30 * time.Minute),
		Captioned: b.captioned, Satellite: b.satellite, Rejected: b.rejected,
	}
}

// outcome は、放送 1 本の扱いを、テストで読みやすい形にしたもの。instead は、代わりに録る放送の添字 (外さなければ -1)。
type outcome struct {
	recorded bool
	instead  int
}

func TestResolve(t *testing.T) {
	t.Parallel()

	const arcSummary = "灯台守の少女が、古い地図に描かれた航路をたどり、消えた船の行方を探す。"
	keep := outcome{recorded: false, instead: -1}

	tests := []struct {
		name       string
		broadcasts []broadcast
		recorded   []string
		want       []outcome
	}{
		{
			// 北と南の番組名は、どちらも短い番組名とは同じエピソードと判定されるが、北と南どうしは違うので、取り違えて録り逃さないよう、どれもまとめない。
			name: "longer series names are not bundled through the shorter one",
			broadcasts: []broadcast{
				{name: "北の" + ep3Subtitle, serviceID: 1, startHour: 0},
				{name: ep3Subtitle, serviceID: 2, startHour: 24},
				{name: "南の" + ep3Subtitle, serviceID: 3, startHour: 48},
			},
			want: []outcome{keep, keep, keep},
		},
		{
			// 概要が一致しても、編を書かない放送を介して、違う編をまとめない。
			name: "different arcs with the same description",
			broadcasts: []broadcast{
				{name: ep3, description: arcSummary, serviceID: 1, startHour: 0},
				{name: harborEp3, description: arcSummary, serviceID: 2, startHour: 24},
				{name: work + " 星の丘編 #3", description: arcSummary, serviceID: 3, startHour: 48},
			},
			want: []outcome{keep, keep, keep},
		},
		{
			name: "the earliest broadcast across stations",
			broadcasts: []broadcast{
				{name: ep3Subtitle, serviceID: 1, startHour: 24},
				{name: ep3, serviceID: 2, startHour: 0},
				{name: ep4, serviceID: 2, startHour: 1},
			},
			want: []outcome{{instead: 1}, keep, keep},
		},
		{
			// 書き方の違う 3 局 (編とサブタイトル、編だけ、どちらも無し) は、どの 2 つも互いに同じエピソードと判定されるので、1 つにまとめる。
			name: "three stations writing differently",
			broadcasts: []broadcast{
				{name: work + " 霧の港編 #3「霧笛」", serviceID: 1, startHour: 0},
				{name: harborEp3, serviceID: 2, startHour: 24},
				{name: ep3, serviceID: 3, startHour: 48},
			},
			want: []outcome{keep, {instead: 0}, {instead: 0}},
		},
		{
			// 編を書かないエピソードは、2 つの違う編のどちらとも同じエピソードと判定されるが、2 つの編どうしは違うエピソードなので、どれもまとめない。
			name: "a group that is not mutually the same is not bundled",
			broadcasts: []broadcast{
				{name: ep3, serviceID: 1, startHour: 0},
				{name: harborEp3, serviceID: 2, startHour: 24},
				{name: work + " 星の丘編 #3", serviceID: 3, startHour: 48},
			},
			want: []outcome{keep, keep, keep},
		},
		{
			name: "an episode already recorded",
			broadcasts: []broadcast{
				{name: ep3, serviceID: 1, startHour: 0},
				{name: ep3Subtitle, serviceID: 2, startHour: 24},
				{name: ep4, serviceID: 2, startHour: 25},
			},
			recorded: []string{ep3Subtitle},
			want:     []outcome{{recorded: true, instead: -1}, {recorded: true, instead: -1}, keep},
		},
		{
			// 週のサブタイトルが同じ帯ドラマの、別の日の回はまとめない。同じ回の再放送はまとめる。
			name: "daily episodes sharing the subtitle of the week",
			broadcasts: []broadcast{
				{name: serial51, serviceID: 1, startHour: 0},
				{name: serial51, serviceID: 1, startHour: 5},
				{name: serial52, serviceID: 1, startHour: 24},
			},
			want: []outcome{keep, {instead: 0}, keep},
		},
		{
			name: "only the recorded one of the daily episodes",
			broadcasts: []broadcast{
				{name: serial51, serviceID: 1, startHour: 0},
				{name: serial52, serviceID: 1, startHour: 24},
			},
			recorded: []string{serial51},
			want:     []outcome{{recorded: true, instead: -1}, keep},
		},
		{
			// 話数を載せない局の同時放送は、作品名が一致するエピソードの束に入れる。
			name: "a simulcast without an episode joins the bundle",
			broadcasts: []broadcast{
				{name: work, serviceID: 1, startHour: 0},
				{name: ep3, serviceID: 2, startHour: 0, satellite: true},
			},
			want: []outcome{{instead: 1}, keep},
		},
		{
			name: "a simulcast that joined the bundle is also recorded",
			broadcasts: []broadcast{
				{name: work, serviceID: 1, startHour: 0},
				{name: ep3, serviceID: 2, startHour: 0},
			},
			recorded: []string{ep3},
			want:     []outcome{{recorded: true, instead: -1}, {recorded: true, instead: -1}},
		},
		{
			name: "a special does not join the bundle",
			broadcasts: []broadcast{
				{name: work, description: "特別編をお届けします", serviceID: 1, startHour: 0},
				{name: ep3, serviceID: 2, startHour: 0},
			},
			want: []outcome{keep, keep},
		},
		{
			name: "a simulcast does not join a special",
			broadcasts: []broadcast{
				{name: work, serviceID: 1, startHour: 0},
				{name: ep3, description: "スペシャルとしてお届けします", serviceID: 2, startHour: 0},
			},
			want: []outcome{keep, keep},
		},
		{
			name: "unknown episodes at the same time",
			broadcasts: []broadcast{
				{name: news, serviceID: 1, startHour: 0},
				{name: "[字]夜のニュース", serviceID: 2, startHour: 0, captioned: true},
			},
			want: []outcome{{instead: 1}, keep},
		},
		{
			// 時刻をまたいでまとめると、毎日のニュースが初回しか録れなくなる。
			name: "unknown episodes at different times",
			broadcasts: []broadcast{
				{name: news, serviceID: 1, startHour: 0},
				{name: news, serviceID: 1, startHour: 24},
			},
			want: []outcome{keep, keep},
		},
		{
			// 間の放送を介してつながるだけで、重ならない放送どうしは同じエピソードと言えない。まとめずに、どれも録る。
			name: "unknown episodes chained through an overlapping one",
			broadcasts: []broadcast{
				{name: news, serviceID: 1, startHour: 0},
				{name: news, serviceID: 2, startHour: 0, startMinute: 20},
				{name: news, serviceID: 3, startHour: 0, startMinute: 40},
			},
			want: []outcome{keep, keep, keep},
		},
		{
			name: "unknown episodes are not compared with the recorded",
			broadcasts: []broadcast{
				{name: news, serviceID: 1, startHour: 0},
			},
			recorded: []string{news},
			want:     []outcome{keep},
		},
		{
			name: "a captioned broadcast overlapping the earliest",
			broadcasts: []broadcast{
				{name: ep3, serviceID: 1, startHour: 0},
				{name: ep3, serviceID: 2, startHour: 0, captioned: true},
				{name: ep3, serviceID: 3, startHour: 24, captioned: true, satellite: true},
			},
			want: []outcome{{instead: 1}, keep, {instead: 1}},
		},
		{
			name: "a satellite broadcast overlapping the earliest",
			broadcasts: []broadcast{
				{name: ep3, serviceID: 1, startHour: 0},
				{name: ep3, serviceID: 2, startHour: 0, satellite: true},
			},
			want: []outcome{{instead: 1}, keep},
		},
		{
			name: "the smaller service at the same time",
			broadcasts: []broadcast{
				{name: ep3, serviceID: 2, startHour: 0},
				{name: ep3, serviceID: 1, startHour: 0},
			},
			want: []outcome{{instead: 1}, keep},
		},
		{
			// 競合で録れない見込みの放送も残し、次の放送をもう 1 本選ぶ。
			name: "a rejected broadcast keeps the next one",
			broadcasts: []broadcast{
				{name: ep3, serviceID: 1, startHour: 0, rejected: true},
				{name: ep3, serviceID: 2, startHour: 24},
				{name: ep3, serviceID: 3, startHour: 48},
			},
			want: []outcome{keep, keep, {instead: 1}},
		},
		{
			name: "every broadcast is rejected",
			broadcasts: []broadcast{
				{name: ep3, serviceID: 1, startHour: 0, rejected: true},
				{name: ep3, serviceID: 2, startHour: 24, rejected: true},
			},
			want: []outcome{keep, keep},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			broadcasts := make([]*episode.Broadcast, 0, len(tt.broadcasts))
			for _, b := range tt.broadcasts {
				broadcasts = append(broadcasts, b.build())
			}
			recorded := make([]*episode.Recorded, 0, len(tt.recorded))
			for _, name := range tt.recorded {
				recorded = append(recorded, &episode.Recorded{Episode: episode.Parse(&episode.Source{Name: name})})
			}

			got := []outcome{}
			for _, d := range episode.Resolve(broadcasts, recorded) {
				o := outcome{recorded: d.Recorded != nil, instead: -1}
				for i, b := range broadcasts {
					if d.Instead == b {
						o.instead = i
					}
				}
				got = append(got, o)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestResolveWithoutNumber は、話数がなくサブタイトルの一致する放送を、時間が重なるときだけ同じエピソードとしてまとめることを確認する。
// 毎日同じサブタイトルで流れる番組を、エピソードが違うのにまとめると、最初の 1 本しか録れないからである。
func TestResolveWithoutNumber(t *testing.T) {
	t.Parallel()

	const daily = work + "「あさの霧笛」"
	keep, recorded := outcome{recorded: false, instead: -1}, outcome{recorded: true, instead: -1}
	linked := func(b broadcast, count float64) *episode.Broadcast {
		built := b.build()
		built.Episode.Anime = &episode.Anime{TID: 100, Count: count}

		return built
	}
	recordedAt := func(name string, startHour, startMinute int) *episode.Recorded {
		b := broadcast{name: name, startHour: startHour, startMinute: startMinute}.build()

		return &episode.Recorded{Episode: b.Episode, StartAt: b.StartAt, EndAt: b.EndAt}
	}
	linkedRecording := func(name string, count float64) *episode.Recorded {
		r := recordedAt(name, 0, 0)
		r.Episode.Anime = &episode.Anime{TID: 100, Count: count}

		return r
	}
	tests := []struct {
		name       string
		broadcasts []*episode.Broadcast
		recorded   []*episode.Recorded
		want       []outcome
	}{
		{
			name: "daily episodes",
			broadcasts: []*episode.Broadcast{
				broadcast{name: daily, serviceID: 1, startHour: 0}.build(), broadcast{name: daily, serviceID: 1, startHour: 24}.build(),
			},
			want: []outcome{keep, keep},
		},
		{
			// 番組の紹介だけの概要は毎日同じなので、概要が一致しても、同じエピソードとはいえない。
			name: "daily episodes with the same description",
			broadcasts: []*episode.Broadcast{
				broadcast{name: daily, description: "港町の朝の様子を、霧笛の音とともにお届けする番組です。", serviceID: 1, startHour: 0}.build(),
				broadcast{name: daily, description: "港町の朝の様子を、霧笛の音とともにお届けする番組です。", serviceID: 1, startHour: 24}.build(),
			},
			want: []outcome{keep, keep},
		},
		{
			name: "a simulcast",
			broadcasts: []*episode.Broadcast{
				broadcast{name: daily, serviceID: 1, startHour: 0}.build(), broadcast{name: daily, serviceID: 2, startHour: 0, startMinute: 10}.build(),
				broadcast{name: daily, serviceID: 1, startHour: 24}.build(),
			},
			want: []outcome{keep, {recorded: false, instead: 0}, keep},
		},
		{
			name: "back to back",
			broadcasts: []*episode.Broadcast{
				broadcast{name: daily, serviceID: 1, startHour: 0}.build(), broadcast{name: daily, serviceID: 1, startHour: 0, startMinute: 30}.build(),
			},
			want: []outcome{keep, keep},
		},
		{
			name: "chained through an overlapping one",
			broadcasts: []*episode.Broadcast{
				broadcast{name: daily, serviceID: 1, startHour: 0}.build(), broadcast{name: daily, serviceID: 2, startHour: 0, startMinute: 20}.build(),
				broadcast{name: daily, serviceID: 3, startHour: 0, startMinute: 40}.build(),
			},
			want: []outcome{keep, keep, keep},
		},
		{
			name:       "recorded on the day before",
			broadcasts: []*episode.Broadcast{broadcast{name: daily, serviceID: 1, startHour: 24}.build()},
			recorded:   []*episode.Recorded{recordedAt(daily, 0, 0)},
			want:       []outcome{keep},
		},
		{
			name:       "recorded at the same time",
			broadcasts: []*episode.Broadcast{broadcast{name: daily, serviceID: 1, startHour: 24}.build()},
			recorded:   []*episode.Recorded{recordedAt(daily, 0, 0), recordedAt(daily, 23, 50)},
			want:       []outcome{recorded},
		},
		{
			name:       "the number of the serial in parentheses",
			broadcasts: []*episode.Broadcast{broadcast{name: serial51, serviceID: 1, startHour: 5}.build()},
			recorded:   []*episode.Recorded{recordedAt(serial51, 0, 0)},
			want:       []outcome{recorded},
		},
		{
			name:       "the year in parentheses",
			broadcasts: []*episode.Broadcast{broadcast{name: work + "（２０２６）「あさの霧笛」", serviceID: 1, startHour: 24}.build()},
			recorded:   []*episode.Recorded{recordedAt(work+"（２０２６）「あさの霧笛」", 0, 0)},
			want:       []outcome{keep},
		},
		{
			name:       "the first year in parentheses",
			broadcasts: []*episode.Broadcast{broadcast{name: work + "（1900）「あさの霧笛」", serviceID: 1, startHour: 24}.build()},
			recorded:   []*episode.Recorded{recordedAt(work+"（1900）「あさの霧笛」", 0, 0)},
			want:       []outcome{keep},
		},
		{
			name:       "the last year in parentheses",
			broadcasts: []*episode.Broadcast{broadcast{name: work + "（2099）「あさの霧笛」", serviceID: 1, startHour: 24}.build()},
			recorded:   []*episode.Recorded{recordedAt(work+"（2099）「あさの霧笛」", 0, 0)},
			want:       []outcome{keep},
		},
		{
			name:       "the year and the number of the serial in parentheses",
			broadcasts: []*episode.Broadcast{broadcast{name: work + "（2026）（51）「あさの霧笛」", serviceID: 1, startHour: 24}.build()},
			recorded:   []*episode.Recorded{recordedAt(work+"（2026）（51）「あさの霧笛」", 0, 0)},
			want:       []outcome{recorded},
		},
		{
			name:       "recorded on the day before as the same episode by the anime",
			broadcasts: []*episode.Broadcast{linked(broadcast{name: daily, serviceID: 1, startHour: 24}, 3)},
			recorded:   []*episode.Recorded{linkedRecording(daily, 3)},
			want:       []outcome{recorded},
		},
		{
			name: "the same episode by the anime",
			broadcasts: []*episode.Broadcast{
				linked(broadcast{name: daily, serviceID: 1, startHour: 0}, 3), linked(broadcast{name: daily, serviceID: 2, startHour: 24}, 3),
				linked(broadcast{name: daily, serviceID: 1, startHour: 48}, 4),
			},
			want: []outcome{keep, {recorded: false, instead: 0}, keep},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := []outcome{}
			for _, d := range episode.Resolve(tt.broadcasts, tt.recorded) {
				got = append(got, outcome{recorded: d.Recorded != nil, instead: slices.Index(tt.broadcasts, d.Instead)})
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestResolveUnnumbered は、複数のエピソードをまとめた放送と小数の話数の放送を、最初の話数のエピソードとみなさず、録ることを確認する。
func TestResolveUnnumbered(t *testing.T) {
	t.Parallel()

	const ep1 = work + " #1"
	for _, tt := range unnumberedTitles() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			name := tt.name
			resolve := func(target *episode.Broadcast, others []*episode.Broadcast, recorded ...*episode.Source) *episode.Decision {
				r := make([]*episode.Recorded, 0, len(recorded))
				for _, src := range recorded {
					r = append(r, &episode.Recorded{Episode: episode.Parse(src)})
				}

				return episode.Resolve(append([]*episode.Broadcast{target}, others...), r)[0]
			}
			keep := &episode.Decision{Recorded: nil, Instead: nil}
			target := broadcast{name: name, serviceID: 1, startHour: 24}
			plain := broadcast{name: ep1, serviceID: 2, startHour: 0}
			described := broadcast{name: name, description: "#1「始まりの朝」", serviceID: 1, startHour: 24}

			assert.Equal(t, keep, resolve(target.build(), nil, &episode.Source{Name: ep1}), "recorded")
			assert.Equal(t, keep, resolve(target.build(), []*episode.Broadcast{plain.build()}), "an earlier broadcast")
			assert.Equal(t, keep, resolve(described.build(), nil, &episode.Source{Name: ep1 + "「始まりの朝」"}), "a summary with the first episode")

			// 1 話だけの放送と時間が重なっても、話数を書かない同時放送とはみなさない。
			plain.startHour, plain.satellite = 24, true
			assert.Equal(t, keep, resolve(target.build(), []*episode.Broadcast{plain.build()}), "an overlapping broadcast")
		})
	}
}

// TestResolveRepeatedUnnumbered は、複数の話数か小数の話数を書いた放送の再放送を、書いてある話数を読み取れるときだけ、同じエピソードとすることを確認する。
// 読み取れないときは、同時の放送だけをまとめ、再放送も録る。
func TestResolveRepeatedUnnumbered(t *testing.T) {
	t.Parallel()

	for _, tt := range unnumberedTitles() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repeat := broadcast{name: tt.name, serviceID: 1, startHour: 24}
			broadcasts := []*episode.Broadcast{
				broadcast{name: tt.name, serviceID: 1, startHour: 0}.build(),
				broadcast{name: tt.name, serviceID: 2, startHour: 0}.build(),
				repeat.build(),
			}
			recorded := []*episode.Recorded{{Episode: episode.Parse(&episode.Source{Name: tt.name})}}
			keep := &episode.Decision{Recorded: nil, Instead: nil}
			simulcast := &episode.Decision{Recorded: nil, Instead: broadcasts[0]}
			wantRepeat, wantRecorded := keep, keep
			if tt.comparable {
				wantRepeat, wantRecorded = simulcast, &episode.Decision{Recorded: recorded[0], Instead: nil}
			}

			assert.Equal(t, []*episode.Decision{keep, simulcast, wantRepeat}, episode.Resolve(broadcasts, nil))
			assert.Equal(t, []*episode.Decision{wantRecorded}, episode.Resolve([]*episode.Broadcast{repeat.build()}, recorded))
		})
	}
}

// TestResolveChain は、話数が 1 つの放送も、複数の話数を書いた放送も、互いに同じエピソードとみなせない組があれば、どれもまとめないことを確認する。
func TestResolveChain(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		names []string
		// want は、代わりに録る放送の添字 (外さなければ -1)。
		want []int
	}{
		{
			name:  "stations write the numbers differently",
			names: []string{work + " #1~#3", work + "　第１話～第３話", work + "　＃０１～０３【一挙放送】"},
			want:  []int{-1, 0, 0},
		},
		{
			name:  "one station leaves out the arc",
			names: []string{work + " #1~#3", work + " 霧の港編 #1~#3"},
			want:  []int{-1, 0},
		},
		{
			name:  "different arcs through a title without an arc",
			names: []string{work + " #1~#3", work + " 霧の港編 #1~#3", work + " 星の丘編 #1~#3"},
			want:  []int{-1, -1, -1},
		},
		{
			name:  "different arcs with the same words after the numbers",
			names: []string{work + " #1~#3 一挙放送", work + " 霧の港編 #1~#3 一挙放送", work + " 星の丘編 #1~#3 一挙放送"},
			want:  []int{-1, -1, -1},
		},
		{
			name:  "one station leaves out the arc before the same words",
			names: []string{work + " #1~#3 一挙放送", work + " 霧の港編 #1~#3 一挙放送", work + " 霧の港編 #1~#3 一挙放送"},
			want:  []int{-1, 0, 0},
		},
		{
			name:  "different arcs of a single episode with the same words after the number",
			names: []string{work + " #1 一挙放送", work + " 霧の港編 #1 一挙放送", work + " 星の丘編 #1 一挙放送"},
			want:  []int{-1, -1, -1},
		},
		{
			name:  "different arcs of a single episode with the same subtitle",
			names: []string{work + " #1「霧笛」", work + " 霧の港編 #1「霧笛」", work + " 星の丘編 #1「霧笛」"},
			want:  []int{-1, -1, -1},
		},
		{
			name:  "broadcasts of one arc stay bundled next to a different arc",
			names: []string{work + " #1", work + " 霧の港編 #1", work + " 霧の港編 #1", work + " 星の丘編 #1"},
			want:  []int{-1, -1, 1, -1},
		},
		{
			name:  "one station leaves out the arc of a single episode",
			names: []string{work + " #1 一挙放送", work + " 霧の港編 #1 一挙放送", work + " 霧の港編 #1 一挙放送"},
			want:  []int{-1, 0, 0},
		},
		{
			name:  "different numbers next to each other",
			names: []string{work + " #1", work + " #1~#3", work + " #4~#6", work + " #1~#3", work + " #4"},
			want:  []int{-1, -1, -1, 1, -1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			broadcasts := make([]*episode.Broadcast, 0, len(tt.names))
			for i, name := range tt.names {
				broadcasts = append(broadcasts, broadcast{name: name, serviceID: int64(i + 1), startHour: i * 24}.build())
			}
			want := make([]*episode.Decision, 0, len(tt.want))
			for _, i := range tt.want {
				d := &episode.Decision{Recorded: nil, Instead: nil}
				if i >= 0 {
					d.Instead = broadcasts[i]
				}
				want = append(want, d)
			}
			assert.Equal(t, want, episode.Resolve(broadcasts, nil))
		})
	}
}

func TestResolveUnnumberedWithAnime(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		title string
		anime *episode.Anime
		// recorded は、録画済みのエピソード。
		recorded *episode.Source
		want     bool
	}{
		{
			// 最初の話数だけに結びついていても、番組名が複数のエピソードを書いていれば、その 1 話とみなさない。
			name:  "several episodes linked to the first one",
			title: work + " #1#2", anime: &episode.Anime{TID: 100, Count: 1},
			recorded: &episode.Source{Name: work + " #1", Anime: &episode.Anime{TID: 100, Count: 1}},
			want:     false,
		},
		{
			// 小数の話数から始まっていても、次の話数を書いていれば、最初の 1 話とみなさない。
			name:  "several episodes starting with a decimal one",
			title: work + " #1.5~#2", anime: &episode.Anime{TID: 100, Count: 1.5},
			recorded: &episode.Source{Name: work + " #1.5", Anime: &episode.Anime{TID: 100, Count: 1.5}},
			want:     false,
		},
		{
			name:  "a decimal episode linked to the same one",
			title: work + " #12.5", anime: &episode.Anime{TID: 100, Count: 12.5},
			recorded: &episode.Source{Name: work + "　第12.5話", Anime: &episode.Anime{TID: 100, Count: 12.5}},
			want:     true,
		},
		{
			name:  "a decimal episode against the whole one",
			title: work + " #12.5", anime: &episode.Anime{TID: 100, Count: 12.5},
			recorded: &episode.Source{Name: work + " #12"},
			want:     false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			target := &episode.Broadcast{
				Episode:   episode.Parse(&episode.Source{Name: tt.title, Anime: tt.anime}),
				ServiceID: 1, EventID: 1, StartAt: base(), EndAt: base().Add(time.Hour),
			}
			decision := episode.Resolve([]*episode.Broadcast{target}, []*episode.Recorded{{Episode: episode.Parse(tt.recorded)}})[0]
			assert.Equal(t, tt.want, decision.Recorded != nil)
		})
	}
}

// TestResolveUnnumberedNeighbors は、複数の話数か小数の話数を書いた放送を最初の話数の放送とみなさなくても、
// 周りの放送を、別のエピソードと取り違えて外さないことを確認する。
func TestResolveUnnumberedNeighbors(t *testing.T) {
	t.Parallel()

	const (
		weekly   = "港町の灯台で暮らす二人が、毎週一つずつ古い地図の謎を解いていく物語をお届けします。どうぞお楽しみに。"
		remaster = work + " リマスター #4"
	)
	type item struct {
		name, description string
		anime             *episode.Anime
	}
	anime := func(tid int32, count float64) *episode.Anime { return &episode.Anime{TID: tid, Count: count} }
	tests := []struct {
		name string
		// others は、target と同じ時刻に流れる放送。
		others, recorded []item
		target           item
	}{
		{
			name:     "the same numbers of another season with the same title",
			recorded: []item{{name: work + " #1・#2", anime: anime(100, 1)}},
			target:   item{name: work + " #1・#2", anime: anime(200, 1)},
		},
		{
			// 分割 2 クール目が、番組名では #1 から数え直す。
			name:     "the same numbers of the second half with the same title",
			recorded: []item{{name: work + " #1~#3", anime: anime(100, 1)}},
			target:   item{name: work + " #1~#3", anime: anime(100, 13)},
		},
		{
			// 結びつきのない放送は、録画済みの期とも、録っていない期とも、番組名が同じになる。
			name:     "another season on air with an unlinked broadcast after the first season was recorded",
			recorded: []item{{name: work + " #1・#2", anime: anime(100, 1)}},
			others:   []item{{name: work + " #1・#2"}},
			target:   item{name: work + " 第1話・第2話", anime: anime(200, 1)},
		},
		{
			name:     "a decimal episode of another season on air with an unlinked broadcast",
			recorded: []item{{name: work + " 第12.5話", anime: anime(100, 12.5)}},
			others:   []item{{name: work + " 第12.5話"}},
			target:   item{name: work + " 第12.5話", anime: anime(200, 12.5)},
		},
		{
			name:   "two seasons on air with an unlinked broadcast",
			others: []item{{name: work + " #1・#2", anime: anime(100, 1)}, {name: work + " #1・#2"}},
			target: item{name: work + " 第1話・第2話", anime: anime(200, 1)},
		},
		{
			name:   "two seasons on air whose numbers are not readable",
			others: []item{{name: work + " #1~#3一挙放送", anime: anime(100, 1)}},
			target: item{name: work + " #1~#3一挙放送", anime: anime(200, 1)},
		},
		{
			name:   "no number while a range and a single episode are on air",
			others: []item{{name: work + " #1~#3"}, {name: ep4}},
			target: item{name: work},
		},
		{
			name:   "no number while separated episodes and a single episode are on air",
			others: []item{{name: work + " #1 霧笛 #2 潮騒"}, {name: ep4}},
			target: item{name: work},
		},
		{
			name:   "no number while a decimal episode and a single episode are on air",
			others: []item{{name: work + " #3.5スペシャル"}, {name: ep4}},
			target: item{name: work},
		},
		{
			// 別の話数の放送と概要が同じなら毎週同じ番組紹介なので、概要の一致でシリーズ名の違いを緩めない。
			name:     "a weekly summary shared with a range",
			recorded: []item{{name: ep4, description: weekly}, {name: work + " #1~#3", description: weekly}},
			target:   item{name: remaster, description: weekly},
		},
		{
			name:     "a weekly summary shared with separated episodes",
			recorded: []item{{name: ep4, description: weekly}, {name: work + " #1 霧笛 #2 潮騒", description: weekly}},
			target:   item{name: remaster, description: weekly},
		},
		{
			name:     "a weekly summary shared with a decimal episode",
			recorded: []item{{name: ep4, description: weekly}, {name: work + " #3.5", description: weekly}},
			target:   item{name: remaster, description: weekly},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			parse := func(i item) *episode.Episode {
				return episode.Parse(&episode.Source{Name: i.name, Description: i.description, Anime: i.anime})
			}
			// 同じエピソードとみなされたら外されるよう、target のサービス ID を最も大きくする。
			broadcasts := []*episode.Broadcast{}
			for i, it := range append([]item{tt.target}, tt.others...) {
				broadcasts = append(broadcasts, &episode.Broadcast{
					Episode: parse(it), ServiceID: int64(100 - i), EventID: 1, StartAt: base(), EndAt: base().Add(time.Hour),
				})
			}
			recorded := []*episode.Recorded{}
			for _, it := range tt.recorded {
				recorded = append(recorded, &episode.Recorded{Episode: parse(it)})
			}
			assert.Equal(t, &episode.Decision{Recorded: nil, Instead: nil}, episode.Resolve(broadcasts, recorded)[0])
		})
	}
}
