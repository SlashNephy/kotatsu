package rule

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// maxActivityHistory は、ルールが止まったかを判断するときに読む、ルールごとの録画履歴の件数。
// 4 週おきの枠を見るのに要る期間 (28 週) を、平日に毎日録るルールでも読める件数にする。
const maxActivityHistory = 200

// ruleMatches は、1 回の照合で分かった、ルールごとの、一致した放送の始まり。
type ruleMatches struct {
	// ruleIDs と nextAts と startAts は、番組が一致したルールと、一致した番組のうち最も早い始まりと、最も遅い始まり。同じ順に並べる。
	ruleIDs  []uuid.UUID
	nextAts  []time.Time
	startAts []time.Time
	// unmatched は、どの番組も一致しなかったルール。
	unmatched []uuid.UUID
	now       time.Time
}

// newRuleMatches は、照合したルール rules と、絞り込む前の一致 matched から、ruleMatches を作る。
func newRuleMatches(rules []*compiledRule, matched map[programKey]*desiredProgram, now time.Time) *ruleMatches {
	next, last := map[uuid.UUID]time.Time{}, map[uuid.UUID]time.Time{}
	for _, d := range matched {
		for _, r := range d.rules {
			if first, ok := next[r.ID]; !ok || d.row.StartAt.Before(first) {
				next[r.ID] = d.row.StartAt
			}
			last[r.ID] = latest(last[r.ID], d.row.StartAt)
		}
	}

	m := &ruleMatches{ruleIDs: []uuid.UUID{}, nextAts: []time.Time{}, startAts: []time.Time{}, unmatched: []uuid.UUID{}, now: now}
	for _, r := range rules {
		start, ok := last[r.ID]
		if !ok {
			m.unmatched = append(m.unmatched, r.ID)

			continue
		}
		m.ruleIDs = append(m.ruleIDs, r.ID)
		m.nextAts = append(m.nextAts, next[r.ID])
		m.startAts = append(m.startAts, start)
	}

	return m
}

// saveMatches は、ルールごとの一致した放送の始まりを書く。
func (e *Engine) saveMatches(ctx context.Context, matches *ruleMatches) error {
	err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		if err := e.guard(ctx, tx); err != nil {
			return err
		}
		q := sqlc.New(tx)
		if err := q.SaveRuleMatches(ctx, sqlc.SaveRuleMatchesParams{RuleIds: matches.ruleIDs, NextAts: matches.nextAts, StartAts: matches.startAts, Now: matches.now}); err != nil {
			return fmt.Errorf("failed to save the matched rules: %w", err)
		}
		if err := q.SaveRulesWithoutMatches(ctx, sqlc.SaveRulesWithoutMatchesParams{RuleIds: matches.unmatched, Now: matches.now}); err != nil {
			return fmt.Errorf("failed to save the rules without matches: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to save the last matches of rules: %w", err)
	}

	return nil
}

// Activities は、ids のルールのうち、止まったか終わったもの (設計書 4.3、#3276) を返す。どちらでもないルールは結果に含めない。
func (r *Rules) Activities(ctx context.Context, db sqlc.DBTX, ids []uuid.UUID) (map[uuid.UUID]*Activity, error) {
	return judgeActivities(ctx, db, ids, r.clock.Now())
}

// judgeActivities は、now の時点で、ids のルールのうち止まったか終わったものを返す。
func judgeActivities(ctx context.Context, db sqlc.DBTX, ids []uuid.UUID, now time.Time) (map[uuid.UUID]*Activity, error) {
	activities := map[uuid.UUID]*Activity{}
	q := sqlc.New(db)
	rows, err := q.ListQuietRules(ctx, sqlc.ListQuietRulesParams{RuleIds: ids, Now: now})
	if err != nil {
		return nil, fmt.Errorf("failed to list rules without upcoming programs: %w", err)
	}
	inputs := make(map[uuid.UUID]*ActivityInput, len(rows))
	quiet := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		// 照合から外しているルールは、一致する番組がないとは言えない。
		if conditions, err := match.Decode(row.Conditions); err != nil || !conditions.HasTarget() {
			continue
		}
		lastMatched := row.LastMatchedAt
		if lastMatched == nil {
			lastMatched = row.AiredAt
		}
		inputs[row.ID] = &ActivityInput{
			History: []*Broadcast{}, LastMatchedAt: lastMatched, ValidUntil: row.ValidUntil, GuideUntil: map[int64]time.Time{}, Now: now,
		}
		quiet = append(quiet, row.ID)
	}
	if len(quiet) == 0 {
		return activities, nil
	}

	guideUntil, err := fillHistory(ctx, q, quiet, inputs)
	if err != nil {
		return nil, err
	}
	for ruleID, in := range inputs {
		in.GuideUntil = guideUntil
		if activity := JudgeActivity(in); activity != nil {
			activities[ruleID] = activity
		}
	}

	return activities, nil
}

// fillHistory は、ルールごとの録画履歴を inputs に入れ、履歴のサービスごとの番組表が届いている時刻を返す。
func fillHistory(ctx context.Context, q *sqlc.Queries, ids []uuid.UUID, inputs map[uuid.UUID]*ActivityInput) (map[int64]time.Time, error) {
	history, err := q.ListRuleHistory(ctx, sqlc.ListRuleHistoryParams{RuleIds: ids, MaxRows: maxActivityHistory})
	if err != nil {
		return nil, fmt.Errorf("failed to list the recording history of rules: %w", err)
	}
	guideUntil := map[int64]time.Time{}
	services := []int64{}
	for _, h := range history {
		in := inputs[h.RuleID]
		in.History = append(in.History, &Broadcast{ServiceID: h.ServiceID, StartAt: h.StartAt.UTC(), Name: h.Name, RecordingID: h.RecordingID})
		if _, ok := guideUntil[h.ServiceID]; !ok {
			guideUntil[h.ServiceID] = time.Time{}
			services = append(services, h.ServiceID)
		}
	}
	ends, err := q.ListGuideEnds(ctx, services)
	if err != nil {
		return nil, fmt.Errorf("failed to read how far the guide goes: %w", err)
	}
	for _, e := range ends {
		guideUntil[e.ServiceID] = e.EndAt
	}

	return guideUntil, nil
}
