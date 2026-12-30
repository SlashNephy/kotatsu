package main

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
)

const (
	// yieldingEventID と yieldedEventID は、yield-tuner で、途中でチューナーを譲る番組と、後ろの優先度の高い番組のイベント ID。
	yieldingEventID = 61001
	yieldedEventID  = 61002
	// yieldAfter は、譲る番組の始まりから、後ろの番組の始まりまでの時間。
	yieldAfter = 50 * time.Second
	// yieldedRecordFor は、後ろの番組の長さ。譲る番組は、後ろの番組と同時に終わる。
	yieldedRecordFor = 30 * time.Second
	// yieldTolerance は、後ろの番組を、録る予定の始まりから遅れて録り始めてよい時間。同じ時刻に、前の録画がチューナーを空ける。
	yieldTolerance = 10 * time.Second
	// undecidedDuration は、終了時刻が未定の番組の長さ (Mirakurun の返し方)。
	undecidedDuration = time.Millisecond
)

// yieldTuner は、チューナーが 1 本しかなく、後ろの優先度の高い予約に本編の終わりを削られた録画が、番組の終わりが未定になっても延長せず、
// 予定の終わりでチューナーを譲り、後ろの予約を始まりから録れることを確認する (recording-first、設計書 5.1)。
func yieldTuner(ctx context.Context, s *stack) error {
	firstID, secondID, err := s.startSingleTunerStack(ctx)
	if err != nil {
		return err
	}
	startAt := time.Now().Add(leadTime + domain.DefaultMarginSeconds*time.Second).Truncate(time.Second)
	low := yieldProgram(firstID, yieldingEventID, "E2E の途中で譲る番組", startAt, yieldAfter+yieldedRecordFor)
	high := yieldProgram(secondID, yieldedEventID, "E2E の優先度の高い番組", startAt.Add(yieldAfter), yieldedRecordFor)
	s.fake.AddProgram(low)
	s.fake.AddProgram(high)
	var overrides domain.RecordingOverrides
	overrides.Priority = new(10)
	highRec, err := s.reserveProgram(ctx, secondID, yieldedEventID, &overrides)
	if err != nil {
		return err
	}
	lowRec, err := s.reserveProgram(ctx, firstID, yieldingEventID, nil)
	if err != nil {
		return err
	}
	err = s.eventually(ctx, "the lower reservation yields its end", leadTime, func(ctx context.Context) (bool, error) {
		var partial bool
		err := s.pool.QueryRow(ctx, `SELECT l.assignment_state = 'partial' AND l.planned_end_at = h.planned_start_at
			FROM reservations l, reservations h WHERE l.id = $1 AND h.id = $2`, lowRec, highRec).Scan(&partial)

		return partial, err
	})
	if err != nil {
		return err
	}
	lowRecording := &recording{reservationID: lowRec, endAt: startAt.Add(yieldAfter), holder: ""}
	err = s.eventually(ctx, "a mikan starts the lower recording", leadTime+stepTimeout, func(ctx context.Context) (bool, error) {
		state, err := s.state(ctx, lowRecording)

		return err == nil && state.segments > 0, err
	})
	if err != nil {
		return err
	}
	// 録画中に、放送の延長が決まり、番組の終わりが未定になる。
	if err := s.fake.RescheduleProgram(low.ID, startAt, undecidedDuration); err != nil {
		return err
	}
	err = s.eventually(ctx, "the program end becomes undecided", yieldAfter, func(ctx context.Context) (bool, error) {
		var undecided bool
		err := s.pool.QueryRow(ctx, "SELECT end_undecided FROM programs WHERE service_id = $1 AND event_id = $2", firstID, yieldingEventID).Scan(&undecided)

		return undecided, err
	})
	if err != nil {
		return err
	}
	if err := s.waitForEnd(ctx, lowRecording, []string{stateCompleted, stateCompletedWithErrors}, 1); err != nil {
		return fmt.Errorf("the lower recording: %w", err)
	}

	return s.checkRecordedOnTime(ctx, highRec, startAt.Add(yieldAfter+yieldedRecordFor))
}

