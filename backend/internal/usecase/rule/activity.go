package rule

import (
	"slices"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

//go:generate go tool go-enum --values --nocomments

// ActivityState は、予約が入らなくなったルールの状態 (設計書 4.3、#3276)。
//
// ENUM(
// stalled // 止まったルール。続いていた枠に番組表が届いても、一致する番組がない。
// ended // 終わったルール。最後の録画が最終回だった。
// )
type ActivityState string

const (
	// ActivityStartTolerance は、続いている枠とみなす、開始の時刻のずれの最大 (付録 A)。
	ActivityStartTolerance = 2 * time.Hour
	// ActivityMaxWeeks は、続いている枠の間隔の最大 (週、付録 A)。
	ActivityMaxWeeks = 4
	// ActivitySlots は、枠が続いているかを見る回数。ActivityRecordedSlots は、そのうち録れている必要のある回数 (付録 A)。
	ActivitySlots         = 4
	ActivityRecordedSlots = 3
	// ActivityNotifyMissed は、止まったルールを通知する、続けて抜けた回数 (設計書 6.2、付録 A)。
	ActivityNotifyMissed = 3
	// finalMark は、最終回の記号。
	finalMark = "終"
)

// Broadcast は、ルールで録った放送 (録画履歴)。
type Broadcast struct {
	ServiceID int64
	StartAt   time.Time
	Name      string
	// RecordingID は、録画の ID。録画を消していれば nil。
	RecordingID *uuid.UUID
}

// ActivityInput は、ルールが止まったかどうかを判断する材料。
type ActivityInput struct {
	// History は、ルールを最後に変えた後に始まった放送の録画履歴。順番は問わない。
	History []*Broadcast
	// LastMatchedAt は、ルールに最後に一致した放送の始まり。一致した放送を見ていなければ nil。
	LastMatchedAt *time.Time
	// ValidUntil は、ルールの有効期間の終わり。区切らなければ nil。
	ValidUntil *time.Time
	// GuideUntil は、サービスごとの、番組表が届いている時刻。
	GuideUntil map[int64]time.Time
	Now        time.Time
}

// Activity は、予約が入らなくなったルールの状態と、そう判断した理由。
type Activity struct {
	State ActivityState
	// IntervalWeeks は、続いていた枠の間隔 (週)。
	IntervalWeeks int
	// Missed は、続けて抜けた回数。終わったルールでは 0。
	Missed int
	// ExpectedAt は、最初に抜けた枠の時刻。終わったルールでは nil。
	ExpectedAt *time.Time
	// Last は、最後に録った放送。
	Last *Broadcast
}

// JudgeActivity は、ルールが止まったか終わったかを判断する (設計書 4.3)。どちらでもないか、判断できなければ nil を返す。
func JudgeActivity(in *ActivityInput) *Activity {
	if len(in.History) == 0 || (in.LastMatchedAt != nil && in.LastMatchedAt.After(in.Now)) {
		return nil
	}
	history := slices.SortedFunc(slices.Values(in.History), func(a, b *Broadcast) int { return b.StartAt.Compare(a.StartAt) })
	last := history[0]
	slot, weeks := regularSlot(history)
	if slot == nil {
		return nil
	}

	// aired は、最後に一致したか録った放送の始まり。録り損ねた放送やスキップした放送は、録画履歴には残らない。
	aired := last.StartAt
	if in.LastMatchedAt != nil {
		aired = latest(aired, *in.LastMatchedAt)
	}
	if !aired.After(last.StartAt.Add(ActivityStartTolerance)) && slices.Contains(domain.Marks(last.Name), finalMark) {
		return &Activity{State: ActivityStateEnded, IntervalWeeks: weeks, Missed: 0, ExpectedAt: nil, Last: last}
	}

	result := &Activity{State: ActivityStateStalled, IntervalWeeks: weeks, Missed: 0, ExpectedAt: nil, Last: last}
	guide := in.GuideUntil[slot.ServiceID]
	for at := slot.StartAt; !at.Add(ActivityStartTolerance).After(guide) && (in.ValidUntil == nil || at.Before(*in.ValidUntil)); at = at.Add(interval(weeks)) {
		if !at.After(aired.Add(ActivityStartTolerance)) {
			continue
		}
		if result.Missed == 0 {
			result.ExpectedAt = &at
		}
		result.Missed++
	}
	if result.Missed == 0 {
		return nil
	}

	return result
}

func interval(weeks int) time.Duration {
	return time.Duration(weeks) * 7 * 24 * time.Hour
}

// regularSlot は、新しい順の録画履歴 history から、続いている枠の最後の放送と、枠の間隔 (週) を返す。続いている枠がなければ nil を返す。
// 最後の録画が別の日時の特番でも枠を見つけられるよう、最後の録画から ActivitySlots 回分の間隔までさかのぼる。
func regularSlot(history []*Broadcast) (*Broadcast, int) {
	for weeks := 1; weeks <= ActivityMaxWeeks; weeks++ {
		oldest := history[0].StartAt.Add(-ActivitySlots * interval(weeks))
		for i, b := range history {
			if b.StartAt.Before(oldest) {
				break
			}
			if recordedSlots(history[i:], b, weeks) >= ActivityRecordedSlots {
				return b, weeks
			}
		}
	}

	return nil, 0
}

// recordedSlots は、放送 b から weeks 週ずつさかのぼった ActivitySlots 回の枠のうち、録れている回数を返す。
func recordedSlots(history []*Broadcast, b *Broadcast, weeks int) int {
	count := 0
	for n := range ActivitySlots {
		at := b.StartAt.Add(-time.Duration(n) * interval(weeks))
		if slices.ContainsFunc(history, func(h *Broadcast) bool {
			return h.ServiceID == b.ServiceID && h.StartAt.Sub(at).Abs() <= ActivityStartTolerance
		}) {
			count++
		}
	}

	return count
}
