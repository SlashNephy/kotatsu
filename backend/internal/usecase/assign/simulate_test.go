package assign_test

import (
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
)

func TestSimulationReserve(t *testing.T) {
	t.Parallel()

	const service, otherService = 101, 102
	defaults := func(priority int) *domain.RecordingSettings {
		settings := domain.DefaultRecordingSettings()
		settings.Priority = priority

		return settings
	}
	sharing := func(r *assign.Reservation) *assign.Reservation {
		r.Service = otherService

		return r
	}
	tests := []struct {
		name           string
		reservations   []*assign.Reservation
		tuners         []*assign.Tuner
		defaults       *domain.RecordingSettings
		shareByService bool
		// channel、minute、length は、仮に予約する番組のチャンネルと、base からの開始と、長さ (分)。
		channel        string
		minute, length int
		want           domain.AssignmentState
		wantWorsened   []int
	}{
		{
			name:         "空いているチューナーがあれば録れる",
			reservations: []*assign.Reservation{program(1, "27", 0, 60)}, tuners: grTuners(2), defaults: defaults(0),
			channel: "26", minute: 0, length: 60, want: domain.AssignmentStateOK, wantWorsened: []int{},
		},
		{
			name:         "予約がなく、種別を受けられるチューナーもなければ録れない",
			reservations: []*assign.Reservation{}, tuners: []*assign.Tuner{}, defaults: defaults(0),
			channel: "26", minute: 0, length: 60, want: domain.AssignmentStateConflict, wantWorsened: []int{},
		},
		{
			name:         "優先度が同じで先に始まる予約には勝てない",
			reservations: []*assign.Reservation{program(1, "27", 0, 60)}, tuners: grTuners(1), defaults: defaults(0),
			channel: "26", minute: 30, length: 30, want: domain.AssignmentStateConflict, wantWorsened: []int{},
		},
		{
			name:         "途中から空くなら一部だけ録れる",
			reservations: []*assign.Reservation{program(1, "27", 0, 60)}, tuners: grTuners(1), defaults: defaults(0),
			channel: "26", minute: 30, length: 60, want: domain.AssignmentStatePartial, wantWorsened: []int{},
		},
		{
			name: "既定の優先度が高ければ、押し出す予約を、録画する予定の早い順に返す",
			reservations: []*assign.Reservation{
				program(1, "25", 40, 20), program(2, "27", 0, 30), program(3, "24", 120, 30),
			},
			tuners: grTuners(1), defaults: defaults(5),
			channel: "26", minute: 0, length: 60, want: domain.AssignmentStateOK, wantWorsened: []int{2, 1},
		},
		{
			name:         "同じチャンネルの予約とは、チューナーを共有する",
			reservations: []*assign.Reservation{program(1, "27", 0, 60)}, tuners: grTuners(1), defaults: defaults(0),
			channel: "27", minute: 30, length: 60, want: domain.AssignmentStateOK, wantWorsened: []int{},
		},
		{
			name:         "サービスごとにチューナーを使うなら、同じチャンネルでも、別のサービスとは共有しない",
			reservations: []*assign.Reservation{sharing(program(1, "27", 0, 60))}, tuners: grTuners(1), defaults: defaults(0), shareByService: true,
			channel: "27", minute: 0, length: 60, want: domain.AssignmentStateConflict, wantWorsened: []int{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			simulation := assign.Simulate(&assign.Inputs{
				Reservations: tt.reservations, Tuners: tt.tuners, Defaults: tt.defaults, ShareByService: tt.shareByService,
			})
			start := base().Add(time.Duration(tt.minute) * time.Minute)
			p := &assign.Program{
				ServiceID: service, ChannelType: typeGR, Channel: tt.channel, StartAt: start, EndAt: start.Add(time.Duration(tt.length) * time.Minute),
			}
			want := make([]uuid.UUID, 0, len(tt.wantWorsened))
			for _, n := range tt.wantWorsened {
				want = append(want, reservationID(n))
			}
			// 2 回目も同じ結果になる。前に仮に予約した番組は、次の計算に残らない。
			for range 2 {
				got, worsened := simulation.Reserve(p)
				assert.Equal(t, tt.want, got.State)
				assert.Equal(t, want, worsened)
			}
			for _, r := range tt.reservations {
				assert.NotNil(t, simulation.Current(r.ID))
			}
			assert.Nil(t, simulation.Current(reservationID(99)))
		})
	}
}
