package episode

import (
	"cmp"
	"slices"
	"time"
)

// Broadcast は、まとめる候補の放送。
type Broadcast struct {
	Episode   *Episode
	ServiceID int64
	EventID   int64
	StartAt   time.Time
	EndAt     time.Time
	// Captioned は、番組名に字幕付きのマークがあるかどうか。Satellite は、地上波でない局の放送かどうか。
	Captioned bool
	Satellite bool
	// Rejected は、割り当てで競合になり、録れない見込みの放送かどうか。
	Rejected bool
}

// Recorded は、録画済みのエピソード (録画履歴か、録画中の録画)。
type Recorded struct {
	Episode *Episode
	StartAt time.Time
	EndAt   time.Time
}

// Decision は、放送 1 本の扱い。どちらも nil なら、予約する。
type Decision struct {
	// Recorded は、録画済みのエピソードと同じなので外したときの、その録画。
	Recorded *Recorded
	// Instead は、同じエピソードを別の放送で録るので外したときの、その放送。
	Instead *Broadcast
}

// Resolve は、候補の放送を局をまたいで同じエピソードでまとめ、グループごとに 1 本だけを残す (設計書 4.4)。
// 返す値は broadcasts と同じ並びで、それぞれの扱いを表す。
// 毎週同じ概要は、候補と録画済みのエピソードを合わせて見分けるので、broadcasts と recorded のエピソードの指紋を書き換える。
func Resolve(broadcasts []*Broadcast, recorded []*Recorded) []*Decision {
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
	known, unknown := bundleKnown(broadcasts)
	known = splitDifferentAnime(broadcasts, known)
	unknown = attachUnknown(broadcasts, known, unknown)
	for _, bundle := range known {
		pick(broadcasts, markRecorded(broadcasts, bundle.members, recorded, decisions), decisions)
	}
	for _, members := range bundleUnknown(broadcasts, unknown) {
		pick(broadcasts, members, decisions)
	}

	return decisions
}

// bundle は、同じエピソードの放送の束。members は broadcasts の添字。
type bundle struct {
	members []int
}

// bundleKnown は、エピソードの分かる放送をまとめ、グループと、エピソードの分からない放送の添字を返す。
// 同じエピソードと判定されうる組 (forEachCandidatePair) だけを比較し、候補の数の 2 乗の大きさのものを作らない (#2397)。
func bundleKnown(broadcasts []*Broadcast) ([]*bundle, []int) {
	known, unknown := []int{}, []int{}
	for i, b := range broadcasts {
		if b.Episode.Known() {
			known = append(known, i)
		} else {
			unknown = append(unknown, i)
		}
	}

	// 確かに同じ組を推移的につなぐ。
	uf := newUnionFind(len(broadcasts))
	forEachCandidatePair(broadcasts, known, func(i, j int) {
		if certainlySame(broadcasts[i].Episode, broadcasts[j].Episode) {
			uf.union(i, j)
		}
	})
	clusters := uf.groups(known)
	clusterOf := make([]int, len(broadcasts))
	for x, cluster := range clusters {
		for _, i := range cluster {
			clusterOf[i] = x
		}
	}

	// どれか 1 組でも同じエピソードと判定される束どうしを相手とし、互いにつながる束の集まりが、どの 2 つも互いに相手のときだけまとめる。
	// 1 組でも相手でなければ、取り違えて録り逃すより 1 本多く録るほうを選び、どれもまとめない。
	// 相手の組は見つかった組だけを持つ。
	adjacent := map[[2]int]struct{}{}
	cuf := newUnionFind(len(clusters))
	forEachCandidatePair(broadcasts, known, func(i, j int) {
		x, y := clusterOf[i], clusterOf[j]
		if x == y {
			return
		}
		pair := [2]int{min(x, y), max(x, y)}
		if _, ok := adjacent[pair]; ok {
			return
		}
		if sameBroadcast(broadcasts[i], broadcasts[j]) {
			adjacent[pair] = struct{}{}
			cuf.union(x, y)
		}
	})
	// 集まりの中の相手の組の数が、集まりから 2 つの束を選ぶ選び方の数に等しければ、どの 2 つも互いに相手である。
	pairs := map[int]int{}
	for pair := range adjacent {
		pairs[cuf.find(pair[0])]++
	}
	indices := make([]int, len(clusters))
	for x := range indices {
		indices[x] = x
	}
	bundles := []*bundle{}
	for _, component := range cuf.groups(indices) {
		if pairs[cuf.find(component[0])] == len(component)*(len(component)-1)/2 {
			members := []int{}
			for _, x := range component {
				members = append(members, clusters[x]...)
			}
			bundles = append(bundles, &bundle{members: members})

			continue
		}
		for _, x := range component {
			bundles = append(bundles, &bundle{members: clusters[x]})
		}
	}

	return bundles, unknown
}

