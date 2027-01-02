package rule_test

import (
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/history"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
)

// lastMatchedAt は、ルールに最後に一致した放送の始まりを返す。まだ照合していないルールでは失敗する。
func (f *engineFixture) lastMatchedAt(t *testing.T, ruleID uuid.UUID) *time.Time {
	t.Helper()

	var start *time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT GREATEST(aired_at, start_at) FROM rule_matches WHERE rule_id = $1", ruleID).Scan(&start))

	return start
}

// recordWeekly は、slot の 1 週前から weeks 週前まで、ルールで毎週録った録画履歴を足し、ルールを変えた日時をその前に戻す。
func (f *engineFixture) recordWeekly(t *testing.T, ruleID uuid.UUID, slot time.Time, weeks int) {
	t.Helper()

	for n := 1; n <= weeks; n++ {
		start := slot.AddDate(0, 0, -7*n)
		_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at, rule_id)
			VALUES ($1, $2, '毎週の番組', '毎週の番組', $3, $4, $4, $5)`, id.New(), serviceID(), start, start.Add(30*time.Minute), ruleID)
		require.NoError(t, err)
	}
	_, err := f.pool.Exec(t.Context(), "UPDATE rules SET updated_at = $2 WHERE id = $1", ruleID, slot.AddDate(0, 0, -7*(weeks+1)))
	require.NoError(t, err)
}

// TestRulesActivities は、毎週録っていたルールに一致する番組がなくなると、止まったルールとして返すことを確認する (設計書 4.3)。
func TestRulesActivities(t *testing.T) {
	t.Parallel()

	slot := testNow().Truncate(time.Hour)
	const gone, airing = `^毎週の番組$`, `テスト番組 5$`
	tests := []struct {
		name    string
		pattern string
		modify  func(in *rule.Input)
		// prepare は、照合の前に行う操作。
		prepare func(t *testing.T, f *engineFixture, ruleID uuid.UUID)
		skipRun bool
		stalled bool
	}{
		{name: "一致する番組がなくなった", pattern: gone, modify: nil, prepare: nil, skipRun: false, stalled: true},
		{name: "まだ照合していない", pattern: gone, modify: nil, prepare: nil, skipRun: true, stalled: false},
		{name: "一致する番組がある", pattern: airing, modify: nil, prepare: nil, skipRun: false, stalled: false},
		{name: "無効のルール", pattern: gone, modify: func(in *rule.Input) { in.Enabled = false }, prepare: nil, skipRun: false, stalled: false},
		{
			name: "有効期間が終わったルール", pattern: gone,
			modify:  func(in *rule.Input) { in.ValidUntil = new(testNow().Add(-time.Hour)) },
			prepare: nil, skipRun: false, stalled: false,
		},
		{
			name: "録った後に変えたルール", pattern: gone, modify: nil,
			prepare: func(t *testing.T, f *engineFixture, ruleID uuid.UUID) {
				t.Helper()
				_, err := f.pool.Exec(t.Context(), "UPDATE rules SET updated_at = $2 WHERE id = $1", ruleID, testNow())
				require.NoError(t, err)
			},
			skipRun: false, stalled: false,
		},
		{
			name: "照合した後に、条件がなくなったルール", pattern: gone, modify: nil,
			prepare: func(t *testing.T, f *engineFixture, ruleID uuid.UUID) {
				t.Helper()
				f.run(t)
				_, err := f.pool.Exec(t.Context(), "UPDATE rules SET conditions = '{}' WHERE id = $1", ruleID)
				require.NoError(t, err)
			},
			skipRun: false, stalled: false,
		},
		{
			name: "番組表が届いていない", pattern: gone, modify: nil,
			prepare: func(t *testing.T, f *engineFixture, _ uuid.UUID) {
				t.Helper()
				_, err := f.pool.Exec(t.Context(), "DELETE FROM programs WHERE service_id = $1", serviceID())
				require.NoError(t, err)
			},
			skipRun: false, stalled: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t)
			r := f.createRule(t, tt.pattern, tt.modify)
			f.recordWeekly(t, r.ID, slot, 3)
			if tt.prepare != nil {
				tt.prepare(t, f, r.ID)
			}
			if !tt.skipRun {
				require.NoError(t, f.run(t).MatchesError)
			}

			got, err := f.rules.Activities(t.Context(), f.pool, []uuid.UUID{r.ID})
			require.NoError(t, err)
			if !tt.stalled {
				assert.Empty(t, got)

				return
			}
			require.Contains(t, got, r.ID)
			assert.Equal(t, rule.ActivityStateStalled, got[r.ID].State)
			assert.Equal(t, 1, got[r.ID].Missed)
			require.NotNil(t, got[r.ID].ExpectedAt)
			assert.Equal(t, slot, *got[r.ID].ExpectedAt)
			assert.Equal(t, slot.AddDate(0, 0, -7), got[r.ID].Last.StartAt)
		})
	}
}

// TestEngineSavesLastMatches は、照合のたびに、ルールに最後に一致した放送を書くことを確認する。
// 重複の回避で予約しなかった放送も含め、始まった放送は残し、始まる前に番組表から消えた放送は消す。
func TestEngineSavesLastMatches(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	r := f.createRule(t, `テスト番組 (5|6)$`, func(in *rule.Input) { in.AvoidDuplicates = true })
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at) VALUES ($1, $2, $3, '', $4, $4, $4)`,
		id.New(), serviceID(), rule.TitleKey("こたつテスト1 テスト番組 6"), testNow().Add(-48*time.Hour))
	require.NoError(t, err)

	// eventId 5 は 13:00、6 は 13:30 に始まる。6 は録画済みなので予約しないが、一致した放送として残す。
	f.run(t)
	assert.Equal(t, map[int64]bool{5: true}, f.reserved(t))
	last := f.lastMatchedAt(t, r.ID)
	require.NotNil(t, last)
	assert.Equal(t, time.Date(2026, 10, 10, 13, 30, 0, 0, time.UTC), last.UTC())

	_, err = f.pool.Exec(t.Context(), "DELETE FROM programs WHERE service_id = $1 AND event_id IN (5, 6)", serviceID())
	require.NoError(t, err)
	f.run(t)
	assert.Nil(t, f.lastMatchedAt(t, r.ID), "a program that vanished before it started is not a match")

	started := testNow().Add(-time.Hour)
	_, err = f.pool.Exec(t.Context(), "UPDATE rule_matches SET start_at = $2 WHERE rule_id = $1", r.ID, started)
	require.NoError(t, err)
	f.run(t)
	last = f.lastMatchedAt(t, r.ID)
	require.NotNil(t, last)
	assert.Equal(t, started, last.UTC())
}

