package assign

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

const (
	// holdGrace は、担当の行が最後に更新されてから、録画がチューナーを使っているとみなす時間 (付録 A)。mikan が落ちるか担当を手放しても、
	// ほかの mikan か再起動した mikan がすぐに続きを録るので、その間にチューナーをほかの予約に空けない。
	// リースの期限 (10 秒) と、担当を探す間隔 (5 秒) より長くする。
	holdGrace = time.Minute
	// delayTolerance は、録画を始めた時刻が、予定の始まりよりこの時間を超えて早ければ、始めた後に番組が繰り下がったとみなす時間。
	// mikan は、チューニングのために予定の始まりより 5 秒早く録画を始める。それを繰り下げとみなすと、前の番組の録画の終わりを削ってしまう。
	delayTolerance = 30 * time.Second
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
	rows, err := q.ListAssignableReservations(ctx, sqlc.ListAssignableReservationsParams{HeldAfter: now.Add(-holdGrace), Now: now})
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

	in := &Inputs{Rows: rows, Reservations: reservations, Tuners: tuners}
	// EDCB では、競合した予約を録りに行かない。延長が短くても試みなくなるので、延長した録画を数えない (#3305)。
	if shareByService {
		return in, nil
	}
	overtimes, err := q.ListOvertimeRecordings(ctx, sqlc.ListOvertimeRecordingsParams{HeldAfter: now.Add(-holdGrace), Now: now})
	if err != nil {
		return nil, fmt.Errorf("failed to list overtime recordings: %w", err)
	}
	in.addOvertimes(overtimes, now)

	return in, nil
}

// inputs は、DB の予約を割り当ての入力にする。録画設定は、全体の既定値に、ルール予約ならルールの上書き、
// さらに予約自体の上書きを重ねて求める。予定の始まりが過ぎた予約は、録画が始まったものとして、割り当てたチューナーから動かさない。
// 録画が始まった予約には、前の計算の予定の終わりも渡す。一部のみの予定なら、その後ろを優先度の高い予約に譲ったままにするためである (#2300)。
// 録画が始まった後に番組が繰り下がっても、mikan が録っている間は、録画が始まったものとする (#3306)。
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
		startMargin := time.Duration(settings.StartMarginSeconds) * time.Second
		progress := progressOf(&row, startMargin, now)
		reservation := &Reservation{
			ID:          row.ID,
			ChannelType: row.ChannelType,
			Channel:     row.Channel,
			Service:     service,
			StartAt:     row.StartAt.UTC(),
			EndAt:       row.EndAt.UTC(),
			StartMargin: startMargin,
			EndMargin:   time.Duration(settings.EndMarginSeconds) * time.Second,
			Priority:    settings.Priority,
			Recording:   progress.recording,
			Tuner:       progress.tuner,
			PlannedEnd:  progress.plannedEnd,
			HeldSince:   progress.heldSince,
			CutOff:      false,
		}
		if progress.recording && row.HeldSince != nil && row.HeldLimitAt != nil {
			reservation.cutOffAt(row.HeldSince.UTC(), row.HeldLimitAt.UTC())
		}
		reservations = append(reservations, reservation)
	}

	return reservations, nil
}

// cutOffAt は、since に始めた録画がチューナーを使う時間を、延長の上限 limit までにする (#3317)。
// 番組の終わりが上限より前なら、本編は変えず、終了マージンだけを上限までにする。録画は上限で終わるので、上限より後ろへ動いた番組は録れない。
// 番組がすべて上限より後ろへ動いたら、本編の代わりに、録画を始めてから上限までの時間帯を使うものとする。
func (r *Reservation) cutOffAt(since, limit time.Time) {
	if !r.fullEnd().After(limit) {
		return
	}
	r.CutOff = r.EndAt.After(limit)
	if !r.StartAt.Before(limit) {
		r.StartAt, r.StartMargin, r.HeldSince = since, 0, time.Time{}
	}
	r.EndAt = earlier(r.EndAt, limit)
	r.EndMargin = min(r.EndMargin, limit.Sub(r.EndAt))
}

// progress は、予約の録画がどこまで進んでいるか。始まっていなければゼロ値。項目の意味は、Reservation の同じ名前の項目と同じ。
type progress struct {
	recording  bool
	tuner      int
	plannedEnd time.Time
	heldSince  time.Time
}

// progressOf は、予約 row の録画がどこまで進んでいるかを返す。
func progressOf(row *sqlc.ListAssignableReservationsRow, startMargin time.Duration, now time.Time) progress {
	if row.AssignedTuner == nil || row.AssignmentState == domain.AssignmentStateConflict {
		return progress{recording: false, tuner: 0, plannedEnd: time.Time{}, heldSince: time.Time{}}
	}
	start := row.StartAt.Add(-startMargin)
	p := progress{
		// 上限まで録る予定だった録画の続きを録る mikan がいなければ、予定の始まりが過ぎていても、動いた先の番組はまだ始まっていない (#3317)。
		recording: row.PlannedStartAt != nil && !row.PlannedStartAt.After(now) && (row.HeldSince != nil || !start.After(now)),
		tuner:     int(*row.AssignedTuner), plannedEnd: time.Time{}, heldSince: time.Time{},
	}
	if row.PlannedEndAt != nil {
		p.plannedEnd = row.PlannedEndAt.UTC()
	}
	if row.HeldSince != nil {
		switch {
		case row.HeldSince.Before(start.Add(-delayTolerance)):
			p.recording, p.heldSince = true, row.HeldSince.UTC()
			// 番組が動いてから初めての計算では、前の予定の終わりは動く前の番組のものなので、一部のみで録る予定だったとみなさない。
			// 動く前から一部のみなら、その後ろは優先度の高い予約に譲ったままにする (#2300)。
			if row.PlannedStartAt != nil && row.PlannedStartAt.Before(start) && row.AssignmentState != domain.AssignmentStatePartial {
				p.plannedEnd = time.Time{}
			}
		case !row.StartAt.After(now) && row.PlannedStartAt != nil && row.HeldSince.Before(row.PlannedStartAt.Add(-delayTolerance)):
			// 繰り下げが取り消された直後は、予定の始まりが、まだ繰り下がった後の時刻になっている。
			p.recording = true
		}
	}
	if !p.recording {
		return progress{recording: false, tuner: 0, plannedEnd: time.Time{}, heldSince: time.Time{}}
	}

	return p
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
		tuners = append(tuners, &Tuner{Index: int(row.TunerIndex), Types: row.Types, Blocks: append([]Block{}, blocks[row.TunerIndex]...), Overtimes: []*Overtime{}})
	}

	return tuners, nil
}
