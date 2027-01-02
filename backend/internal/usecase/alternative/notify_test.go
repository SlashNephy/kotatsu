package alternative_test

import (
	"context"
	"log/slog"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/alternative"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
)

const (
	// failedState は、失敗した録画の状態。
	failedState = "failed"
	// keyName は、通知の payload の番組名の項目。
	keyName = "name"
	// keyReservationID と keyRecordingID は、通知の payload の予約と録画の ID の項目。
	keyReservationID = "reservationId"
	keyRecordingID   = "recordingId"
)

// failedAt は、今の番組表の番組 target の、now の前日の録画。
func failedAt(state string) *failedRecording {
	return &failedRecording{name: title, reserved: nil, state: state, eventID: new(int64(target)), described: false}
}

func enricherOptions(clk *clocktest.Fake) *alternative.EnricherOptions {
	return &alternative.EnricherOptions{
		Clock: clk,
		Defaults: func(context.Context, sqlc.DBTX) (*domain.RecordingSettings, error) {
			return domain.DefaultRecordingSettings(), nil
		},
		ShareByService: false,
		ConflictURL:    func(reservationID uuid.UUID) string { return "/conflicts/" + reservationID.String() },
		RecordingURL:   func(recordingID uuid.UUID) string { return "/recordings/" + recordingID.String() },
	}
}

// user は、ユーザーを足し、ID を返す。
func (f *fixture) user(t *testing.T, username string) uuid.UUID {
	t.Helper()

	userID := id.New()
	require.NoError(t, sqlc.New(f.pool).InsertUser(t.Context(), sqlc.InsertUserParams{
		ID: userID, Username: username, DisplayName: username, Role: "member", PasswordHash: nil, CreatedAt: now(),
	}))

	return userID
}

// emit は、通知するイベントを足す。audience が nil なら、全員に届ける。
func (f *fixture) emit(t *testing.T, kind domain.NotificationKind, payload map[string]any, audience *notification.Audience) {
	t.Helper()

	require.NoError(t, notification.EmitTo(t.Context(), f.pool, clocktest.NewFake(now()), kind, payload, audience))
}

// dispatch は、別の放送を書き添えて、イベントを配信する。
func (f *fixture) dispatch(t *testing.T) {
	t.Helper()

	clk := clocktest.NewFake(now())
	_, err := notification.NewDispatcher(f.pool, clk).
		WithEnricher(alternative.NewEnricher(enricherOptions(clk)), slog.New(slog.DiscardHandler)).DispatchOnce(t.Context())
	require.NoError(t, err)
}

// rebroadcast は、at に再放送を探し、通知した数を返す。
func (f *fixture) rebroadcast(t *testing.T, at time.Time) int {
	t.Helper()

	notified, err := alternative.NewRebroadcastNotifier(f.pool, enricherOptions(clocktest.NewFake(at))).NotifyOnce(t.Context())
	require.NoError(t, err)

	return notified
}

// inbox は、ユーザーに届いた通知の文と、押したときに開く画面のパスを、新しい順に返す。
func (f *fixture) inbox(t *testing.T, userID uuid.UUID) [][2]string {
	t.Helper()

	notifications, err := query.New(f.pool).ListNotifications(t.Context(), userID, &query.NotificationListQuery{
		UnreadOnly: false, Before: nil, Limit: 10, Kinds: nil,
	})
	require.NoError(t, err)
	got := make([][2]string, 0, len(notifications))
	for _, n := range notifications {
		got = append(got, [2]string{notification.Message(n.Kind, n.Payload, time.UTC), domain.NotificationURL(n.Payload)})
	}

	return got
}

