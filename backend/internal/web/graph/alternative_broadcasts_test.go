package graph_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const alternativeBroadcastsQuery = `query($program: ID!) {
	alternativeBroadcasts(program: $program) {
		program { name service { name } reservation { name } }
		forecast { state worsened { name } }
	}
}`

type alternativeBroadcastsResult struct {
	AlternativeBroadcasts []struct {
		Program struct {
			Name    string `json:"name"`
			Service struct {
				Name string `json:"name"`
			} `json:"service"`
			Reservation *struct {
				Name string `json:"name"`
			} `json:"reservation"`
		} `json:"program"`
		Forecast *struct {
			State    string `json:"state"`
			Worsened []struct {
				Name string `json:"name"`
			} `json:"worsened"`
		} `json:"forecast"`
	} `json:"alternativeBroadcasts"`
}

// TestAlternativeBroadcasts は、同じエピソードの別の放送を、録れる見込みと、押し出す予約を添えて返すことを確認する (#3275)。
func TestAlternativeBroadcasts(t *testing.T) {
	t.Parallel()

	const title, rival = "霧笛の港 #4", "昼の番組"
	f := newFixture(t, nil)
	f.syncEPG(t)
	exec := func(sql string, args ...any) {
		t.Helper()

		_, err := f.pool.Exec(t.Context(), sql, args...)
		require.NoError(t, err)
	}
	exec(`DELETE FROM tuners`)
	exec(`INSERT INTO tuners (tuner_index, name, types, is_available, is_remote, is_fault, updated_at)
		VALUES (0, 'GR0', '{GR}', $2, $3, $3, $1)`, testNow(), true, false)
	service := func(name string) int64 {
		t.Helper()

		var serviceID int64
		require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT id FROM services WHERE name = $1`, name).Scan(&serviceID))

		return serviceID
	}
	// addProgram は、testNow から hours 時間後に始まる 1 時間の番組を足す。
	addProgram := func(serviceID, eventID int64, hours int, name string) {
		t.Helper()

		exec(`INSERT INTO programs (service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
			name_normalized, description_normalized, extended, genres, related_items, series, episode_number, created_at, updated_at)
			VALUES ($1, $2, $2, $3::timestamptz + make_interval(hours => $4), $3::timestamptz + make_interval(hours => $4 + 1), false, true, $5, '',
			$5, '', '{}', '[]', '[]', '霧笛の港', 4, $3, $3)`, serviceID, eventID, testNow(), hours, name)
	}
	target := service("こたつテスト1")
	other := service("こたつテスト2")
	addProgram(target, 9000, 24, title)
	addProgram(other, 9001, 48, title)
	addProgram(other, 9002, 72, title)
	addProgram(service("こたつテスト3"), 9003, 48, rival)
	reserve := func(serviceID, eventID int64, priority int) {
		t.Helper()

		exec(`INSERT INTO reservations (id, kind, service_id, event_id, start_at, end_at, name, description, extended, genres,
			enabled, follow_event_relay, settings, created_at, updated_at)
			SELECT gen_random_uuid(), 'program', service_id, event_id, start_at, end_at, name, '', '{}', '[]', true, false,
			jsonb_build_object('priority', $1::integer), $2, $2 FROM programs WHERE service_id = $3 AND event_id = $4`, priority, testNow(), serviceID, eventID)
	}
	// 優先度が既定値より低い予約は、仮の予約に押し出される。
	reserve(service("こたつテスト3"), 9003, -5)
	reserve(other, 9002, 0)

	var got alternativeBroadcastsResult
	require.Empty(t, f.query(t, alternativeBroadcastsQuery, map[string]any{varProgram: graph.GlobalID("Program", fmt.Sprintf("%d.%d", target, 9000))}, &got))
	require.Len(t, got.AlternativeBroadcasts, 2)
	free, reserved := got.AlternativeBroadcasts[0], got.AlternativeBroadcasts[1]
	assert.Equal(t, "こたつテスト2", free.Program.Service.Name)
	assert.Nil(t, free.Program.Reservation)
	require.NotNil(t, free.Forecast)
	assert.Equal(t, stateOK, free.Forecast.State)
	require.Len(t, free.Forecast.Worsened, 1)
	assert.Equal(t, rival, free.Forecast.Worsened[0].Name)
	assert.NotNil(t, reserved.Program.Reservation)
	require.NotNil(t, reserved.Forecast)
	assert.Equal(t, stateOK, reserved.Forecast.State)
	assert.Empty(t, reserved.Forecast.Worsened)

	// 番組表にない番組と、放送を終えてアーカイブした番組では、何も返さない。
	for _, id := range []string{
		graph.GlobalID("Program", fmt.Sprintf("%d.%d", target, 9999)),
		graph.GlobalID("ProgramArchive", fmt.Sprintf("%d.%d.%d", target, 9000, testNow().Unix())),
	} {
		var none alternativeBroadcastsResult
		require.Empty(t, f.query(t, alternativeBroadcastsQuery, map[string]any{varProgram: id}, &none))
		assert.Empty(t, none.AlternativeBroadcasts)
	}
	for _, id := range []string{"x", graph.GlobalID("Service", "1"), graph.GlobalID("Program", "1")} {
		assert.Equal(t, []string{codeBadUserInput}, f.query(t, alternativeBroadcastsQuery, map[string]any{varProgram: id}, nil))
	}
	// 失敗した録画からも、同じ形で引ける。番組表に残っている、録画した番組は返さない。
	recordingID := id.New()
	exec(`INSERT INTO recordings (id, service_id, event_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
		SELECT $1, service_id, event_id, name, '', start_at, end_at, 'failed', start_at, $2, $2 FROM programs WHERE service_id = $3 AND event_id = 9000`,
		recordingID, testNow(), target)
	var fromRecording struct {
		Node alternativeBroadcastsResult `json:"node"`
	}
	require.Empty(t, f.query(t, `query($id: ID!) { node(id: $id) { ... on Recording { alternativeBroadcasts {
		program { name service { name } reservation { name } } forecast { state worsened { name } }
	} } } }`, map[string]any{"id": graph.GlobalID("Recording", recordingID.String())}, &fromRecording))
	assert.Equal(t, got, fromRecording.Node)

	// 重いフィールドとして数えるので、エイリアスで 4 つ並べると、複雑度の上限を超える。
	assert.NotEmpty(t, f.query(t, `query($p: ID!) {
		a: alternativeBroadcasts(program: $p) { __typename } b: alternativeBroadcasts(program: $p) { __typename }
		c: alternativeBroadcasts(program: $p) { __typename } d: alternativeBroadcasts(program: $p) { __typename }
	}`, map[string]any{"p": graph.GlobalID("Program", fmt.Sprintf("%d.%d", target, 9000))}, nil))
}
