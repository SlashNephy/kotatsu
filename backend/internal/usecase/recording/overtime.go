package recording

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// overtimeSaveInterval は、延長で決まっている終わりを DB に書き直す間隔。放送中の間は、終わりが確認のたびに後ろへ動くので、
// これだけ動くまで書かない。前に動いたとき (放送の終わりを検知したとき) は、すぐに書く。
const overtimeSaveInterval = time.Minute

// overtimeState は、延長や繰り下げで、予定の終わりを過ぎて録っている録画の状態 (設計書 5.1、5.4)。
// 予約の予定の終わりは、過ぎると neko が計算し直さない。延長した終わりを DB に残し、録画を取ったほかの mikan が続きを録れるようにする。
type overtimeState struct {
	// resumedUntil は、続きを録り始めたときの、延長で決まっていた終わり。EIT[p/f] を読むまでは、これより前に止めない。
	resumedUntil time.Time
	// until は、今決まっている録画の終わり。予定の終わりを過ぎて録っていなければゼロ値。
	until time.Time
	// saved は、DB に記録した until。
	saved time.Time
}

// stop は、延長していた録画の終わりを、止めた時刻 at にする。録画を終えられずに担当を手放しても、ほかの mikan が続きを録らないようにする。
func (o *overtimeState) stop(at time.Time) {
	if !o.until.IsZero() {
		o.until = at
	}
}

// overtime は、sessionCache に残した、延長で決まっている録画の終わりを返す。c が nil (予約を読めていない) なら nil。
func (c *sessionCache) overtime() *time.Time {
	if c == nil {
		return nil
	}

	return c.overtimeUntil
}

// overtimeEnd は、予定の終わり planned と、延長した終わり overtime の遅いほうを返す。planned が nil なら nil。
func overtimeEnd(planned, overtime *time.Time) *time.Time {
	if planned == nil || overtime == nil || !overtime.After(*planned) {
		return planned
	}

	return overtime
}

// loadOvertime は、予定の終わりの後に担当を取ったとき、延長で決まっている終わりを読んで cache に残し、続きを録るかどうかを返す。
// 2 つ目の戻り値は、読めたかどうか。延長しているかを読めないまま終えると、続きを録れなくなるので、読めるまでやり直す。
func (r *Recorder) loadOvertime(ctx context.Context, cache *sessionCache, now time.Time) (bool, bool) {
	until, resume, err := r.overtime(ctx, &cache.reservation, now)
	if err != nil {
		if ctx.Err() == nil {
			r.logger.WarnContext(ctx, "failed to get the overtime of the recording; retrying", slog.Any("error", err))
		}

		return false, false
	}
	cache.overtimeUntil = until

	return resume, true
}

// overtime は、予定の終わりの後に担当を取ったとき、前の mikan が録っていた録画の、延長で決まっている終わりと、続きを録るかどうかを返す。
// 録画中の録画がなければ、続きを録らない。延ばすのは、録画を始めたときの予定の終わりから MaxExtension までにする。
func (r *Recorder) overtime(ctx context.Context, reservation *sqlc.GetReservationForRecordingRow, now time.Time) (*time.Time, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
	defer cancel()
	row, err := sqlc.New(r.pool).GetRecordingOvertime(ctx, &reservation.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("failed to get the overtime of the recording: %w", err)
	}
	limit := extensionLimit(reservation.ExtensionLimitAt, *reservation.PlannedEndAt)
	if !now.Before(limit) || !resumesOvertime(&row, now) {
		return row.OvertimeUntil, false, nil
	}
	if row.OvertimeUntil != nil && now.Before(*row.OvertimeUntil) {
		return row.OvertimeUntil, true, nil
	}

	return new(minTime(now.Add(ExtensionStep), limit)), true, nil
}

// resumesOvertime は、予定の終わりを過ぎた録画の続きを、now に録るかどうかを返す (設計書 5.4)。
//   - 延長で決まっている終わりの前なら録る。
//   - その終わりを過ぎていても、放送の終わりを検知しておらず、番組表の終了時刻が未定なら録る。延長を記録する前に mikan が落ちたときも含む。
//   - 延長していた番組の終了時刻が、録る mikan のいない間に決まり、まだ来ていなければ録る。
func resumesOvertime(row *sqlc.GetRecordingOvertimeRow, now time.Time) bool {
	switch {
	case row.OvertimeUntil != nil && now.Before(*row.OvertimeUntil):
		return true
	case row.BroadcastEndedAt != nil:
		return false
	case row.EndUndecided:
		return true
	default:
		return row.OvertimeUntil != nil && row.ProgramEndAt != nil && now.Before(*row.ProgramEndAt)
	}
}