// TestEnrichConflict は、競合の通知に、同じエピソードを録れる別の放送を書き添えることを確認する (設計書 6.2)。
func TestEnrichConflict(t *testing.T) {
	t.Parallel()

	const (
		message  = "チューナーが足りず、録画できない見込みの予約があります"
		recorded = "。同じエピソードを、11/18（水）03:00 放送局の放送で録画できます"
	)
	tests := []struct {
		name     string
		programs []*faketuner.Program
		// reserved は、予約のある番組の eventId から、予約が有効かどうかへの対応。
		reserved map[int]bool
		want     string
		linked   bool
	}{
		{name: "別の放送がある", programs: []*faketuner.Program{airing(gr2(), 501, 48*time.Hour, title)}, reserved: nil, want: message + recorded, linked: true},
		{name: "別の放送がない", programs: nil, reserved: nil, want: message, linked: false},
		{
			name: "予約済みの放送を、早い放送より先に書く", programs: []*faketuner.Program{airing(gr2(), 501, 24*time.Hour, title), airing(gr2(), 502, 48*time.Hour, title)},
			reserved: map[int]bool{502: true}, want: message + "。同じエピソードは、11/18（水）03:00 放送局の放送を予約済みです", linked: true,
		},
		{
			name: "無効にした予約の放送は書かない", programs: []*faketuner.Program{airing(gr2(), 501, 24*time.Hour, title)},
			reserved: map[int]bool{501: false}, want: message, linked: false,
		},
		{
			name:     "録れない見込みの放送は書かない",
			programs: []*faketuner.Program{airing(gr2(), 501, 24*time.Hour+15*time.Minute, title), airing(gr3(), 601, 24*time.Hour, "昼の番組"), airing(gr2(), 502, 48*time.Hour, title)},
			reserved: map[int]bool{601: true}, want: message + recorded, linked: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			programs := append([]*faketuner.Program{airing(gr1(), target, 2*time.Hour, title)}, tt.programs...)
			f := newFixture(t, programs...)
			f.exec(t, `UPDATE services SET name = '放送局'`)
			for eventID, enabled := range tt.reserved {
				s := gr2()
				if eventID == 601 {
					s = gr3()
				}
				f.reserve(t, s, eventID, enabled)
			}
			userID := f.user(t, "alice")
			reservationID := f.reserve(t, gr1(), target, true)
			f.emit(t, domain.NotificationKindReservationConflict, map[string]any{keyReservationID: reservationID.String()}, nil)
			f.dispatch(t)

			url := ""
			if tt.linked {
				url = "/conflicts/" + reservationID.String()
			}
			assert.Equal(t, [][2]string{{tt.want, url}}, f.inbox(t, userID))
		})
	}
}

// TestEnrichMissing は、予約か録画が消えていても、通知を今までどおり届けることを確認する。
func TestEnrichMissing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		kind    domain.NotificationKind
		payload map[string]any
		want    string
	}{
		{name: "消えた予約", kind: domain.NotificationKindReservationConflict, payload: map[string]any{keyReservationID: id.New().String()}, want: "チューナーが足りず、録画できない見込みの予約があります"},
		{name: "消えた録画", kind: domain.NotificationKindRecordingFailed, payload: map[string]any{keyRecordingID: id.New().String(), keyName: title}, want: "「" + title + "」の録画に失敗しました"},
		{name: "ID のない失敗", kind: domain.NotificationKindRecordingFailed, payload: map[string]any{keyName: title}, want: "「" + title + "」の録画に失敗しました"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, airing(gr2(), 501, 24*time.Hour, title))
			userID := f.user(t, "alice")
			f.emit(t, tt.kind, tt.payload, nil)
			f.dispatch(t)
			assert.Equal(t, [][2]string{{tt.want, ""}}, f.inbox(t, userID))
			assert.Zero(t, f.rebroadcast(t, now().Add(time.Hour)))
		})
	}
}

// failure は、ユーザー userID に届ける録画の失敗を通知し、録画の ID を返す。
func (f *fixture) failure(t *testing.T, userID uuid.UUID) uuid.UUID {
	t.Helper()

	recordingID := f.record(t, failedAt(failedState))
	f.emit(t, domain.NotificationKindRecordingFailed, map[string]any{keyRecordingID: recordingID.String(), keyName: title},
		&notification.Audience{UserIDs: []uuid.UUID{userID}, ByRule: false})

	return recordingID
}

// list は、番組 eventID を、番組表に載せるか、まだ載っていないことにする。終了時刻の決まっていない番組は探さないので、それで代える。
func (f *fixture) list(t *testing.T, eventID int, listed bool) {
	t.Helper()

	f.exec(t, `UPDATE programs SET end_undecided = NOT $2::boolean WHERE event_id = $1`, eventID, listed)
}

