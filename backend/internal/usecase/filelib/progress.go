package filelib

import (
	"context"
	"log/slog"
	"sync/atomic"

	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/ffprogress"
	"github.com/SlashNephy/kotatsu/internal/usecase/jobprogress"
)

// progressSaver は、ジョブ row の今の試行の進み具合を書く関数を返す。
type progressSaver func(ctx context.Context, row *rivertype.JobRow) ffprogress.SaveFunc

// newProgressSaver は、録画のジョブと同じテーブル (job_progress) に書く progressSaver を返す (設計書 5.8)。
func newProgressSaver(db sqlc.DBTX, clk clock.Clock, logger *slog.Logger) progressSaver {
	return func(ctx context.Context, row *rivertype.JobRow) ffprogress.SaveFunc {
		return jobprogress.Saver(ctx, db, clk, logger.With(slog.Int64("job_id", row.ID)), row.ID, row.Attempt)
	}
}

// fileProgress は、1 つのファイルを読む進み具合。読んだ量を、全体の量 total で割って割合にする。
type fileProgress struct {
	reporter *ffprogress.Reporter
	read     atomic.Int64
}

func newFileProgress(total int64, clk clock.Clock, save ffprogress.SaveFunc, logger *slog.Logger) *fileProgress {
	p := &fileProgress{reporter: nil, read: atomic.Int64{}}
	p.reporter = ffprogress.NewReporter(ffprogress.DefaultConfig(), ffprogress.Estimate{Frames: 0, Bytes: total}, clk, p.read.Load, save, logger)

	return p
}

// observe は、read まで読んだときの、FFmpeg の -progress のまとまり b を読む。
func (p *fileProgress) observe(ctx context.Context, b *ffprogress.Block, read int64) {
	p.read.Store(read)
	p.reporter.Observe(ctx, b)
}
