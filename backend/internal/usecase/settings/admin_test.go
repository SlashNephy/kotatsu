package settings_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

const (
	// testPool は、テストで設定を変える保存先プールの ID。
	testPool = "main"
	// testChannelType は、テストで表示を変えるチャンネル種別。
	testChannelType = "GR"
	// reasonCancelled と reasonStorageFull は、録画の失敗の理由。
	reasonCancelled   = "cancelled"
	reasonStorageFull = "storage_full"
)

// auditEvent は、監査ログの 1 件。
type auditEvent struct {
	Action   string
	TargetID string
	Summary  map[string]any
}

// auditEvents は、監査ログを記録した順に返す。
func auditEvents(t *testing.T, db *pgxpool.Pool) []auditEvent {
	t.Helper()

	rows, err := db.Query(t.Context(), `SELECT action, target_id, summary FROM audit_events ORDER BY id`)
	require.NoError(t, err)
	defer rows.Close()
	events := []auditEvent{}
	for rows.Next() {
		var event auditEvent
		var raw []byte
		require.NoError(t, rows.Scan(&event.Action, &event.TargetID, &raw))
		require.NoError(t, json.Unmarshal(raw, &event.Summary))
		events = append(events, event)
	}
	require.NoError(t, rows.Err())

	return events
}

// storagePool は、保存先プール testPool の行を返す。行がなければ nil を返す。
func storagePool(t *testing.T, db *pgxpool.Pool) *sqlc.StoragePool {
	t.Helper()

	pools, err := sqlc.New(db).ListStoragePools(t.Context())
	require.NoError(t, err)
	for _, pool := range pools {
		if pool.ID == testPool {
			return &pool
		}
	}

	return nil
}

// TestUpdateStoragePoolBounds は、優先順位と容量の閾値の範囲の境目を受け付け、範囲の外は DB も監査ログも変えずに拒むことを確認する (#2350)。
func TestUpdateStoragePoolBounds(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		changes *settings.StoragePoolChanges
		wantErr bool
	}{
		{name: "優先順位の下限", changes: &settings.StoragePoolChanges{Priority: new(-1000), MinFreeBytes: nil}, wantErr: false},
		{name: "優先順位の上限", changes: &settings.StoragePoolChanges{Priority: new(1000), MinFreeBytes: nil}, wantErr: false},
		{name: "容量の閾値が 0", changes: &settings.StoragePoolChanges{Priority: nil, MinFreeBytes: new(int64(0))}, wantErr: false},
		{name: "優先順位が下限より小さい", changes: &settings.StoragePoolChanges{Priority: new(-1001), MinFreeBytes: nil}, wantErr: true},
		{name: "優先順位が上限より大きい", changes: &settings.StoragePoolChanges{Priority: new(1001), MinFreeBytes: nil}, wantErr: true},
		{name: "容量の閾値が負", changes: &settings.StoragePoolChanges{Priority: nil, MinFreeBytes: new(int64(-1))}, wantErr: true},
		{name: "知らない削除の順", changes: &settings.StoragePoolChanges{DeletionOrder: new(domain.DeletionOrder("newest_first"))}, wantErr: true},
		{name: "変える項目がない", changes: nil, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := newDB(t)
			got, err := newStore().UpdateStoragePool(t.Context(), db, audit.System("test"), testPool, tt.changes)
			if tt.wantErr {
				require.ErrorIs(t, err, settings.ErrInvalidSettings)
				assert.Nil(t, storagePool(t, db))
				assert.Empty(t, auditEvents(t, db))

				return
			}
			require.NoError(t, err)
			if tt.changes.Priority != nil {
				assert.EqualValues(t, *tt.changes.Priority, got.Priority)
			}
			if tt.changes.MinFreeBytes != nil {
				assert.Equal(t, *tt.changes.MinFreeBytes, got.MinFreeBytes)
			}
			assert.Len(t, auditEvents(t, db), 1)
		})
	}
}

