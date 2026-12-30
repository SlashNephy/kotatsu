package graph_test

import (
	"bufio"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
	"github.com/SlashNephy/kotatsu/internal/usecase/tunerstate"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

// subscribe は、subscription を SSE で購読し、届いた data を、届いた順に渡すチャンネルを返す。
func (f *fixture) subscribe(t *testing.T, query string) <-chan json.RawMessage {
	t.Helper()

	return f.subscribeWith(t, query, nil)
}

// subscribeWith は、subscribe と同じく購読し、変数 variables を渡す。
func (f *fixture) subscribeWith(t *testing.T, query string, variables map[string]any) <-chan json.RawMessage {
	t.Helper()

	body, err := json.Marshal(struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables,omitempty"`
	}{Query: query, Variables: variables})
	require.NoError(t, err)
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.server.URL+"/graphql", strings.NewReader(string(body)))
	require.NoError(t, err)
	r.Header.Set("Content-Type", contentTypeJSON)
	r.Header.Set("Accept", "text/event-stream")
	r.Header.Set("Cookie", auth.CookieName+"="+f.token)
	resp, err := httpclienttest.New(t).Do(r)
	require.NoError(t, err)
	// 本文は、テストが終わるときに閉じ、購読をやめる。
	t.Cleanup(func() { _ = resp.Body.Close() })
	require.Equal(t, http.StatusOK, resp.StatusCode)

	events := make(chan json.RawMessage, 100)
	go func() {
		defer close(events)
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			data, ok := strings.CutPrefix(scanner.Text(), "data: ")
			if !ok {
				continue
			}
			var payload struct {
				Data   json.RawMessage `json:"data"`
				Errors []any           `json:"errors"`
			}
			if json.Unmarshal([]byte(data), &payload) != nil {
				continue
			}
			if len(payload.Errors) > 0 {
				events <- json.RawMessage(data)

				continue
			}
			events <- payload.Data
		}
	}()

	return events
}

func next(t *testing.T, events <-chan json.RawMessage) json.RawMessage {
	t.Helper()

	select {
	case event, ok := <-events:
		require.True(t, ok, "the stream ended")

		return event
	case <-time.After(10 * time.Second):
		t.Fatal("no event arrived")

		return nil
	}
}

func (f *fixture) publish(t *testing.T, channel string) {
	t.Helper()

	require.NoError(t, pgx.BeginFunc(t.Context(), f.pool, func(tx pgx.Tx) error {
		_, err := notify.Publish(t.Context(), tx, f.clock, channel)

		return err
	}))
}

// TestDataChanged は、購読を始めたときに今のバージョンが届き、ほかの tenban で起きた変更も届くことを確認する (設計書 1.4、9.1)。
func TestDataChanged(t *testing.T) {
	t.Parallel()

	f := newFixtureWithChanges(t)
	events := f.as(t, "viewer", domain.RoleViewer).subscribe(t, `subscription { dataChanged { channel version } }`)
	initial := make([]string, 0, 10)
	for range 10 {
		initial = append(initial, string(next(t, events)))
	}
	assert.Equal(t, []string{
		`{"dataChanged":{"channel":"EPG","version":0}}`,
		`{"dataChanged":{"channel":"RULES","version":0}}`,
		`{"dataChanged":{"channel":"RESERVATIONS","version":0}}`,
		`{"dataChanged":{"channel":"ASSIGNMENTS","version":0}}`,
		`{"dataChanged":{"channel":"RESERVATION_CONFLICTS","version":0}}`,
		`{"dataChanged":{"channel":"TUNERS","version":0}}`,
		`{"dataChanged":{"channel":"RECORDINGS","version":0}}`,
		`{"dataChanged":{"channel":"ANIME_FOLLOWING","version":0}}`,
		`{"dataChanged":{"channel":"ANIME_WISHLIST","version":0}}`,
		`{"dataChanged":{"channel":"DRAMA_WATCHLIST","version":0}}`,
	}, initial)

	// 別の tenban の変更は、DB の変更の通知だけで届く。ここでは、この tenban を通さずに DB で通知する。
	f.publish(t, rule.NotifyChannel)
	assert.JSONEq(t, `{"dataChanged":{"channel":"RULES","version":1}}`, string(next(t, events)))
	f.publish(t, notify.RecordingsChannel)
	assert.JSONEq(t, `{"dataChanged":{"channel":"RECORDINGS","version":1}}`, string(next(t, events)))
	f.publish(t, tunerstate.NotifyChannel)
	f.publish(t, tunerstate.NotifyChannel)
	// 立て続けの変更は 1 つにまとまることがあるので、最後のバージョンが届くまで読む。
	for {
		var got struct {
			DataChanged struct {
				Channel string `json:"channel"`
				Version int    `json:"version"`
			} `json:"dataChanged"`
		}
		require.NoError(t, json.Unmarshal(next(t, events), &got))
		assert.Equal(t, "TUNERS", got.DataChanged.Channel)
		if got.DataChanged.Version == 2 {
			break
		}
	}
}