// splitDifferentAnime は、しょぼいカレンダーの作品か話数の違う放送が入った束を、1 本ずつに分ける。
// 番組名が同じ別の期の放送が、結びつきのない放送を介してつながったもので、どれが同じエピソードかを決められないからである。
func splitDifferentAnime(broadcasts []*Broadcast, bundles []*bundle) []*bundle {
	result := make([]*bundle, 0, len(bundles))
	for _, bu := range bundles {
		if !hasDifferentAnime(broadcasts, bu.members) {
			result = append(result, bu)

			continue
		}
		for _, i := range bu.members {
			result = append(result, &bundle{members: []int{i}})
		}
	}

	return result
}

// hasDifferentAnime は、members の複数の話数か小数の話数を書いた放送に、しょぼいカレンダーの作品か話数の違うものがあるかどうかを返す。
func hasDifferentAnime(broadcasts []*Broadcast, members []int) bool {
	var first *Episode
	for _, i := range members {
		ep := broadcasts[i].Episode
		if ep.irregularAnime() == nil {
			continue
		}
		if first == nil {
			first = ep
		}
		if differentAnime(first, ep) {
			return true
		}
	}

	return false
}

// forEachCandidatePair は、エピソードの分かる放送 known のうち、Same か certainlySame で同じエピソードと判定されうる組を、1 組につき 1 回ずつ f に渡す。
// どちらの判定も、両方にしょぼいカレンダーのエピソードがあれば、そのエピソードが等しい組だけを同じエピソードとする。
// そうでなければ、両方が番組名でエピソードが分かり、話数 (複数の話数や小数の話数も) が等しく、概要の指紋 (空でない)、シリーズ名、作品名 (空でない)、
// サブタイトル (空でない) のどれかが等しい組だけを同じエピソードとする。それぞれの値で放送を分け、同じ分け先の組だけを渡す。
func forEachCandidatePair(broadcasts []*Broadcast, known []int, f func(i, j int)) {
	byAnime := map[Anime][]int{}
	type titleKey struct {
		field     int
		number    int
		numbering string
		value     string
	}
	byTitle := map[titleKey][]int{}
	for _, i := range known {
		ep := broadcasts[i].Episode
		if ep.Anime != nil {
			byAnime[*ep.Anime] = append(byAnime[*ep.Anime], i)
		}
		if !ep.knownByTitle() {
			continue
		}
		for field, value := range titleFields(ep) {
			if value != nil {
				key := titleKey{field: field, number: ep.Number, numbering: ep.Numbering, value: *value}
				byTitle[key] = append(byTitle[key], i)
			}
		}
	}

	for _, members := range byAnime {
		forEachPair(members, f)
	}
	for key, members := range byTitle {
		forEachPair(members, func(i, j int) {
			a, b := broadcasts[i].Episode, broadcasts[j].Episode
			if a.Anime != nil && b.Anime != nil {
				// しょぼいカレンダーのエピソードで決まる組は、上で渡した。
				return
			}
			// 前の値でも同じ分け先に入る組は、そちらで渡したので、1 組を 2 回渡さない。
			fa, fb := titleFields(a), titleFields(b)
			for field := range key.field {
				if fa[field] != nil && fb[field] != nil && *fa[field] == *fb[field] {
					return
				}
			}
			f(i, j)
		})
	}
}

// titleFields は、番組名でエピソードの分かる放送を分ける値 (概要の指紋、シリーズ名、作品名、サブタイトル) を返す。空なら分けない値は nil にする。
func titleFields(ep *Episode) [4]*string {
	nonEmpty := func(s *string) *string {
		if *s == "" {
			return nil
		}

		return s
	}

	return [4]*string{nonEmpty(&ep.Fingerprint), &ep.Series, nonEmpty(&ep.Work), nonEmpty(&ep.Subtitle)}
}

// forEachPair は、members の組を、添字の小さいほうを先にして f に渡す。
func forEachPair(members []int, f func(i, j int)) {
	for x, i := range members {
		for _, j := range members[x+1:] {
			f(min(i, j), max(i, j))
		}
	}
}

