package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

func TestRelayedPrograms(t *testing.T) {
	t.Parallel()

	// こたつテスト1 (ネットワーク 0x7FE0、サービス 0x0400) の、Mirakurun のサービス ID。
	const serviceID = 0x7FE0*100_000 + 0x0400
	tests := []struct {
		name         string
		relatedItems string
		want         []*domain.RelayedProgram
		wantErr      bool
	}{
		{name: "no related items", relatedItems: "", want: []*domain.RelayedProgram{}},
		{name: "empty", relatedItems: `[]`, want: []*domain.RelayedProgram{}},
		{
			name:         "network omitted means the same network",
			relatedItems: `[{"type":"relay","serviceId":1025,"eventId":7}]`,
			want:         []*domain.RelayedProgram{{ServiceID: 0x7FE0*100_000 + 1025, EventID: 7}},
		},
		{
			name:         "another network",
			relatedItems: `[{"type":"relay","networkId":4,"serviceId":101,"eventId":8}]`,
			want:         []*domain.RelayedProgram{{ServiceID: 4*100_000 + 101, EventID: 8}},
		},
		{
			name: "keeps the upstream order and skips sharing",
			relatedItems: `[{"type":"relay","serviceId":1026,"eventId":2},{"type":"shared","serviceId":1025,"eventId":3},` +
				`{"type":"relay","serviceId":1025,"eventId":1}]`,
			want: []*domain.RelayedProgram{
				{ServiceID: 0x7FE0*100_000 + 1026, EventID: 2},
				{ServiceID: 0x7FE0*100_000 + 1025, EventID: 1},
			},
		},
		{name: "invalid JSON", relatedItems: `{`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := domain.RelayedPrograms(serviceID, []byte(tt.relatedItems))
			if tt.wantErr {
				require.Error(t, err)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
