package tunerstate

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
)

const (
	// MaxDowntime は、チューナーサーバーを止める予定の長さの上限 (付録 A)。書き誤った予定で、障害に気づけない時間が長く続かないようにする。
	MaxDowntime = 24 * time.Hour
	// downtimeAuditTarget は、止める予定の監査ログの対象の種類。
	downtimeAuditTarget = "tuner_server_downtime"
)

var (
	// ErrInvalidDowntime は、止める予定の時間帯が正しくないことを表す。
	ErrInvalidDowntime = errors.New("invalid tuner server downtime")
	// ErrDowntimeNotFound は、止める予定が見つからないことを表す。
	ErrDowntimeNotFound = errors.New("tuner server downtime not found")
)

// Database は、トランザクションでの書き込みに使う DB。*pgxpool.Pool が満たす。
type Database interface {
	sqlc.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Downtime は、チューナーサーバーを止める予定 [Start, End)。この間は、接続できなくなっても通知しない (設計書 3.7、#3333)。
type Downtime struct {
	ID    uuid.UUID
	Start time.Time
	End   time.Time
}

// Downtimes は、管理者が登録する、チューナーサーバーを止める予定を読み書きする。
type Downtimes struct {
	clock    clock.Clock
	recorder audit.Recorder
}

// NewDowntimes は Downtimes を返す。
func NewDowntimes(clk clock.Clock, recorder audit.Recorder) *Downtimes {
	return &Downtimes{clock: clk, recorder: recorder}
}

// List は、まだ終わっていない予定を、始まる順に返す。
func (d *Downtimes) List(ctx context.Context, db sqlc.DBTX) ([]*Downtime, error) {
	rows, err := sqlc.New(db).ListTunerServerDowntimes(ctx, d.clock.Now())
	if err != nil {
		return nil, fmt.Errorf("failed to list the tuner server downtimes: %w", err)
	}
	downtimes := make([]*Downtime, 0, len(rows))
	for _, row := range rows {
		downtimes = append(downtimes, &Downtime{ID: row.ID, Start: row.StartAt, End: row.EndAt})
	}

	return downtimes, nil
}

// Add は、予定を登録する。終わった予定は、このときに消す。
func (d *Downtimes) Add(ctx context.Context, db Database, actor *audit.Actor, start, end time.Time) (*Downtime, error) {
	now := d.clock.Now()
	switch {
	case !end.After(start):
		return nil, fmt.Errorf("%w: endAt must be after startAt", ErrInvalidDowntime)
	case !end.After(now):
		return nil, fmt.Errorf("%w: endAt must be in the future", ErrInvalidDowntime)
	case end.Sub(start) > MaxDowntime:
		return nil, fmt.Errorf("%w: a downtime must be at most %s", ErrInvalidDowntime, MaxDowntime)
	}
	downtime := &Downtime{ID: id.New(), Start: start.UTC(), End: end.UTC()}
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		if err := q.DeleteEndedTunerServerDowntimes(ctx, now); err != nil {
			return fmt.Errorf("failed to delete the ended tuner server downtimes: %w", err)
		}
		if err := q.InsertTunerServerDowntime(ctx, sqlc.InsertTunerServerDowntimeParams{
			ID: downtime.ID, StartAt: downtime.Start, EndAt: downtime.End, Now: now,
		}); err != nil {
			return fmt.Errorf("failed to add the tuner server downtime: %w", err)
		}

		return d.record(ctx, tx, actor, "tuner_server_downtime.created", downtime)
	})
	if err != nil {
		return nil, err
	}

	return downtime, nil
}

// Remove は、予定を消す。始まっている予定を消すと、接続できないままなら、次の確認で通知する。
func (d *Downtimes) Remove(ctx context.Context, db Database, actor *audit.Actor, downtimeID uuid.UUID) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		row, err := sqlc.New(tx).DeleteTunerServerDowntime(ctx, downtimeID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDowntimeNotFound
		}
		if err != nil {
			return fmt.Errorf("failed to remove the tuner server downtime: %w", err)
		}

		return d.record(ctx, tx, actor, "tuner_server_downtime.deleted", &Downtime{ID: downtimeID, Start: row.StartAt, End: row.EndAt})
	})
}

func (d *Downtimes) record(ctx context.Context, tx pgx.Tx, actor *audit.Actor, action string, downtime *Downtime) error {
	return d.recorder.Record(ctx, tx, &audit.Event{
		Actor:      actor,
		Action:     action,
		TargetType: downtimeAuditTarget,
		TargetID:   downtime.ID.String(),
		Summary:    map[string]any{"startAt": downtime.Start.UTC(), "endAt": downtime.End.UTC()},
		// 送信元は、操作者 (actor) に持たせる。
		SourceIP:  netip.Addr{},
		UserAgent: "",
	})
}