func TestDataChangedRequiresLogin(t *testing.T) {
	t.Parallel()

	f := newFixtureWithChanges(t)
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.server.URL+"/graphql",
		strings.NewReader(`{"query":"subscription { dataChanged { channel } }"}`))
	require.NoError(t, err)
	r.Header.Set("Content-Type", contentTypeJSON)
	r.Header.Set("Accept", "text/event-stream")
	resp, err := httpclienttest.New(t).Do(r)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

// TestDataChangedAdmin は、管理のデータの変更 (ADMIN) が、管理者にだけ届くことを確認する (#869)。
func TestDataChangedAdmin(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		role domain.Role
		want bool
	}{
		{name: "管理者", role: domain.RoleAdmin, want: true},
		{name: "視聴者ロール", role: domain.RoleViewer, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixtureWithChanges(t)
			events := f.as(t, "user", tt.role).subscribe(t, `subscription { dataChanged { channel version } }`)
			channels := []string{}
			for range len(dataChannelNames(tt.want)) {
				var got struct {
					DataChanged struct {
						Channel string `json:"channel"`
					} `json:"dataChanged"`
				}
				require.NoError(t, json.Unmarshal(next(t, events), &got))
				channels = append(channels, got.DataChanged.Channel)
			}
			assert.Equal(t, dataChannelNames(tt.want), channels)

			// 管理の変更と、ほかの変更を起こす。2 つの通知は 1 つにまとまることがあり、届く順は決まらないので、
			// 届く数で、管理の変更が届いたかを見分ける。管理者でなければ、ほかの変更だけが届く。
			f.publish(t, notify.AuditChannel)
			f.publish(t, rule.NotifyChannel)
			want := []string{`{"dataChanged":{"channel":"RULES","version":1}}`}
			if tt.want {
				want = append(want, `{"dataChanged":{"channel":"ADMIN","version":1}}`)
			}
			got := make([]string, 0, len(want))
			for range want {
				got = append(got, string(next(t, events)))
			}
			assert.ElementsMatch(t, want, got)
		})
	}
}

// dataChannelNames は、購読を始めたときに届くデータの種類の名前を、届く順に返す。admin なら ADMIN も含む。
func dataChannelNames(admin bool) []string {
	names := []string{"EPG", "RULES", "RESERVATIONS", "ASSIGNMENTS", "RESERVATION_CONFLICTS", "TUNERS", "RECORDINGS", "ANIME_FOLLOWING", "ANIME_WISHLIST", "DRAMA_WATCHLIST"}
	if admin {
		names = append(names, "ADMIN")
	}

	return names
}

