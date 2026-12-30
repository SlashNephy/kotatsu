package graph_test

import (
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const (
	listDowntimes  = `{ tunerServerDowntimes { id startAt endAt } }`
	addDowntime    = `mutation($startAt: Time!, $endAt: Time!) { addTunerServerDowntime(startAt: $startAt, endAt: $endAt) { id startAt endAt } }`
	removeDowntime = `mutation($id: ID!) { removeTunerServerDowntime(id: $id) }`
)

type downtime struct {
	ID      string    `json:"id"`
	StartAt time.Time `json:"startAt"`
	EndAt   time.Time `json:"endAt"`
}

func (f *fixture) downtimes(t *testing.T) []downtime {
	t.Helper()

	var got struct {
		TunerServerDowntimes []downtime `json:"tunerServerDowntimes"`
	}
	require.Empty(t, f.query(t, listDowntimes, nil, &got))

	return got.TunerServerDowntimes
}

// TestTunerServerDowntimes は、管理者だけが、チューナーサーバーを止める予定を登録し、始まる順に読み、消せることを確認する (#3333)。
func TestTunerServerDowntimes(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	admin := f.as(t, adminName, domain.RoleAdmin)
	now := f.clock.Now().UTC()
	span := func(start, end time.Duration) map[string]any {
		return map[string]any{varStartAt: now.Add(start), "endAt": now.Add(end)}
	}
	assert.Equal(t, []string{codeForbidden}, f.query(t, listDowntimes, nil, nil))
	assert.Equal(t, []string{codeForbidden}, f.query(t, addDowntime, span(0, time.Hour), nil))

	add := func(start, end time.Duration) downtime {
		var got struct {
			AddTunerServerDowntime downtime `json:"addTunerServerDowntime"`
		}
		require.Empty(t, admin.query(t, addDowntime, span(start, end), &got))

		return got.AddTunerServerDowntime
	}
	later := add(2*time.Hour, 26*time.Hour)
	sooner := add(-time.Hour, time.Hour)
	assert.Equal(t, []downtime{sooner, later}, admin.downtimes(t))
	assert.True(t, now.Add(-time.Hour).Equal(sooner.StartAt))

	remove := map[string]any{varID: later.ID}
	assert.Equal(t, []string{codeForbidden}, f.query(t, removeDowntime, remove, nil))
	require.Empty(t, admin.query(t, removeDowntime, remove, nil))
	assert.Equal(t, []string{codeNotFound}, admin.query(t, removeDowntime, remove, nil))
	assert.Equal(t, []string{codeBadUserInput}, admin.query(t, removeDowntime, map[string]any{varID: graph.GlobalID("User", uuid.New().String())}, nil))
	assert.Equal(t, []downtime{sooner}, admin.downtimes(t))

	var actions []string
	rows, err := f.pool.Query(t.Context(), "SELECT action FROM audit_events WHERE target_type = 'tuner_server_downtime' ORDER BY id")
	require.NoError(t, err)
	for rows.Next() {
		var action string
		require.NoError(t, rows.Scan(&action))
		actions = append(actions, action)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, []string{"tuner_server_downtime.created", "tuner_server_downtime.created", "tuner_server_downtime.deleted"}, actions)
}

// TestAddTunerServerDowntimeRejectsInvalidSpan は、終わりが始まりより後でないもの、終わった時間帯、24 時間を超えるものを拒否することを確認する。
func TestAddTunerServerDowntimeRejectsInvalidSpan(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	admin := f.as(t, adminName, domain.RoleAdmin)
	tests := []struct {
		name       string
		start, end time.Duration
		want       []string
	}{
		{name: "empty", start: time.Hour, end: time.Hour, want: []string{codeBadUserInput}},
		{name: "reversed", start: 2 * time.Hour, end: time.Hour, want: []string{codeBadUserInput}},
		{name: "ends now", start: -time.Hour, end: 0, want: []string{codeBadUserInput}},
		{name: "24 hours", start: 0, end: 24 * time.Hour, want: []string{}},
		{name: "over 24 hours", start: 0, end: 24*time.Hour + time.Second, want: []string{codeBadUserInput}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			now := f.clock.Now().UTC()
			assert.Equal(t, tt.want, admin.query(t, addDowntime, map[string]any{varStartAt: now.Add(tt.start), "endAt": now.Add(tt.end)}, nil))
		})
	}
}
