package filelib

import (
	"context"
	"net/netip"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
)

const (
	// auditTarget は、ライブラリのファイルの生成ファイルを片付けたときの、監査ログの対象の種類。対象の ID は持たない。
	auditTarget = "library_artifacts"
	// actionClear は、ライブラリのファイルの生成ファイルを片付けたときの、監査ログの種類 (#1896)。
	actionClear = "library_artifacts.clear"
)

// Beginner は、トランザクションを始める。*pgxpool.Pool が満たす。
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// ClearArtifactsWithAudit は、ClearArtifacts で生成ファイルの保存先を移し、まだ動いていないライブラリのジョブの行を消して、
// actor の操作として監査ログに残す (設計書 5.8、#1896)。監査ログを書けなければ消さない。
// 移した保存先は消さないので、呼んだ側が PurgeDetached で消す。
func (x *Indexer) ClearArtifactsWithAudit(ctx context.Context, db Beginner, recorder audit.Recorder, actor *audit.Actor) (*Usage, error) {
	var usage *Usage
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var err error
		usage, err = x.ClearArtifacts(ctx, func(u *Usage) error {
			jobs, err := DeleteWaitingJobs(ctx, tx)
			if err != nil {
				return err
			}

			return recorder.Record(ctx, tx, &audit.Event{
				Actor: actor, Action: actionClear, TargetType: auditTarget, TargetID: "",
				Summary:  map[string]any{"size": u.Size, "files": u.Files, "jobs": jobs},
				SourceIP: netip.Addr{}, UserAgent: "",
			})
		})

		return err
	})
	if err != nil {
		return nil, err
	}

	return usage, nil
}
