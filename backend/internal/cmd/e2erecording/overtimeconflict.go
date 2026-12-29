package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

const (
	// overtimeConflictEventID と afterOvertimeEventID は、overtime-conflict で、延長する番組と、その後ろの番組のイベント ID。
	overtimeConflictEventID = 61013
	afterOvertimeEventID    = 61014
	// overtimeConflictRecordFor は、延長する番組の、延長する前の長さ。
	overtimeConflictRecordFor = 30 * time.Second
	// afterOvertimeRecordFor は、後ろの番組の長さ。5 分ずつ延びる延長が終わった後にも録れるよう、長くする。
	afterOvertimeRecordFor = 10 * time.Minute
	// afterOvertimeWatch は、チューナーが空いてから、後ろの番組を録れていることを確認するまでの上限。
	afterOvertimeWatch = 30 * time.Second
)

// overtimeConflict は、チューナーが 1 本しかなく、録っている番組が延長したとき、後ろに始まる別のチャンネルの優先度の高い予約を
// 「一部のみ」にして 1 回だけ通知し、延長した録画を中止すれば、見込みの時刻を待たずに後ろの予約を録り始めることを確認する
// (設計書 4.5、6.2、#3305)。
func overtimeConflict(ctx context.Context, s *stack) error {
	firstID, secondID, err := s.startSingleTunerStack(ctx)
	if err != nil {
		return err
	}
	startAt := time.Now().Add(leadTime + domain.DefaultMarginSeconds*time.Second).Truncate(time.Second)
	endAt := startAt.Add(overtimeConflictRecordFor)
	extended := yieldProgram(firstID, overtimeConflictEventID, "E2E の延長する番組", startAt, overtimeConflictRecordFor)
	next := yieldProgram(secondID, afterOvertimeEventID, "E2E の延長の後ろの番組", endAt, afterOvertimeRecordFor)
	s.fake.AddProgram(next)
	var overrides domain.RecordingOverrides
	overrides.Priority = new(10)
	nextID, err := s.reserveProgram(ctx, secondID, afterOvertimeEventID, &overrides)
	if err != nil {
		return err
	}
	rec, err := s.recordProgram(ctx, firstID, extended)
	if err != nil {
		return err
	}
	if err := s.fake.RescheduleProgram(extended.ID, startAt, undecidedDuration); err != nil {
		return err
	}

	err = s.eventually(ctx, "the next reservation is shortened by the overtime", time.Until(rec.endAt)+2*time.Minute, func(ctx context.Context) (bool, error) {
		var shortened bool
		err := s.pool.QueryRow(ctx, `SELECT assignment_state = 'partial' AND planned_start_at > now() AND $2 = ANY (assignment_peers)
			FROM reservations WHERE id = $1`, nextID, rec.reservationID).Scan(&shortened)

		return shortened, err
	})
	if err != nil {
		return err
	}
	var notified int
	err = s.pool.QueryRow(ctx, `SELECT count(*) FROM notification_events
		WHERE kind = 'reservation_conflict' AND payload->>'reservationId' = $1 AND (payload->>'partial')::boolean`, nextID.String()).Scan(&notified)
	if err != nil {
		return fmt.Errorf("failed to count the conflict notifications: %w", err)
	}
	if notified != 1 {
		return fmt.Errorf("the shortened reservation was notified %d times", notified)
	}
	if state, err := s.state(ctx, rec); err != nil || state.state != stateRecording {
		return errors.Join(err, errors.New("the overtime recording did not keep its tuner"))
	}

	// 延長した録画を中止すると、見込みの時刻を待たずに録り始める。
	if err := s.exec(ctx, "UPDATE reservations SET enabled = false WHERE id = $1", rec.reservationID); err != nil {
		return err
	}

	return s.eventually(ctx, "the next reservation is recorded as soon as the tuner is released", afterOvertimeWatch, func(ctx context.Context) (bool, error) {
		var recorded bool
		err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM recordings r JOIN recording_files f ON f.recording_id = r.id
			WHERE r.reservation_id = $1 AND r.state = 'recording')`, nextID).Scan(&recorded)

		return recorded, err
	})
}
