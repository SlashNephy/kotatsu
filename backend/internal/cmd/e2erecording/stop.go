package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
)

// stopRecordFor は、中止する録画の長さ。中止してから予定の終わりまでに、止まったことを確認できる長さにする。
const stopRecordFor = 2 * time.Minute

// stopRecording は、録画中に予約を消すと、予定の終わりを待たずに録画が止まり、録れたファイルが残ることを確認する。
func stopRecording(ctx context.Context, s *stack) error {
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
	clk := clock.Real{}
	if err := reserve.NewReservations(clk, audit.NewRecorder(clk)).Delete(ctx, s.pool, audit.System("e2e"), rec.reservationID); err != nil {
		return fmt.Errorf("failed to stop the recording: %w", err)
	}
	stoppedAt := time.Now()
	var state string
	err = s.eventually(ctx, "the recording stops", stepTimeout, func(ctx context.Context) (bool, error) {
		err := s.pool.QueryRow(ctx, "SELECT state FROM recordings WHERE id = $1", recordingID).Scan(&state)

		return state != stateRecording, err
	})
	if err != nil {
		return err
	}
	if !time.Now().Before(rec.endAt) {
		return errors.New("the recording did not stop before the planned end")
	}
	if state != "stopped" {
		return fmt.Errorf("the recording ended as %s", state)
	}
	s.logger.InfoContext(ctx, "the recording stopped", slog.Duration("after", time.Since(stoppedAt)))

	return s.checkStopped(ctx, recordingID)
}

// checkStopped は、中止した録画 recordingID のファイルが確定した名前で残り、失敗に数えず、失敗の通知も出していないことを確認する。
func (s *stack) checkStopped(ctx context.Context, recordingID uuid.UUID) error {
	var path string
	err := s.pool.QueryRow(ctx, "SELECT path FROM recording_files WHERE recording_id = $1 AND kind = 'segment'", recordingID).Scan(&path)
	if err != nil {
		return fmt.Errorf("failed to read the path of the segment: %w", err)
	}
	if strings.HasSuffix(path, ".part") {
		return fmt.Errorf("the name of %q is not settled", path)
	}
	info, err := s.root.Stat(filepath.Join("recordings", path))
	if err != nil {
		return fmt.Errorf("failed to look for the recording file: %w", err)
	}
	if info.Size() == 0 {
		return fmt.Errorf("the recording file %q is empty", path)
	}
	var failures, failed, stopped int
	err = s.pool.QueryRow(ctx, `SELECT (SELECT coalesce(sum(count), 0) FROM recording_failure_counts),
		(SELECT count(*) FROM notification_events WHERE kind = 'recording_failed'),
		(SELECT count(*) FROM notification_events WHERE kind = 'recording_stopped')`).Scan(&failures, &failed, &stopped)
	if err != nil {
		return fmt.Errorf("failed to count the failures: %w", err)
	}
	if failures != 0 || failed != 0 || stopped != 1 {
		return fmt.Errorf("unexpected events: %d failures counted, %d failed and %d stopped notifications", failures, failed, stopped)
	}

	return nil
}
