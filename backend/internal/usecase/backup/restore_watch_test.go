package backup_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"
	"uuid"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/backup"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
	"github.com/SlashNephy/kotatsu/internal/usecase/watch"
)

const (
	watchNetworkID = 0x7FE0
	watchServiceID = 0x0400
	// lastEventID は、モックのチューナーサーバーが返す最後の番組の eventId。
	lastEventID = 14
)

// watchDB は、番組表の同期、視聴予約の通知、ルールの照合を動かせる DB。
// モックのチューナーサーバーの番組は 02:00 から 30 分ごとで、今は 03:00。eventId 10 は 06:30、11 は 07:00、12 は 07:30 に始まる。
type watchDB struct {
	pool  *pgxpool.Pool
	fake  *faketuner.Server
	clock *clocktest.Fake
	user  uuid.UUID
	// ruleID は、eventId 11 と 12 の番組に一致する視聴ルール。
	ruleID uuid.UUID
}

func newWatchDB(t *testing.T, pool *pgxpool.Pool) *watchDB {
	t.Helper()

	return &watchDB{
		pool: pool, fake: faketuner.New(faketuner.DefaultOptions(testNow(), nil)), clock: clocktest.NewFake(testNow()), user: uuid.Nil(), ruleID: uuid.Nil(),
	}
}

// newWatchSource は、視聴予約のある DB を作る。10 は手で付け、12 は視聴ルールが付け、11 は視聴ルールが付けたものを手で外してある。
func newWatchSource(t *testing.T) *watchDB {
	t.Helper()

	d := newWatchDB(t, newDB(t))
	d.sync(t)
	user, err := auth.NewUsers(d.clock).Create(t.Context(), d.pool, &auth.NewUser{Username: "alice", DisplayName: "alice", Role: domain.RoleViewer, PasswordHash: nil})
	require.NoError(t, err)
	d.user = user.ID
	created, err := watch.CreateRule(t.Context(), d.pool, d.clock, d.user, &watch.RuleInput{Name: "11 と 12", Enabled: true, Conditions: &match.Conditions{
		Keywords:   []*match.Keyword{{Text: `テスト番組 1[12]$`, Regexp: true, CaseSensitive: false, Fields: []match.Field{match.FieldName}}},
		ServiceIDs: []int64{watchService()},
	}})
	require.NoError(t, err)
	d.ruleID = created.ID
	require.NoError(t, watch.Reserve(t.Context(), d.pool, d.clock, d.user, domain.ProgramKey{ServiceID: watchService(), EventID: 10}))
	d.runJobs(t)
	require.NoError(t, watch.Cancel(t.Context(), d.pool, d.clock, d.user, domain.ProgramKey{ServiceID: watchService(), EventID: 11}))
	d.runJobs(t)
	require.Equal(t, []int64{10, 12}, d.reserved(t))
	require.Equal(t, []int64{11}, d.dismissed(t))

	return d
}

func watchService() int64 {
	return faketuner.ServiceItemID(watchNetworkID, watchServiceID)
}

func watchProgramID(eventID int) int64 {
	return faketuner.ProgramID(watchNetworkID, watchServiceID, eventID)
}

// startOf は、モックのチューナーサーバーの番組 eventID の開始を返す。
func startOf(eventID int) time.Time {
	return time.Date(2026, 11, 17, 2, 0, 0, 0, time.UTC).Add(time.Duration(eventID-1) * 30 * time.Minute)
}

// backupAndRestore は、d のバックアップを空の DB に戻す。戻した DB は、番組表をまだ再取得していない。
func (d *watchDB) backupAndRestore(t *testing.T) *watchDB {
	t.Helper()

	identity := newIdentity(t)
	var buf bytes.Buffer
	_, err := backup.Write(t.Context(), writeOptions(d.pool, kago.New(nil, nil)), &buf, []age.Recipient{identity.Recipient()})
	require.NoError(t, err)
	target := newEmptyDB(t)
	_, err = backup.Restore(t.Context(), restoreOptions(target, kago.New(nil, nil)), bytes.NewReader(buf.Bytes()), []age.Identity{identity})
	require.NoError(t, err)
	restored := newWatchDB(t, target)
	restored.user, restored.ruleID = d.user, d.ruleID

	return restored
}

