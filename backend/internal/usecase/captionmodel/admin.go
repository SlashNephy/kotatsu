package captionmodel

import (
	"context"
	"errors"
	"net/netip"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
)

const (
	// AuditTargetType は、字幕の自動生成のモデルの操作の、監査ログの対象の種類。対象の ID は、モデルの種類 (WHISPER か VAD)。
	AuditTargetType = "caption_model"
	// AuditSummaryModel は、監査ログの要約の、モデルの ID のキー。
	AuditSummaryModel = "model"
	// 字幕の自動生成のモデルの操作の、監査ログの種類 (#1682)。
	actionDownload = "caption_model.download"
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
			Actor: actor, Action: actionDownload, TargetType: AuditTargetType, TargetID: string(model.Kind),
			Summary: map[string]string{AuditSummaryModel: model.ID}, SourceIP: netip.Addr{}, UserAgent: "",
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
		summary := map[string]string{AuditSummaryModel: ""}
		if removed != nil {
			summary[AuditSummaryModel] = removed.ModelID
		}

		return recorder.Record(ctx, tx, &audit.Event{
			Actor: actor, Action: actionDelete, TargetType: AuditTargetType, TargetID: string(kind),
			Summary: summary, SourceIP: netip.Addr{}, UserAgent: "",
		})
	})
}
