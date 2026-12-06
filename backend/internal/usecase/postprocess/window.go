// Package postprocess は、後処理のジョブを、管理者が決めた時間帯にだけ始める (設計書 6.1、#2613)。
package postprocess

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/domain/jobwindow"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

// WindowMiddleware は、後処理のジョブを始める直前に、その種類の時間帯の中かを確かめ、外なら次の始まりまで延ばす。
// 動いているジョブは止めない。ジョブの追加も受け付ける。時間帯を決めていない種類と、ほかのジョブは、そのまま始める。
// 時間帯は、ジョブを始めるたびに読み直すので、設定を変えれば、次に始めるジョブから効く。
type WindowMiddleware struct {
	river.MiddlewareDefaults

	db       sqlc.DBTX
	clock    clock.Clock
	location *time.Location
}

var _ rivertype.WorkerMiddleware = new(WindowMiddleware)

// NewWindowMiddleware は、WindowMiddleware を作る。location は、時間帯を決める表示のタイムゾーン。
func NewWindowMiddleware(db sqlc.DBTX, clk clock.Clock, location *time.Location) *WindowMiddleware {
	return &WindowMiddleware{MiddlewareDefaults: river.MiddlewareDefaults{}, db: db, clock: clk, location: location}
}

// Work は、時間帯の外なら、ジョブを次の始まりまで延ばす。
func (m *WindowMiddleware) Work(ctx context.Context, job *rivertype.JobRow, doInner func(context.Context) error) error {
	kind, ok := jobwindow.KindOfJob(job.Kind)
	if !ok {
		return doInner(ctx)
	}
	wait, err := m.wait(ctx, kind)
	if err != nil {
		return err
	}
	if wait > 0 {
		return river.JobSnooze(wait)
	}

	return doInner(ctx)
}

// wait は、kind の時間帯の次の始まりまでの時間を返す。時間帯の中か、時間帯を決めていなければ 0。
func (m *WindowMiddleware) wait(ctx context.Context, kind jobwindow.Kind) (time.Duration, error) {
	encoded, err := sqlc.New(m.db).GetPostProcessingWindows(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("failed to get the post-processing windows: %w", err)
	}
	windows, err := settings.DecodePostProcessingWindows(encoded)
	if err != nil {
		return 0, err
	}
	window, ok := windows[kind]
	if !ok {
		return 0, nil
	}

	return window.Wait(m.clock.Now(), m.location), nil
}
