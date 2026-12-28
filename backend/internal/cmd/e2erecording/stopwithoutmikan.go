package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
)

// stopWithoutMikan は、録っている mikan が落ち、録画を終える人がいないまま予約を消すと、neko が録画を中止にすることを確認する。
// 通知の payload の rules は、mikan が中止にしたときと同じく、空の配列にする。
func stopWithoutMikan(ctx context.Context, s *stack) error {
	if err := s.migrate(ctx, s.opts.kotatsu); err != nil {
		return err
	}
	if _, err := s.start(ctx, s.opts.kotatsu, "neko"); err != nil {
		return err
	}
	mikan, err := s.start(ctx, s.opts.kotatsu, "mikan")
	if err != nil {
		return err
	}
	if err := s.waitForAlive(ctx, mikan); err != nil {
		return err
	}
	rec, err := s.reserve(ctx, leadTime, stopRecordFor)
	if err != nil {
		return err
	}
	err = s.eventually(ctx, "the mikan starts recording", leadTime+stepTimeout, func(ctx context.Context) (bool, error) {
		state, err := s.state(ctx, rec)

		return err == nil && state.segments > 0, err
	})
	if err != nil {
		return err
	}
	// 予約を消すと、録画の reservation_id は NULL になるので、録画の ID で追う。
	var recordingID uuid.UUID
	if err := s.pool.QueryRow(ctx, "SELECT id FROM recordings WHERE reservation_id = $1", rec.reservationID).Scan(&recordingID); err != nil {
		return fmt.Errorf("failed to find the recording: %w", err)
	}
	s.logger.InfoContext(ctx, "crashing the mikan that records", slog.String("mikan", mikan.name))
	if err := mikan.crash(); err != nil {
		return err
	}
	clk := clock.Real{}
	if err := reserve.NewReservations(clk, audit.NewRecorder(clk)).Delete(ctx, s.pool, audit.System("e2e"), rec.reservationID); err != nil {
		return fmt.Errorf("failed to delete the reservation: %w", err)
	}
	// neko は、番組の終わりから猶予 (recording.StuckGrace) が過ぎた録画だけを終えるので、録画の時間を過去にずらして、待たずに済ませる。
	err = s.exec(ctx, "UPDATE recordings SET start_at = start_at - interval '1 hour', end_at = end_at - interval '1 hour' WHERE id = $1", recordingID)
	if err != nil {
		return err
	}
	var state string
	err = s.eventually(ctx, "the neko stops the recording", stepTimeout, func(ctx context.Context) (bool, error) {
		err := s.pool.QueryRow(ctx, "SELECT state FROM recordings WHERE id = $1", recordingID).Scan(&state)

		return state != stateRecording, err
	})
	if err != nil {
		return err
	}
	if state != "stopped" {
		return fmt.Errorf("the recording ended as %s", state)
	}

	return s.checkStoppedWithoutRules(ctx)
}

// checkStoppedWithoutRules は、録画を中止にした通知が 1 件だけあり、失敗には数えず、payload の rules が空の配列であることを確認する。
func (s *stack) checkStoppedWithoutRules(ctx context.Context) error {
	var failures, failed, stopped int
	err := s.pool.QueryRow(ctx, `SELECT (SELECT coalesce(sum(count), 0) FROM recording_failure_counts),
		(SELECT count(*) FROM notification_events WHERE kind = 'recording_failed'),
		(SELECT count(*) FROM notification_events WHERE kind = 'recording_stopped')`).Scan(&failures, &failed, &stopped)
	if err != nil {
		return fmt.Errorf("failed to count the failures: %w", err)
	}
	if failures != 0 || failed != 0 || stopped != 1 {
		return fmt.Errorf("unexpected events: %d failures counted, %d failed and %d stopped notifications", failures, failed, stopped)
	}
	var payload []byte
	if err := s.pool.QueryRow(ctx, "SELECT payload FROM notification_events WHERE kind = 'recording_stopped'").Scan(&payload); err != nil {
		return fmt.Errorf("failed to read the notification: %w", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil {
		return fmt.Errorf("failed to decode the notification: %w", err)
	}
	rules, ok := fields["rules"]
	if !ok {
		return errors.New("the notification has no rules")
	}
	if string(rules) != "[]" {
		return fmt.Errorf("the notification has rules %s; want an empty array", rules)
	}

	return nil
}
