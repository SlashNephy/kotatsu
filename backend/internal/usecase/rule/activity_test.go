package rule_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
)

const (
	activityService      = 3273601024
	activityOtherService = 3273601025
	week                 = 7 * 24 * time.Hour
)

// activityBase は、毎週の枠の始まり (月曜の 22:00 JST)。
func activityBase() time.Time {
	return time.Date(2026, 11, 2, 13, 0, 0, 0, time.UTC)
}

// recorded は、activityBase から after だけ後に始まった、サービス activityService の録画履歴を作る。
func recorded(after time.Duration) *rule.Broadcast {
	return &rule.Broadcast{ServiceID: activityService, StartAt: activityBase().Add(after), Name: "こたつニュース", RecordingID: nil}
}

// weekly は、activityBase から weeks 週後に録った録画履歴を作る。
func weekly(weeks ...int) []*rule.Broadcast {
	history := make([]*rule.Broadcast, 0, len(weeks))
	for _, n := range weeks {
		history = append(history, recorded(time.Duration(n)*week))
	}

	return history
}

// finale は、activityBase から weeks 週後に録った最終回の録画履歴を作る。
func finale(weeks int, name string) *rule.Broadcast {
	b := recorded(time.Duration(weeks) * week)
	b.Name = name

	return b
}