// TestUnreadNotificationCount は、通知が増えたときと、ほかの端末で既読にしたときに、未読の数が届くことを確認する (設計書 6.2)。
func TestUnreadNotificationCount(t *testing.T) {
	t.Parallel()

	f := newFixtureWithChanges(t)
	f.notify(t, domain.NotificationKindRecordingStarted, nil)
	events := f.subscribe(t, `subscription { unreadNotificationCount }`)
	assert.JSONEq(t, `{"unreadNotificationCount":1}`, string(next(t, events)))

	// nekonote が配信した通知が届く。
	f.notify(t, domain.NotificationKindRecordingCompleted, nil)
	assert.JSONEq(t, `{"unreadNotificationCount":2}`, string(next(t, events)))

	// 別の端末 (同じユーザーの別のセッション) で既読にすると、数が減る。
	other := f.withNewSession(t)
	require.Empty(t, other.query(t, markAllRead, nil, nil))
	assert.JSONEq(t, `{"unreadNotificationCount":0}`, string(next(t, events)))
}

// TestUnreadNotificationCountIsPerUser は、ほかのユーザーの既読では、自分の未読の数を送らないことを確認する。
func TestUnreadNotificationCountIsPerUser(t *testing.T) {
	t.Parallel()

	f := newFixtureWithChanges(t)
	other := f.as(t, "viewer", domain.RoleViewer)
	f.notify(t, domain.NotificationKindRecordingStarted, nil)
	events := f.subscribe(t, `subscription { unreadNotificationCount }`)
	assert.JSONEq(t, `{"unreadNotificationCount":1}`, string(next(t, events)))

	// ほかのユーザーが既読にしても、自分の数は変わらないので、何も届かない。
	require.Empty(t, other.query(t, markAllRead, nil, nil))
	// 自分の数が変わると、それだけが届く。
	f.notify(t, domain.NotificationKindRecordingFailed, nil)
	assert.JSONEq(t, `{"unreadNotificationCount":2}`, string(next(t, events)))
}

// TestViewerSettingsChanged は、ある端末で設定を変えると、同じユーザーのほかの端末にだけ届くことを確認する (設計書 9.1)。
func TestViewerSettingsChanged(t *testing.T) {
	t.Parallel()

	f := newFixtureWithChanges(t)
	other := f.as(t, "viewer", domain.RoleViewer)
	mine := f.subscribe(t, `subscription { viewerSettingsChanged }`)
	theirs := other.subscribe(t, `subscription { viewerSettingsChanged }`)
	assert.JSONEq(t, `{"viewerSettingsChanged":0}`, string(next(t, mine)))
	assert.JSONEq(t, `{"viewerSettingsChanged":0}`, string(next(t, theirs)))

	tests := []struct {
		name   string
		change func(t *testing.T, device *fixture)
	}{
		{name: "通知の設定", change: func(t *testing.T, device *fixture) {
			t.Helper()

			input := map[string]any{keyKind: "STORAGE_LOW", keyInApp: false, keyWebPush: true}
			require.Empty(t, device.query(t, updatePreference, map[string]any{varInput: input}, nil))
		}},
		{name: "番組表ビュー", change: func(t *testing.T, device *fixture) {
			t.Helper()

			require.Empty(t, device.query(t, `mutation { createGuideView(input: {name: "地上波", hideEmptyServices: false}) { id } }`, nil, nil))
		}},
		{name: "セッションの失効", change: func(t *testing.T, device *fixture) {
			t.Helper()

			_, spare, err := device.sessions.Create(t.Context(), device.pool, device.userID, nil)
			require.NoError(t, err)
			require.Empty(t, device.query(t, `mutation($id: ID!) { revokeSession(id: $id) }`, map[string]any{varID: graph.GlobalID("Session", spare.ID.String())}, nil))
		}},
	}
	// 別の端末 (同じユーザーの別のセッション) で変える。
	device := f.withNewSession(t)
	for i, tt := range tests {
		tt.change(t, device)
		assert.JSONEq(t, `{"viewerSettingsChanged":`+strconv.Itoa(i+1)+`}`, string(next(t, mine)), tt.name)
	}
	// ほかのユーザーの端末には届かない。そのユーザーが自分で変えたときだけ届く。
	tests[0].change(t, other)
	assert.JSONEq(t, `{"viewerSettingsChanged":1}`, string(next(t, theirs)))
}

