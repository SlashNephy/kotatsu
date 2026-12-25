package epg

import (
	"cmp"
	"slices"
	"time"
)

// slot は、番組の放送時間。Undecided なら終わりが未定で、End を使わない。
type slot struct {
	Start     time.Time
	End       time.Time
	Undecided bool
}

// covers は、番組が時刻 t に放送しているかどうか (開始が t と同じか前で、終わりが t より後か未定か) を返す。
func (s slot) covers(t time.Time) bool {
	return !s.Start.After(t) && (s.Undecided || s.End.After(t))
}

// inferEnd は、開始が start の終了時刻が未定の番組が上流から消えたときの終わりを、上流の番組 upstream から推し量る (設計書 3.3、#2910)。
// 上流の番組のうち now に放送しているものから、隙間なく続く番組を start より後までさかのぼり、その先頭の開始を返す。
// now に放送している番組がないか、start と同じか前に始まったときは、start より後で now までに始まる番組のうち最も早いものの開始を返す。
// それもなければ now を返す。
func inferEnd(start time.Time, upstream []slot, now time.Time) time.Time {
	var anchor *slot
	for i := range upstream {
		s := &upstream[i]
		if s.covers(now) && (anchor == nil || s.Start.After(anchor.Start)) {
			anchor = s
		}
	}
	if anchor != nil && anchor.Start.After(start) {
		first := anchor.Start
		for {
			previous := false
			for _, s := range upstream {
				if !s.Undecided && s.End.Equal(first) && s.Start.After(start) && s.Start.Before(first) {
					first, previous = s.Start, true

					break
				}
			}
			if !previous {
				return first
			}
		}
	}

	end := now
	for _, s := range upstream {
		if s.Start.After(start) && s.Start.Before(end) {
			end = s.Start
		}
	}

	return end
}

// notBroadcast は、開始が start の放送の始まった番組が上流から消えたときに、差し替えられて放送されなかったとみなすかどうかを返す (設計書 3.3、#2910)。
// upstream は上流の番組、stored は上流から消えた後も DB に残っている番組 (消えた時刻で終わらせた終了時刻の決まった番組を除く)。どちらも消えた番組自身を含まない。
// ほかの番組が start に放送していれば、放送されなかったとみなす。DB にだけ残る番組は、互いに消し合わないよう、start より前に始まったものだけを数える。
func notBroadcast(start time.Time, upstream, stored []slot) bool {
	for _, s := range upstream {
		if s.covers(start) {
			return true
		}
	}
	for _, s := range stored {
		if s.Start.Before(start) && s.covers(start) {
			return true
		}
	}

	return false
}

// slot は、番組の放送時間を返す。
func (p *program) slot() slot {
	return slot{Start: p.StartAt, End: p.EndAt, Undecided: p.EndUndecided}
}

// vanishedPlan は、上流から消えた番組のうち、放送の始まった番組の扱い (設計書 3.3、#2910)。
type vanishedPlan struct {
	// notBroadcast は、放送されなかったとみなす番組。予約か録画がなければ削除する。
	notBroadcast []*program
	// ends は、終了時刻が未定の番組の、推し量った終わり。
	ends map[programKey]time.Time
}

// planVanished は、上流から消えた番組 vanished の扱いを決める。upstream は、サービスごとの上流の番組の放送時間。
// 先に終了時刻が未定の番組の終わりを推し量り、その終わりで、放送されなかったかを判断する。
func planVanished(vanished []*program, upstream map[int64][]slot, now time.Time) *vanishedPlan {
	plan := &vanishedPlan{notBroadcast: []*program{}, ends: map[programKey]time.Time{}}
	byService := map[int64][]*program{}
	for _, p := range vanished {
		if p.StartAt.After(now) {
			continue
		}
		byService[p.ServiceID] = append(byService[p.ServiceID], p)
		if p.EndUndecided {
			plan.ends[p.key()] = inferEnd(p.StartAt, upstream[p.ServiceID], now)
		}
	}

	for serviceID, programs := range byService {
		// 早く始まった番組から判断し、放送されなかったとみなした番組は、後の番組の判断に使わない。
		// notBroadcast は DB にだけ残る番組のうち先に始まったものだけを見るので、この順で決まる。
		slices.SortFunc(programs, func(a, b *program) int {
			return cmp.Or(a.StartAt.Compare(b.StartAt), compareKeys(a.key(), b.key()))
		})
		stored := []slot{}
		for _, p := range programs {
			if notBroadcast(p.StartAt, upstream[serviceID], stored) {
				plan.notBroadcast = append(plan.notBroadcast, p)

				continue
			}
			switch {
			case p.EndUndecided:
				stored = append(stored, slot{Start: p.StartAt, End: plan.ends[p.key()], Undecided: false})
			case p.Vanished || p.EndAt.After(now):
				// 消えた時刻を残した番組 (消えた時刻で終わらせた番組と、予約があって消さなかった、放送されなかった番組) と、
				// これから消えた時刻で終わらせる番組の終わりは、放送の終わりとは限らない。
			default:
				stored = append(stored, p.slot())
			}
		}
	}
	slices.SortFunc(plan.notBroadcast, func(a, b *program) int { return compareKeys(a.key(), b.key()) })

	return plan
}