// attachUnknown は、エピソードの分からない放送を、時間が重なり、作品名が完全に一致する放送を持つ束が 1 つだけなら、その束に入れる。
// 番組名にも概要にも話数を載せずに、別の局が話数を付けて流すエピソードと同じ時刻に流す局があるからである。
// 複数の話数か小数の話数を書いた放送も時間が重なり、作品名が一致すれば、どちらと同じ放送か決められないので、入れない。
// どの束にも入れなかった放送の添字を返す。
func attachUnknown(broadcasts []*Broadcast, bundles []*bundle, unknown []int) []int {
	// 入れる先になりうる放送を、作品名で分けておく。束に入れる放送はエピソードが分からないので、入れる先にはならない。
	type member struct {
		bundle *bundle
		index  int
	}
	byWork := map[string][]member{}
	for _, bu := range bundles {
		for _, i := range bu.members {
			if ep := broadcasts[i].Episode; ep.Work != "" {
				byWork[ep.Work] = append(byWork[ep.Work], member{bundle: bu, index: i})
			}
		}
	}

	irregular := map[string][]*Broadcast{}
	for _, b := range broadcasts {
		if ep := b.Episode; ep.Work != "" && (ep.Several || ep.Decimal) {
			irregular[ep.Work] = append(irregular[ep.Work], b)
		}
	}

	rest := []int{}
	for _, u := range unknown {
		ub := broadcasts[u]
		var target *bundle
		count := 0
		if ub.Episode.Work != "" && !ub.Episode.Special {
			// 同じ束の放送は続けて並ぶので、直前に数えた束と違うときだけ数える。
			for _, m := range byWork[ub.Episode.Work] {
				if m.bundle != target && attachable(ub, broadcasts[m.index]) {
					target = m.bundle
					count++
				}
			}
		}
		if count != 1 || slices.ContainsFunc(irregular[ub.Episode.Work], func(b *Broadcast) bool { return overlaps(ub, b) }) {
			rest = append(rest, u)

			continue
		}
		target.members = append(target.members, u)
	}

	return rest
}

func attachable(u, b *Broadcast) bool {
	return b.Episode.Known() && !b.Episode.Special && b.Episode.Work == u.Episode.Work && overlaps(u, b)
}

// bundleUnknown は、残ったエピソードの分からない放送を、飾りのマークを除いて揃えた番組名ごとに分け、時間が重なるものだけをまとめる。
// 時刻をまたいではまとめない。まとめると、毎日の「ニュース」が初回しか録れなくなる。2 本以上のグループだけを返す。
// 間の放送を介してつながるだけで、どれかの組が重ならないグループと、しょぼいカレンダーの作品か話数の違う放送が入ったグループは、まとめない。
// エピソードが分からないので、どれも録る。
func bundleUnknown(broadcasts []*Broadcast, unknown []int) [][]int {
	byKey := map[string][]int{}
	for _, i := range unknown {
		if key := broadcasts[i].Episode.Key; key != "" {
			byKey[key] = append(byKey[key], i)
		}
	}
	uf := newUnionFind(len(broadcasts))
	for _, members := range byKey {
		// 始まりの順に並べ、終わるまでに始まる放送とだけ比較する。
		sorted := slices.Clone(members)
		slices.SortStableFunc(sorted, func(i, j int) int { return broadcasts[i].StartAt.Compare(broadcasts[j].StartAt) })
		for x, i := range sorted {
			for _, j := range sorted[x+1:] {
				if !broadcasts[j].StartAt.Before(broadcasts[i].EndAt) {
					break
				}
				if overlaps(broadcasts[i], broadcasts[j]) {
					uf.union(i, j)
				}
			}
		}
	}
	result := [][]int{}
	for _, members := range uf.groups(unknown) {
		if len(members) >= 2 && allOverlap(broadcasts, members) && !hasDifferentAnime(broadcasts, members) {
			result = append(result, members)
		}
	}

	return result
}

// allOverlap は、members のどの 2 本も時間が重なるかどうかを返す。
func allOverlap(broadcasts []*Broadcast, members []int) bool {
	for x, i := range members {
		for _, j := range members[x+1:] {
			if !overlaps(broadcasts[i], broadcasts[j]) {
				return false
			}
		}
	}

	return true
}

func overlaps(a, b *Broadcast) bool {
	return periodsOverlap(a.StartAt, a.EndAt, b.StartAt, b.EndAt)
}

func periodsOverlap(aStart, aEnd, bStart, bEnd time.Time) bool {
	return aStart.Before(bEnd) && bStart.Before(aEnd)
}

// sameBroadcast は、2 本の放送が同じエピソードかどうかを返す。
func sameBroadcast(a, b *Broadcast) bool {
	return (!needsOverlap(a.Episode, b.Episode) || overlaps(a, b)) && Same(a.Episode, b.Episode)
}

