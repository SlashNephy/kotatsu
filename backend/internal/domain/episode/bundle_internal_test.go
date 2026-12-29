package episode

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestResolveWithoutAllPairs は、候補を作品名などで分けてから比較するまとめ方を確認する (#2397)。
// 候補が多くても、候補の数の 2 乗の大きさのものを作らないこと、すべての組を比較するまとめ方 (#2397 の前の実装) と同じ結果を返すことを見る。
func TestResolveWithoutAllPairs(t *testing.T) {
	// 2 乗の大きさのものを作ると、全局に当たるルールで neko がメモリ不足で落ちる。1 万本で、2 乗の行列 (1 億バイト) より十分に小さく収まることを見る。
	// 計測はプロセス全体の確保の量を読むので、t.Parallel を呼ぶ前に済ませる。呼ぶまでは、ほかのテストは並べて走らない。
	const n = 10000
	broadcasts := manyBroadcasts(n)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	decisions := Resolve(broadcasts, []*Recorded{})
	runtime.ReadMemStats(&after)
	assert.Len(t, decisions, n)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(32<<20))

	t.Parallel()

	tests := []struct {
		name  string
		seed  int64
		cases int
	}{
		{name: "seed 1", seed: 1, cases: 3000},
		{name: "seed 2", seed: 2, cases: 3000},
		{name: "seed 3", seed: 3, cases: 3000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := &numbers{state: tt.seed}
			cov := &allPairsCoverage{}
			for c := range tt.cases {
				broadcasts, recorded := randomCandidates(r)
				want := outcomes(cloneCandidates(broadcasts, recorded), resolveAllPairs, cov)
				got := outcomes(cloneCandidates(broadcasts, recorded), func(b []*Broadcast, rec []*Recorded, _ *allPairsCoverage) []*Decision {
					return Resolve(b, rec)
				}, nil)
				require.Equal(t, want, got, "case %d", c)
			}
			// 生成した候補でまとめ方の分かれ道をどれも通ったことを確認する。通らなければ、結果を比較しても意味がない。
			assert.Positive(t, cov.merged, "bundles merged from several clusters")
			assert.Positive(t, cov.notClique, "components that are not mutually the same")
			assert.Positive(t, cov.attached, "unknown episodes attached to a bundle")
			assert.Positive(t, cov.unknownBundled, "unknown episodes bundled together")
			assert.Positive(t, cov.unknownNotClique, "unknown episodes chained but not bundled")
			assert.Positive(t, cov.recorded, "bundles already recorded")
		})
	}
}

// BenchmarkResolve は、候補の数ごとに、まとめ方 1 回の時間とメモリを計測する (#2397)。
func BenchmarkResolve(b *testing.B) {
	for _, n := range []int{1000, 5000, 24000} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			// 概要の指紋が空なので、Resolve は候補を書き換えない。同じ候補を使い回す。
			broadcasts := manyBroadcasts(n)
			for b.Loop() {
				Resolve(broadcasts, []*Recorded{})
			}
		})
	}
}

// manyBroadcasts は、全局に当たる広いルールに一致した 1 週間ぶんほどの候補を n 本作る。
// 40 局が 30 分ごとに流し、半分は話数の分かるエピソード、半分はエピソードの分からない番組にする。
func manyBroadcasts(n int) []*Broadcast {
	broadcasts := make([]*Broadcast, 0, n)
	for i := range n {
		start := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC).Add(time.Duration(i/40) * 30 * time.Minute)
		ep := &Episode{}
		if i%2 == 0 {
			work := fmt.Sprintf("作品%d", (i/2)%500)
			ep.Series, ep.Work, ep.Core, ep.Key = work, work, work, work
			ep.Number = (i/1000)%12 + 1
		} else {
			ep.Key = fmt.Sprintf("番組%d", (i/2)%700)
		}
		broadcasts = append(broadcasts, &Broadcast{
			Episode: ep, ServiceID: int64(i % 40), EventID: int64(i), StartAt: start, EndAt: start.Add(30 * time.Minute),
		})
	}

	return broadcasts
}

// candidates は、比較する候補の組。
type candidates struct {
	broadcasts []*Broadcast
	recorded   []*Recorded
}

func cloneCandidates(broadcasts []*Broadcast, recorded []*Recorded) *candidates {
	c := &candidates{broadcasts: make([]*Broadcast, 0, len(broadcasts)), recorded: make([]*Recorded, 0, len(recorded))}
	for _, b := range broadcasts {
		clone := *b
		ep := *b.Episode
		clone.Episode = &ep
		c.broadcasts = append(c.broadcasts, &clone)
	}
	for _, r := range recorded {
		ep := *r.Episode
		c.recorded = append(c.recorded, &Recorded{Episode: &ep, StartAt: r.StartAt, EndAt: r.EndAt})
	}

	return c
}

// outcome は、放送 1 本の扱いを、添字で表したもの。外さなければ -1。
type outcome struct {
	recorded int
	instead  int
}

