package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
)

const (
	// overtimeEventID は、handover-overtime で録る番組の eventId。
	overtimeEventID = 40009
	// overtimeAfterEnd は、handover-overtime で、予定の終わりを過ぎてから、録っている mikan を止めるまでの時間。
	overtimeAfterEnd = 10 * time.Second
	// overtimeRecordFor は、handover-overtime で、引き継いだ mikan に録らせる時間。
	overtimeRecordFor = 15 * time.Second
)

// handoverOvertime は、終了時刻が未定のまま予定の終わりを過ぎて録っている mikan を止めても、引き継いだ mikan が、残された録画として終えずに、
// 番組の終わりが決まるまで続きを録ることを確認する (設計書 5.1、5.4)。
func handoverOvertime(ctx context.Context, s *stack) error {
	serviceID, err := s.startRecordingStack(ctx)
	if err != nil {
		return err
	}
	holder := s.processes[len(s.processes)-1]
	network, service := int(serviceID/serviceIDBase), int(serviceID%serviceIDBase)
	startAt := time.Now().Add(leadTime).Truncate(time.Second)
	program := &faketuner.Program{
		ID: faketuner.ProgramID(network, service, overtimeEventID), EventID: overtimeEventID, ServiceID: service, NetworkID: network,
		StartAt: startAt.UnixMilli(), Duration: (30 * time.Second).Milliseconds(), IsFree: true,
		Name: "E2E の延長する番組", Description: "", Extended: nil, Audios: nil, Video: nil, Series: nil,
		RelatedItems: []*faketuner.RelatedItem{},
	}
	rec, err := s.recordProgram(ctx, serviceID, program)
	if err != nil {
		return err
	}
	// 放送中に、終了時刻が未定になる。Mirakurun は、未定の番組の長さを 1 ミリ秒で返す。
	if err := s.fake.RescheduleProgram(program.ID, startAt, time.Millisecond); err != nil {
		return err
	}
	successor, err := s.start(ctx, s.opts.kotatsu, "mikan")
	if err != nil {
		return err
	}
	if err := s.waitForAlive(ctx, successor); err != nil {
		return err
	}
	if err := sleep(ctx, time.Until(rec.endAt.Add(overtimeAfterEnd))); err != nil {
		return err
	}
	before, err := s.segments(ctx, rec)
	if err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "stopping the mikan that records past the planned end", slog.String("mikan", holder.name))
	if err := holder.terminate(); err != nil {
		return err
	}
	if err := s.waitForTakeOver(ctx, rec, before, successor); err != nil {
		return err
	}
	if err := holder.wait(stepTimeout); err != nil {
		return err
	}
	if err := sleep(ctx, overtimeRecordFor); err != nil {
		return err
	}

	// 番組の終わりが決まったら、その終わりで止まる。
	endedAt := time.Now().Truncate(time.Second)
	if err := s.fake.RescheduleProgram(program.ID, startAt, endedAt.Sub(startAt)); err != nil {
		return err
	}
	if err := s.waitForCompletion(ctx, rec); err != nil {
		return err
	}
	var recordedUntil *time.Time
	if err := s.pool.QueryRow(ctx, "SELECT recorded_until FROM recordings WHERE reservation_id = $1", rec.reservationID).Scan(&recordedUntil); err != nil {
		return fmt.Errorf("failed to read the recording: %w", err)
	}
	if recordedUntil == nil {
		return errors.New("the recording does not have the end")
	}
	if recordedUntil.Before(endedAt) {
		return fmt.Errorf("the recording stopped at %s before the program ended at %s", recordedUntil, endedAt)
	}

	return nil
}
