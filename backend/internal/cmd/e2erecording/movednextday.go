package main

import (
	"context"
	"fmt"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

const (
	// movedEventID と afterLimitEventID は、moved-next-day で、録り始めた後に翌日へ動く番組と、上限の後に始まる番組のイベント ID。
	movedEventID      = 61005
	afterLimitEventID = 61006
	// movedRecordFor は、翌日へ動く番組の長さ。
	movedRecordFor = time.Minute
	// movedLimitAfter は、予定の終わりから、縮めた上限までの時間。
	movedLimitAfter = 30 * time.Second
	// afterLimitMargin は、上限から、次の予約を録り始めるまでの間隔。
	afterLimitMargin = 5 * time.Second
)

// movedNextDay は、チューナーが 1 本しかなく、録り始めた後に番組が翌日へ動いたとき、延長の上限で録画を止め、
// 上限の後に始まる別のチャンネルの予約を、始まりから録ることを確認する (設計書 4.5、5.1、#3317)。
// モックのチューナーサーバーの EIT[p/f] には予約した番組が出ないので、録画は一度も放送中にならなかったとして失敗にし、録った TS は残す (設計書 5.5)。
// 3 時間を待たずに確認するため、録画を始めてから、DB に記録した上限を予定の終わりの近くへずらす。
func movedNextDay(ctx context.Context, s *stack) error {
	firstID, secondID, err := s.startSingleTunerStack(ctx)
	if err != nil {
		return err
	}
	margin := domain.DefaultMarginSeconds * time.Second
	startAt := time.Now().Add(leadTime + margin).Truncate(time.Second)
	limit := startAt.Add(movedRecordFor + margin + movedLimitAfter)
	nextStartAt := limit.Add(margin + afterLimitMargin)
	moved := yieldProgram(firstID, movedEventID, "E2E の翌日へ動く番組", startAt, movedRecordFor)
	next := yieldProgram(secondID, afterLimitEventID, "E2E の上限の後に始まる番組", nextStartAt, waitedRecordFor)
	s.fake.AddProgram(next)
	nextRec, err := s.reserveProgram(ctx, secondID, afterLimitEventID, nil)
	if err != nil {
		return err
	}
	rec, err := s.recordProgram(ctx, firstID, moved)
	if err != nil {
		return err
	}
	if err := s.exec(ctx, "UPDATE recordings SET extension_limit_at = $2 WHERE reservation_id = $1", rec.reservationID, limit); err != nil {
		return err
	}

	// 録り始めた後に、番組が翌日へ動く。
	movedAt := startAt.Add(24 * time.Hour)
	if err := s.fake.RescheduleProgram(moved.ID, movedAt, movedRecordFor); err != nil {
		return err
	}
	err = s.eventually(ctx, "the recording is planned to end at the limit", stepTimeout, func(ctx context.Context) (bool, error) {
		var planned bool
		err := s.pool.QueryRow(ctx, "SELECT start_at = $2 AND assignment_state = 'partial' AND planned_end_at = $3 FROM reservations WHERE id = $1",
			rec.reservationID, movedAt, limit).Scan(&planned)

		return planned, err
	})
	if err != nil {
		return err
	}
	if err := s.waitForAssignment(ctx, nextRec, domain.AssignmentStateOK, next); err != nil {
		return err
	}
	rec.endAt = limit
	if err := s.waitForEnd(ctx, rec, []string{string(domain.RecordingStateFailed)}, 1); err != nil {
		return err
	}
	state, err := s.state(ctx, rec)
	if err != nil {
		return err
	}
	if state.failureReason != string(domain.RecordingFailureReasonProgramNotFound) {
		return fmt.Errorf("the recording failed as %s", state.failureReason)
	}

	return s.checkRecordedOnTime(ctx, nextRec, nextStartAt.Add(waitedRecordFor))
}