// startSingleTunerStack は、地上波のチューナーを 1 本にして neko と mikan を立て、チャンネルの違う 2 つのサービスの ID を返す。
func (s *stack) startSingleTunerStack(ctx context.Context) (int64, int64, error) {
	s.fake.SetTuners([]*faketuner.TunerConfig{{Name: "GR0", Types: []string{"GR"}, IsRemote: false, IsFault: false}})
	if _, err := s.startRecordingStack(ctx); err != nil {
		return 0, 0, err
	}
	var firstID, secondID int64
	err := s.eventually(ctx, "two services on different channels are imported", stepTimeout, func(ctx context.Context) (bool, error) {
		err := s.pool.QueryRow(ctx, `SELECT a.id, b.id FROM services a JOIN services b ON b.channel_type = a.channel_type AND b.channel <> a.channel
			WHERE a.channel_type = 'GR' ORDER BY a.id, b.id LIMIT 1`).Scan(&firstID, &secondID)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}

		return err == nil, err
	})

	return firstID, secondID, err
}

// checkRecordedOnTime は、予約 reservationID の録画が、録る予定の始まりから yieldTolerance までに始まり、番組の終わり endAt まで録って
// 完了することを確認する。
func (s *stack) checkRecordedOnTime(ctx context.Context, reservationID uuid.UUID, endAt time.Time) error {
	rec := &recording{reservationID: reservationID, endAt: endAt, holder: ""}
	// 予定の始まりまでの時間も待つ。
	if err := s.eventually(ctx, "the recording starts", max(0, time.Until(endAt))+stepTimeout, func(ctx context.Context) (bool, error) {
		state, err := s.state(ctx, rec)

		return err == nil && state.segments > 0, err
	}); err != nil {
		return err
	}
	var late time.Duration
	err := s.pool.QueryRow(ctx, `SELECT f.started_at - v.planned_start_at FROM recordings r JOIN reservations v ON v.id = r.reservation_id
		JOIN recording_files f ON f.recording_id = r.id AND f.kind = 'segment' WHERE v.id = $1 ORDER BY f.started_at LIMIT 1`, reservationID).Scan(&late)
	if err != nil {
		return fmt.Errorf("failed to read the start of the recording: %w", err)
	}
	if late > yieldTolerance {
		return fmt.Errorf("the recording started %s after its planned start", late)
	}

	return s.waitForEnd(ctx, rec, []string{stateCompleted, stateCompletedWithErrors}, 1)
}

// waitForAssignment は、予約 reservationID の割り当てが、番組 program の時刻のまま、状態 want になるまで待つ。
func (s *stack) waitForAssignment(ctx context.Context, reservationID uuid.UUID, want domain.AssignmentState, program *faketuner.Program) error {
	return s.eventually(ctx, "the reservation becomes "+string(want), stepTimeout, func(ctx context.Context) (bool, error) {
		var state domain.AssignmentState
		var startAt time.Time
		var planned bool
		err := s.pool.QueryRow(ctx, "SELECT assignment_state, start_at, planned_start_at <= start_at AND planned_end_at >= end_at FROM reservations WHERE id = $1 AND planned_start_at IS NOT NULL", reservationID).
			Scan(&state, &startAt, &planned)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}

		return err == nil && state == want && planned && startAt.UnixMilli() == program.StartAt, err
	})
}

func yieldProgram(serviceID int64, eventID int, name string, startAt time.Time, duration time.Duration) *faketuner.Program {
	network, service := int(serviceID/serviceIDBase), int(serviceID%serviceIDBase)

	return &faketuner.Program{
		ID: faketuner.ProgramID(network, service, eventID), EventID: eventID, ServiceID: service, NetworkID: network,
		StartAt: startAt.UnixMilli(), Duration: duration.Milliseconds(), IsFree: true,
		Name: name, Description: "", Extended: nil, Audios: nil, Video: nil, Series: nil,
		RelatedItems: []*faketuner.RelatedItem{},
	}
}

// reserveProgram は、サービス serviceID の番組 eventID が番組表に取り込まれるのを待って予約し、予約の ID を返す。
func (s *stack) reserveProgram(ctx context.Context, serviceID int64, eventID int, overrides *domain.RecordingOverrides) (uuid.UUID, error) {
	err := s.eventually(ctx, "the program is imported", stepTimeout, func(ctx context.Context) (bool, error) {
		var n int
		err := s.pool.QueryRow(ctx, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = $2", serviceID, eventID).Scan(&n)

		return n == 1, err
	})
	if err != nil {
		return uuid.UUID{}, err
	}
	clk := clock.Real{}
	reservation, _, err := reserve.NewReservations(clk, audit.NewRecorder(clk)).CreateProgram(ctx, s.pool, audit.System("e2e"), &reserve.ProgramInput{
		ServiceID: serviceID, EventID: int64(eventID), FollowEventRelay: false, Overrides: overrides, EnableExisting: false,
	})
	if err != nil {
		return uuid.UUID{}, fmt.Errorf("failed to reserve: %w", err)
	}

	return reservation.ID, nil
}
