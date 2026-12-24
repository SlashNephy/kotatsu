package rule_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
)

// TestRunKeepsManualCancellation は、ルールにも一致する手動予約を取り消したら、次の照合で予約し直さないことを確認する。
func TestRunKeepsManualCancellation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// ruleFirst は、ルールで予約した番組を手動で予約し直すかどうか。偽なら、手動で予約した番組に、後からルールが一致する。
		ruleFirst bool
		// withRule は、番組に一致するルールがあるかどうか。
		withRule bool
		want     map[int64]bool
	}{
		{name: "ルール予約を手動で予約し直した", ruleFirst: true, withRule: true, want: map[int64]bool{5: false}},
		{name: "手動予約に後からルールが一致した", ruleFirst: false, withRule: true, want: map[int64]bool{5: false}},
		{name: "ルールに一致しない手動予約", ruleFirst: false, withRule: false, want: map[int64]bool{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t)
			if tt.ruleFirst {
				f.createRule(t, `テスト番組 5$`, nil)
				f.run(t)
			}
			_, _, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user, &reserve.ProgramInput{
				ServiceID: serviceID(), EventID: 5, FollowEventRelay: true, Overrides: nil, EnableExisting: true,
			})
			require.NoError(t, err)
			if tt.withRule && !tt.ruleFirst {
				f.createRule(t, `テスト番組 5$`, nil)
			}
			f.run(t)

			require.NoError(t, f.reservations.Delete(t.Context(), f.pool, f.user, f.reservationOf(t, 5).ID))
			assert.Equal(t, tt.want, f.reserved(t))
			f.run(t)
			assert.Equal(t, tt.want, f.reserved(t))
		})
	}
}
