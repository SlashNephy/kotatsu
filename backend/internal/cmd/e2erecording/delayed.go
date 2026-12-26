package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
)

const (
	// delayedEventID と waitedEventID は、delayed-after-start で、録り始めた後に繰り下がる番組と、待っている間に始まる番組のイベント ID。
	delayedEventID = 61003
	waitedEventID  = 61004
	// delayedRecordFor は、繰り下がる番組の長さ。
	delayedRecordFor = time.Minute
	// waitedAfter は、繰り下がる番組の元の始まりから、待っている間に始まる番組の始まりまでの時間。
	waitedAfter = 90 * time.Second
	// waitedRecordFor は、待っている間に始まる番組の長さ。
	waitedRecordFor = 30 * time.Second
	// delayFor は、番組を繰り下げる時間。待っている間に始まる番組より後にする。
	delayFor = 150 * time.Second
)

// delayedAfterStart は、チューナーが 1 本しかなく、録り始めた後に番組が繰り下がったとき、待っている間に始まる別のチャンネルの
// 優先度の高い予約を、始まる前に競合にして通知し、待っている録画を中止すれば、その予約を始まりから録れることを確認する
// (recording-first、設計書 4.5、#3306)。
func delayedAfterStart(ctx context.Context, s *stack) error {
	firstID, secondID, err := s.startSingleTunerStack(ctx)
	if err != nil {
		return err
	}
	startAt := time.Now().Add(leadTime + domain.DefaultMarginSeconds*time.Second).Truncate(time.Second)
	delayed := yieldProgram(firstID, delayedEventID, "E2E の繰り下がる番組", startAt, delayedRecordFor)
	waited := yieldProgram(secondID, waitedEventID, "E2E の待っている間に始まる番組", startAt.Add(waitedAfter), waitedRecordFor)
	s.fake.AddProgram(waited)
	var overrides domain.RecordingOverrides
	overrides.Priority = new(10)
	waitedRec, err := s.reserveProgram(ctx, secondID, waitedEventID, &overrides)
	if err != nil {
		return err
	}
	delayedRec, err := s.recordProgram(ctx, firstID, delayed)
	if err != nil {
		return err
	}
	if err := s.waitForAssignment(ctx, waitedRec, domain.AssignmentStateOK, waited); err != nil {
		return err
	}

	// 録り始めた後に、番組が繰り下がる。
	if err := s.fake.RescheduleProgram(delayed.ID, startAt.Add(delayFor), delayedRecordFor); err != nil {
		return err
	}
	delayed.StartAt = startAt.Add(delayFor).UnixMilli()
	if err := s.waitForAssignment(ctx, delayedRec.reservationID, domain.AssignmentStateOK, delayed); err != nil {
		return err
	}
	if err := s.waitForAssignment(ctx, waitedRec, domain.AssignmentStateConflict, waited); err != nil {
		return err
	}
	var notified int
	err = s.pool.QueryRow(ctx, "SELECT count(*) FROM notification_events WHERE kind = 'reservation_conflict' AND payload->>'reservationId' = $1", waitedRec.String()).
		Scan(&notified)
	if err != nil {
		return fmt.Errorf("failed to count the conflict notifications: %w", err)
	}
	if notified != 1 {
		return fmt.Errorf("the conflict was notified %d times", notified)
	}
	left := time.Until(startAt.Add(waitedAfter))
	if left <= 0 {
		return errors.New("the conflict was not found before the program starts")
	}
	s.logger.InfoContext(ctx, "the conflict was found before the program starts", slog.Duration("left", left))

	// 待っている録画を中止すると、チューナーが空く。
	clk := clock.Real{}
	if err := reserve.NewReservations(clk, audit.NewRecorder(clk)).Delete(ctx, s.pool, audit.System("e2e"), delayedRec.reservationID); err != nil {
		return fmt.Errorf("failed to stop the delayed recording: %w", err)
	}
	if err := s.waitForAssignment(ctx, waitedRec, domain.AssignmentStateOK, waited); err != nil {
		return err
	}

	return s.checkRecordedOnTime(ctx, waitedRec, startAt.Add(waitedAfter+waitedRecordFor))
}