// latestOvertime は、録画に記録した、延長で決まっている終わりを読み直す。読めなければ before を返す。
func (r *Recorder) latestOvertime(ctx context.Context, reservation *sqlc.GetReservationForRecordingRow, before *time.Time) *time.Time {
	ctx, cancel := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
	defer cancel()
	row, err := sqlc.New(r.pool).GetRecordingOvertime(ctx, &reservation.ID)
	if err != nil {
		return before
	}

	return row.OvertimeUntil
}

// overtimeAfterGrace は、前の mikan が残した録画を終える前に待った後で、延長で決まっている終わりを読み直し、続きを録るかどうかも返す。
// 待つ間に、前の mikan が、DB に届かずに持っていた延長の終わりを書いたかもしれないからである。読めなければ、前に読めた before を返す。
func (r *Recorder) overtimeAfterGrace(
	ctx context.Context, reservation *sqlc.GetReservationForRecordingRow, before *time.Time,
) (*time.Time, bool) {
	until, resume, err := r.overtime(ctx, reservation, r.clock.Now())
	if err != nil {
		r.logger.WarnContext(ctx, "failed to get the overtime of the recording again", slog.Any("error", err))

		return before, false
	}

	return until, resume
}

// resumeOvertime は、延長した終わり until から、録画 recording の続きを録るようにする。until が nil (延長していない) なら何もしない。
func (t *endTracker) resumeOvertime(recording *sqlc.Recording, until *time.Time) {
	if until == nil {
		return
	}
	t.overtime.resumedUntil, t.overtime.until = *until, *until
	if recording.OvertimeUntil != nil {
		t.overtime.saved = *recording.OvertimeUntil
	}
	// 番組表の終わりで延ばすときも、前の mikan の続きから延ばす。
	t.extendedUntil = *until
}

// plannedEnd は、最後に読めた予約の予定の終わりを返す。延長していれば、延長した終わりを返す。割り当てを消されていれば nil。
func (t *endTracker) plannedEnd() *time.Time {
	return overtimeEnd(t.last.PlannedEndAt, &t.overtime.until)
}

// keepOvertime は、予定の終わり planned を過ぎて録っている録画の、now に決まっている終わり end を記録し、end を返す。
// 続きを録り始めた直後で、EIT[p/f] をまだ読んでいなければ、前の mikan が決めた終わりまでは録る。
// EIT[p/f] だけで延長が分かる番組では、番組表の終わりは予定の終わりのままだからである。番組表の終わりが予定の終わりより後に決まっていれば、
// 番組表で延長が分かるので、その終わりで止める。
func (t *endTracker) keepOvertime(ctx context.Context, planned, end, now time.Time) time.Time {
	decided := t.lastProgram != nil && !t.lastProgram.EndUndecided && t.lastProgram.EndAt.After(planned)
	if t.broadcast != nil && !t.broadcast.observed && !decided {
		end = maxTime(end, t.overtime.resumedUntil)
	}
	if now.Before(planned) || !now.Before(end) || !t.overran(planned) {
		return end
	}
	t.overtime.until = end
	// 仮の録画で録っている間 (#1073) は、記録する行がない。DB に届くようになったら記録する。
	if t.unreachable || t.savedRecordingID.Load() == nil {
		return end
	}
	if saved := t.overtime.saved; !saved.IsZero() && !end.Before(saved) && end.Sub(saved) < overtimeSaveInterval {
		return end
	}
	if err := t.saveOvertime(ctx); err != nil && ctx.Err() == nil {
		t.recorder.logger.WarnContext(ctx, "failed to record the overtime", slog.Any("error", err))
	}

	return end
}

// overran は、番組が予定の終わり planned を過ぎても続いていると確認できたかどうかを返す。番組表の終了時刻が未定になったか、
// planned の後に読んだ EIT[p/f] で、予約した番組が放送中か次の番組だったときである。
// ストリームが届かないまま、延長に備えて待っているだけのときは含めない (stalledEnd)。
func (t *endTracker) overran(planned time.Time) bool {
	return !t.extendedUntil.IsZero() || t.broadcast.seenAfter(planned)
}

// saveOvertime は、今決まっている録画の終わりを記録する。延長していないか、記録したものから変わっていなければ、何もしない。
func (t *endTracker) saveOvertime(ctx context.Context) error {
	until := t.overtime.until
	if until.IsZero() || until.Equal(t.overtime.saved) {
		return nil
	}
	r := t.recorder
	if err := sqlc.New(r.pool).SetRecordingOvertimeUntil(ctx, sqlc.SetRecordingOvertimeUntilParams{
		Until: &until, Now: r.clock.Now(), ID: t.recordingID,
	}); err != nil {
		return fmt.Errorf("failed to record the overtime: %w", err)
	}
	t.overtime.saved = until

	return nil
}
