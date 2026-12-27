package recording

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// closingSegment は、ストリームが切れて、別のゴルーチンで閉じているセグメント (設計書 5.2)。
type closingSegment struct {
	seg   *segment
	stats *ts.Stats
	// stoppedAt は、セグメントに書くのをやめた時刻。
	stoppedAt time.Time
	// copyErr は、書くのをやめた理由のエラー。
	copyErr error
	// done は、閉じ終えたら閉じる。errs は、閉じるときのエラーで、done が閉じてから読む。
	done chan struct{}
	errs []error
}

// closeStopped は、書くのをやめたセグメント seg を閉じる。end と copyErr は、copyUntilEnd が返した、やめた理由とエラー。
// ストリームが切れたか、書き込めなくなって開き直すときは、別のゴルーチンで閉じ始め、待たずに返る。fsync は、混んだディスクでは数秒かかり、
// その間は録れないためである。閉じ終えたことは、次のセグメントを作る前に settleClosing で記録する。ほかのときは、閉じ終えて記録してから返る。
// 引数と返す値の残りは closeSegment と同じ。
func (r *Recorder) closeStopped(
	ctx context.Context, logger *slog.Logger, tracker *endTracker, recording *sqlc.Recording, seg *segment, stats *ts.Stats, stoppedAt time.Time,
	end endReason, copyErr error,
) (bool, error) {
	if end != endNone || ctx.Err() != nil {
		return r.closeSegment(ctx, logger, tracker, recording, seg, stats, stoppedAt)
	}
	tracker.closing = r.startClosing(ctx, logger, seg, stats, stoppedAt, copyErr)

	return stats.Bytes == 0, nil
}

// startClosing は、copyErr で書くのをやめたセグメント seg を、別のゴルーチンで書き終え、fsync して閉じ始める。
// 別のゴルーチンではファイルだけを扱い、DB には、閉じ終えてから settleClosing で記録する。
func (r *Recorder) startClosing(
	ctx context.Context, logger *slog.Logger, seg *segment, stats *ts.Stats, stoppedAt time.Time, copyErr error,
) *closingSegment {
	c := &closingSegment{seg: seg, stats: stats, stoppedAt: stoppedAt, copyErr: copyErr, done: make(chan struct{}), errs: []error{}}
	go func() {
		defer close(c.done)
		c.errs = r.syncAndClose(context.WithoutCancel(ctx), logger, seg)
	}()

	return c
}

// settleClosing は、閉じているセグメントがあれば、閉じ終えるのを待って記録する。なければ何もしない。
// 閉じられなかったら、録画できなかった理由を result に残す。
func (r *Recorder) settleClosing(ctx context.Context, logger *slog.Logger, tracker *endTracker, recording *sqlc.Recording, result *sessionResult) {
	c := tracker.closing
	if c == nil {
		return
	}
	<-c.done
	tracker.closing = nil
	_, err := r.saveClosedSegment(ctx, logger, tracker, recording, c.seg, c.stats, c.stoppedAt, c.errs)
	switch {
	case err == nil:
	case ctx.Err() != nil:
		// 止めるときは、続きを録る mikan が、ファイルの大きさと、最後に書き込んだ時刻で閉じる。
		logger.WarnContext(ctx, "failed to close the interrupted segment while stopping", slog.Any("error", err))
	default:
		result.failed(interruption(ctx, logger, err, c.copyErr), errors.Join(c.copyErr, err))
	}
}

// awaitClosing は、開き直したストリーム stream に書き始める前に、閉じているセグメントを閉じ終えて記録するまで待つ。
// 待つ間に届いた TS は、分け合うストリームの受け手 (streamshare、EDCB では edcb) がバッファするので、書き始めてから読んでも欠けない。
// 待つ間に録画を止めるときが来たら、チューナーを手放すために stream をすぐに閉じ、録画を終えて、true と、録画を終えた結果を返す。
func (r *Recorder) awaitClosing(
	ctx context.Context, logger *slog.Logger, assignment *Assignment, recording *sqlc.Recording, tracker *endTracker, result *sessionResult,
	stream io.ReadCloser,
) (bool, error) {
	if tracker.closing == nil {
		return false, nil
	}
	ticker := time.NewTicker(r.opts.Tick)
	defer ticker.Stop()
	for {
		select {
		case <-tracker.closing.done:
			r.settleClosing(ctx, logger, tracker, recording, result)

			return false, nil
		case <-ctx.Done():
			_ = stream.Close()

			return true, context.Cause(ctx)
		case <-ticker.C:
			if end := tracker.check(ctx); end != endNone {
				_ = stream.Close()

				return true, r.finish(ctx, logger, assignment, recording, end, result, tracker.disconnected, r.clock.Now(), tracker)
			}
		}
	}
}