// alreadyRecorded は、放送 b のエピソードが、録画済みのエピソード r と同じかどうかを返す。
func alreadyRecorded(b *Broadcast, r *Recorded) bool {
	if needsOverlap(b.Episode, r.Episode) && !periodsOverlap(b.StartAt, b.EndAt, r.StartAt, r.EndAt) {
		return false
	}

	return Same(b.Episode, r.Episode)
}

// markRecorded は、束のどれかと同じエピソードを録画済みなら、束の放送を「録画済み」として外し、外さなかった放送の添字を返す。
// 番組名が同じでも、しょぼいカレンダーの作品か話数が録画済みのエピソードと違う放送は、束のほかの放送と一緒に外さない。
func markRecorded(broadcasts []*Broadcast, members []int, recorded []*Recorded, decisions []*Decision) []int {
	r := findRecorded(broadcasts, members, recorded)
	if r == nil {
		return members
	}
	rest := []int{}
	for _, i := range members {
		ep := broadcasts[i].Episode
		if !differentAnime(ep, r.Episode) {
			decisions[i].Recorded = r

			continue
		}
		// 束の中で最初に見つかった録画とは違っても、ほかの録画とは同じかもしれない。
		if own := findRecorded(broadcasts, []int{i}, recorded); own != nil {
			decisions[i].Recorded = own

			continue
		}
		rest = append(rest, i)
	}

	return rest
}

// findRecorded は、束のエピソードの分かる放送のどれかと同じ、録画済みのエピソードを返す。無ければ nil。
func findRecorded(broadcasts []*Broadcast, members []int, recorded []*Recorded) *Recorded {
	for _, i := range members {
		if !broadcasts[i].Episode.Known() {
			continue
		}
		for _, r := range recorded {
			if r.Episode.Known() && alreadyRecorded(broadcasts[i], r) {
				return r
			}
		}
	}

	return nil
}

// pick は、束から 1 本を選び、選ばなかった放送を「別の放送で録る」として外す。
// 選んだ放送が競合で録れない見込みなら、それも予約したまま残し、残りから同じ手順でもう 1 本選ぶ (空けば録れるからである)。
func pick(broadcasts []*Broadcast, members []int, decisions []*Decision) {
	if len(members) < 2 {
		return
	}
	remaining := slices.Clone(members)
	slices.SortFunc(remaining, func(i, j int) int { return compareStart(broadcasts[i], broadcasts[j]) })
	var chosen *Broadcast
	for len(remaining) > 0 {
		first := broadcasts[remaining[0]]
		best := -1
		for x, i := range remaining {
			if x > 0 && !overlaps(first, broadcasts[i]) {
				continue
			}
			if best < 0 || comparePreference(broadcasts[i], broadcasts[remaining[best]]) < 0 {
				best = x
			}
		}
		chosen = broadcasts[remaining[best]]
		remaining = slices.Delete(remaining, best, best+1)
		if !chosen.Rejected {
			break
		}
	}
	for _, i := range remaining {
		decisions[i].Instead = chosen
	}
}

func compareStart(a, b *Broadcast) int {
	return cmp.Or(a.StartAt.Compare(b.StartAt), cmp.Compare(a.ServiceID, b.ServiceID), cmp.Compare(a.EventID, b.EventID))
}

// comparePreference は、一番早い放送と時間が重なる放送から 1 本を選ぶ順 (字幕付き、衛星、開始の早さ、サービス ID、番組 ID)。
func comparePreference(a, b *Broadcast) int {
	return cmp.Or(compareTrue(a.Captioned, b.Captioned), compareTrue(a.Satellite, b.Satellite), compareStart(a, b))
}

// compareTrue は、true を先にする。
func compareTrue(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	default:
		return 1
	}
}

// unionFind は、素集合。
type unionFind struct {
	parent []int
}

func newUnionFind(n int) *unionFind {
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}

	return &unionFind{parent: parent}
}

func (u *unionFind) find(i int) int {
	for u.parent[i] != i {
		u.parent[i] = u.parent[u.parent[i]]
		i = u.parent[i]
	}

	return i
}

func (u *unionFind) union(i, j int) {
	ri, rj := u.find(i), u.find(j)
	if ri != rj {
		u.parent[max(ri, rj)] = min(ri, rj)
	}
}

// groups は、members を同じ集合ごとに分ける。集合の並びと集合の中の並びは、members での最初の出現の順。
func (u *unionFind) groups(members []int) [][]int {
	index := map[int]int{}
	result := [][]int{}
	for _, i := range members {
		root := u.find(i)
		x, ok := index[root]
		if !ok {
			x = len(result)
			index[root] = x
			result = append(result, []int{})
		}
		result[x] = append(result[x], i)
	}

	return result
}
