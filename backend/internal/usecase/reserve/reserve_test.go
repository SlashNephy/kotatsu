package reserve_test

import (
	"context"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
)

const (
	// grNetworkID と grServiceID は、faketuner.DefaultOptions の最初のサービス。
	grNetworkID = 0x7FE0
	grServiceID = 0x0400
	// futureEvent は、テストの時刻より後に放送される番組の eventId。
	futureEvent = 6
)

func testNow() time.Time {
	return time.Date(2026, 10, 10, 12, 10, 0, 0, time.UTC)
}

func serviceID() int64 {
	return faketuner.ServiceItemID(grNetworkID, grServiceID)
}

type fixture struct {
	pool         *pgxpool.Pool
	fake         *faketuner.Server
	reconciler   *epg.Reconciler
	reservations *reserve.Reservations
	user         *audit.Actor
	clock        *clocktest.Fake
}

// newFixture は、偽チューナーサーバーの EPG を同期した DB と、予約を作るユーザーを用意する。
func newFixture(t *testing.T) *fixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	fake := faketuner.New(faketuner.DefaultOptions(testNow(), nil))
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
	require.NoError(t, err)
	clk := clocktest.NewFake(testNow())
	reconciler := epg.NewReconciler(pool, client, clk, func(context.Context, pgx.Tx) error { return nil })
	_, err = reconciler.SyncAll(t.Context())
	require.NoError(t, err)

	user, err := auth.NewUsers(clk).Create(t.Context(), pool, &auth.NewUser{
		Username: "kotatsu", DisplayName: "こたつ", Role: domain.RoleMember, PasswordHash: nil,
	})
	require.NoError(t, err)

	return &fixture{
		pool:         pool,
		fake:         fake,
		reconciler:   reconciler,
		reservations: reserve.NewReservations(clk, audit.NewRecorder(clk)),
		user:         audit.User(user.ID),
		clock:        clk,
	}
}

func (f *fixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()

	var n int
	require.NoError(t, f.pool.QueryRow(t.Context(), query, args...).Scan(&n))

	return n
}

func programInput() *reserve.ProgramInput {
	return &reserve.ProgramInput{ServiceID: serviceID(), EventID: futureEvent, FollowEventRelay: true, Overrides: nil}
}

// TestCreateProgramKeepsOneReservationPerProgram は、同じ番組を同時に何度予約しても、予約は 1 件になることを確認する。
func TestCreateProgramKeepsOneReservationPerProgram(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	const attempts = 8
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		ids     = map[uuid.UUID]bool{}
		created int
		errs    = []error{}
	)
	for range attempts {
		wg.Go(func() {
			reservation, ok, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user, programInput())
			mu.Lock()
			defer mu.Unlock()
			// require は別の goroutine から呼べないので、エラーは集めて、待ち合わせた後に確認する。
			if err != nil {
				errs = append(errs, err)

				return
			}
			ids[reservation.ID] = true
			if ok {
				created++
			}
		})
	}
	wg.Wait()

	require.Empty(t, errs)
	assert.Equal(t, 1, created)
	assert.Len(t, ids, 1)
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM reservations"))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM audit_events WHERE action = 'reservation.create'"))
}

// TestCreateProgramOverExisting は、手動予約のある番組をもう一度予約したとき、人の操作で、予約が無効だった場合だけ、新しい設定で有効に戻すことを確認する。
func TestCreateProgramOverExisting(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		enabled        bool
		enableExisting bool
		wantEnabled    bool
		// wantUpdated は、渡した設定に書き直し、監査ログに残すかどうか。
		wantUpdated bool
	}{
		{name: "無効の予約を人が予約し直した", enabled: false, enableExisting: true, wantEnabled: true, wantUpdated: true},
		{name: "無効の予約のある番組を取り込んだ", enabled: false, enableExisting: false, wantEnabled: false, wantUpdated: false},
		{name: "有効な予約を人が予約し直した", enabled: true, enableExisting: true, wantEnabled: true, wantUpdated: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			first, _, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user, programInput())
			require.NoError(t, err)
			_, err = f.reservations.Update(t.Context(), f.pool, f.user, first.ID, &reserve.Update{
				Enabled: &tt.enabled, FollowEventRelay: nil, Overrides: nil, StartAt: nil, EndAt: nil, Name: nil,
			})
			require.NoError(t, err)
			const updates = "SELECT count(*) FROM audit_events WHERE action = 'reservation.update'"
			before := f.count(t, updates)

			in := programInput()
			in.EnableExisting = tt.enableExisting
			in.Overrides = &domain.RecordingOverrides{EndMarginSeconds: new(120)}
			got, created, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user, in)
			require.NoError(t, err)
			assert.False(t, created)
			assert.Equal(t, first.ID, got.ID)
			assert.Equal(t, tt.wantEnabled, got.Enabled)
			wantOverrides := new(domain.RecordingOverrides)
			if tt.wantUpdated {
				wantOverrides = in.Overrides
			}
			assert.Equal(t, wantOverrides, got.Overrides)
			assert.Equal(t, tt.wantUpdated, f.count(t, updates) > before)
		})
	}
}