// sync は、番組表の全量を照合する。
func (d *watchDB) sync(t *testing.T) {
	t.Helper()

	_, err := d.reconciler(t).SyncAll(t.Context())
	require.NoError(t, err)
}

// syncService は、番組の変更のイベントを受けたときと同じく、サービスの番組だけを照合する。
func (d *watchDB) syncService(t *testing.T) {
	t.Helper()

	_, err := d.reconciler(t).SyncServices(t.Context(), []int64{watchService()})
	require.NoError(t, err)
}

func (d *watchDB) reconciler(t *testing.T) *epg.Reconciler {
	t.Helper()

	server := httptest.NewServer(d.fake)
	t.Cleanup(server.Close)
	client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
	require.NoError(t, err)

	return epg.NewReconciler(d.pool, client, d.clock, noGuard)
}

func noGuard(context.Context, pgx.Tx) error { return nil }

// runJobs は、視聴予約の通知のジョブと、ルールの照合を 1 回ずつ動かし、通知した数を返す。
func (d *watchDB) runJobs(t *testing.T) int {
	t.Helper()

	notified, _, err := watch.NewNotifier(d.pool, d.clock, func(id int64) string { return fmt.Sprintf("/play/live/%d", id) }).Notify(t.Context())
	require.NoError(t, err)
	reservations := reserve.NewReservations(d.clock, audit.NewRecorder(d.clock))
	_, err = rule.NewEngine(d.pool, d.clock, time.UTC, noGuard, reservations).Run(t.Context())
	require.NoError(t, err)

	return notified
}

func (d *watchDB) advanceTo(now time.Time) {
	d.clock.Advance(now.Sub(d.clock.Now()))
}

// reserved は、視聴予約の行のある番組の eventId を返す。
func (d *watchDB) reserved(t *testing.T) []int64 {
	t.Helper()

	return d.eventIDs(t, "watch_reservations")
}

// dismissed は、手で外したか、通知した記録のある番組の eventId を返す。
func (d *watchDB) dismissed(t *testing.T) []int64 {
	t.Helper()

	return d.eventIDs(t, "watch_rule_dismissals")
}

func (d *watchDB) eventIDs(t *testing.T, table string) []int64 {
	t.Helper()

	rows, err := d.pool.Query(t.Context(), "SELECT event_id FROM "+table+" WHERE user_id = $1 ORDER BY event_id", d.user)
	require.NoError(t, err)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	require.NoError(t, err)

	return ids
}

// forget は、チューナーサーバーが番組 eventIDs をまだ返さないことにする。
func (d *watchDB) forget(t *testing.T, eventIDs ...int) {
	t.Helper()

	for _, eventID := range eventIDs {
		require.NoError(t, d.fake.ForgetProgram(watchProgramID(eventID)))
	}
}

// add は、番組 eventID を、開始が start、長さが duration のものとして、チューナーサーバーに足す。
func (d *watchDB) add(eventID int, start time.Time, duration time.Duration) {
	d.fake.AddProgram(&faketuner.Program{
		ID: watchProgramID(eventID), EventID: eventID, ServiceID: watchServiceID, NetworkID: watchNetworkID,
		StartAt: start.UnixMilli(), Duration: duration.Milliseconds(), IsFree: true, Name: fmt.Sprintf("こたつテスト1 テスト番組 %d", eventID),
	})
}

