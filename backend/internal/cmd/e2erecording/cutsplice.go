package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
)

// splicedRecordFor は、cut-while-splicing の録画の長さ。録り始めに前のストリームが切れた後も続くことを見るだけなので、短くする。
const splicedRecordFor = 30 * time.Second

// cutWhileSplicing は、タイムシフトで録っているサービスに録画が加わり、優先度を上げて上流を開き直した直後に、前の上流が次のデータを
// 届けずに切れても、録画とタイムシフトを切らずに、新しい上流で録り続けることを確認する (設計書 5.7、#3282)。
// 切れば、タイムシフトは別のチャンクに続きを書くので、チャンクが 1 つのままかどうかで見分ける。録画は、最初のデータが届くまで
// セグメントを作らないので、ここで切れてもセグメントは増えない。後から切れていないことを、セグメントが 1 つのままかどうかで見る。
func cutWhileSplicing(ctx context.Context, s *stack) error {
	if err := s.root.Mkdir("timeshift", 0o755); err != nil {
		return fmt.Errorf("failed to create the timeshift directory: %w", err)
	}
	s.environ = append(s.environ, "KOTATSU_STORAGE_TIMESHIFT_DIR="+filepath.Join(s.dir, "timeshift"))
	serviceID, err := s.startRecordingStack(ctx)
	if err != nil {
		return err
	}
	clk := clock.Real{}
	err = timeshift.NewChannels(clk, audit.NewRecorder(clk)).
		Set(ctx, s.pool, audit.System("e2e"), serviceID, int(timeshift.DefaultRetention/time.Second))
	if err != nil {
		return fmt.Errorf("failed to enable timeshift: %w", err)
	}
	err = s.eventually(ctx, "the timeshift starts", stepTimeout, func(ctx context.Context) (bool, error) {
		chunks, err := s.timeshiftChunks(ctx, serviceID)

		return chunks > 0, err
	})
	if err != nil {
		return err
	}

	cut := s.fake.CutPreviousOnNextOpen(serviceID)
	rec, err := s.reserve(ctx, leadTime, splicedRecordFor)
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-cut:
		s.logger.InfoContext(ctx, "cut the previous stream after the stream with the new priority was opened")
	case <-time.After(leadTime + stepTimeout):
		return errors.New("the recording did not reopen the stream of the timeshift")
	}
	err = s.eventually(ctx, "a mikan starts recording", stepTimeout, func(ctx context.Context) (bool, error) {
		segments, err := s.segments(ctx, rec)

		return segments > 0, err
	})
	if err != nil {
		return err
	}
	if err := s.waitForEnd(ctx, rec, []string{stateCompleted, stateCompletedWithErrors}, 1); err != nil {
		return err
	}
	segments, err := s.segments(ctx, rec)
	if err != nil {
		return err
	}
	chunks, err := s.timeshiftChunks(ctx, serviceID)
	if err != nil {
		return err
	}
	if segments != 1 || chunks != 1 {
		return fmt.Errorf("the recording has %d segments and the timeshift has %d chunks; want 1 each: the stream was interrupted", segments, chunks)
	}

	return nil
}

// timeshiftChunks は、サービス serviceID のタイムシフトのチャンクの数を返す。
func (s *stack) timeshiftChunks(ctx context.Context, serviceID int64) (int, error) {
	var n int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM timeshift_chunks WHERE service_id = $1", serviceID).Scan(&n); err != nil {
		return 0, fmt.Errorf("failed to count the timeshift chunks: %w", err)
	}

	return n, nil
}
