package recording

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// extensionLimitOf は、予約 reservation の録画を今始めるときの、延長の上限を返す (設計書 5.1、#3317)。今の予定の終わりから MaxExtension まで。
// 録画中の録画の続きを録るときは、始めたときに記録した上限にする。
// 番組と対応しない時刻予約では nil。終わりを動かすのはユーザーだけなので、動かした終わりまで録る。
func extensionLimitOf(reservation *sqlc.GetReservationForRecordingRow) *time.Time {
	if reservation.ExtensionLimitAt != nil {
		return reservation.ExtensionLimitAt
	}
	if reservation.EventID == nil || reservation.PlannedEndAt == nil {
		return nil
	}

	return new(reservation.PlannedEndAt.Add(MaxExtension))
}

// extensionLimit は、録画に記録した、延長の上限 recorded を返す。記録していない録画では、予定の終わり plannedEnd から MaxExtension までにする。
func extensionLimit(recorded *time.Time, plannedEnd time.Time) time.Time {
	if recorded != nil {
		return *recorded
	}

	return plannedEnd.Add(MaxExtension)
}

// limitPlanned は、予約 reservation の予定の終わりを、延長の上限 limit までにする。limit が nil なら変えない。
// 予定の始まりも上限より後ろへ動いていれば、録画を始めた時刻にする。引き継いだ mikan が、翌日まで待たずに続きを録れるようにするためである。
// 録り始めた後に番組が翌日へ動いても、チューナーを使い続けないようにする (#3317)。neko も割り当てで同じ上限までにするが、
// neko が計算し直す前や止まっている間でも、上限で止められるようにする。
func limitPlanned(reservation *sqlc.GetReservationForRecordingRow, limit *time.Time) {
	if limit == nil || reservation.PlannedEndAt == nil || !limit.Before(*reservation.PlannedEndAt) {
		return
	}
	reservation.PlannedEndAt = new(*limit)
	if reservation.RecordedFrom != nil && reservation.PlannedStartAt != nil && !reservation.PlannedStartAt.Before(*limit) {
		reservation.PlannedStartAt = new(*reservation.RecordedFrom)
	}
}

// loadReservation は、予約 reservationID を読む。録画中なら、予定の終わりは、その延長の上限までにする。
func (r *Recorder) loadReservation(ctx context.Context, reservationID uuid.UUID) (sqlc.GetReservationForRecordingRow, error) {
	reservation, err := sqlc.New(r.pool).GetReservationForRecording(ctx, reservationID)
	if err != nil {
		return reservation, err
	}
	limitPlanned(&reservation, reservation.ExtensionLimitAt)

	return reservation, nil
}

// cutOff は、番組が延長の上限より後ろへ動いたか延びて、上限で止めた録画かどうかと、予約した番組が一度も放送中に
// ならなかったと分かっているかどうかを返す (設計書 5.5、#3317)。引き継いだ mikan でも同じ結果になるよう、録画の記録から決める。
// stoppedAt は、録画を止めた時刻。止めた後、DB に届かずに終えられないまま上限を過ぎても、上限で止めたとはしない。
func (r *Recorder) cutOff(ctx context.Context, recordingID uuid.UUID, stoppedAt time.Time) (bool, bool, error) {
	row, err := sqlc.New(r.pool).GetRecordingCutOff(ctx, sqlc.GetRecordingCutOffParams{ID: recordingID, StoppedAt: stoppedAt})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("failed to check whether the recording was cut off at the limit: %w", err)
	}

	return row.CutOff, row.NeverAired, nil
}