// TestViewerEvents は、データの変更、設定のバージョン、未読の通知の数が、1 つの購読にまとまって届くことを確認する (設計書 9.1)。
func TestViewerEvents(t *testing.T) {
	t.Parallel()

	f := newFixtureWithChanges(t)
	events := f.subscribe(t, `subscription { viewerEvents { viewerId dataChange { channel version } viewerSettingsVersion unreadNotificationCount } }`)
	// 始めに、すべての今の値が届く。3 つの購読から届くので、順は決まらない。
	initial := make([]string, 0, 13)
	for range 13 {
		initial = append(initial, string(next(t, events)))
	}
	event := func(dataChange, settings, unread string) string {
		return `{"viewerEvents":{"viewerId":null,"dataChange":` + dataChange + `,"viewerSettingsVersion":` + settings + `,"unreadNotificationCount":` + unread + `}}`
	}
	want := make([]string, 0, 13)
	// どのユーザーとして購読しているかは、始めに一度だけ届く。
	want = append(want, `{"viewerEvents":{"viewerId":"`+graph.GlobalID("User", f.userID.String())+`","dataChange":null,"viewerSettingsVersion":null,"unreadNotificationCount":null}}`)
	want = append(want, event("null", "0", "null"), event("null", "null", "0"))
	for _, channel := range []string{"EPG", "RULES", "RESERVATIONS", "ASSIGNMENTS", "RESERVATION_CONFLICTS", "TUNERS", "RECORDINGS", "ANIME_FOLLOWING", "ANIME_WISHLIST", "DRAMA_WATCHLIST"} {
		want = append(want, event(`{"channel":"`+channel+`","version":0}`, "null", "null"))
	}
	assert.ElementsMatch(t, want, initial)

	f.publish(t, rule.NotifyChannel)
	assert.JSONEq(t, event(`{"channel":"RULES","version":1}`, "null", "null"), string(next(t, events)))
	f.notify(t, domain.NotificationKindRecordingStarted, nil)
	assert.JSONEq(t, event("null", "null", "1"), string(next(t, events)))
	device := f.withNewSession(t)
	require.Empty(t, device.query(t, markAllRead, nil, nil))
	assert.JSONEq(t, event("null", "null", "0"), string(next(t, events)))
	input := map[string]any{keyKind: "STORAGE_LOW", keyInApp: false, keyWebPush: true}
	require.Empty(t, device.query(t, updatePreference, map[string]any{varInput: input}, nil))
	assert.JSONEq(t, event("null", "1", "null"), string(next(t, events)))
}

// fakeDrain は、テストで、tenban を止める前の通知を始める。
type fakeDrain struct {
	draining chan struct{}
}

func (d *fakeDrain) Draining() <-chan struct{} {
	return d.draining
}

var _ graph.Drain = new(fakeDrain)

// TestViewerEventsStreamsDraining は、tenban を止める前の通知を始めたら、viewerEvents で一度だけ届くことを確認する (#1085)。
func TestViewerEventsStreamsDraining(t *testing.T) {
	t.Parallel()

	drain := &fakeDrain{draining: make(chan struct{})}
	f := newFixtureWith(t, &graph.Options{Drain: drain}, true)
	events := f.subscribe(t, `subscription { viewerEvents { viewerSettingsVersion unreadNotificationCount streamsDraining } }`)
	// 始めに、すべての今の値が届く。
	for range 13 {
		next(t, events)
	}

	close(drain.draining)
	assert.JSONEq(t, `{"viewerEvents":{"viewerSettingsVersion":null,"unreadNotificationCount":null,"streamsDraining":true}}`, string(next(t, events)))
	// 一度だけ届き、その後は、ほかの通知が今までどおり届く。
	f.notify(t, domain.NotificationKindRecordingStarted, nil)
	assert.JSONEq(t, `{"viewerEvents":{"viewerSettingsVersion":null,"unreadNotificationCount":1,"streamsDraining":null}}`, string(next(t, events)))
}
