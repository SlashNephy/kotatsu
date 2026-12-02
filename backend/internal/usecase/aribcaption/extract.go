package aribcaption

import (
	"context"
	"errors"
	"net/netip"
	"strconv"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
)

const (
	// actionExtract は、既にある録画の ARIB 字幕の文を取り出すジョブを入れた操作 (#2218)。
	actionExtract = "arib_captions.extract"
	// auditTarget は、ARIB 字幕の文の取り出しの操作の対象の種類。録画をまとめて扱うので、対象の ID は持たない。
	auditTarget = "arib_captions"
	// summaryRecordings と summaryQueued は、監査ログの要約の、対象の録画の数と、入れたジョブの数のキー。
	summaryRecordings = "recordings"
	summaryQueued     = "queued"
)

// BackfillDatabase は、既にある録画の取り出しを頼むのに使う DB。*pgxpool.Pool が満たす。
type BackfillDatabase interface {
	sqlc.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// ExtractPending は、字幕の文を取り出していないか、取り出し方の古いバージョンで取り出した録画の、取り出すジョブをまとめて入れ、
// actor の操作として監査ログに残す (#2218)。入れた数を返す。
func ExtractPending(ctx context.Context, db BackfillDatabase, inserter Inserter, recorder audit.Recorder, actor *audit.Actor) (int, error) {
	recordings, err := Pending(ctx, db, false)
	if err != nil {
		return 0, err
	}
	ids := make([]uuid.UUID, 0, len(recordings))
	for _, recording := range recordings {
		ids = append(ids, recording.RecordingID)
	}
	queued, enqueueErr := EnqueueMany(ctx, db, inserter, ids)
	// 途中で失敗しても、入れた分は動くので、入れた数を監査ログに残す。
	if queued > 0 || enqueueErr == nil {
		err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			return recorder.Record(ctx, tx, &audit.Event{
				Actor: actor, Action: actionExtract, TargetType: auditTarget, TargetID: "",
				Summary:  map[string]string{summaryRecordings: strconv.Itoa(len(ids)), summaryQueued: strconv.Itoa(queued)},
				SourceIP: netip.Addr{}, UserAgent: "",
			})
		})
		if err != nil {
			return 0, errors.Join(enqueueErr, err)
		}
	}
	if enqueueErr != nil {
		return 0, enqueueErr
	}

	return queued, nil
}