// TestEngineKeepsStartedMatches は、始まった放送に一致した記録が、次の回にも一致していた後で次の回が番組表から消えても残ることを確認する。
// 残らないと、録り損ねた放送やスキップした放送を、抜けた回に数えてしまう。
func TestEngineKeepsStartedMatches(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	r := f.createRule(t, `テスト番組 (5|6)$`, nil)
	f.run(t)

	// eventId 5 が始まり、6 はまだ始まらない。
	started := testNow().Add(-time.Hour)
	_, err := f.pool.Exec(t.Context(), "UPDATE rule_matches SET next_at = $2 WHERE rule_id = $1", r.ID, started)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "DELETE FROM programs WHERE service_id = $1 AND event_id = 5", serviceID())
	require.NoError(t, err)
	f.run(t)
	_, err = f.pool.Exec(t.Context(), "DELETE FROM programs WHERE service_id = $1 AND event_id = 6", serviceID())
	require.NoError(t, err)
	f.run(t)

	last := f.lastMatchedAt(t, r.ID)
	require.NotNil(t, last)
	assert.Equal(t, started, last.UTC())
}

// TestRulesActivitiesReadRecordings は、録画が残っていれば、録画履歴に記録しないドロップのある録画も使い、失敗した録画は使わないことを確認する。
// 最終回にドロップがあると、終わったルールでなく、止まったルールになってしまうからである。
// 録画を消した後は、録画履歴に残したルールで見分ける。
func TestRulesActivitiesReadRecordings(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t)
	r := f.createRule(t, `^毎週の番組$`, nil)
	slot := testNow().Truncate(time.Hour)
	_, err := f.pool.Exec(t.Context(), "UPDATE rules SET updated_at = $2 WHERE id = $1", r.ID, slot.AddDate(0, 0, -35))
	require.NoError(t, err)
	record := func(start time.Time, name, state string, drops int) uuid.UUID {
		recordingID := id.New()
		_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, rule_id, judged_drops, created_at, updated_at)
			VALUES ($1, $2, $3, '', $4, $5, $6, $4, $7, $8, $4, $4)`, recordingID, serviceID(), name, start, start.Add(30*time.Minute), state, r.ID, drops)
		require.NoError(t, err)
		q := sqlc.New(f.pool)
		row, err := q.GetRecording(t.Context(), recordingID)
		require.NoError(t, err)
		require.NoError(t, history.Record(t.Context(), q, &row, testNow()))

		return recordingID
	}
	activity := func() *rule.Activity {
		got, err := f.rules.Activities(t.Context(), f.pool, []uuid.UUID{r.ID})
		require.NoError(t, err)

		return got[r.ID]
	}
	clean := record(slot.AddDate(0, 0, -28), "毎週の番組 第1話", "completed", 0)
	record(slot.AddDate(0, 0, -21), "毎週の番組 第2話", "completed", 0)
	f.run(t)
	record(slot.AddDate(0, 0, -7), "毎週の番組 第4話[終]", "failed", 0)
	assert.Nil(t, activity(), "a failed recording does not count")

	final := record(slot.AddDate(0, 0, -14), "毎週の番組 第3話[終]", "recording", 0)
	assert.Nil(t, activity(), "a recording in progress does not count")
	_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET state = 'completed_with_errors', judged_drops = 5 WHERE id = $1", final)
	require.NoError(t, err)
	got := activity()
	require.NotNil(t, got)
	assert.Equal(t, rule.ActivityStateEnded, got.State)
	assert.Equal(t, &final, got.Last.RecordingID)

	_, err = f.pool.Exec(t.Context(), "DELETE FROM recordings WHERE id = $1", clean)
	require.NoError(t, err)
	got = activity()
	require.NotNil(t, got, "the history of a deleted recording keeps the rule")
	assert.Equal(t, rule.ActivityStateEnded, got.State)
}
