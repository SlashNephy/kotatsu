package assign

import (
	"bytes"
	"log/slog"
	"testing"
	"uuid"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

// TestLogViolations は、守る条件に反した割り当てを、条件の名前と予約を付けて error のログに出すことを確認する (設計書 0.7)。
func TestLogViolations(t *testing.T) {
	t.Parallel()

	id := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	other := uuid.MustParse("00000000-0000-0000-0000-000000000002")
	tests := []struct {
		name       string
		violations []*Violation
		want       string
	}{
		{name: "no violations", violations: []*Violation{}, want: ""},
		{
			name:       "an overlap has the other reservation",
			violations: []*Violation{{Invariant: domain.InvariantOneChannelPerTuner, ReservationID: id, OtherID: other, Tuner: 1}},
			want: `level=ERROR msg="tuner assignment violates an invariant" invariant=one-channel-per-tuner ` +
				"reservation_id=" + id.String() + " tuner=1 other_reservation_id=" + other.String() + "\n",
		},
		{
			name:       "a moved recording has no other reservation",
			violations: []*Violation{{Invariant: domain.InvariantRecordingFirst, ReservationID: id, OtherID: uuid.Nil(), Tuner: 0}},
			want: `level=ERROR msg="tuner assignment violates an invariant" invariant=recording-first ` +
				"reservation_id=" + id.String() + " tuner=0\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var buf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
				if a.Key == slog.TimeKey {
					return slog.Attr{}
				}

				return a
			}}))
			(&Runner{logger: logger}).logViolations(t.Context(), tt.violations)

			assert.Equal(t, tt.want, buf.String())
		})
	}
}
