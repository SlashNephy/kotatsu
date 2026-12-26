package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
)

const (
	// relayingEventID と relayedEventID は、relay-overtime で、延長してからリレーする番組と、リレー先の番組のイベント ID。
	relayingEventID = 61011
	relayedEventID  = 61012
	// relayOvertimeShift は、録っている番組と予約の時刻を過去へずらす時間。リレー先を待つ 1 時間 (付録 A) より長くする。
	relayOvertimeShift = 70 * time.Minute
	// relayedRecordFor は、リレー先の番組の長さ。
	relayedRecordFor = 30 * time.Second
)

// relayOvertime は、予定の終わりから 1 時間を過ぎて延長している録画の番組が、臨時のサブチャンネルへリレーしたとき、
// リレー先の番組の予約を作り、続きを録ることを確認する (relay-after-recorded-end、設計書 4.6)。
// 1 時間を待たずに確認するため、延長が始まってから、番組と予約の時刻を過去へずらす。mikan は、延長した終わりを今の時刻から決め、
// neko は、終わりの過ぎた予約を割り当て直さないので、ずらしても録画は続く。
func relayOvertime(ctx context.Context, s *stack) error {
	if _, err := s.startRecordingStack(ctx); err != nil {
		return err
	}
	var serviceID, targetID int64
	err := s.eventually(ctx, "two services on the same channel are imported", stepTimeout, func(ctx context.Context) (bool, error) {
		err := s.pool.QueryRow(ctx, `SELECT a.id, b.id FROM services a JOIN services b ON b.channel_type = a.channel_type AND b.channel = a.channel AND b.id > a.id
			WHERE a.channel_type = 'GR' ORDER BY a.id, b.id LIMIT 1`).Scan(&serviceID, &targetID)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}

		return err == nil, err
	})
	if err != nil {
		return err
	}
	startAt := time.Now().Add(leadTime).Truncate(time.Second)
	program := yieldProgram(serviceID, relayingEventID, "E2E の延長してリレーする番組", startAt, 30*time.Second)
	target := yieldProgram(targetID, relayedEventID, "E2E のリレー先の番組", startAt, relayedRecordFor)
	program.RelatedItems = []*faketuner.RelatedItem{
		{Type: "relay", NetworkID: target.NetworkID, ServiceID: target.ServiceID, EventID: relayedEventID},
	}
	rec, err := s.recordProgram(ctx, serviceID, program)
	if err != nil {
		return err
	}
	if err := s.exec(ctx, "UPDATE reservations SET follow_event_relay = true WHERE id = $1", rec.reservationID); err != nil {
		return err
	}
	if err := s.fake.RescheduleProgram(program.ID, startAt, undecidedDuration); err != nil {
		return err
	}
	err = s.eventually(ctx, "the recording runs over the planned end", time.Until(rec.endAt)+stepTimeout, func(ctx context.Context) (bool, error) {
		var overran bool
		err := s.pool.QueryRow(ctx, "SELECT coalesce(overtime_until > $2, false) FROM recordings WHERE reservation_id = $1", rec.reservationID, rec.endAt).Scan(&overran)

		return overran, err
	})
	if err != nil {
		return err
	}
	shiftedAt := startAt.Add(-relayOvertimeShift)
	if err := s.shiftToPast(ctx, rec, program.ID, shiftedAt); err != nil {
		return err
	}
	if state, err := s.state(ctx, rec); err != nil || state.state != stateRecording {
		return errors.Join(err, errors.New("the recording stopped before the relay"))
	}

	return s.checkRelayed(ctx, rec, program.ID, shiftedAt, target)
}

// shiftToPast は、録っている番組 programID の開始を startAt へずらし、予約の時刻も同じだけ過去へずらす。
func (s *stack) shiftToPast(ctx context.Context, rec *recording, programID int64, startAt time.Time) error {
	if err := s.fake.RescheduleProgram(programID, startAt, undecidedDuration); err != nil {
		return err
	}
	err := s.eventually(ctx, "the shifted program is imported", stepTimeout, func(ctx context.Context) (bool, error) {
		var imported bool
		err := s.pool.QueryRow(ctx, `SELECT p.start_at = $2 FROM reservations r JOIN programs p ON p.service_id = r.service_id AND p.event_id = r.event_id
			WHERE r.id = $1`, rec.reservationID, startAt).Scan(&imported)

		return imported, err
	})
	if err != nil {
		return err
	}

	return s.exec(ctx, `UPDATE reservations SET start_at = start_at - $2::interval, end_at = end_at - $2::interval,
		planned_start_at = planned_start_at - $2::interval, planned_end_at = planned_end_at - $2::interval WHERE id = $1`,
		rec.reservationID, relayOvertimeShift)
}

// checkRelayed は、今の時刻に始まるリレー先の番組 target を番組表に出し、startAt に始まった番組 programID をその時刻で終わらせて、
// 続きが録れることを確認する。
func (s *stack) checkRelayed(ctx context.Context, rec *recording, programID int64, startAt time.Time, target *faketuner.Program) error {
	relayAt := time.Now().Truncate(time.Second)
	if airing := s.fake.AiringProgram(target.NetworkID, target.ServiceID, relayAt); airing != nil {
		start := time.UnixMilli(airing.StartAt)
		if err := s.fake.RescheduleProgram(airing.ID, start, relayAt.Sub(start)); err != nil {
			return err
		}
	}
	target.StartAt = relayAt.UnixMilli()
	s.fake.AddProgram(target)
	var relayedID uuid.UUID
	err := s.eventually(ctx, "the relayed reservation is created", stepTimeout, func(ctx context.Context) (bool, error) {
		err := s.pool.QueryRow(ctx, "SELECT id FROM reservations WHERE relayed_from = $1", rec.reservationID).Scan(&relayedID)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}

		return err == nil, err
	})
	if err != nil {
		return fmt.Errorf("%s: %w", domain.InvariantRelayAfterRecordedEnd, err)
	}
	s.logger.InfoContext(ctx, "the relayed reservation was created", slog.Duration("after", time.Since(relayAt)))
	if err := s.fake.RescheduleProgram(programID, startAt, relayAt.Sub(startAt)); err != nil {
		return err
	}
	// 予定の開始を過去へずらしたので、始まりの欠けた録画 (partial) になる。
	if err := s.waitForEnd(ctx, rec, []string{statePartial}, 1); err != nil {
		return err
	}

	return s.waitForEnd(ctx, &recording{reservationID: relayedID, endAt: relayAt.Add(relayedRecordFor), holder: ""},
		[]string{stateCompleted, stateCompletedWithErrors}, 1)
}