// TestRestoreKeepsWatchReservations は、バックアップから戻した後、番組表を再取得するまでの間にジョブが動いても、視聴予約と、
// 手で外した記録が残り、再取得した番組表で番組が消えたと分かれば片付けることを確認する (設計書 4.8、11.4)。
func TestRestoreKeepsWatchReservations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// upstream は、戻した後にチューナーサーバーが返す番組を変える。
		upstream      func(t *testing.T, d *watchDB)
		wantReserved  []int64
		wantDismissed []int64
	}{
		{
			name:         "同じ番組表を再取得した",
			upstream:     func(*testing.T, *watchDB) {},
			wantReserved: []int64{10, 12}, wantDismissed: []int64{11},
		},
		{
			name: "先の時間の番組をまだ返さない",
			upstream: func(t *testing.T, d *watchDB) {
				t.Helper()
				d.forget(t, 8, 9, 10, 11, 12, 13, lastEventID)
			},
			wantReserved: []int64{10, 12}, wantDismissed: []int64{11},
		},
		{
			name: "後の番組だけを先に返す",
			upstream: func(t *testing.T, d *watchDB) {
				t.Helper()
				d.forget(t, 9, 10, 11, 12)
			},
			wantReserved: []int64{10, 12}, wantDismissed: []int64{11},
		},
		{
			name: "放送中の、終了時刻が未定の番組だけを返す",
			upstream: func(t *testing.T, d *watchDB) {
				t.Helper()
				d.fake.ForgetPrograms(watchNetworkID, watchServiceID)
				d.add(100, testNow(), time.Millisecond)
			},
			wantReserved: []int64{10, 12}, wantDismissed: []int64{11},
		},
		{
			name: "番組の時刻が変わっていた",
			upstream: func(t *testing.T, d *watchDB) {
				t.Helper()
				d.forget(t, 13, lastEventID)
				require.NoError(t, d.fake.RescheduleProgram(watchProgramID(10), startOf(13), 30*time.Minute))
				d.add(100, startOf(10), 30*time.Minute)
			},
			wantReserved: []int64{10, 12}, wantDismissed: []int64{11},
		},
		{
			name: "別の番組に差し替わっていた",
			upstream: func(t *testing.T, d *watchDB) {
				t.Helper()
				d.forget(t, 10, 11)
				d.add(100, startOf(10), time.Hour)
			},
			wantReserved: []int64{12}, wantDismissed: []int64{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			d := newWatchSource(t).backupAndRestore(t)
			assert.Zero(t, d.runJobs(t))
			require.Equal(t, []int64{10, 12}, d.reserved(t), "before the EPG is fetched again")
			require.Equal(t, []int64{11}, d.dismissed(t), "before the EPG is fetched again")

			tt.upstream(t, d)
			d.sync(t)
			assert.Zero(t, d.runJobs(t))
			assert.Equal(t, tt.wantReserved, d.reserved(t))
			assert.Equal(t, tt.wantDismissed, d.dismissed(t))
		})
	}
}

// TestRestoreWatchReservationsAfterFetch は、戻した後に番組表を再取得し終えたら、通知と片付けがふつうの運用と同じに動くことを確認する。
func TestRestoreWatchReservationsAfterFetch(t *testing.T) {
	t.Parallel()

	d := newWatchSource(t).backupAndRestore(t)
	// 途中まで返した番組表を照合してから、残りをイベントで受け取る。
	d.forget(t, 10, 11, 12, 13, lastEventID)
	d.sync(t)
	d.runJobs(t)
	for eventID := 10; eventID <= lastEventID; eventID++ {
		d.add(eventID, startOf(eventID), 30*time.Minute)
	}
	d.syncService(t)
	assert.Zero(t, d.runJobs(t))
	require.Equal(t, []int64{10, 12}, d.reserved(t))
	require.Equal(t, []int64{11}, d.dismissed(t), "the watch rule must not reserve the dismissed program again")

	// 時刻が変わらない 10 は、既定の 5 分前に通知する。
	d.advanceTo(startOf(10).Add(-5 * time.Minute))
	assert.Equal(t, 1, d.runJobs(t))
	assert.Equal(t, []int64{12}, d.reserved(t))

	// 再取得した後に番組表から消えた番組は、空いた時間に別の番組が入らなくても、次のジョブで片付ける。
	d.forget(t, 11, 12, 13, lastEventID)
	d.syncService(t)
	assert.Zero(t, d.runJobs(t))
	assert.Empty(t, d.reserved(t))
	assert.Equal(t, []int64{10}, d.dismissed(t), "only the notified program, which is still in the EPG, remains")
}

