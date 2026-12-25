package epgstation_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/usecase/epgstation"
)

// jst は、曜日と時間帯を判定するタイムゾーンを返す。
func jst() *time.Location {
	return time.FixedZone("JST", 9*60*60)
}

// matchRule は、EPGStation のルールを変換した条件が、番組に一致するかどうかを返す。
func matchRule(t *testing.T, r *epgstation.Rule, program *match.ProgramInput) bool {
	t.Helper()

	conditions, _ := epgstation.RuleConditions(r)
	matcher, err := match.Compile(conditions, jst())
	require.NoError(t, err)
	program.ServiceID, program.ChannelType, program.Duration = channelID, "GR", 30*time.Minute

	return matcher.Match(match.NewProgram(program))
}

// TestRuleConditionsMatchTimes は、時刻の条件が EPGStation と同じ番組に一致することを確認する。
// EPGStation は番組の始まる曜日と時 (0〜23) を別々に確認する。0 時を過ぎた番組の曜日は、始まる日の曜日である。
func TestRuleConditionsMatchTimes(t *testing.T) {
	t.Parallel()

	const (
		sunday    = 0x01
		tuesday   = 0x04
		saturday  = 0x40
		beforeSun = 3 // 2026-10-03 は土曜日。
		sun       = 4
		mon       = 5
		tue       = 6
		wed       = 7
	)
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 10, day, hour, minute, 0, 0, jst()) }
	tests := []struct {
		name  string
		times []*epgstation.SearchTime
		want  map[time.Time]bool
	}{
		{
			name:  "0 時をまたぐ範囲は、0 時の後も同じ曜日の番組に一致する",
			times: []*epgstation.SearchTime{{Start: new(23), Range: new(3), Week: tuesday}},
			want: map[time.Time]bool{
				at(mon, 23, 59): false,
				at(tue, 0, 0):   true,
				at(tue, 1, 59):  true,
				at(tue, 2, 0):   false,
				at(tue, 22, 59): false,
				at(tue, 23, 0):  true,
				at(tue, 23, 59): true,
				at(wed, 0, 0):   false,
				at(wed, 1, 59):  false,
			},
		},
		{
			name:  "週の終わりの曜日も、次の週へ移さない",
			times: []*epgstation.SearchTime{{Start: new(23), Range: new(2), Week: saturday}},
			want: map[time.Time]bool{
				at(beforeSun, 0, 30):  true,
				at(beforeSun, 23, 30): true,
				at(sun, 0, 30):        false,
			},
		},
		{
			name:  "24 時ちょうどに終わる範囲は、0 時の番組に一致しない",
			times: []*epgstation.SearchTime{{Start: new(22), Range: new(2), Week: tuesday}},
			want: map[time.Time]bool{
				at(tue, 0, 0):   false,
				at(tue, 21, 59): false,
				at(tue, 22, 0):  true,
				at(tue, 23, 59): true,
				at(wed, 0, 0):   false,
			},
		},
		{
			name:  "24 時間の範囲は、その曜日の終日に一致する",
			times: []*epgstation.SearchTime{{Start: new(20), Range: new(24), Week: sunday}},
			want: map[time.Time]bool{
				at(beforeSun, 23, 59): false,
				at(sun, 0, 0):         true,
				at(sun, 19, 59):       true,
				at(sun, 23, 59):       true,
				at(mon, 0, 0):         false,
			},
		},
		{
			name:  "24 時以降の始まりは、同じ曜日の 0 時からの時とみなす",
			times: []*epgstation.SearchTime{{Start: new(25), Range: new(2), Week: tuesday}},
			want: map[time.Time]bool{
				at(tue, 0, 59): false,
				at(tue, 1, 0):  true,
				at(tue, 2, 59): true,
				at(tue, 3, 0):  false,
				at(wed, 1, 0):  false,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := baseRule()
			r.Times = tt.times
			for startAt, want := range tt.want {
				assert.Equal(t, want, matchRule(t, r, &match.ProgramInput{Name: programName, StartAt: startAt}), startAt.Format("Mon 15:04"))
			}
		})
	}
}

// TestRuleConditionsRejectEmptyTimeRange は、長さが 0 時間の範囲を、時刻で絞り込まない条件や終日の条件に変えず、条件の検証で拒むことを確認する。
func TestRuleConditionsRejectEmptyTimeRange(t *testing.T) {
	t.Parallel()

	r := baseRule()
	r.Times = []*epgstation.SearchTime{{Start: new(23), Range: new(0), Week: 0x04}}
	conditions, _ := epgstation.RuleConditions(r)
	require.ErrorIs(t, conditions.Validate(), match.ErrInvalidConditions)
}
