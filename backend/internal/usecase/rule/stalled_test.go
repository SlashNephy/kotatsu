package rule_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
)

// stalledEvent は、止まったルールの通知のイベント。
type stalledEvent struct {
	audience []uuid.UUID
	payload  map[string]any
}

// notifyStalled は、照合してから、止まったルールを通知する。
func (f *engineFixture) notifyStalled(t *testing.T) {
	t.Helper()

	f.run(t)
	notifier := rule.NewStalledNotifier(f.pool, f.clock, func(context.Context, pgx.Tx) error { return nil },
		func(ruleID uuid.UUID) string { return "/rules/" + ruleID.String() })
	require.NoError(t, notifier.Run(t.Context()))
}

// stalledEvents は、止まったルールの通知のイベントを、起きた順に返す。
func (f *engineFixture) stalledEvents(t *testing.T) []*stalledEvent {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT audience, payload FROM notification_events WHERE kind = $1 ORDER BY occurred_at, id",
		string(domain.NotificationKindRuleStalled))
	require.NoError(t, err)
	events, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*stalledEvent, error) {
		event := &stalledEvent{audience: nil, payload: nil}
		var payload []byte
		if err := row.Scan(&event.audience, &payload); err != nil {
			return nil, err
		}

		return event, json.Unmarshal(payload, &event.payload)
	})
	require.NoError(t, err)

	return events
}

// passWeeks は、録画とルールの日時を weeks 週だけ前にずらし、番組のないまま weeks 週が過ぎた状態にする。
func (f *engineFixture) passWeeks(t *testing.T, weeks int) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), "UPDATE recording_history SET start_at = start_at - make_interval(weeks => $1)", weeks)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE rules SET updated_at = updated_at - make_interval(weeks => $1)", weeks)
	require.NoError(t, err)
}

// matchPattern は、番組名の条件を pattern に替え、ルールを変えた日時を元に戻す。番組表の側が変わった代わりに使う。
func (f *engineFixture) matchPattern(t *testing.T, r *rule.Rule, pattern string) {
	t.Helper()

	var updatedAt time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT updated_at FROM rules WHERE id = $1", r.ID).Scan(&updatedAt))
	in := ruleInput(r)
	in.Conditions.Keywords[0].Text = pattern
	_, err := f.rules.Update(t.Context(), f.pool, f.user, r.ID, in)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE rules SET updated_at = $2 WHERE id = $1", r.ID, updatedAt)
	require.NoError(t, err)
}

// TestStalledNotifier は、3 回続けて抜けたルールを、作ったユーザーに 1 回だけ通知することを確認する (設計書 6.2)。
func TestStalledNotifier(t *testing.T) {
	t.Parallel()

	const gone, airing = `^毎週の番組$`, `テスト番組 5$`
	slot := testNow().Truncate(time.Hour)
	f := newEngineFixture(t)
	created := f.createRule(t, gone, nil)
	f.recordWeekly(t, created.ID, slot, 4)

	f.notifyStalled(t)
	assert.Empty(t, f.stalledEvents(t), "one missed slot must not be notified")
	f.passWeeks(t, 1)
	f.notifyStalled(t)
	assert.Empty(t, f.stalledEvents(t), "two missed slots must not be notified")

	f.passWeeks(t, 1)
	f.notifyStalled(t)
	f.notifyStalled(t)
	f.passWeeks(t, 1)
	f.notifyStalled(t)
	events := f.stalledEvents(t)
	require.Len(t, events, 1, "a stalled rule must be notified only once")
	assert.Equal(t, []uuid.UUID{f.user.UserID}, events[0].audience)
	assert.Equal(t, created.ID.String(), events[0].payload["ruleId"])
	assert.Equal(t, gone, events[0].payload["ruleName"])
	assert.InDelta(t, 3, events[0].payload["missedCount"], 0)
	assert.Equal(t, "/rules/"+created.ID.String(), events[0].payload["url"])

	// 番組が一致したら、止まったことも通知したことも忘れ、次に止まったときにもう一度通知する。
	f.matchPattern(t, created, airing)
	f.notifyStalled(t)
	_, err := f.pool.Exec(t.Context(), "DELETE FROM recording_history")
	require.NoError(t, err)
	f.recordWeekly(t, created.ID, slot, 4)
	f.matchPattern(t, created, gone)
	_, err = f.pool.Exec(t.Context(), "UPDATE rule_matches SET next_at = NULL, start_at = NULL, aired_at = NULL")
	require.NoError(t, err)
	f.notifyStalled(t)
	assert.Len(t, f.stalledEvents(t), 1, "the first missed slot after a match must not be notified")
	f.passWeeks(t, 2)
	f.notifyStalled(t)
	assert.Len(t, f.stalledEvents(t), 2)
}