// TestRebroadcast は、失敗の通知の後から番組表に載った再放送を、失敗の通知と同じユーザーに 1 回だけ通知することを確認する (設計書 6.2)。
func TestRebroadcast(t *testing.T) {
	t.Parallel()

	f := newFixture(t, airing(gr2(), 501, 48*time.Hour, title), airing(gr2(), 502, 72*time.Hour, title))
	f.exec(t, `UPDATE services SET name = '放送局'`)
	alice, bob := f.user(t, "alice"), f.user(t, "bob")
	f.list(t, 501, false)
	f.list(t, 502, false)
	recordingID := f.failure(t, alice)
	url := "/recordings/" + recordingID.String()
	f.dispatch(t)
	require.Equal(t, [][2]string{{"「" + title + "」の録画に失敗しました", ""}}, f.inbox(t, alice))
	assert.Zero(t, f.rebroadcast(t, now().Add(time.Hour)), "再放送がまだ番組表にない")

	f.list(t, 501, true)
	assert.Equal(t, 1, f.rebroadcast(t, now().Add(2*time.Hour)))
	f.dispatch(t)
	assert.Equal(t, [][2]string{
		{"録画に失敗した「" + title + "」を、11/18（水）03:00 放送局の放送で録り直せます", url},
		{"「" + title + "」の録画に失敗しました。同じエピソードを、11/18（水）03:00 放送局の放送で録り直せます", url},
	}, f.inbox(t, alice))
	assert.Empty(t, f.inbox(t, bob))

	// ほかの再放送が後から増えても、同じ録画では繰り返さない。
	f.list(t, 502, true)
	assert.Zero(t, f.rebroadcast(t, now().Add(3*time.Hour)))
}

// TestRebroadcastSkipped は、再放送があっても、通知しない場合を確認する (設計書 6.2)。
func TestRebroadcastSkipped(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// prepare は、失敗を通知した後、再放送を探す前にすること。
		prepare func(t *testing.T, f *fixture, recordingID uuid.UUID)
		at      time.Time
		want    int
	}{
		{name: "対照", prepare: func(*testing.T, *fixture, uuid.UUID) {}, at: now().Add(time.Hour), want: 1},
		{name: "もう予約されている", prepare: func(t *testing.T, f *fixture, _ uuid.UUID) {
			t.Helper()
			f.reserve(t, gr2(), 501, true)
		}, at: now().Add(time.Hour), want: 0},
		{name: "録画を消した", prepare: func(t *testing.T, f *fixture, recordingID uuid.UUID) {
			t.Helper()
			f.exec(t, `DELETE FROM recordings WHERE id = $1`, recordingID)
		}, at: now().Add(time.Hour), want: 0},
		{name: "別の放送を探す前のバージョンが通知した失敗", prepare: func(t *testing.T, f *fixture, _ uuid.UUID) {
			t.Helper()
			f.exec(t, `UPDATE notification_events SET payload = payload - 'alternative'`)
		}, at: now().Add(time.Hour), want: 0},
		{name: "探し続ける長さを過ぎた", prepare: func(t *testing.T, f *fixture, _ uuid.UUID) {
			t.Helper()
			f.exec(t, `UPDATE programs SET start_at = start_at + interval '60 days', end_at = end_at + interval '60 days' WHERE event_id = 501`)
		}, at: now().Add(alternative.RebroadcastWindow + time.Second), want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, airing(gr2(), 501, 48*time.Hour, title))
			f.list(t, 501, false)
			recordingID := f.failure(t, f.user(t, "alice"))
			f.dispatch(t)
			f.list(t, 501, true)
			tt.prepare(t, f, recordingID)
			assert.Equal(t, tt.want, f.rebroadcast(t, tt.at))
		})
	}
}

// TestRebroadcastAlreadyAttached は、失敗の通知に別の放送を書き添えた録画では、再放送を改めて通知しないことを確認する。
func TestRebroadcastAlreadyAttached(t *testing.T) {
	t.Parallel()

	f := newFixture(t, airing(gr2(), 501, 48*time.Hour, title), airing(gr2(), 502, 72*time.Hour, title))
	f.failure(t, f.user(t, "alice"))
	f.dispatch(t)
	assert.Zero(t, f.rebroadcast(t, now().Add(time.Hour)))
}