func outcomes(c *candidates, resolve func([]*Broadcast, []*Recorded, *allPairsCoverage) []*Decision, cov *allPairsCoverage) []outcome {
	decisions := resolve(c.broadcasts, c.recorded, cov)
	result := make([]outcome, 0, len(decisions))
	for _, d := range decisions {
		o := outcome{recorded: -1, instead: -1}
		for i, r := range c.recorded {
			if d.Recorded == r {
				o.recorded = i
			}
		}
		for i, b := range c.broadcasts {
			if d.Instead == b {
				o.instead = i
			}
		}
		result = append(result, o)
	}

	return result
}

// numbers は、シードから決まった並びの数を返す線形合同法。比較した入力を、同じシードで作り直せる。
type numbers struct {
	state int64
}

// IntN は、0 以上 n 未満の数を返す。下の位は周期が短いので、上の位を使う。
func (r *numbers) IntN(n int) int {
	r.state = r.state*6364136223846793005 + 1442695040888963407

	return int(((r.state >> 33) & (1<<30 - 1)) % int64(n))
}

// randomCandidates は、同じエピソードの判定の分かれ道に当たるよう、少ない種類の値を組み合わせた候補を作る。
// 番組名から読まずにエピソードを直に作り、作品名の包含、芯、毎週同じ概要、しょぼいカレンダーのエピソード、長さが 0 以下の放送も混ぜる。
func randomCandidates(r *numbers) ([]*Broadcast, []*Recorded) {
	pickString := func(values ...string) string { return values[r.IntN(len(values))] }
	animes := []*Anime{{TID: 1, Count: 1}, {TID: 1, Count: 2}, {TID: 2, Count: 1}}
	randomEpisode := func() *Episode {
		ep := &Episode{
			Series:            pickString("", "ab", "abcd", "abcdx", "xabcdy", "zz2", "zz3"),
			Work:              pickString("", "ab", "abcd", "zz"),
			Arc:               pickString("", "", "a1", "a2"),
			HasSeason:         r.IntN(4) == 0,
			Core:              pickString("", "ab", "abcd", "zz2"),
			Number:            r.IntN(4),
			Numbering:         "",
			Several:           false,
			Decimal:           false,
			Subtitle:          pickString("", "", "s1", "s2"),
			UncertainSubtitle: r.IntN(3) == 0,
			Fingerprint:       pickString("", "", "fp1", "fp2", "fpx"),
			Key:               pickString("", "k1", "k1", "k2"),
			Special:           r.IntN(8) == 0,
			Anime:             nil,
			SeveralAnime:      nil,
		}
		if r.IntN(4) == 0 {
			ep.Number, ep.Numbering, ep.Several = 0, pickString("1~2", "1~3"), true
		}
		if r.IntN(4) == 0 {
			a := *animes[r.IntN(len(animes))]
			if ep.Several {
				ep.SeveralAnime = &a
			} else {
				ep.Anime = &a
			}
		}

		return ep
	}

	base := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	n := r.IntN(25) + 1
	broadcasts := make([]*Broadcast, 0, n)
	for i := range n {
		// 時刻は分の単位でずらし、長さが 0 や負の放送も混ぜる。
		start := base.Add(time.Duration(r.IntN(90)) * time.Minute)
		broadcasts = append(broadcasts, &Broadcast{
			Episode:   randomEpisode(),
			ServiceID: int64(r.IntN(5) + 1),
			EventID:   int64(i),
			StartAt:   start,
			EndAt:     start.Add(time.Duration(r.IntN(75)-15) * time.Minute),
			Captioned: r.IntN(3) == 0,
			Satellite: r.IntN(3) == 0,
			Rejected:  r.IntN(5) == 0,
		})
	}
	m := r.IntN(3)
	recorded := make([]*Recorded, 0, m)
	for range m {
		start := base.Add(time.Duration(r.IntN(90)) * time.Minute)
		recorded = append(recorded, &Recorded{Episode: randomEpisode(), StartAt: start, EndAt: start.Add(time.Duration(r.IntN(75)-15) * time.Minute)})
	}

	return broadcasts, recorded
}

// allPairsCoverage は、すべての組を比較するまとめ方が通った分かれ道を数える。
type allPairsCoverage struct {
	merged, notClique, attached, unknownBundled, unknownNotClique, recorded int
}

// 以下は #2397 の前の、候補のすべての組を比較し、候補の数の 2 乗の行列を作るまとめ方。結果を比較する基準にだけ使う。