// TestStalledNotifierSkipsKnownRules は、初めて見たときに、もう 3 回続けて抜けていたルールを、後からも通知しないことを確認する (設計書 6.2)。
func TestStalledNotifierSkipsKnownRules(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	created := f.createRule(t, `^毎週の番組$`, nil)
	f.recordWeekly(t, created.ID, testNow().Truncate(time.Hour).AddDate(0, 0, -14), 4)

	f.notifyStalled(t)
	f.passWeeks(t, 1)
	f.notifyStalled(t)

	assert.Empty(t, f.stalledEvents(t))
	var stalledAt, notifiedAt *time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT stalled_at, notified_at FROM rule_matches WHERE rule_id = $1", created.ID).Scan(&stalledAt, &notifiedAt))
	assert.Nil(t, stalledAt)
	assert.NotNil(t, notifiedAt)
}

// TestStalledNotifierIgnoresEndedRules は、最終回を録り終えたルールを通知しないことを確認する (設計書 4.3、6.2)。
func TestStalledNotifierIgnoresEndedRules(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	created := f.createRule(t, `^毎週の番組$`, nil)
	f.recordWeekly(t, created.ID, testNow().Truncate(time.Hour), 4)
	_, err := f.pool.Exec(t.Context(), "UPDATE recording_history SET name = '毎週の番組[終]' WHERE start_at = (SELECT max(start_at) FROM recording_history)")
	require.NoError(t, err)
	f.notifyStalled(t)
	f.passWeeks(t, 2)
	f.notifyStalled(t)

	assert.Empty(t, f.stalledEvents(t))
}

// TestStalledNotifierRemembersWhileGuideIsMissing は、番組表が届かず判断できない間があっても、同じルールを再び通知しないことを確認する (設計書 6.2)。
func TestStalledNotifierRemembersWhileGuideIsMissing(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	created := f.createRule(t, `^毎週の番組$`, nil)
	f.recordWeekly(t, created.ID, testNow().Truncate(time.Hour), 4)
	f.notifyStalled(t)
	f.passWeeks(t, 2)
	f.notifyStalled(t)
	require.Len(t, f.stalledEvents(t), 1)

	_, err := f.pool.Exec(t.Context(), "DELETE FROM programs WHERE service_id = $1", serviceID())
	require.NoError(t, err)
	f.notifyStalled(t)
	_, err = f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	f.notifyStalled(t)

	assert.Len(t, f.stalledEvents(t), 1)
}

// TestStalledNotifierWithoutCreator は、作ったユーザーが分からないルールを、全員に通知することを確認する (設計書 6.2)。
func TestStalledNotifierWithoutCreator(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	created := f.createRule(t, `^毎週の番組$`, nil)
	f.recordWeekly(t, created.ID, testNow().Truncate(time.Hour), 4)
	_, err := f.pool.Exec(t.Context(), "UPDATE rules SET created_by = NULL WHERE id = $1", created.ID)
	require.NoError(t, err)
	f.notifyStalled(t)
	f.passWeeks(t, 2)
	f.notifyStalled(t)

	events := f.stalledEvents(t)
	require.Len(t, events, 1)
	assert.Nil(t, events[0].audience)
}
