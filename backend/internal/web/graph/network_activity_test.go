package graph_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

// TestNetworkActivity は、外部との通信の記録を、保持期間の中だけ、新しい時間帯から上限の件数まで返し、
// 合計は、上限で切らずに保持期間の中のすべてから求めることを確認する (#1369)。
func TestNetworkActivity(t *testing.T) {
	t.Parallel()

	const query = `{ networkActivity { enabled enabledAt retentionDays totalCount totalSentBytes totalReceivedBytes
		entries { hour purpose host initiator success count sentBytes receivedBytes } } }`
	const (
		updateCheck = "UPDATE_CHECK"
		programSync = "ANIME_PROGRAM_SYNC"
		scheduled   = "SCHEDULED"
	)
	type entry struct {
		Hour          time.Time `json:"hour"`
		Purpose       string    `json:"purpose"`
		Host          *string   `json:"host"`
		Initiator     string    `json:"initiator"`
		Success       bool      `json:"success"`
		Count         int64     `json:"count"`
		SentBytes     int64     `json:"sentBytes"`
		ReceivedBytes int64     `json:"receivedBytes"`
	}
	type payload struct {
		NetworkActivity struct {
			Enabled            bool       `json:"enabled"`
			EnabledAt          *time.Time `json:"enabledAt"`
			RetentionDays      int        `json:"retentionDays"`
			TotalCount         int64      `json:"totalCount"`
			TotalSentBytes     int64      `json:"totalSentBytes"`
			TotalReceivedBytes int64      `json:"totalReceivedBytes"`
			Entries            []entry    `json:"entries"`
		} `json:"networkActivity"`
	}

	f := newFixture(t, nil)
	// 記録は、ログインしていれば誰でも見られる。
	viewer := f.as(t, "viewer", domain.RoleViewer)
	var got payload
	require.Empty(t, viewer.query(t, query, nil, &got))
	assert.False(t, got.NetworkActivity.Enabled)
	assert.Nil(t, got.NetworkActivity.EnabledAt)
	assert.Empty(t, got.NetworkActivity.Entries)
	assert.Zero(t, got.NetworkActivity.TotalCount)

	admin := f.as(t, adminName, domain.RoleAdmin)
	require.Empty(t, admin.query(t, updateSettings, map[string]any{varInput: map[string]any{"networkActivityEnabled": true, "networkActivityRetentionDays": 7}}, nil))
	// oldest は、保持期間の中で最も古い時間帯。
	oldest := testNow().Add(-7 * 24 * time.Hour).Truncate(time.Hour)
	latest := testNow().Truncate(time.Hour)
	insert := func(hour time.Time, purpose, host string, success bool, count int64) {
		t.Helper()
		_, err := f.pool.Exec(t.Context(), `INSERT INTO network_activity (hour, purpose, host, initiator, success, count, sent_bytes, received_bytes)
			VALUES ($1, $2, $3, 'SCHEDULED', $4, $5, $6, $7)`, hour, purpose, host, success, count, count*10, count*100)
		require.NoError(t, err)
	}
	const host = "api.example.com"
	insert(oldest.Add(-time.Hour), updateCheck, host, true, 1000)
	insert(oldest, updateCheck, host, true, 1)
	insert(latest, updateCheck, host, false, 2)
	insert(latest, updateCheck, host, true, 3)
	// ホスト名を残さない通信。
	insert(latest, programSync, "", true, 4)

	got = payload{}
	require.Empty(t, viewer.query(t, query, nil, &got))
	activity := got.NetworkActivity
	assert.True(t, activity.Enabled)
	require.NotNil(t, activity.EnabledAt)
	assert.True(t, activity.EnabledAt.Equal(testNow()))
	assert.Equal(t, 7, activity.RetentionDays)
	assert.EqualValues(t, 10, activity.TotalCount)
	assert.EqualValues(t, 100, activity.TotalSentBytes)
	assert.EqualValues(t, 1000, activity.TotalReceivedBytes)
	want := []entry{
		{Hour: latest, Purpose: programSync, Host: nil, Initiator: scheduled, Success: true, Count: 4, SentBytes: 40, ReceivedBytes: 400},
		{Hour: latest, Purpose: updateCheck, Host: new(host), Initiator: scheduled, Success: true, Count: 3, SentBytes: 30, ReceivedBytes: 300},
		{Hour: latest, Purpose: updateCheck, Host: new(host), Initiator: scheduled, Success: false, Count: 2, SentBytes: 20, ReceivedBytes: 200},
		{Hour: oldest, Purpose: updateCheck, Host: new(host), Initiator: scheduled, Success: true, Count: 1, SentBytes: 10, ReceivedBytes: 100},
	}
	for i := range activity.Entries {
		activity.Entries[i].Hour = activity.Entries[i].Hour.UTC()
	}
	assert.Equal(t, want, activity.Entries)

	// 最も新しい時間帯に、ほかの 4 件と合わせて上限の 2000 件を超える記録があれば、古い時間帯の記録は一覧に出さない。
	_, err := f.pool.Exec(t.Context(), `INSERT INTO network_activity (hour, purpose, host, initiator, success, count, sent_bytes, received_bytes)
		SELECT $1, 'WEBHOOK', 'host' || i || '.example.com', 'SCHEDULED', true, 1, 0, 0 FROM generate_series(1, 1997) AS i`, latest)
	require.NoError(t, err)
	got = payload{}
	require.Empty(t, viewer.query(t, query, nil, &got))
	require.Len(t, got.NetworkActivity.Entries, 2000)
	assert.True(t, got.NetworkActivity.Entries[1999].Hour.Equal(latest))
	assert.EqualValues(t, 10+1997, got.NetworkActivity.TotalCount)
}
