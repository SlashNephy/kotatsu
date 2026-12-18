package assign

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// Inputs は、割り当ての入力。Rows と Reservations は同じ順に並ぶ。
type Inputs struct {
	Rows         []sqlc.ListAssignableReservationsRow
	Reservations []*Reservation
	Tuners       []*Tuner
}

// Load は、割り当ての入力を DB から読む。neko の割り当てと、画面の競合の試算 (#2568) は、同じ入力で計算する。
// defaults が nil を返せば、録画設定の既定値を使う。shareByService は、相乗りの単位をサービスにするかどうか (EDCB、#1536)。
func Load(ctx context.Context, db sqlc.DBTX, defaults DefaultsFunc, now time.Time, shareByService bool) (*Inputs, error) {
	q := sqlc.New(db)
	rows, err := q.ListAssignableReservations(ctx, now)
	if err != nil {
		return nil, fmt.Errorf("failed to list reservations: %w", err)
	}
	settings, err := defaults(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("failed to get the default recording settings: %w", err)
	}
	if settings == nil {
		settings = domain.DefaultRecordingSettings()
	}
	reservations, err := inputs(ctx, q, settings, rows, now, shareByService)
	if err != nil {
		return nil, err
	}
	tuners, err := usableTuners(ctx, q)
	if err != nil {
		return nil, err
	}

	return &Inputs{Rows: rows, Reservations: reservations, Tuners: tuners}, nil
}

// inputs は、DB の予約を割り当ての入力にする。録画設定は、全体の既定値に、ルール予約ならルールの上書き、
// さらに予約自体の上書きを重ねて求める。予定の始まりが過ぎた予約は、録画が始まったものとして、割り当てたチューナーから動かさない。
// 録画が始まった予約には、前の計算の予定の終わりも渡す。一部のみの予定なら、その後ろを優先度の高い予約に譲ったままにするためである (#2300)。
func inputs(
	ctx context.Context,
	q *sqlc.Queries,
	defaults *domain.RecordingSettings,
	rows []sqlc.ListAssignableReservationsRow,
	now time.Time,
	shareByService bool,
) ([]*Reservation, error) {
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	ruleRows, err := q.ListFirstRuleSettings(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to list rule settings: %w", err)
	}
	ruleSettings := map[uuid.UUID][]byte{}
	for _, row := range ruleRows {
		ruleSettings[row.ReservationID] = row.Settings
	}

	reservations := make([]*Reservation, 0, len(rows))
	for _, row := range rows {
		settings := defaults
		if raw, ok := ruleSettings[row.ID]; ok && row.Kind == domain.ReservationKindRule {
			overrides, err := domain.DecodeOverrides(raw)
			if err != nil {
				return nil, err
			}
			settings = settings.Resolve(overrides)
		}
		overrides, err := domain.DecodeOverrides(row.Settings)
		if err != nil {
			return nil, err
		}
		settings = settings.Resolve(overrides)

		var service int64
		if shareByService {
			service = row.ServiceID
		}
		recording := row.PlannedStartAt != nil && !row.PlannedStartAt.After(now) &&
			row.AssignedTuner != nil && row.AssignmentState != domain.AssignmentStateConflict
		tuner := 0
		var plannedEnd time.Time
		if recording {
			tuner = int(*row.AssignedTuner)
			if row.PlannedEndAt != nil {
				plannedEnd = row.PlannedEndAt.UTC()
			}
		}
		reservations = append(reservations, &Reservation{
			ID:          row.ID,
			ChannelType: row.ChannelType,
			Channel:     row.Channel,
			Service:     service,
			StartAt:     row.StartAt.UTC(),
			EndAt:       row.EndAt.UTC(),
			StartMargin: time.Duration(settings.StartMarginSeconds) * time.Second,
			EndMargin:   time.Duration(settings.EndMarginSeconds) * time.Second,
			Priority:    settings.Priority,
			Recording:   recording,
			Tuner:       tuner,
			PlannedEnd:  plannedEnd,
		})
	}

	return reservations, nil
}

// usableTuners は、割り当てに使えるチューナーと、Kotatsu の外の予約がそれぞれをふさぐ時間帯を返す (#1536)。
func usableTuners(ctx context.Context, q *sqlc.Queries) ([]*Tuner, error) {
	rows, err := q.ListUsableTuners(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list tuners: %w", err)
	}
	occupancies, err := q.ListTunerOccupancies(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list tuner occupancies: %w", err)
	}
	blocks := map[int64][]Block{}
	for _, o := range occupancies {
		blocks[o.TunerIndex] = append(blocks[o.TunerIndex], Block{Start: o.StartAt.UTC(), End: o.EndAt.UTC()})
	}
	tuners := make([]*Tuner, 0, len(rows))
	for _, row := range rows {
		tuners = append(tuners, &Tuner{Index: int(row.TunerIndex), Types: row.Types, Blocks: append([]Block{}, blocks[row.TunerIndex]...)})
	}

	return tuners, nil
}