// TestUpdateStoragePoolKeepsOtherFields は、保存先プールの設定を一部だけ変えたら、ほかの設定と、容量の管理が残した計測の結果を保つことを確認する (#2350)。
func TestUpdateStoragePoolKeepsOtherFields(t *testing.T) {
	t.Parallel()

	db := newDB(t)
	store := newStore()
	_, err := db.Exec(t.Context(), `
INSERT INTO storage_pools (id, priority, min_free_bytes, low_since, updated_at, total_bytes, free_bytes, measured_at)
VALUES ($1, 5, 100, $2, $2, 1000, 50, $2)`, testPool, testNow())
	require.NoError(t, err)
	before := storagePool(t, db)

	_, err = store.UpdateStoragePool(t.Context(), db, audit.System("test"), testPool, &settings.StoragePoolChanges{Priority: new(7), MinFreeBytes: nil})
	require.NoError(t, err)
	after := storagePool(t, db)
	want := *before
	want.Priority = 7
	assert.Equal(t, want, *after)

	_, err = store.UpdateStoragePool(t.Context(), db, audit.System("test"), testPool, &settings.StoragePoolChanges{Priority: nil, MinFreeBytes: new(int64(200))})
	require.NoError(t, err)
	want.MinFreeBytes = 200
	assert.Equal(t, want, *storagePool(t, db))
}

// insertChannelType は、チャンネル種別 testChannelType を足す。EPG の取り込みと同じく、表示名は種別の名前にする。
func insertChannelType(t *testing.T, db *pgxpool.Pool) {
	t.Helper()

	_, err := db.Exec(t.Context(), `INSERT INTO channel_types (type, display_name, sort_order) VALUES ($1, $1, 10)`, testChannelType)
	require.NoError(t, err)
}

// TestUpdateChannelTypeDisplayName は、表示名を、前後の空白を落として 32 文字まで受け付けることを確認する (#2350)。
// 33 文字の表示名を拒むことは、GraphQL のテスト (TestUpdateChannelTypeRejectsInvalidInput) で確認している。
func TestUpdateChannelTypeDisplayName(t *testing.T) {
	t.Parallel()

	name32 := strings.Repeat("地", 32)
	tests := []struct {
		name    string
		changes *settings.ChannelTypeChanges
		want    string
		wantErr bool
	}{
		{name: "日本語で 32 文字", changes: &settings.ChannelTypeChanges{DisplayName: &name32, SortOrder: nil}, want: name32, wantErr: false},
		{
			name:    "前後の全角の空白とタブを落とす",
			changes: &settings.ChannelTypeChanges{DisplayName: new("　\t" + name32 + " 　"), SortOrder: nil},
			want:    name32, wantErr: false,
		},
		{name: "空白だけ", changes: &settings.ChannelTypeChanges{DisplayName: new("　 "), SortOrder: nil}, want: testChannelType, wantErr: true},
		{name: "変える項目がない", changes: nil, want: testChannelType, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := newDB(t)
			insertChannelType(t, db)
			_, err := newStore().UpdateChannelType(t.Context(), db, audit.System("test"), testChannelType, tt.changes)
			if tt.wantErr {
				require.ErrorIs(t, err, settings.ErrInvalidSettings)
				assert.Empty(t, auditEvents(t, db))
			} else {
				require.NoError(t, err)
			}
			current, err := sqlc.New(db).LockChannelType(t.Context(), testChannelType)
			require.NoError(t, err)
			assert.Equal(t, tt.want, current.DisplayName)
		})
	}
}