func resolveAllPairs(broadcasts []*Broadcast, recorded []*Recorded, cov *allPairsCoverage) []*Decision {
	episodes := make([]*Episode, 0, len(broadcasts)+len(recorded))
	for _, b := range broadcasts {
		episodes = append(episodes, b.Episode)
	}
	for _, r := range recorded {
		episodes = append(episodes, r.Episode)
	}
	SuppressWeeklySummaries(episodes)

	decisions := make([]*Decision, len(broadcasts))
	for i := range decisions {
		decisions[i] = &Decision{Recorded: nil, Instead: nil}
	}
	known, unknown := bundleKnownAllPairs(broadcasts, cov)
	known = splitDifferentAnime(broadcasts, known)
	unknown = attachUnknownAllPairs(broadcasts, known, unknown, cov)
	for _, bundle := range known {
		rest := markRecorded(broadcasts, bundle.members, recorded, decisions)
		if len(rest) < len(bundle.members) {
			cov.recorded++
		}
		pick(broadcasts, rest, decisions)
	}
	for _, members := range bundleUnknownAllPairs(broadcasts, unknown, cov) {
		pick(broadcasts, members, decisions)
	}

	return decisions
}

func bundleKnownAllPairs(broadcasts []*Broadcast, cov *allPairsCoverage) ([]*bundle, []int) {
	known, unknown := []int{}, []int{}
	for i, b := range broadcasts {
		if b.Episode.Known() {
			known = append(known, i)
		} else {
			unknown = append(unknown, i)
		}
	}

	uf := newUnionFind(len(broadcasts))
	for x, i := range known {
		for _, j := range known[x+1:] {
			if certainlySame(broadcasts[i].Episode, broadcasts[j].Episode) {
				uf.union(i, j)
			}
		}
	}
	clusters := uf.groups(known)

	adjacent := make([][]bool, len(clusters))
	for x := range clusters {
		adjacent[x] = make([]bool, len(clusters))
	}
	cuf := newUnionFind(len(clusters))
	for x := range clusters {
		for y := x + 1; y < len(clusters); y++ {
			if anySameAllPairs(broadcasts, clusters[x], clusters[y]) {
				adjacent[x][y], adjacent[y][x] = true, true
				cuf.union(x, y)
			}
		}
	}
	indices := make([]int, len(clusters))
	for x := range indices {
		indices[x] = x
	}
	bundles := []*bundle{}
	for _, component := range cuf.groups(indices) {
		if isCliqueAllPairs(component, adjacent) {
			if len(component) >= 2 {
				cov.merged++
			}
			members := []int{}
			for _, x := range component {
				members = append(members, clusters[x]...)
			}
			bundles = append(bundles, &bundle{members: members})

			continue
		}
		cov.notClique++
		for _, x := range component {
			bundles = append(bundles, &bundle{members: clusters[x]})
		}
	}

	return bundles, unknown
}

func anySameAllPairs(broadcasts []*Broadcast, a, b []int) bool {
	for _, i := range a {
		for _, j := range b {
			if sameBroadcast(broadcasts[i], broadcasts[j]) {
				return true
			}
		}
	}

	return false
}

func isCliqueAllPairs(component []int, adjacent [][]bool) bool {
	for x, i := range component {
		for _, j := range component[x+1:] {
			if !adjacent[i][j] {
				return false
			}
		}
	}

	return true
}

func attachUnknownAllPairs(broadcasts []*Broadcast, bundles []*bundle, unknown []int, cov *allPairsCoverage) []int {
	rest := []int{}
	for _, u := range unknown {
		ub := broadcasts[u]
		var target *bundle
		count := 0
		if ub.Episode.Work != "" && !ub.Episode.Special {
			for _, bu := range bundles {
				for _, i := range bu.members {
					if attachable(ub, broadcasts[i]) {
						target = bu
						count++

						break
					}
				}
			}
		}
		for _, b := range broadcasts {
			// 複数の話数か小数の話数を書いた放送と、どちらと同じか決められなければ、入れない。
			if (b.Episode.Several || b.Episode.Decimal) && b.Episode.Work == ub.Episode.Work && overlaps(ub, b) {
				count = 0
			}
		}
		if count != 1 {
			rest = append(rest, u)

			continue
		}
		cov.attached++
		target.members = append(target.members, u)
	}

	return rest
}

func bundleUnknownAllPairs(broadcasts []*Broadcast, unknown []int, cov *allPairsCoverage) [][]int {
	uf := newUnionFind(len(broadcasts))
	adjacent := make([][]bool, len(broadcasts))
	for i := range adjacent {
		adjacent[i] = make([]bool, len(broadcasts))
	}
	for x, i := range unknown {
		for _, j := range unknown[x+1:] {
			a, b := broadcasts[i], broadcasts[j]
			if a.Episode.Key != "" && a.Episode.Key == b.Episode.Key && overlaps(a, b) {
				uf.union(i, j)
				adjacent[i][j], adjacent[j][i] = true, true
			}
		}
	}
	result := [][]int{}
	for _, members := range uf.groups(unknown) {
		if len(members) < 2 {
			continue
		}
		if !isCliqueAllPairs(members, adjacent) {
			cov.unknownNotClique++

			continue
		}
		if hasDifferentAnime(broadcasts, members) {
			continue
		}
		cov.unknownBundled++
		result = append(result, members)
	}

	return result
}
