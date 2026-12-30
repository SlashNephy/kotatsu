package main

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
)

const (
	// cutRecordFor は、cut-stream の録画の長さ。
	cutRecordFor = 40 * time.Second
	// cutTolerance は、ストリームが切れてから、次のセグメントに書き始めるまでに空いてよい時間。
	cutTolerance = 5 * time.Second
)

// cutStream は、録画中にチューナーサーバーがストリームを切ると、すぐに開き直して次のセグメントに続きを録り、どちらのセグメントも書き終えて
// 残ることを確認する (設計書 5.2)。
func cutStream(ctx context.Context, s *stack) error {
	if _, err := s.startRecordingStack(ctx); err != nil {
		return err
	}
	rec, err := s.reserve(ctx, leadTime, cutRecordFor)
	if err != nil {
		return err
	}
	err = s.eventually(ctx, "the mikan starts recording", leadTime+stepTimeout, func(ctx context.Context) (bool, error) {
		segments, err := s.segments(ctx, rec)

		return segments > 0, err
	})
	if err != nil {
		return err
	}
	// 開いてすぐに切れたときは、開き直すまで待つので、それより長く録ってから切る。
	if err := sleep(ctx, 10*time.Second); err != nil {
		return err
	}
	// チューナーの構成を置き換えると、使っている利用者のストリームが切れる。
	s.fake.SetTuners([]*faketuner.TunerConfig{{Name: "MLT0", Types: []string{"GR", "BS", "CS"}, IsRemote: false, IsFault: false}})
	s.logger.InfoContext(ctx, "cut the stream of the recording")
	// 開き直すまでの短い間も、途切れた区間として記録する。
	if err := s.waitForEnd(ctx, rec, []string{statePartial}, 2); err != nil {
		return err
	}

	return s.checkReopened(ctx, rec)
}

// checkReopened は、録画 rec のセグメントが 2 つで、間が cutTolerance より短く、どちらも記録した大きさのまま残ることを確認する。
// 分かれたセグメントの名前は、つなぐジョブ (nekonote) が確定させるので、ここでは見ない。
func (s *stack) checkReopened(ctx context.Context, rec *recording) error {
	rows, err := s.pool.Query(ctx, `SELECT f.path, f.size, f.started_at, f.ended_at FROM recording_files f JOIN recordings r ON r.id = f.recording_id
		WHERE r.reservation_id = $1 AND f.kind = 'segment' ORDER BY f.started_at`, rec.reservationID)
	if err != nil {
		return fmt.Errorf("failed to read the segments: %w", err)
	}
	defer rows.Close()
	segments := 0
	var previousEnd time.Time
	for rows.Next() {
		var path string
		var size int64
		var startedAt, endedAt time.Time
		if err := rows.Scan(&path, &size, &startedAt, &endedAt); err != nil {
			return fmt.Errorf("failed to read a segment: %w", err)
		}
		info, err := s.root.Stat(filepath.Join("recordings", path))
		if err != nil {
			return fmt.Errorf("failed to look for the recording file: %w", err)
		}
		if size == 0 || info.Size() != size {
			return fmt.Errorf("the recording file %q has %d bytes; %d bytes are recorded", path, info.Size(), size)
		}
		if segments > 0 {
			gap := startedAt.Sub(previousEnd)
			s.logger.InfoContext(ctx, "the recording was resumed", slog.Duration("gap", gap))
			if gap > cutTolerance {
				return fmt.Errorf("the recording was interrupted for %s", gap)
			}
		}
		previousEnd = endedAt
		segments++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("failed to read the segments: %w", err)
	}
	if segments != 2 {
		return fmt.Errorf("the recording has %d segments; want 2", segments)
	}

	return nil
}