// TestRebroadcastAfterError は、失敗を通知したときに別の放送を探せなくても、通知は届き、後から再放送を通知することを確認する。
func TestRebroadcastAfterError(t *testing.T) {
	t.Parallel()

	f := newFixture(t, airing(gr2(), 501, 48*time.Hour, title))
	userID := f.user(t, "alice")
	f.failure(t, userID)
	clk := clocktest.NewFake(now())
	opts := enricherOptions(clk)
	// クエリの失敗は、配信のトランザクションも失敗させうる。
	opts.Defaults = func(ctx context.Context, db sqlc.DBTX) (*domain.RecordingSettings, error) {
		_, err := db.Exec(ctx, `SELECT id FROM missing_table`)

		return nil, err
	}
	_, err := notification.NewDispatcher(f.pool, clk).WithEnricher(alternative.NewEnricher(opts), slog.New(slog.DiscardHandler)).DispatchOnce(t.Context())
	require.NoError(t, err)
	assert.Equal(t, [][2]string{{"「" + title + "」の録画に失敗しました", ""}}, f.inbox(t, userID))
	assert.Equal(t, 1, f.rebroadcast(t, now().Add(time.Hour)))
}

// TestRebroadcastByRule は、ルール予約の録画の再放送を、ルール予約の分を受け取らないユーザーには通知しないことを確認する。
func TestRebroadcastByRule(t *testing.T) {
	t.Parallel()

	f := newFixture(t, airing(gr2(), 501, 48*time.Hour, title))
	f.list(t, 501, false)
	alice, bob := f.user(t, "alice"), f.user(t, "bob")
	require.NoError(t, sqlc.New(f.pool).UpsertNotificationPreference(t.Context(), sqlc.UpsertNotificationPreferenceParams{
		UserID: bob, Kind: domain.NotificationKindRerecordingAvailable, InApp: true, WebPush: true, RuleReservations: false, Now: now(),
	}))
	f.emit(t, domain.NotificationKindRecordingFailed, map[string]any{keyRecordingID: f.record(t, failedAt(failedState)).String(), keyName: title},
		&notification.Audience{UserIDs: []uuid.UUID{alice, bob}, ByRule: true})
	f.dispatch(t)
	f.list(t, 501, true)
	require.Equal(t, 1, f.rebroadcast(t, now().Add(time.Hour)))
	f.dispatch(t)
	assert.Len(t, f.inbox(t, alice), 2)
	assert.Len(t, f.inbox(t, bob), 1)
}

// TestRebroadcastReserved は、もう予約されている再放送を、通知せずに失敗の通知に書き添え、その後は探さないことを確認する。
func TestRebroadcastReserved(t *testing.T) {
	t.Parallel()

	f := newFixture(t, airing(gr2(), 501, 48*time.Hour, title))
	f.exec(t, `UPDATE services SET name = '放送局'`)
	f.list(t, 501, false)
	userID := f.user(t, "alice")
	recordingID := f.failure(t, userID)
	f.dispatch(t)
	f.list(t, 501, true)
	reservationID := f.reserve(t, gr2(), 501, true)
	assert.Zero(t, f.rebroadcast(t, now().Add(time.Hour)))
	assert.Equal(t, [][2]string{
		{"「" + title + "」の録画に失敗しました。同じエピソードは、11/18（水）03:00 放送局の放送を予約済みです", "/recordings/" + recordingID.String()},
	}, f.inbox(t, userID))

	f.exec(t, `DELETE FROM reservations WHERE id = $1`, reservationID)
	assert.Zero(t, f.rebroadcast(t, now().Add(2*time.Hour)))
}

// TestEnrichTimeReservation は、番組の決まらない時刻予約の競合には、別の放送を書き添えないことを確認する。
func TestEnrichTimeReservation(t *testing.T) {
	t.Parallel()

	f := newFixture(t, airing(gr1(), target, 2*time.Hour, title), airing(gr2(), 501, 48*time.Hour, title))
	userID := f.user(t, "alice")
	reservationID := f.reserve(t, gr1(), target, true)
	f.exec(t, `UPDATE reservations SET kind = 'time', event_id = NULL WHERE id = $1`, reservationID)
	f.emit(t, domain.NotificationKindReservationConflict, map[string]any{keyReservationID: reservationID.String()}, nil)
	f.dispatch(t)
	assert.Equal(t, [][2]string{{"チューナーが足りず、録画できない見込みの予約があります", ""}}, f.inbox(t, userID))
}