// TestUpdateKeepsConcurrentChanges は、予約の設定を変える間に、別の操作が確定した時刻と無効を、古い値に戻さないことを確認する。
func TestUpdateKeepsConcurrentChanges(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservation, _, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user, programInput())
	require.NoError(t, err)

	// 別の操作が行を書き換えて確定する前に、設定の変更を始め、行のロックを待つところまで進めてから確定する。
	tx, err := f.pool.Begin(t.Context())
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	_, err = tx.Exec(t.Context(),
		"UPDATE reservations SET start_at = start_at + interval '30 minutes', end_at = end_at + interval '30 minutes', enabled = false WHERE id = $1",
		reservation.ID)
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() {
		_, err := f.reservations.Update(t.Context(), f.pool, f.user, reservation.ID, &reserve.Update{
			Enabled: nil, FollowEventRelay: nil, Overrides: &domain.RecordingOverrides{Priority: new(3)}, StartAt: nil, EndAt: nil, Name: nil,
		})
		done <- err
	}()
	require.Eventually(t, func() bool {
		return f.count(t, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'") > 0
	}, 10*time.Second, 10*time.Millisecond)
	require.NoError(t, tx.Commit(t.Context()))
	require.NoError(t, <-done)

	got, err := query.New(f.pool).GetReservation(t.Context(), reservation.ID)
	require.NoError(t, err)
	assert.Equal(t, reservation.StartAt.Add(30*time.Minute), got.StartAt)
	assert.False(t, got.Enabled)
	assert.Equal(t, &domain.RecordingOverrides{Priority: new(3)}, got.Overrides)
}

// TestProgramReservationKeepsCopyAfterEPGRemoval は、番組が EPG から消えても、予約の番組情報を取得できることを確認する。
func TestProgramReservationKeepsCopyAfterEPGRemoval(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	created, _, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user, programInput())
	require.NoError(t, err)

	require.NoError(t, f.fake.ForgetProgram(faketuner.ProgramID(grNetworkID, grServiceID, futureEvent)))
	_, err = f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	require.Zero(t, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = $2", serviceID(), futureEvent))

	got, err := query.New(f.pool).GetReservation(t.Context(), created.ID)
	require.NoError(t, err)
	assert.Equal(t, "こたつテスト1 テスト番組 6", got.Name)
	assert.Equal(t, "偽のチューナーサーバーが合成した番組です。", got.Description)
	assert.Equal(t, time.Date(2026, 10, 10, 13, 30, 0, 0, time.UTC), got.StartAt)
	assert.Equal(t, time.Date(2026, 10, 10, 14, 0, 0, 0, time.UTC), got.EndAt)
}

func TestCreateProgramRejectsUnknownProgram(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	in := programInput()
	in.EventID = 9999
	_, _, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user, in)
	require.ErrorIs(t, err, reserve.ErrProgramNotFound)
}

// TestOverridesApplyOnDefaults は、録画設定を、全体の既定値の上に予約ごとに上書きできることを確認する。
func TestOverridesApplyOnDefaults(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	in := programInput()
	in.Overrides = &domain.RecordingOverrides{
		PoolID:             new("archive"),
		FileNameTemplate:   new(`{{.Name}}`),
		StartMarginSeconds: new(60),
		EndMarginSeconds:   nil,
		Priority:           new(3),
		JoinSegments:       new(false),
	}
	created, _, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user, in)
	require.NoError(t, err)

	got, err := query.New(f.pool).GetReservation(t.Context(), created.ID)
	require.NoError(t, err)
	assert.Equal(t, &domain.RecordingSettings{
		PoolID:             "archive",
		FileNameTemplate:   `{{.Name}}`,
		StartMarginSeconds: 60,
		// 上書きしなかった項目は、全体の既定値のまま。
		EndMarginSeconds:   domain.DefaultMarginSeconds,
		Priority:           3,
		JoinSegments:       false,
		TranscodeFrameRate: domain.DefaultTranscodeFrameRate,
	}, got.Settings(domain.DefaultRecordingSettings()))
}

