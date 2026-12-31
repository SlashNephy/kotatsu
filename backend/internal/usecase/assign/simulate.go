package assign

import (
	"cmp"
	"slices"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
)

// Program は、予約する番組。
type Program struct {
	ServiceID   int64
	ChannelType string
	Channel     string
	StartAt     time.Time
	EndAt       time.Time
}

// Simulation は、今の割り当てと、番組を仮に予約した割り当てを計算する (#3275、設計書 4.5)。DB には触れない。
type Simulation struct {
	in      *Inputs
	current map[uuid.UUID]*Assignment
}

// Simulate は、入力 in の今の割り当てを計算し、番組を仮に予約できるようにする。
func Simulate(in *Inputs) *Simulation {
	return &Simulation{in: in, current: byReservation(Assign(in.Reservations, in.Tuners))}
}

// Current は、予約の今の割り当てを返す。割り当ての対象でない予約 (見つからない、無効、終わった) なら nil。
func (s *Simulation) Current(reservationID uuid.UUID) *Assignment {
	return s.current[reservationID]
}

// Reserve は、番組 p を、録画設定の既定値で 1 件だけ仮に予約し、その割り当てと、状態が悪くなる今の予約を返す。
// 悪くなる予約は、今の割り当てで録画する予定の始まりの早い順に並べ、同じなら予約 ID の順にする。前の Reserve の結果は、次の計算に影響しない。
func (s *Simulation) Reserve(p *Program) (*Assignment, []uuid.UUID) {
	added := newReservation(id.New(), p, s.in.Defaults, s.in.ShareByService)
	trial := byReservation(Assign(append(slices.Clone(s.in.Reservations), added), s.in.Tuners))

	worsened := []uuid.UUID{}
	for _, r := range s.in.Reservations {
		if severity(trial[r.ID].State) > severity(s.current[r.ID].State) {
			worsened = append(worsened, r.ID)
		}
	}
	slices.SortFunc(worsened, func(a, b uuid.UUID) int {
		return cmp.Or(s.current[a].PlannedStart.Compare(s.current[b].PlannedStart), slices.Compare(a[:], b[:]))
	})

	return trial[added.ID], worsened
}

// newReservation は、番組 p の、まだ録画の始まっていない予約を、録画設定 settings で割り当ての入力にする。
// shareByService は、相乗りの単位をサービスにするかどうか (EDCB、#1536)。
func newReservation(reservationID uuid.UUID, p *Program, settings *domain.RecordingSettings, shareByService bool) *Reservation {
	var service int64
	if shareByService {
		service = p.ServiceID
	}

	return &Reservation{
		ID: reservationID, ChannelType: p.ChannelType, Channel: p.Channel, Service: service, StartAt: p.StartAt.UTC(), EndAt: p.EndAt.UTC(),
		StartMargin: time.Duration(settings.StartMarginSeconds) * time.Second, EndMargin: time.Duration(settings.EndMarginSeconds) * time.Second,
		Priority: settings.Priority, Recording: false, Tuner: 0, PlannedEnd: time.Time{}, HeldSince: time.Time{}, CutOff: false,
	}
}

func byReservation(assignments []*Assignment) map[uuid.UUID]*Assignment {
	result := make(map[uuid.UUID]*Assignment, len(assignments))
	for _, a := range assignments {
		result[a.ReservationID] = a
	}

	return result
}