// TestJudgeActivity は、録画履歴と最後に一致した放送から、止まったルールと終わったルールを見分けることを確認する (設計書 4.3)。
func TestJudgeActivity(t *testing.T) {
	t.Parallel()

	at := func(after time.Duration) *time.Time { return new(activityBase().Add(after)) }
	weekdays := make([]*rule.Broadcast, 0, 3*5)
	for n := range 3 {
		for day := range 5 {
			weekdays = append(weekdays, recorded(time.Duration(n)*week+time.Duration(day)*24*time.Hour))
		}
	}
	other := recorded(2 * week)
	other.ServiceID = activityOtherService

	tests := []struct {
		name    string
		history []*rule.Broadcast
		// matched は、最後に一致した放送の始まり。
		matched *time.Time
		// now と guide は、activityBase からの今の時刻と、番組表が届いている時刻。
		now, guide time.Duration
		validUntil *time.Time
		// state が空なら、止まったルールでも終わったルールでもない。
		state  rule.ActivityState
		weeks  int
		missed int
		next   time.Duration
	}{
		{name: "録画がない", history: weekly(), now: 3 * week, guide: 4 * week},
		{name: "録画が 2 件しかない", history: weekly(0, 1), now: 3 * week, guide: 4 * week},
		{
			name: "次の枠まで番組表が届き、一致する番組がない", history: weekly(0, 1, 2), now: 2*week + 24*time.Hour, guide: 3*week + 24*time.Hour,
			state: rule.ActivityStateStalled, weeks: 1, missed: 1, next: 3 * week,
		},
		{name: "次の枠まで番組表が届いていない", history: weekly(0, 1, 2), now: 2*week + 24*time.Hour, guide: 3*week - time.Hour},
		{name: "番組表がない", history: weekly(0, 1, 2), now: 6 * week, guide: -week},
		{name: "次の放送が一致している", history: weekly(0, 1, 2), matched: at(3 * week), now: 2*week + time.Hour, guide: 5 * week},
		{
			name: "3 回続けて抜けた", history: weekly(0, 1, 2), matched: at(2 * week), now: 5*week + 24*time.Hour, guide: 5*week + 3*24*time.Hour,
			state: rule.ActivityStateStalled, weeks: 1, missed: 3, next: 3 * week,
		},
		{name: "録画に失敗したが、一致した放送があった", history: weekly(0, 1, 2), matched: at(3 * week), now: 3*week + 24*time.Hour, guide: 4*week - 24*time.Hour},
		{
			name: "1 週休んだ後に録れていた枠", history: weekly(0, 2, 3), now: 3*week + 24*time.Hour, guide: 4*week + 24*time.Hour,
			state: rule.ActivityStateStalled, weeks: 1, missed: 1, next: 4 * week,
		},
		{
			name: "隔週の番組は、間の週を抜けたと数えない", history: weekly(0, 2, 4), now: 5*week + 24*time.Hour, guide: 5*week + 2*24*time.Hour,
		},
		{
			name: "隔週の番組", history: weekly(0, 2, 4), now: 5*week + 24*time.Hour, guide: 6*week + 24*time.Hour,
			state: rule.ActivityStateStalled, weeks: 2, missed: 1, next: 6 * week,
		},
		{name: "平日の毎日の番組は、週末に抜けたと数えない", history: weekdays, now: 2*week + 5*24*time.Hour, guide: 2*week + 7*24*time.Hour - time.Hour},
		{
			name: "平日の毎日の番組", history: weekdays, now: 2*week + 5*24*time.Hour, guide: 3*week + 5*24*time.Hour,
			state: rule.ActivityStateStalled, weeks: 1, missed: 1, next: 3*week + 4*24*time.Hour,
		},
		{name: "間隔がばらばらの録画", history: []*rule.Broadcast{recorded(0), recorded(9 * 24 * time.Hour), recorded(47 * 24 * time.Hour)}, now: 10 * week, guide: 11 * week},
		{name: "ほかのサービスで録った回は、同じ枠に数えない", history: append(weekly(0, 1), other), now: 3 * week, guide: 4 * week},
		{
			name: "開始が許容幅までずれた", history: []*rule.Broadcast{recorded(0), recorded(week + rule.ActivityStartTolerance), recorded(2 * week)},
			now: 2*week + 24*time.Hour, guide: 3*week + 24*time.Hour,
			state: rule.ActivityStateStalled, weeks: 1, missed: 1, next: 3 * week,
		},
		{
			name: "開始が許容幅を超えてずれた", history: []*rule.Broadcast{recorded(0), recorded(week + rule.ActivityStartTolerance + time.Minute), recorded(2 * week)},
			now: 2*week + 24*time.Hour, guide: 3*week + 24*time.Hour,
		},
		{
			name: "最後の録画が別の日時の特番", history: append(weekly(0, 1, 2), recorded(5*week+3*24*time.Hour)), now: 5*week + 4*24*time.Hour, guide: 6*week + 24*time.Hour,
			state: rule.ActivityStateStalled, weeks: 1, missed: 1, next: 6 * week,
		},
		{name: "続いている枠が、最後の録画から 4 回分より前", history: append(weekly(0, 1, 2), recorded(7*week)), now: 7*week + 24*time.Hour, guide: 9 * week},
		{name: "次の枠が有効期間の外", history: weekly(0, 1, 2), now: 2*week + 24*time.Hour, guide: 4 * week, validUntil: at(3 * week)},
		{
			name: "最終回を録った", history: append(weekly(0, 1), finale(2, "こたつドラマ 第3話[終]")), now: 2*week + 24*time.Hour, guide: 2*week + 2*24*time.Hour,
			state: rule.ActivityStateEnded, weeks: 1,
		},
		{
			name: "最終回を囲み文字で示した", history: append(weekly(0, 1), finale(2, "こたつドラマ 第3話🈡")), now: 6 * week, guide: 7 * week,
			state: rule.ActivityStateEnded, weeks: 1,
		},
		{name: "最終回の後に、続編が一致している", history: append(weekly(0, 1), finale(2, "こたつドラマ 第3話[終]")), matched: at(3 * week), now: 2*week + 24*time.Hour, guide: 4 * week},
		{
			name: "最終回の後に一致した放送も、続かなかった", history: append(weekly(0, 1), finale(2, "こたつドラマ 第3話[終]")), matched: at(3 * week),
			now: 4*week + 24*time.Hour, guide: 4*week + 2*24*time.Hour,
			state: rule.ActivityStateStalled, weeks: 1, missed: 1, next: 4 * week,
		},
		{name: "不定期に録るルールの最後の録画が、最終回だった", history: []*rule.Broadcast{recorded(0), finale(5, "こたつドラマ 最終話[終]")}, now: 6 * week, guide: 7 * week},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := rule.JudgeActivity(&rule.ActivityInput{
				History: tt.history, LastMatchedAt: tt.matched, ValidUntil: tt.validUntil, Now: activityBase().Add(tt.now),
				GuideUntil: map[int64]time.Time{activityService: activityBase().Add(tt.guide)},
			})
			if tt.state == "" {
				assert.Nil(t, got)

				return
			}
			require.NotNil(t, got)
			assert.Equal(t, tt.state, got.State)
			assert.Equal(t, tt.weeks, got.IntervalWeeks)
			assert.Equal(t, tt.missed, got.Missed)
			if tt.missed > 0 {
				require.NotNil(t, got.ExpectedAt)
				assert.Equal(t, activityBase().Add(tt.next), *got.ExpectedAt)
			} else {
				assert.Nil(t, got.ExpectedAt)
			}
			assert.Equal(t, tt.history[len(tt.history)-1], got.Last)
		})
	}
}
