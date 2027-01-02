package rule

import (
	"context"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
)

// StalledNotifier は、止まったルール (設計書 4.3、#3276) を、ルールを作ったユーザーに通知する。
type StalledNotifier struct {
	pool  *pgxpool.Pool
	clock clock.Clock
	guard Guard
	// ruleURL は、ルールの編集画面のパスを返す。通知を押したときに開く。
	ruleURL func(ruleID uuid.UUID) string
}

// NewStalledNotifier は StalledNotifier を作る。ruleURL は、ルールの編集画面のパスを返す。
func NewStalledNotifier(pool *pgxpool.Pool, clk clock.Clock, guard Guard, ruleURL func(ruleID uuid.UUID) string) *StalledNotifier {
	return &StalledNotifier{pool: pool, clock: clk, guard: guard, ruleURL: ruleURL}
}

// Run は、ActivityNotifyMissed 回続けて抜けたルールを、番組が一致するまでに 1 回だけ通知する。照合の結果を書いた後に呼ぶ。
//
// 初めて見たときにもうその回数だけ抜けていたルールは、通知しない。この通知のないバージョンから更新したときに、前から止まっているルールを
// まとめて通知しないためである。番組表が届かず判断できない間も、通知したことは忘れない。
func (n *StalledNotifier) Run(ctx context.Context) error {
	err := pgx.BeginFunc(ctx, n.pool, func(tx pgx.Tx) error {
		if err := n.guard(ctx, tx); err != nil {
			return err
		}
		q := sqlc.New(tx)
		now := n.clock.Now()
		ids, err := q.ListUnmatchedRuleIDs(ctx)
		if err != nil {
			return fmt.Errorf("failed to list the rules without matches: %w", err)
		}
		activities, err := judgeActivities(ctx, tx, ids, now)
		if err != nil {
			return err
		}
		stalled, reached := []uuid.UUID{}, []uuid.UUID{}
		for ruleID, activity := range activities {
			if activity.State != ActivityStateStalled {
				continue
			}
			if activity.Missed >= ActivityNotifyMissed {
				reached = append(reached, ruleID)
			} else {
				stalled = append(stalled, ruleID)
			}
		}
		claimed, err := q.ClaimStalledRules(ctx, sqlc.ClaimStalledRulesParams{RuleIds: reached, Now: now})
		if err != nil {
			return fmt.Errorf("failed to claim the stalled rules: %w", err)
		}
		for _, row := range claimed {
			// まだ通知する回数に達していないときに見ていなければ、初めて見たルールである。
			if row.StalledAt == nil {
				continue
			}
			if err := n.emit(ctx, tx, &row, activities[row.ID]); err != nil {
				return err
			}
		}
		if err := q.MarkStalledRules(ctx, sqlc.MarkStalledRulesParams{RuleIds: stalled, Now: now}); err != nil {
			return fmt.Errorf("failed to save when the rules stalled: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to notify stalled rules: %w", err)
	}

	return nil
}

// emit は、止まったルールを通知する。ルールを作ったユーザーが分からなければ、ルール予約の通知と同じく全員に届ける。
func (n *StalledNotifier) emit(ctx context.Context, tx pgx.Tx, row *sqlc.ClaimStalledRulesRow, activity *Activity) error {
	var audience *notification.Audience
	if row.CreatedBy != nil {
		audience = &notification.Audience{UserIDs: []uuid.UUID{*row.CreatedBy}, ByRule: false}
	}
	payload := map[string]any{
		"ruleId": row.ID.String(), "ruleName": row.Name, "missedCount": activity.Missed,
		"lastRecordedAt": activity.Last.StartAt, "url": n.ruleURL(row.ID),
	}
	if err := notification.EmitTo(ctx, tx, n.clock, domain.NotificationKindRuleStalled, payload, audience); err != nil {
		return fmt.Errorf("failed to notify the stalled rule %s: %w", row.ID, err)
	}

	return nil
}
