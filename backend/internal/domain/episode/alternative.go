package episode

// Alternatives は、broadcasts のうち、放送 target と同じエピソードの、別の放送を返す (設計書 4.4、#3275)。並びは broadcasts と同じ。
// 同じエピソードと判定できた放送だけを返す。エピソードが読めない放送は、番組名が同じでも返さない。
//
// 毎週同じ概要を見分けるので、broadcasts には、target のシリーズのほかの話数の放送も入れる。broadcasts と target のエピソードの指紋を書き換える。
func Alternatives(target *Broadcast, broadcasts []*Broadcast) []*Broadcast {
	episodes := make([]*Episode, 0, len(broadcasts)+1)
	episodes = append(episodes, target.Episode)
	for _, b := range broadcasts {
		episodes = append(episodes, b.Episode)
	}
	SuppressWeeklySummaries(episodes)

	result := []*Broadcast{}
	if !target.Episode.Known() {
		return result
	}
	for _, b := range broadcasts {
		if b.ServiceID == target.ServiceID && b.EventID == target.EventID {
			continue
		}
		if b.Episode.Known() && sameBroadcast(target, b) {
			result = append(result, b)
		}
	}

	return result
}