// TestUpdateConcurrentlyKeepsBothChanges は、同じ保存先プールやチャンネル種別の違う項目を同時に変えても、どちらの変更も残し、
// 後に変えた方の監査ログの「変える前」が、先に変えた方の「変えた後」になることを確認する (#2350)。
func TestUpdateConcurrentlyKeepsBothChanges(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// fields は、監査ログの要約にある 2 つの項目の名前。
		fields [2]string
		// update は、i 番目 (0 か 1) の項目だけを変える。
		update func(t *testing.T, db *pgxpool.Pool, store *settings.Store, i int) error
		// want は、i 番目の項目を変える前と後の値 (JSON の数や文字列)。
		want [2][2]any
		// get は、変えた後の 2 つの項目の値を返す。
		get func(t *testing.T, db *pgxpool.Pool) [2]any
	}{
		{
			name:   "保存先プール",
			fields: [2]string{"priority", "minFreeBytes"},
			update: func(t *testing.T, db *pgxpool.Pool, store *settings.Store, i int) error {
				t.Helper()
				changes := &settings.StoragePoolChanges{Priority: new(10), MinFreeBytes: nil}
				if i == 1 {
					changes = &settings.StoragePoolChanges{Priority: nil, MinFreeBytes: new(int64(500))}
				}
				_, err := store.UpdateStoragePool(t.Context(), db, audit.System("test"), testPool, changes)

				return err
			},
			want: [2][2]any{{float64(0), float64(10)}, {float64(0), float64(500)}},
			get: func(t *testing.T, db *pgxpool.Pool) [2]any {
				t.Helper()
				pool := storagePool(t, db)

				return [2]any{float64(pool.Priority), float64(pool.MinFreeBytes)}
			},
		},
		{
			name:   "チャンネル種別",
			fields: [2]string{"displayName", "sortOrder"},
			update: func(t *testing.T, db *pgxpool.Pool, store *settings.Store, i int) error {
				t.Helper()
				changes := &settings.ChannelTypeChanges{DisplayName: new("地上波"), SortOrder: nil}
				if i == 1 {
					changes = &settings.ChannelTypeChanges{DisplayName: nil, SortOrder: new(20)}
				}
				_, err := store.UpdateChannelType(t.Context(), db, audit.System("test"), testChannelType, changes)

				return err
			},
			want: [2][2]any{{testChannelType, "地上波"}, {float64(10), float64(20)}},
			get: func(t *testing.T, db *pgxpool.Pool) [2]any {
				t.Helper()
				current, err := sqlc.New(db).LockChannelType(t.Context(), testChannelType)
				require.NoError(t, err)

				return [2]any{current.DisplayName, float64(current.SortOrder)}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := newDB(t)
			insertChannelType(t, db)
			_, err := db.Exec(t.Context(), `INSERT INTO storage_pools (id, priority, min_free_bytes, updated_at) VALUES ($1, 0, 0, $2)`, testPool, testNow())
			require.NoError(t, err)
			store := newStore()
			// 行をロックしておき、2 つの更新がどちらもロックを待ってから、ロックを外す。
			lock, err := db.Begin(t.Context())
			require.NoError(t, err)
			defer func() { _ = lock.Rollback(context.Background()) }()
			_, err = lock.Exec(t.Context(), `SELECT 1 FROM storage_pools, channel_types FOR UPDATE`)
			require.NoError(t, err)
			var wg sync.WaitGroup
			defer wg.Wait()
			for i := range 2 {
				wg.Go(func() { assert.NoError(t, tt.update(t, db, store, i)) })
			}
			require.Eventually(t, func() bool {
				var waiting int
				err := db.QueryRow(t.Context(),
					`SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting)

				return err == nil && waiting == 2
			}, 10*time.Second, 10*time.Millisecond, "both updates wait for the lock")
			require.NoError(t, lock.Commit(t.Context()))
			wg.Wait()

			assert.Equal(t, [2]any{tt.want[0][1], tt.want[1][1]}, tt.get(t, db))
			events := auditEvents(t, db)
			require.Len(t, events, 2)
			// どちらの監査ログも 1 つの項目だけを変え、2 つのログは違う項目を変えている。
			// 先に変えた方の監査ログでは、もう一方の項目はまだ変わっていない。後に変えた方では、もう一方の項目は変わった後の値になっている。
			changedFields := map[string]bool{}
			for k, event := range events {
				changedInEvent := 0
				for i, field := range tt.fields {
					got, ok := event.Summary[field].(map[string]any)
					require.True(t, ok, field)
					if got["from"] != got["to"] {
						changedInEvent++
						changedFields[field] = true
						assert.Equal(t, fromTo(tt.want[i][0], tt.want[i][1]), got, field)

						continue
					}
					wantValue := tt.want[i][0]
					if k == 1 {
						wantValue = tt.want[i][1]
					}
					assert.Equal(t, fromTo(wantValue, wantValue), got, field)
				}
				assert.Equal(t, 1, changedInEvent)
			}
			assert.Len(t, changedFields, 2)
		})
	}
}

// errAudit は、監査ログを記録できないことを表すテストのエラー。
var errAudit = errors.New("the audit log is unavailable")

// failingRecorder は、監査ログを記録しようとすると errAudit を返す。
type failingRecorder struct{}

var _ audit.Recorder = new(failingRecorder)

func (failingRecorder) Record(context.Context, sqlc.DBTX, *audit.Event) error {
	return errAudit
}

// TestUpdateRollsBackWhenAuditFails は、監査ログを記録できなければ、保存先プール、チャンネル種別、録画の失敗の累計の変更を戻すことを確認する (#2350)。
// 保存先プールの行がまだなければ、行も作らない。
func TestUpdateRollsBackWhenAuditFails(t *testing.T) {
	t.Parallel()

	db := newDB(t)
	insertChannelType(t, db)
	_, err := db.Exec(t.Context(), `UPDATE recording_failure_counts SET count = 3, last_failed_at = $1 WHERE reason = 'cancelled'`, testNow())
	require.NoError(t, err)
	store := settings.NewStore(clocktest.NewFake(testNow()), failingRecorder{})

	_, err = store.UpdateStoragePool(t.Context(), db, audit.System("test"), testPool, &settings.StoragePoolChanges{Priority: new(10), MinFreeBytes: nil})
	require.ErrorIs(t, err, errAudit)
	assert.Nil(t, storagePool(t, db))

	_, err = store.UpdateChannelType(t.Context(), db, audit.System("test"), testChannelType, &settings.ChannelTypeChanges{DisplayName: new("地上波"), SortOrder: new(20), Enabled: new(false)})
	require.ErrorIs(t, err, errAudit)
	current, err := sqlc.New(db).LockChannelType(t.Context(), testChannelType)
	require.NoError(t, err)
	assert.Equal(t, sqlc.ChannelType{Type: testChannelType, DisplayName: testChannelType, SortOrder: 10, Enabled: true}, current)

	require.ErrorIs(t, store.ResetRecordingFailureCounts(t.Context(), db, audit.System("test"), []string{reasonCancelled}), errAudit)
	var count int64
	require.NoError(t, db.QueryRow(t.Context(), `SELECT count FROM recording_failure_counts WHERE reason = 'cancelled'`).Scan(&count))
	assert.Equal(t, int64(3), count)
}

// TestResetRecordingFailureCounts は、指定した理由の累計を一度ずつ戻し、戻す前の値を監査ログに残し、ほかの理由の累計は保つことを確認する (#2350)。
func TestResetRecordingFailureCounts(t *testing.T) {
	t.Parallel()

	db := newDB(t)
	store := newStore()
	// マイグレーションが理由ごとの行を 0 件で作っている。
	_, err := db.Exec(t.Context(), `
UPDATE recording_failure_counts c SET count = v.count, last_failed_at = v.last_failed_at
FROM (VALUES ('cancelled', 3, timestamptz '2026-10-01T00:00:00Z'), ('storage_full', 2, '2026-10-02T00:00:00Z'), ('tuner_unavailable', 1, '2026-10-03T00:00:00Z'))
	AS v (reason, count, last_failed_at)
WHERE c.reason = v.reason`)
	require.NoError(t, err)

	require.ErrorIs(t, store.ResetRecordingFailureCounts(t.Context(), db, audit.System("test"), []string{}), settings.ErrInvalidSettings)
	require.NoError(t, store.ResetRecordingFailureCounts(t.Context(), db, audit.System("test"), []string{reasonCancelled, reasonStorageFull, reasonCancelled}))

	rows, err := db.Query(t.Context(), `SELECT reason, count, last_failed_at IS NULL, reset_at IS NOT NULL FROM recording_failure_counts
WHERE reason IN ('cancelled', 'storage_full', 'tuner_unavailable') ORDER BY reason`)
	require.NoError(t, err)
	defer rows.Close()
	type row struct {
		Reason  string
		Count   int64
		Cleared bool
		Reset   bool
	}
	got := []row{}
	for rows.Next() {
		var r row
		require.NoError(t, rows.Scan(&r.Reason, &r.Count, &r.Cleared, &r.Reset))
		got = append(got, r)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, []row{
		{Reason: reasonCancelled, Count: 0, Cleared: true, Reset: true},
		{Reason: reasonStorageFull, Count: 0, Cleared: true, Reset: true},
		{Reason: "tuner_unavailable", Count: 1, Cleared: false, Reset: false},
	}, got)

	recorded := auditEvents(t, db)
	require.Len(t, recorded, 2, "each reason is reset once")
	events := map[string]map[string]any{}
	for _, event := range recorded {
		assert.Equal(t, "recording_failure_count.reset", event.Action)
		events[event.TargetID] = event.Summary
	}
	assert.Equal(t, map[string]map[string]any{
		reasonCancelled:   {"count": float64(3), "lastFailedAt": "2026-10-01T00:00:00Z"},
		reasonStorageFull: {"count": float64(2), "lastFailedAt": "2026-10-02T00:00:00Z"},
	}, events)
}
