package captionkeyword

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
)

// PlaybackAt は、サービスの時刻 at の放送を再生する録画か、バッファの番組を返す (設計書 6.6)。録画のほうが長く残るので、録画を先に探す。
// どちらもなければ、両方とも nil を返す。withTimeshift は、バッファを再生できるかどうか。
func PlaybackAt(ctx context.Context, db sqlc.DBTX, serviceID int64, at, now time.Time, withTimeshift bool) (*uuid.UUID, *timeshift.PlayableProgram, error) {
	recordingID, err := sqlc.New(db).GetRecordingAt(ctx, sqlc.GetRecordingAtParams{ServiceID: serviceID, At: at})
	if err == nil {
		return &recordingID, nil, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, fmt.Errorf("failed to find the recording of the broadcast: %w", err)
	}
	if !withTimeshift {
		return nil, nil, nil
	}
	programs, err := timeshift.PlayablePrograms(ctx, db, serviceID, now)
	if err != nil {
		return nil, nil, fmt.Errorf("service %d: %w", serviceID, err)
	}

	return nil, programAt(programs, at), nil
}