// TestRestoreWatchReservationsWithoutFetch は、戻した後に番組表を再取得できないままでも、番組のない視聴予約を通知せず、
// 視聴予約の一覧にも出さず、放送の時刻を過ぎたら、視聴予約と手で外した記録を片付けることを確認する。
func TestRestoreWatchReservationsWithoutFetch(t *testing.T) {
	t.Parallel()

	source := newWatchSource(t)
	// 12 は、終了時刻が未定になっていた。放送の時刻を過ぎても、アーカイブへ移す時刻までは放送が終わっていないとみなす。
	_, err := source.pool.Exec(t.Context(), "UPDATE programs SET end_undecided = true, end_at = start_at WHERE service_id = $1 AND event_id = 12", watchService())
	require.NoError(t, err)
	d := source.backupAndRestore(t)

	tests := []struct {
		now           time.Time
		wantReserved  []int64
		wantDismissed []int64
	}{
		{now: startOf(10).Add(-time.Minute), wantReserved: []int64{10, 12}, wantDismissed: []int64{11}},
		{now: startOf(11).Add(-time.Second), wantReserved: []int64{10, 12}, wantDismissed: []int64{11}},
		{now: startOf(11), wantReserved: []int64{12}, wantDismissed: []int64{11}},
		{now: startOf(12), wantReserved: []int64{12}, wantDismissed: []int64{}},
		{now: startOf(12).Add(epg.DefaultArchiveGrace - time.Second), wantReserved: []int64{12}, wantDismissed: []int64{}},
		{now: startOf(12).Add(epg.DefaultArchiveGrace), wantReserved: []int64{}, wantDismissed: []int64{}},
	}
	for _, tt := range tests {
		d.advanceTo(tt.now)
		assert.Zero(t, d.runJobs(t), tt.now)
		assert.Equal(t, tt.wantReserved, d.reserved(t), tt.now)
		assert.Equal(t, tt.wantDismissed, d.dismissed(t), tt.now)
		listed, err := query.New(d.pool).ListWatchReservations(t.Context(), d.user)
		require.NoError(t, err, tt.now)
		assert.Empty(t, listed, tt.now)
	}
}

// TestRestoreTwiceKeepsWatchReservations は、戻した後、番組表を再取得する前に作ったバックアップからも、視聴予約と手で外した記録が戻ることを確認する。
func TestRestoreTwiceKeepsWatchReservations(t *testing.T) {
	t.Parallel()

	d := newWatchSource(t).backupAndRestore(t).backupAndRestore(t)
	d.runJobs(t)
	assert.Equal(t, []int64{10, 12}, d.reserved(t))
	assert.Equal(t, []int64{11}, d.dismissed(t))
}

// TestRestoreDeleteWatchRule は、戻した後、番組表を再取得する前に視聴ルールを消しても、そのルールが付けた視聴予約が、
// 手で付けたものとして残らないことを確認する (#1268)。
func TestRestoreDeleteWatchRule(t *testing.T) {
	t.Parallel()

	d := newWatchSource(t).backupAndRestore(t)
	d.runJobs(t)
	require.NoError(t, watch.DeleteRule(t.Context(), d.pool, d.clock, d.user, d.ruleID))
	assert.Equal(t, []int64{10}, d.reserved(t))
}