func TestInvalidOverridesAreRejected(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		overrides *domain.RecordingOverrides
		wantErr   string
	}{
		{name: "unknown field in the file name template", overrides: &domain.RecordingOverrides{FileNameTemplate: new(`{{.Title}}`)}, wantErr: "invalid file name template"},
		{name: "broken file name template", overrides: &domain.RecordingOverrides{FileNameTemplate: new(`{{.Name`)}, wantErr: "invalid file name template"},
		{name: "invalid pool ID", overrides: &domain.RecordingOverrides{PoolID: new("../main")}, wantErr: `poolId "../main"`},
		{name: "negative margin", overrides: &domain.RecordingOverrides{EndMarginSeconds: new(-1)}, wantErr: "endMarginSeconds must be between 0 and 3600"},
		{name: "priority out of range", overrides: &domain.RecordingOverrides{Priority: new(11)}, wantErr: "priority must be between -10 and 10"},
		{name: "unknown transcode frame rate", overrides: &domain.RecordingOverrides{TranscodeFrameRate: new("24")}, wantErr: "transcodeFrameRate must be one of"},
		{name: "unknown CM detector", overrides: &domain.RecordingOverrides{CMDetector: new("join_logo_scp")}, wantErr: "cmDetector must be one of"},
		{name: "empty CM detector", overrides: &domain.RecordingOverrides{CMDetector: new("")}, wantErr: "cmDetector must be one of"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := reserve.ValidateOverrides(tt.overrides)
			require.ErrorIs(t, err, reserve.ErrInvalidSettings)
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestCreateTimeValidatesSchedule(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	start := testNow().Add(time.Hour)
	tests := []struct {
		name    string
		in      *reserve.TimeInput
		wantErr error
	}{
		{name: "valid", in: &reserve.TimeInput{ServiceID: serviceID(), StartAt: start, EndAt: start.Add(time.Hour), Name: "朝の番組", Overrides: nil}},
		{name: "end before start", in: &reserve.TimeInput{ServiceID: serviceID(), StartAt: start, EndAt: start, Name: "", Overrides: nil}, wantErr: domain.ErrInvalidReservation},
		{name: "longer than a day", in: &reserve.TimeInput{ServiceID: serviceID(), StartAt: start, EndAt: start.Add(25 * time.Hour), Name: "", Overrides: nil}, wantErr: domain.ErrInvalidReservation},
		{name: "invalid overrides", in: &reserve.TimeInput{ServiceID: serviceID(), StartAt: start, EndAt: start.Add(time.Hour), Name: "", Overrides: &domain.RecordingOverrides{Priority: new(100)}}, wantErr: reserve.ErrInvalidSettings},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			reservation, err := f.reservations.CreateTime(t.Context(), f.pool, f.user, tt.in)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, domain.ReservationKindTime, reservation.Kind)
			assert.Nil(t, reservation.EventID)
			assert.Equal(t, tt.in.Name, reservation.Name)
		})
	}
}

// TestChangesAreAudited は、予約の作成、変更、削除が、操作者とともに監査ログに残ることを確認する。
func TestChangesAreAudited(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservation, _, err := f.reservations.CreateProgram(t.Context(), f.pool, f.user, programInput())
	require.NoError(t, err)

	updated, err := f.reservations.Update(t.Context(), f.pool, f.user, reservation.ID, &reserve.Update{
		Enabled: new(false), FollowEventRelay: nil, Overrides: &domain.RecordingOverrides{Priority: new(5)},
		StartAt: nil, EndAt: nil, Name: nil,
	})
	require.NoError(t, err)
	assert.False(t, updated.Enabled)
	assert.Equal(t, new(5), updated.Overrides.Priority)
	assert.Equal(t, &f.user.UserID, updated.UpdatedBy)

	// 番組予約の時刻は EPG に従うので、変えられない。
	_, err = f.reservations.Update(t.Context(), f.pool, f.user, reservation.ID, &reserve.Update{Name: new("別の名前")})
	require.ErrorIs(t, err, domain.ErrInvalidReservation)

	require.NoError(t, f.reservations.Delete(t.Context(), f.pool, f.user, reservation.ID))
	_, err = query.New(f.pool).GetReservation(t.Context(), reservation.ID)
	require.ErrorIs(t, err, domain.ErrReservationNotFound)
	// 消した予約は、変えることも消すこともできず、監査ログも増えない。
	require.ErrorIs(t, f.reservations.Delete(t.Context(), f.pool, f.user, reservation.ID), domain.ErrReservationNotFound)
	_, err = f.reservations.Update(t.Context(), f.pool, f.user, reservation.ID, &reserve.Update{Enabled: new(true)})
	require.ErrorIs(t, err, domain.ErrReservationNotFound)
	_, err = f.reservations.Update(t.Context(), f.pool, f.user, reservation.ID, nil)
	require.ErrorIs(t, err, domain.ErrInvalidReservation)

	for _, action := range []string{"reservation.create", "reservation.update", "reservation.delete"} {
		assert.Equal(t, 1, f.count(t,
			"SELECT count(*) FROM audit_events WHERE action = $1 AND target_type = 'reservation' AND target_id = $2 AND actor_user_id = $3",
			action, reservation.ID.String(), f.user.UserID), action)
	}
	assert.Equal(t, 1, f.count(t,
		"SELECT count(*) FROM audit_events WHERE action = 'reservation.update' AND summary -> 'changed' = '[\"enabled\", \"settings\"]'::jsonb"))
}

// TestSystemActorLeavesCreatorEmpty は、neko のようなシステムが作った予約では、作成者を空にすることを確認する。
func TestSystemActorLeavesCreatorEmpty(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservation, _, err := f.reservations.CreateProgram(t.Context(), f.pool, audit.System("neko"), programInput())
	require.NoError(t, err)
	assert.Nil(t, reservation.CreatedBy)
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM audit_events WHERE actor_type = 'system' AND actor_role = 'neko'"))
}
