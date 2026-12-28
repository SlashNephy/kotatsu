package captionmodel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
)

const (
	// auditTargetType は、字幕の自動生成のモデルの操作の、監査ログの対象の種類。対象の ID は、モデルの種類 (WHISPER か VAD)。
	auditTargetType = "caption_model"
	// auditSummaryModel は、監査ログの要約の、モデルの ID のキー。
	auditSummaryModel = "model"
	// 字幕の自動生成のモデルの操作の、監査ログの種類 (#1682)。
	actionDownload = "caption_model.download"
	actionCancel   = "caption_model.cancel"
	actionDelete   = "caption_model.delete"
)

// ErrAlreadyDownloading は、同じ種類のモデルのダウンロードを待っているか動かしていることを表す。
var ErrAlreadyDownloading = errors.New("a caption model of this kind is already being downloaded")

// Beginner は、トランザクションを始める。*pgxpool.Pool が満たす。
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// RequestDownload は、モデル model をダウンロードするジョブを入れ、actor の操作として監査ログに残す (#1682)。
// 同じ種類のジョブを待っているか動かしていれば、ErrAlreadyDownloading を返す。
func RequestDownload(ctx context.Context, db Beginner, inserter Inserter, recorder audit.Recorder, actor *audit.Actor, model *Model) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		inserted, err := EnqueueTx(ctx, tx, inserter, model)
		if err != nil {
			return err
		}
		if !inserted {
			return ErrAlreadyDownloading
		}

		return recorder.Record(ctx, tx, &audit.Event{
			Actor: actor, Action: actionDownload, TargetType: auditTargetType, TargetID: string(model.Kind),
			Summary: map[string]string{auditSummaryModel: model.ID}, SourceIP: netip.Addr{}, UserAgent: "",
		})
	})
}

// JobCanceller は、River のジョブを取り消す。*river.Client が満たす。
type JobCanceller interface {
	JobCancelTx(ctx context.Context, tx pgx.Tx, id int64) (*rivertype.JobRow, error)
}

// Cancel は、種類 kind の終えていないダウンロードを取り消し、actor の操作として監査ログに残す (#1682)。監査ログに残せなければ、取り消さない。
// 終えていないダウンロードがなければ、ErrNotFound を返す。
func Cancel(ctx context.Context, db Beginner, canceller JobCanceller, recorder audit.Recorder, actor *audit.Actor, kind Kind) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		id, err := ActiveJob(ctx, tx, kind)
		if err != nil {
			return err
		}
		job, err := canceller.JobCancelTx(ctx, tx, id)
		if errors.Is(err, river.ErrNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("failed to cancel the caption model download: %w", err)
		}
		// 監査ログには、取り消したモデルを残す。引数を読めなくても、取り消したことは残す。
		var args DownloadArgs
		_ = json.Unmarshal(job.EncodedArgs, &args)

		return recorder.Record(ctx, tx, &audit.Event{
			Actor: actor, Action: actionCancel, TargetType: auditTargetType, TargetID: string(kind),
			Summary: map[string]string{auditSummaryModel: args.ModelID}, SourceIP: netip.Addr{}, UserAgent: "",
		})
	})
}

// Delete は、データディレクトリ dataDir の既定の場所から、種類 kind のモデルを消し、actor の操作として監査ログに残す (#1682)。
// 返すエラーは Remove と同じ。
func Delete(ctx context.Context, db Beginner, recorder audit.Recorder, actor *audit.Actor, dataDir string, kind Kind) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		removed, err := Remove(ctx, tx, dataDir, kind)
		if err != nil {
			return err
		}
		summary := map[string]string{auditSummaryModel: ""}
		if removed != nil {
			summary[auditSummaryModel] = removed.ModelID
		}

		return recorder.Record(ctx, tx, &audit.Event{
			Actor: actor, Action: actionDelete, TargetType: auditTargetType, TargetID: string(kind),
			Summary: summary, SourceIP: netip.Addr{}, UserAgent: "",
		})
	})
}
