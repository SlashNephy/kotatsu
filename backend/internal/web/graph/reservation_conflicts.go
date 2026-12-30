package graph

import (
	"context"
	"slices"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// maxConflictChanges は、競合の試算で一度に受け付ける変更の数。
const maxConflictChanges = 100

// reservationConflict は、予約と競合している予約の一群と、変更を重ねた試算を返す (#2568、設計書 4.5)。
// neko の割り当てと同じ入力を DB から読み、同じ関数で計算する。DB には書かず、通知もしない。
func (r *Resolver) reservationConflict(ctx context.Context, id string, input []*model.ReservationConflictChange) (*model.ReservationConflict, error) {
	target, err := parseReservationID(id)
	if err != nil {
		return nil, err
	}
	changes, err := toConflictChanges(input)
	if err != nil {
		return nil, err
	}
	in, err := assign.Load(ctx, r.db, settings.RecordingDefaults, r.clock.Now(), r.shareTunersByService)
	if err != nil {
		return nil, err
	}
	comparison := assign.Compare(in.Reservations, in.Tuners, target, changes)
	// 割り当ての対象でない予約 (見つからない、無効、終わった) は、null を返す。
	if comparison == nil {
		return nil, err
	}
	result := &model.ReservationConflict{
		Entries: []*model.ReservationConflictEntry{}, Worsened: []*model.ReservationConflictEntry{}, Tuners: []*model.ReservationConflictTuner{},
	}
	if len(comparison.Group) == 0 {
		return result, nil
	}

	byID := make(map[uuid.UUID]*assign.Reservation, len(in.Reservations))
	for _, res := range in.Reservations {
		byID[res.ID] = res
	}
	result.Entries, err = conflictEntries(ctx, comparison, byID, comparison.Group)
	if err != nil {
		return nil, err
	}
	result.Worsened, err = conflictEntries(ctx, comparison, byID, comparison.Worsened)
	if err != nil {
		return nil, err
	}
	// 帯に置くのは一群の予約だけなので、チューナーと、チューナーをふさぐ時間帯も、一群の予約で絞る。
	members := make([]*assign.Reservation, 0, len(comparison.Group))
	for _, id := range comparison.Group {
		members = append(members, byID[id])
	}
	result.Tuners, err = conflictTuners(ctx, in.Tuners, members)
	if err != nil {
		return nil, err
	}

	return result, nil
}

// toConflictChanges は、試算に重ねる変更を検証して、割り当ての入力にする。同じ予約を 2 度変えることは受け付けない。
func toConflictChanges(input []*model.ReservationConflictChange) ([]assign.Change, error) {
	if len(input) > maxConflictChanges {
		return nil, NewError(CodeBadUserInput, "too many changes")
	}
	changes := make([]assign.Change, 0, len(input))
	seen := map[uuid.UUID]bool{}
	for _, c := range input {
		id, err := parseReservationID(c.Reservation)
		if err != nil {
			return nil, err
		}
		if seen[id] {
			return nil, NewError(CodeBadUserInput, "duplicate reservation in changes")
		}
		seen[id] = true
		if c.Priority != nil && (*c.Priority < reserve.MinPriority || *c.Priority > reserve.MaxPriority) {
			return nil, NewError(CodeBadUserInput, "priority out of range")
		}
		changes = append(changes, assign.Change{ReservationID: id, Priority: c.Priority, Disable: c.Enabled != nil && !*c.Enabled})
	}

	return changes, nil
}

// conflictEntries は、予約 ids の今の割り当てと試算を、ids の順に返す。割り当てを読んだ後に消えた予約は外す。
func conflictEntries(
	ctx context.Context, comparison *assign.Comparison, byID map[uuid.UUID]*assign.Reservation, ids []uuid.UUID,
) ([]*model.ReservationConflictEntry, error) {
	found, err := loadAll(ctx, loadersFrom(ctx).Reservations, ids)
	if err != nil {
		return nil, err
	}
	found = slices.DeleteFunc(found, func(r *domain.Reservation) bool { return r == nil })
	models, err := toReservations(ctx, found...)
	if err != nil {
		return nil, err
	}

	entries := make([]*model.ReservationConflictEntry, 0, len(found))
	for i, row := range found {
		res := byID[row.ID]
		entry := &model.ReservationConflictEntry{
			Reservation: models[i], Priority: comparison.Priorities[row.ID], Enabled: !comparison.Disabled[row.ID], Recording: res.Recording,
			FullStartAt: res.StartAt.Add(-res.StartMargin), FullEndAt: res.EndAt.Add(res.EndMargin),
			Current: toConflictAssignment(comparison.Current[row.ID]), Trial: nil,
		}
		if a, ok := comparison.Trial[row.ID]; ok {
			entry.Trial = toConflictAssignment(a)
		}
		entries = append(entries, entry)
	}

	return entries, nil
}

func toConflictAssignment(a *assign.Assignment) *model.ReservationConflictAssignment {
	m := &model.ReservationConflictAssignment{State: a.State, Tuner: nil, PlannedStartAt: a.PlannedStart, PlannedEndAt: a.PlannedEnd}
	if a.Tuner != assign.NoTuner {
		m.Tuner = new(a.Tuner)
	}

	return m
}

// conflictTuners は、予約 members の種別を受けられるチューナーと、予約の区間 (マージン込み) に重なる、チューナーをふさぐ時間帯と延長した録画を返す。
func conflictTuners(ctx context.Context, tuners []*assign.Tuner, members []*assign.Reservation) ([]*model.ReservationConflictTuner, error) {
	types := map[string]bool{}
	var from, to time.Time
	for i, m := range members {
		types[m.ChannelType] = true
		start, end := m.StartAt.Add(-m.StartMargin), m.EndAt.Add(m.EndMargin)
		if i == 0 || start.Before(from) {
			from = start
		}
		if i == 0 || end.After(to) {
			to = end
		}
	}

	out := []*model.ReservationConflictTuner{}
	for _, t := range tuners {
		if !slices.ContainsFunc(t.Types, func(s string) bool { return types[s] }) {
			continue
		}
		blocks := []*model.ReservationConflictBlock{}
		for _, b := range t.Blocks {
			if b.Start.Before(to) && b.End.After(from) {
				blocks = append(blocks, &model.ReservationConflictBlock{StartAt: b.Start, EndAt: b.End})
			}
		}
		overtimes, err := conflictOvertimes(ctx, t.Overtimes, from, to)
		if err != nil {
			return nil, err
		}
		out = append(out, &model.ReservationConflictTuner{Index: t.Index, Types: slices.Clone(t.Types), Blocks: blocks, Overtimes: overtimes})
	}

	return out, nil
}

// conflictOvertimes は、延長した録画のうち、チューナーを使う時間帯が from から to までに重なるものを返す。割り当てを読んだ後に消えた予約は外す。
func conflictOvertimes(ctx context.Context, overtimes []*assign.Overtime, from, to time.Time) ([]*model.ReservationConflictOvertime, error) {
	out := []*model.ReservationConflictOvertime{}
	for _, o := range overtimes {
		if !o.Start.Before(to) || !o.End.After(from) {
			continue
		}
		found, err := loadAll(ctx, loadersFrom(ctx).Reservations, []uuid.UUID{o.ReservationID})
		if err != nil {
			return nil, err
		}
		found = slices.DeleteFunc(found, func(r *domain.Reservation) bool { return r == nil })
		models, err := toReservations(ctx, found...)
		if err != nil {
			return nil, err
		}
		for _, m := range models {
			out = append(out, &model.ReservationConflictOvertime{Reservation: m, StartAt: o.Start, EndAt: o.End})
		}
	}

	return out, nil
}
