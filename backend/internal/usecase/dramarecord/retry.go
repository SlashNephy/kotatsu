package dramarecord

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
)

const (
	// failedRecordsPeriod は、送り直せるエピソードとして画面に出す、見た日時からの期間。
	failedRecordsPeriod = 30 * 24 * time.Hour
	// maxFailedRecords は、送り直せるエピソードとして画面に出す件数の上限。
	maxFailedRecords = 20
)

var (
	// ErrRecordNotFailed は、送り直す記録がないか、記録できなかった記録ではない (もう送り直した) ことを表す。
	ErrRecordNotFailed = errors.New("the failed drama record was not found")
	// ErrRecordBusy は、同じ番組の記録を送っている途中なので、終わるまで送り直せないことを表す。
	ErrRecordBusy = errors.New("the program is being recorded")
)

// FailedRecord は、記録先に記録できなかったエピソード。
type FailedRecord struct {
	ID          uuid.UUID
	ProgramName string
	Season      int32
	Number      int32
	WatchedAt   time.Time
	// Reason は、記録できなかった理由。
	Reason string
}

// FailedRecords は、ユーザー userID が記録先 destination に記録できなかったエピソードを、見た日時の新しい順に返す (#3266)。
// 30 日より前に見たものは返さず、20 件までにする。
func (s *Service) FailedRecords(ctx context.Context, db sqlc.DBTX, userID uuid.UUID, destination string) ([]*FailedRecord, error) {
	rows, err := sqlc.New(db).ListFailedDramaRecords(ctx, sqlc.ListFailedDramaRecordsParams{
		UserID: userID, Destination: destination, Since: s.clock.Now().Add(-failedRecordsPeriod), MaxRows: maxFailedRecords,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list the failed drama records: %w", err)
	}
	records := make([]*FailedRecord, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		record := &FailedRecord{
			ID: row.ID, ProgramName: row.ProgramName, Season: row.SeasonNumber, Number: row.EpisodeNumber, WatchedAt: row.WatchedAt, Reason: "",
		}
		if row.Error != nil {
			record.Reason = *row.Error
		}
		records = append(records, record)
	}

	return records, nil
}

// RetryRecord は、ユーザー userID の、記録できなかったエピソード recordID を、もう一度送るジョブを入れる (#3266)。
// 連携を外していれば ErrNotConnected を、連携し直す必要があれば
// ErrReauthorizationRequired を、同じ番組の記録を送っている途中なら ErrRecordBusy を、送り直す記録がなければ ErrRecordNotFailed を返す。
// どれも、記録は記録できなかったまま残す。
func (s *Service) RetryRecord(ctx context.Context, db Database, inserter anime.Inserter, userID, recordID uuid.UUID) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		row, err := q.RetryFailedDramaRecord(ctx, sqlc.RetryFailedDramaRecordParams{ID: recordID, UserID: userID, Now: s.clock.Now()})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRecordNotFailed
		}
		if err != nil {
			return fmt.Errorf("failed to retry the drama record: %w", err)
		}
		connection, err := q.GetDramaRecordConnection(ctx, sqlc.GetDramaRecordConnectionParams{UserID: userID, Destination: row.Destination})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotConnected
		}
		if err != nil {
			return fmt.Errorf("failed to read the drama record connection: %w", err)
		}
		if connection.ReauthorizationRequired {
			return ErrReauthorizationRequired
		}
		if inserter == nil {
			return errNoInserter
		}
		args := RecordArgs{UserID: userID, ServiceID: row.ServiceID, StartAt: row.StartAt, Destination: row.Destination}
		results, err := inserter.InsertManyTx(ctx, tx, []river.InsertManyParams{{Args: args, InsertOpts: nil}})
		if err != nil {
			return fmt.Errorf("failed to enqueue the drama record: %w", err)
		}
		// 同じ番組を送るジョブが動いていると、ジョブは入らず、動いているジョブも、一度失敗した記録を送り直さない (Record)。
		// 送る前に戻すと送られないまま残るので、記録できなかったままにする。まだ始まっていないジョブは、送り直す記録も送る。
		for _, result := range results {
			if result.UniqueSkippedAsDuplicate && result.Job.State == rivertype.JobStateRunning {
				return ErrRecordBusy
			}
		}

		return nil
	})
}
