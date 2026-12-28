package backup

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
)

const (
	// auditTarget は、バックアップの操作の、監査ログの対象の種類 (#1926)。
	auditTarget = "backup"
	// 監査ログの種類。設定を変えたことと、今すぐバックアップするよう頼んだこと。
	actionSettingsUpdate = "backup.settings.update"
	actionRun            = "backup.run"
)

var (
	// ErrNoPublicKey は、公開鍵を登録していないので、今すぐのバックアップを頼めないことを表す。
	ErrNoPublicKey = errors.New("register an age public key before making a backup")
	// ErrAlreadyRequested は、頼んだバックアップを待っているか動かしていることを表す。
	ErrAlreadyRequested = errors.New("a backup is already requested")
)

// Beginner は、トランザクションを始める。*pgxpool.Pool が満たす。
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// SettingsUpdate は、定期のバックアップの設定のうち、変える項目。nil の項目は変えない。
type SettingsUpdate struct {
	// Recipients は、登録してある公開鍵をすべて置き換える公開鍵。nil なら変えない。空のスライスなら、すべて外す。
	Recipients    []string
	IntervalHours *int
	Generations   *int
}

// UpdateSettings は、定期のバックアップの設定を変え、actor の操作として監査ログに残す (#1926)。
// 値が正しくなければ、ErrInvalidSettings を包んだエラーを返す。
func UpdateSettings(ctx context.Context, db Beginner, recorder audit.Recorder, actor *audit.Actor, now time.Time, update *SettingsUpdate) error {
	return changeSettings(ctx, db, recorder, actor, now, func(settings *Settings) bool {
		if update.Recipients != nil {
			settings.Recipients = update.Recipients
		}
		if update.IntervalHours != nil {
			settings.IntervalHours = *update.IntervalHours
		}
		if update.Generations != nil {
			settings.Generations = *update.Generations
		}

		return true
	})
}

// AddRecipient は、暗号化する公開鍵に recipient を足し、actor の操作として監査ログに残す。登録済みなら何もしない。
// 公開鍵として読めなければ、ErrInvalidSettings を包んだエラーを返す。
func AddRecipient(ctx context.Context, db Beginner, recorder audit.Recorder, actor *audit.Actor, now time.Time, recipient string) error {
	recipient = strings.TrimSpace(recipient)
	// SaveSettings は空の公開鍵を誤りにせずに除くので、ここで拒む。
	if recipient == "" {
		return fmt.Errorf("%w: the public key is empty", ErrInvalidSettings)
	}

	return changeSettings(ctx, db, recorder, actor, now, func(settings *Settings) bool {
		if slices.Contains(settings.Recipients, recipient) {
			return false
		}
		settings.Recipients = append(settings.Recipients, recipient)

		return true
	})
}

// RemoveRecipient は、暗号化する公開鍵から recipient を消し、actor の操作として監査ログに残す。登録していなければ何もしない。
func RemoveRecipient(ctx context.Context, db Beginner, recorder audit.Recorder, actor *audit.Actor, now time.Time, recipient string) error {
	recipient = strings.TrimSpace(recipient)

	return changeSettings(ctx, db, recorder, actor, now, func(settings *Settings) bool {
		before := len(settings.Recipients)
		settings.Recipients = slices.DeleteFunc(settings.Recipients, func(registered string) bool { return registered == recipient })

		return len(settings.Recipients) != before
	})
}

// changeSettings は、今の設定を change で変えて保存し、監査ログに残す。change が false を返したら、何も保存しない。
// 同時に変える操作は 1 つずつ行い、互いの変更を消さないようにする。
func changeSettings(ctx context.Context, db Beginner, recorder audit.Recorder, actor *audit.Actor, now time.Time, change func(*Settings) bool) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		settings, err := lockSettings(ctx, tx, now)
		if err != nil {
			return err
		}
		if !change(settings) {
			return nil
		}
		if err := SaveSettings(ctx, tx, now, settings); err != nil {
			return err
		}
		saved, err := LoadSettings(ctx, tx)
		if err != nil {
			return err
		}

		// 公開鍵は秘密ではないが、監査ログには数だけを残す。
		return recorder.Record(ctx, tx, &audit.Event{
			Actor: actor, Action: actionSettingsUpdate, TargetType: auditTarget, TargetID: "settings",
			Summary: map[string]string{
				"recipients":    strconv.Itoa(len(saved.Recipients)),
				"intervalHours": strconv.Itoa(saved.IntervalHours),
				"generations":   strconv.Itoa(saved.Generations),
			},
			SourceIP: netip.Addr{}, UserAgent: "",
		})
	})
}

// lockSettings は、定期のバックアップの設定を、トランザクション tx が終わるまでロックして読む。一度も変えていなければ、既定値で作る。
func lockSettings(ctx context.Context, tx pgx.Tx, now time.Time) (*Settings, error) {
	row, err := sqlc.New(tx).LockBackupSettings(ctx, sqlc.LockBackupSettingsParams{
		IntervalHours: DefaultIntervalHours, Generations: DefaultGenerations, Now: now,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to lock the backup settings: %w", err)
	}

	return &Settings{Recipients: row.Recipients, IntervalHours: int(row.IntervalHours), Generations: int(row.Generations), UpdatedAt: &row.UpdatedAt}, nil
}

// RequestManual は、今すぐバックアップを作成するジョブを入れ、actor の操作として監査ログに残す (#1926)。
// 公開鍵を登録していなければ ErrNoPublicKey を、頼んだものを待っているか動かしていれば ErrAlreadyRequested を返す。
func RequestManual(ctx context.Context, db Beginner, inserter Inserter, recorder audit.Recorder, actor *audit.Actor) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		settings, err := LoadSettings(ctx, tx)
		if err != nil {
			return err
		}
		if len(settings.Recipients) == 0 {
			return ErrNoPublicKey
		}
		inserted, err := EnqueueManualTx(ctx, tx, inserter)
		if err != nil {
			return err
		}
		if !inserted {
			return ErrAlreadyRequested
		}

		return recorder.Record(ctx, tx, &audit.Event{
			Actor: actor, Action: actionRun, TargetType: auditTarget, TargetID: "run",
			Summary: map[string]string{}, SourceIP: netip.Addr{}, UserAgent: "",
		})
	})
}
