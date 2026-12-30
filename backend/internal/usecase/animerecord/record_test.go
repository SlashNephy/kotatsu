package animerecord_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/lib/netactivity"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
	"github.com/SlashNephy/kotatsu/internal/usecase/animerecord"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/dramalibrary"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

const (
	grNetworkID = 0x7FE0
	grServiceID = 0x0400
	// testTID は、番組に結びつける作品のしょぼいカレンダーの TID。
	testTID = 6776
	// annictWorkID と aniListID は、testTID に対応する作品の ID。
	annictWorkID = 10
	aniListID    = 600
	origin       = "http://kotatsu.test"
	// testCode は、モックの記録先が受け付ける認可コード。
	testCode = "code"
	// annictThirdPending は、Annict に第 3 話を送る前の記録。
	annictThirdPending = "annict:3:pending"
	// annictFourthPending は、Annict に第 4 話を送る前の記録。
	annictFourthPending = "annict:4:pending"
	// annictThirdRecorded と annictFourthRecorded は、Annict に第 3 話と第 4 話を送れた記録。
	annictThirdRecorded  = "annict:3:recorded"
	annictFourthRecorded = "annict:4:recorded"
	// annictThirdFailed と annictFourthFailed は、Annict に第 3 話と第 4 話を記録できなかった記録。
	annictThirdFailed  = "annict:3:failed"
	annictFourthFailed = "annict:4:failed"
)

// testNow は、偽チューナーの EPG を取り込む時刻。番組は 11:00 から 30 分ごとで、12:00 から 12:30 の番組にエピソードを結びつける。
func testNow() time.Time {
	return time.Date(2026, 10, 10, 12, 10, 0, 0, time.UTC)
}

func at(hour, minute int) time.Time {
	return time.Date(2026, 10, 10, hour, minute, 0, 0, time.UTC)
}

func serviceID() int64 {
	return faketuner.ServiceItemID(grNetworkID, grServiceID)
}

// fakeInserter は、入れたジョブを保存する。
type fakeInserter struct {
	mu   sync.Mutex
	jobs []animerecord.RecordArgs
	// wishlists は、入れた、見たいリストを取り込むジョブ (#928)。
	wishlists []animerecord.WishlistArgs
	// followings は、入れた、視聴状況を取得するジョブ (#1372)。
	followings []animerecord.FollowingArgs
	// scheduled は、入れた記録のジョブを始める日時。すぐに始めるジョブはゼロ。
	scheduled []time.Time
	// duplicate は、同じ引数のジョブが既にあるとして、記録のジョブを入れなかったことにするかどうか。
	duplicate bool
	// unique は、River と同じく、同じ引数の記録のジョブが残っている間は入れないかどうか。active は、残っているジョブの ID。
	unique bool
	active map[animerecord.RecordArgs]int64
	nextID int64
	// deleted は、消したジョブの ID。
	deleted []int64
	// libraries は、入れた、ライブラリのファイルの放送を照合するジョブ (#2930)。
	libraries []*anime.LibraryBroadcast
}

var _ animerecord.JobDeleter = new(fakeInserter)

// JobDelete は、River の JobDelete と同じく、ジョブを消す。
func (f *fakeInserter) JobDelete(_ context.Context, id int64) (*rivertype.JobRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for args, active := range f.active {
		if active == id {
			delete(f.active, args)
		}
	}
	f.deleted = append(f.deleted, id)

	return &rivertype.JobRow{ID: id}, nil
}

func (f *fakeInserter) InsertManyTx(_ context.Context, _ pgx.Tx, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	results := make([]*rivertype.JobInsertResult, 0, len(params))
	for _, param := range params {
		results = append(results, &rivertype.JobInsertResult{Job: nil, UniqueSkippedAsDuplicate: false})
		switch args := param.Args.(type) {
		case animerecord.RecordArgs:
			if _, ok := f.active[args]; f.duplicate || (f.unique && ok) {
				results[len(results)-1].UniqueSkippedAsDuplicate = true

				continue
			}
			f.nextID++
			results[len(results)-1].Job = &rivertype.JobRow{ID: f.nextID}
			if f.unique {
				if f.active == nil {
					f.active = map[animerecord.RecordArgs]int64{}
				}
				f.active[args] = f.nextID
			}
			f.jobs = append(f.jobs, args)
			var scheduledAt time.Time
			if param.InsertOpts != nil {
				scheduledAt = param.InsertOpts.ScheduledAt
			}
			f.scheduled = append(f.scheduled, scheduledAt)
		case animerecord.WishlistArgs:
			f.wishlists = append(f.wishlists, args)
		case animerecord.FollowingArgs:
			f.followings = append(f.followings, args)
		case anime.MatchArgs:
			f.libraries = append(f.libraries, args.Library)
		default:
			return nil, errors.New("unexpected job")
		}
	}

	return results, nil
}

func (f *fakeInserter) taken() []animerecord.RecordArgs {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]animerecord.RecordArgs{}, f.jobs...)
}

type recordFixture struct {
	pool     *pgxpool.Pool
	clock    *clocktest.Fake
	service  *animerecord.Service
	annict   *fakeService
	anilist  *fakeService
	inserter *fakeInserter
	client   *auth.ClientInfo
	// alice は視聴者ロールのユーザー。視聴者ロールのユーザーも、自分が見たアニメを記録できる (設計書 9.7)。
	alice *auth.Principal
	bob   *auth.Principal
}

func newRecordFixture(t *testing.T) *recordFixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	clk := clocktest.NewFake(testNow())
	tuner := httptest.NewServer(faketuner.New(faketuner.DefaultOptions(testNow(), nil)))
	t.Cleanup(tuner.Close)
	client, err := mirakurun.New(&mirakurun.Options{URL: tuner.URL})
	require.NoError(t, err)
	_, err = epg.NewReconciler(pool, client, clk, func(context.Context, pgx.Tx) error { return nil }).SyncAll(t.Context())
	require.NoError(t, err)

	f := &recordFixture{
		pool: pool, clock: clk, annict: newFakeService(t), anilist: newFakeService(t), inserter: new(fakeInserter),
		client: &auth.ClientInfo{UserAgent: "kotatsu-test/1.0", SourceIP: netip.MustParseAddr("192.168.1.10"), Host: "kotatsu.test", Secure: false},
	}
	httpClient := animerecord.NewHTTPClient(nil, netactivity.PurposeAnimeRecord)
	f.service, err = animerecord.NewService(&animerecord.Options{
		Clock: clk, Recorder: audit.NewRecorder(clk), AppSecret: strings.Repeat("k", 32),
		Destinations: []animerecord.Destination{
			animerecord.NewAnnict(httpClient, clk, f.annict.server.URL), animerecord.NewAniList(httpClient, clk, f.anilist.server.URL),
		},
		Logger: slog.New(slog.DiscardHandler), Inserter: f.inserter, WishlistInterval: 0,
	})
	require.NoError(t, err)
	f.alice = f.login(t, "alice", domain.RoleViewer)
	f.bob = f.login(t, "bob", domain.RoleMember)

	actor := audit.User(f.bob.UserID)
	_, err = settings.NewStore(clk, audit.NewRecorder(clk)).Update(t.Context(), pool, actor, &settings.Changes{
		Recording: nil, ArchiveRetentionDays: nil, NotificationRetentionDays: nil, Rule: nil, MCPEnabled: nil, DataBroadcastIPEnabled: nil,
		AnimeLinkingEnabled: new(true), DRCSReplacements: nil,
	})
	require.NoError(t, err)
	for _, name := range []string{animerecord.DestinationAnnict, animerecord.DestinationAniList} {
		require.NoError(t, f.service.UpdateApp(t.Context(), pool, actor, name, &animerecord.AppChanges{ClientID: "client", ClientSecret: new("secret")}))
	}

	// 12:00 からの番組に、第 3 話と第 4 話 (2 話連続の放送) を結びつける。
	for _, statement := range []string{
		`INSERT INTO program_anime_matches (service_id, start_at, event_id, matched_at) SELECT service_id, start_at, event_id, now() FROM programs WHERE service_id = $1 AND start_at = $2`,
		`INSERT INTO program_anime_episodes (service_id, start_at, position, source, syobocal_tid, count_start, count_end, subtitle, is_first, is_last)
			VALUES ($1, $2, 0, 'syobocal', 6776, 3, 4, NULL, false, false)`,
	} {
		_, err := pool.Exec(t.Context(), statement, serviceID(), at(12, 0))
		require.NoError(t, err)
	}
	_, err = pool.Exec(t.Context(), `INSERT INTO anime_works (source, syobocal_tid, position, annict_work_id, anilist_id, mal_id) VALUES ('arm', $1, 0, $2, $3, NULL)`,
		testTID, annictWorkID, aniListID)
	require.NoError(t, err)
	f.annict.works[annictWorkID] = &fakeWork{AnnictID: annictWorkID, Episodes: []fakeEpisode{
		{ID: "E3", AnnictID: 103, Number: new(3)}, {ID: "E4", AnnictID: 104, Number: new(4)},
	}}
	f.anilist.media[aniListID] = new(12)

	return f
}

func (f *recordFixture) login(t *testing.T, name string, role domain.Role) *auth.Principal {
	t.Helper()
	user, err := auth.NewUsers(f.clock).Create(t.Context(), f.pool, &auth.NewUser{Username: name, DisplayName: name, Role: role, PasswordHash: nil})
	require.NoError(t, err)
	_, session, err := auth.NewSessions(&auth.SessionsOptions{Clock: f.clock}).Create(t.Context(), f.pool, user.ID, f.client)
	require.NoError(t, err)

	return &auth.Principal{UserID: user.ID, Role: role, SessionID: session.ID, AuthenticatedAt: session.CreatedAt, OAuthClientID: ""}
}

// begin は、principal と記録先 name の連携を始め、記録先に送り出す URL の state を返す。
// モックの記録先は、認可コード code を、トークン token と引き換える。
func (f *recordFixture) begin(t *testing.T, principal *auth.Principal, name, code, token string) string {
	t.Helper()
	fake := f.annict
	if name == animerecord.DestinationAniList {
		fake = f.anilist
	}
	fake.mu.Lock()
	fake.codes[code] = token
	fake.mu.Unlock()
	authorizationURL, err := f.service.Begin(t.Context(), f.pool, principal, name, origin)
	require.NoError(t, err)
	parsed, err := url.Parse(authorizationURL)
	require.NoError(t, err)
	query := parsed.Query()
	assert.Equal(t, origin+"/internal/auth/"+name+"/callback", query.Get("redirect_uri"))
	assert.Equal(t, "S256", query.Get("code_challenge_method"), "PKCE is used")
	assert.NotEmpty(t, query.Get("code_challenge"))

	return query.Get("state")
}

// connect は、principal と記録先 name を連携する。
func (f *recordFixture) connect(t *testing.T, principal *auth.Principal, name string) {
	t.Helper()
	token := "token-" + name + "-" + principal.UserID.String()
	state := f.begin(t, principal, name, "code-"+token, token)
	require.NoError(t, f.service.Complete(t.Context(), f.pool, principal, name, &animerecord.Callback{State: state, Code: "code-" + token, Error: ""}, f.client))
}

// TestConnect は、記録先から戻ってきた認可を、始めたセッションと記録先のまま戻ってきたときだけ受け付け、
// トークンを暗号化して保存することを確認する (#927)。ほかのセッションやユーザーで始めた認可を使わせないため (CSRF とアカウントの取り違え)。
func TestConnect(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// complete は、戻ってきたリクエストを受け付ける。state は、alice が Annict と始めた認可のもの。
		complete func(t *testing.T, f *recordFixture, state string) error
		wantErr  error
	}{
		{
			name: "the session that began it",
			complete: func(t *testing.T, f *recordFixture, state string) error {
				t.Helper()

				return f.service.Complete(t.Context(), f.pool, f.alice, animerecord.DestinationAnnict, &animerecord.Callback{State: state, Code: testCode, Error: ""}, f.client)
			},
			wantErr: nil,
		},
		{
			name: "another user's session",
			complete: func(t *testing.T, f *recordFixture, state string) error {
				t.Helper()

				return f.service.Complete(t.Context(), f.pool, f.bob, animerecord.DestinationAnnict, &animerecord.Callback{State: state, Code: testCode, Error: ""}, f.client)
			},
			wantErr: animerecord.ErrAuthorizationMismatch,
		},
		{
			name: "another session of the same user",
			complete: func(t *testing.T, f *recordFixture, state string) error {
				t.Helper()
				_, other, err := auth.NewSessions(&auth.SessionsOptions{Clock: f.clock}).Create(t.Context(), f.pool, f.alice.UserID, f.client)
				require.NoError(t, err)
				principal := *f.alice
				principal.SessionID = other.ID

				return f.service.Complete(t.Context(), f.pool, &principal, animerecord.DestinationAnnict, &animerecord.Callback{State: state, Code: testCode, Error: ""}, f.client)
			},
			wantErr: animerecord.ErrAuthorizationMismatch,
		},
		{
			name: "no session",
			complete: func(t *testing.T, f *recordFixture, state string) error {
				t.Helper()

				return f.service.Complete(t.Context(), f.pool, nil, animerecord.DestinationAnnict, &animerecord.Callback{State: state, Code: testCode, Error: ""}, f.client)
			},
			wantErr: animerecord.ErrAuthorizationMismatch,
		},
		{
			name: "another destination's callback",
			complete: func(t *testing.T, f *recordFixture, state string) error {
				t.Helper()

				return f.service.Complete(t.Context(), f.pool, f.alice, animerecord.DestinationAniList, &animerecord.Callback{State: state, Code: testCode, Error: ""}, f.client)
			},
			wantErr: animerecord.ErrAuthorizationMismatch,
		},
		{
			name: "an unknown state",
			complete: func(t *testing.T, f *recordFixture, _ string) error {
				t.Helper()

				return f.service.Complete(t.Context(), f.pool, f.alice, animerecord.DestinationAnnict, &animerecord.Callback{State: "forged", Code: testCode, Error: ""}, f.client)
			},
			wantErr: animerecord.ErrAuthorizationExpired,
		},
		{
			name: "the same state twice",
			complete: func(t *testing.T, f *recordFixture, state string) error {
				t.Helper()
				callback := &animerecord.Callback{State: state, Code: testCode, Error: ""}
				require.NoError(t, f.service.Complete(t.Context(), f.pool, f.alice, animerecord.DestinationAnnict, callback, f.client))
				_, err := f.pool.Exec(t.Context(), `DELETE FROM anime_record_connections`)
				require.NoError(t, err)

				return f.service.Complete(t.Context(), f.pool, f.alice, animerecord.DestinationAnnict, callback, f.client)
			},
			wantErr: animerecord.ErrAuthorizationExpired,
		},
		{
			name: "after the authorization expires",
			complete: func(t *testing.T, f *recordFixture, state string) error {
				t.Helper()
				f.clock.Advance(11 * time.Minute)

				return f.service.Complete(t.Context(), f.pool, f.alice, animerecord.DestinationAnnict, &animerecord.Callback{State: state, Code: testCode, Error: ""}, f.client)
			},
			wantErr: animerecord.ErrAuthorizationExpired,
		},
		{
			name: "denied by the user",
			complete: func(t *testing.T, f *recordFixture, state string) error {
				t.Helper()

				return f.service.Complete(t.Context(), f.pool, f.alice, animerecord.DestinationAnnict, &animerecord.Callback{State: state, Code: "", Error: "access_denied"}, f.client)
			},
			wantErr: animerecord.ErrAccessDenied,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRecordFixture(t)
			state := f.begin(t, f.alice, animerecord.DestinationAnnict, testCode, "secret-token-value")

			err := tt.complete(t, f, state)
			connections, listErr := f.service.Connections(t.Context(), f.pool, f.alice.UserID)
			require.NoError(t, listErr)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Empty(t, connections)

				return
			}
			require.NoError(t, err)
			require.Len(t, connections, 1)
			assert.Equal(t, "annict-user", connections[0].AccountName)
			var stored []byte
			require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT access_token_encrypted FROM anime_record_connections WHERE user_id = $1`, f.alice.UserID).Scan(&stored))
			assert.NotContains(t, string(stored), "secret-token-value", "the token is encrypted")
			var summary string
			require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT summary::text FROM audit_events WHERE action = 'anime_record.connect'`).Scan(&summary))
			assert.NotContains(t, summary, "secret-token-value", "the audit log has no token")
			others, err := f.service.Connections(t.Context(), f.pool, f.bob.UserID)
			require.NoError(t, err)
			assert.Empty(t, others, "other users do not see the connection")
		})
	}
}

// TestBeginRequiresSessionAndApp は、ブラウザーのセッションでないと連携を始められず、連携が無効なら始められないことを確認する。
func TestBeginRequiresSessionAndApp(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)

	token := &auth.Principal{UserID: f.alice.UserID, Role: domain.RoleViewer, SessionID: uuid.Nil(), AuthenticatedAt: time.Time{}, OAuthClientID: "mcp"}
	_, err := f.service.Begin(t.Context(), f.pool, token, animerecord.DestinationAnnict, origin)
	require.ErrorIs(t, err, animerecord.ErrSessionRequired)

	require.NoError(t, f.service.UpdateApp(t.Context(), f.pool, audit.User(f.bob.UserID), animerecord.DestinationAniList, &animerecord.AppChanges{ClientID: "", ClientSecret: nil}))
	_, err = f.service.Begin(t.Context(), f.pool, f.alice, animerecord.DestinationAniList, origin)
	require.ErrorIs(t, err, animerecord.ErrUnavailable, "the app is not registered")

	_, err = settings.NewStore(f.clock, audit.NewRecorder(f.clock)).Update(t.Context(), f.pool, audit.User(f.bob.UserID), &settings.Changes{
		Recording: nil, ArchiveRetentionDays: nil, NotificationRetentionDays: nil, Rule: nil, MCPEnabled: nil, DataBroadcastIPEnabled: nil,
		AnimeLinkingEnabled: new(false), DRCSReplacements: nil,
	})
	require.NoError(t, err)
	_, err = f.service.Begin(t.Context(), f.pool, f.alice, animerecord.DestinationAnnict, origin)
	require.ErrorIs(t, err, animerecord.ErrUnavailable, "the linking is disabled")
}

// interval は、h1:m1 から h2:m2 までの区間を返す。
func interval(h1, m1, h2, m2 int) *animerecord.Interval {
	return &animerecord.Interval{From: at(h1, m1), To: at(h2, m2)}
}

// pendingRecords は、ユーザーの記録を、記録先と話数の組にして返す。
func pendingRecords(t *testing.T, f *recordFixture, userID uuid.UUID) []string {
	t.Helper()
	rows, err := f.pool.Query(t.Context(), `SELECT destination || ':' || episode_number::text || ':' || state FROM anime_records WHERE user_id = $1 ORDER BY 1`, userID)
	require.NoError(t, err)
	records, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)

	return records
}

// TestReport は、プレイヤーが実際に再生した区間を足し、番組の長さの 20% (30 分の番組では 6 分) を見たら記録を作ることを確認する (#927)。
// 同じ区間の送り直しや、複数のタブで重なった区間は多く数えず、見直しても記録もジョブも増えない。
func TestReport(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	f.connect(t, f.alice, animerecord.DestinationAniList)
	live := &animerecord.Target{ServiceID: new(serviceID()), RecordingID: nil}

	// 5 分を、2 つのタブから重ねて、送り直しも含めて送る。重なった分は 1 回だけ数えるので、5 分のまま。
	for _, intervals := range [][]*animerecord.Interval{
		{interval(12, 0, 12, 3)},
		{interval(12, 2, 12, 5)},
		{interval(12, 0, 12, 3), interval(12, 2, 12, 5)},
	} {
		tracked, err := f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, live, intervals)
		require.NoError(t, err)
		assert.True(t, tracked)
	}
	assert.Empty(t, pendingRecords(t, f, f.alice.UserID), "5 minutes of a 30-minute program is below 20%")
	assert.Empty(t, f.inserter.taken())

	// 前の番組 (11:30 から) の区間は、この番組には数えない。
	_, err := f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, live, []*animerecord.Interval{interval(11, 50, 12, 0)})
	require.NoError(t, err)
	assert.Empty(t, pendingRecords(t, f, f.alice.UserID), "time outside the program does not count")

	// 1 分を足して 6 分になったら、2 話連続の放送の両方のエピソードを、記録先ごとに記録する。
	_, err = f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, live, []*animerecord.Interval{interval(12, 5, 12, 6)})
	require.NoError(t, err)
	assert.Equal(t, []string{"anilist:3:pending", "anilist:4:pending", annictThirdPending, annictFourthPending}, pendingRecords(t, f, f.alice.UserID))
	jobs := f.inserter.taken()
	require.Len(t, jobs, 2)
	assert.ElementsMatch(t, []string{animerecord.DestinationAnnict, animerecord.DestinationAniList}, []string{jobs[0].Destination, jobs[1].Destination})

	// 見続けても、見直しても、同じ番組とエピソードと記録先は 1 回だけ記録する。
	f.clock.Advance(30 * time.Minute)
	for _, intervals := range [][]*animerecord.Interval{{interval(12, 6, 12, 20)}, {interval(12, 0, 12, 30)}} {
		_, err := f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, live, intervals)
		require.NoError(t, err)
	}
	assert.Len(t, pendingRecords(t, f, f.alice.UserID), 4)
	assert.Len(t, f.inserter.taken(), 2, "no more jobs after the threshold")

	// bob は連携していないので、何も記録しない。
	tracked, err := f.service.Report(t.Context(), f.pool, f.inserter, f.bob.UserID, live, []*animerecord.Interval{interval(12, 0, 12, 30)})
	require.NoError(t, err)
	assert.False(t, tracked)
	assert.Empty(t, pendingRecords(t, f, f.bob.UserID))

	// 壊れた区間は受け付けない。
	_, err = f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, live, []*animerecord.Interval{interval(12, 6, 12, 5)})
	require.ErrorIs(t, err, animerecord.ErrInvalidReport)
	// 時計の進んだ端末から届いた、今より先の区間は、拒否せずに切り捨てる。拒否すると、端末が送り直し続ける。
	var before int64
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT played_ms FROM anime_watch_progress WHERE user_id = $1`, f.alice.UserID).Scan(&before))
	_, err = f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, live, []*animerecord.Interval{interval(13, 0, 14, 0)})
	require.NoError(t, err)
	var after int64
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT played_ms FROM anime_watch_progress WHERE user_id = $1`, f.alice.UserID).Scan(&after))
	assert.Equal(t, before, after, "time after now does not count")
}

// TestReportEnqueuesRiverJob は、割合に届いたら、本物の River のクライアントで記録のジョブを入れ、
// 報告を重ねても、終わるまでは同じ番組と記録先のジョブを 1 つにすることを確認する。
func TestReportEnqueuesRiverJob(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	client, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
	require.NoError(t, err)
	live := &animerecord.Target{ServiceID: new(serviceID()), RecordingID: nil}

	_, err = f.service.Report(t.Context(), f.pool, client, f.alice.UserID, live, []*animerecord.Interval{interval(12, 0, 12, 10)})
	require.NoError(t, err)
	// 記録をやり直させても (行を消して作り直させても)、待っているジョブは重ねない。
	_, err = f.pool.Exec(t.Context(), `DELETE FROM anime_records`)
	require.NoError(t, err)
	_, err = f.service.Report(t.Context(), f.pool, client, f.alice.UserID, live, []*animerecord.Interval{interval(12, 0, 12, 10)})
	require.NoError(t, err)
	var count int
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT count(*) FROM river_job WHERE kind = 'anime_record'`).Scan(&count))
	assert.Equal(t, 1, count)
}

// TestReportWithoutInserter は、ジョブを入れられなければ、記録の行も残さず、次の報告で作り直せることを確認する。
func TestReportWithoutInserter(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	live := &animerecord.Target{ServiceID: new(serviceID()), RecordingID: nil}

	_, err := f.service.Report(t.Context(), f.pool, nil, f.alice.UserID, live, []*animerecord.Interval{interval(12, 0, 12, 10)})
	require.Error(t, err)
	assert.Empty(t, pendingRecords(t, f, f.alice.UserID), "no orphan records")
	_, err = f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, live, []*animerecord.Interval{interval(12, 0, 12, 10)})
	require.NoError(t, err)
	assert.Len(t, f.inserter.taken(), 1)
}

// TestReportRecording は、録画の再生でも、録画した番組の結びつきで記録することを確認する。ライブ視聴で見た区間と合わせて数える。
func TestReportRecording(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	recordingID := uuid.MustParse("0192f000-0000-7000-8000-000000000001")
	for _, statement := range []string{
		`INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
			VALUES ($1, $2, 'テスト', '', $3, $4, 'completed', $3, now(), now())`,
		`INSERT INTO recording_anime_matches (recording_id, matched_at) VALUES ($1, now())`,
		`INSERT INTO recording_anime_episodes (recording_id, position, source, syobocal_tid, count_start, count_end, is_first, is_last)
			VALUES ($1, 0, 'syobocal', 6776, 3, 3, false, false)`,
	} {
		args := []any{recordingID}
		if strings.Contains(statement, "INSERT INTO recordings ") {
			args = []any{recordingID, serviceID(), at(12, 0), at(12, 30)}
		}
		_, err := f.pool.Exec(t.Context(), statement, args...)
		require.NoError(t, err)
	}

	_, err := f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, &animerecord.Target{ServiceID: new(serviceID()), RecordingID: nil},
		[]*animerecord.Interval{interval(12, 0, 12, 3)})
	require.NoError(t, err)
	_, err = f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, &animerecord.Target{ServiceID: nil, RecordingID: new(recordingID)},
		[]*animerecord.Interval{interval(12, 3, 12, 6)})
	require.NoError(t, err)
	assert.Equal(t, []string{annictThirdPending}, pendingRecords(t, f, f.alice.UserID), "the recording's episodes are recorded")
}

// libraryProgramName は、ライブラリのファイルの放送の番組名。
const libraryProgramName = "テスト"

// TestReportLibrary は、ライブラリのファイルの再生も、ファイルの放送で記録することを確認する (#2930)。
// 照合し終えるまでに見た区間も後で数え、同じ放送の番組の結びつきがあれば、それを使って、録画やライブ視聴と二重に記録しない。
func TestReportLibrary(t *testing.T) {
	t.Parallel()

	// Kotatsu のサービスがない局の、番組表にない放送。
	unknown := &anime.LibraryBroadcast{ServiceID: 32_000*100_000 + 1, StartAt: at(9, 0), EndAt: at(9, 30), Name: libraryProgramName}
	// 照合した番組 (12:00 から) と同じ放送。
	known := &anime.LibraryBroadcast{ServiceID: serviceID(), StartAt: at(12, 0), EndAt: at(12, 30), Name: libraryProgramName}

	tests := []struct {
		name string
		run  func(t *testing.T, f *recordFixture)
	}{
		{
			name: "照合する前に見た区間も、照合した後に数える",
			run: func(t *testing.T, f *recordFixture) {
				t.Helper()
				library := &animerecord.Target{ServiceID: nil, RecordingID: nil, Library: unknown}
				tracked, err := f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, library, []*animerecord.Interval{interval(9, 0, 9, 5)})
				require.NoError(t, err)
				assert.True(t, tracked, "the player keeps reporting while the broadcast is matched")
				assert.Equal(t, []*anime.LibraryBroadcast{unknown}, f.inserter.libraries)
				assert.Empty(t, pendingRecords(t, f, f.alice.UserID))

				// ジョブが照合し、第 3 話に結びつけた。
				for _, statement := range []string{
					`INSERT INTO library_anime_matches (service_id, start_at, matched_at) VALUES ($1, $2, now())`,
					`INSERT INTO library_anime_episodes (service_id, start_at, position, source, syobocal_tid, count_start, count_end, is_first, is_last)
						VALUES ($1, $2, 0, 'syobocal', 6776, 3, 3, false, false)`,
				} {
					_, err := f.pool.Exec(t.Context(), statement, unknown.ServiceID, unknown.StartAt)
					require.NoError(t, err)
				}
				// 照合する前の 5 分と、この 1 分を合わせて、30 分の 20% に届く。
				_, err = f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, library, []*animerecord.Interval{interval(9, 5, 9, 6)})
				require.NoError(t, err)
				assert.Equal(t, []string{annictThirdPending}, pendingRecords(t, f, f.alice.UserID))
				assert.Len(t, f.inserter.libraries, 1, "a matched broadcast is not matched again")
			},
		},
		{
			name: "同じ放送の番組の結びつきを使い、ライブ視聴と合わせて 1 回だけ記録する",
			run: func(t *testing.T, f *recordFixture) {
				t.Helper()
				library := &animerecord.Target{ServiceID: nil, RecordingID: nil, Library: known}
				live := &animerecord.Target{ServiceID: new(serviceID()), RecordingID: nil, Library: nil}
				_, err := f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, library, []*animerecord.Interval{interval(12, 0, 12, 3)})
				require.NoError(t, err)
				// 番組の結びつきは、番組が番組表と過去の番組から消えると消えるので、ファイルの放送にコピーするジョブを入れる。
				assert.Equal(t, []*anime.LibraryBroadcast{known}, f.inserter.libraries, "the program's match is copied")
				_, err = f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, live, []*animerecord.Interval{interval(12, 3, 12, 6)})
				require.NoError(t, err)
				_, err = f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, library, []*animerecord.Interval{interval(12, 0, 12, 30)})
				require.NoError(t, err)
				assert.Equal(t, []string{annictThirdPending, annictFourthPending}, pendingRecords(t, f, f.alice.UserID))
				assert.Len(t, f.inserter.taken(), 1)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRecordFixture(t)
			f.connect(t, f.alice, animerecord.DestinationAnnict)
			tt.run(t, f)
		})
	}
}

// TestReportLibraryThrottlesMatch は、照合できなかった放送を、報告のたびに照合し直さず、1 時間に 1 回までにすることを確認する (#2930)。
func TestReportLibraryThrottlesMatch(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	client, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
	require.NoError(t, err)
	library := &animerecord.Target{ServiceID: nil, RecordingID: nil, Library: &anime.LibraryBroadcast{
		ServiceID: serviceID(), StartAt: at(9, 0), EndAt: at(9, 30), Name: libraryProgramName,
	}}
	count := func() int {
		var n int
		require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT count(*) FROM river_job WHERE kind = 'anime_match'`).Scan(&n))

		return n
	}

	_, err = f.service.Report(t.Context(), f.pool, client, f.alice.UserID, library, []*animerecord.Interval{interval(9, 0, 9, 1)})
	require.NoError(t, err)
	require.Equal(t, 1, count())
	// しょぼいカレンダーに問い合わせられず、照合したことにしないまま、ジョブを終えた。
	_, err = f.pool.Exec(t.Context(), `UPDATE river_job SET state = 'completed', finalized_at = now() WHERE kind = 'anime_match'`)
	require.NoError(t, err)
	_, err = f.service.Report(t.Context(), f.pool, client, f.alice.UserID, library, []*animerecord.Interval{interval(9, 1, 9, 2)})
	require.NoError(t, err)
	assert.Equal(t, 1, count(), "the broadcast is not matched again within an hour")
}

// TestRecord は、記録のジョブが、エピソードを 1 話ずつ送り、送れたものは送り直さず、送れなかったものだけを再試行で送ることを確認する (#927)。
func TestRecord(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	live := &animerecord.Target{ServiceID: new(serviceID()), RecordingID: nil}
	_, err := f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, live, []*animerecord.Interval{interval(12, 0, 12, 10)})
	require.NoError(t, err)
	jobs := f.inserter.taken()
	require.Len(t, jobs, 1)

	// 第 3 話は送れ、第 4 話の記録は Annict が 500 を返したので、再試行に回す。
	f.annict.mu.Lock()
	f.annict.failures["createRecord"] = 1
	f.annict.works[annictWorkID].Episodes = []fakeEpisode{{ID: "E4", AnnictID: 104, Number: new(4)}, {ID: "E3", AnnictID: 103, Number: new(3)}}
	f.annict.mu.Unlock()
	err = f.service.Record(t.Context(), f.pool, &jobs[0], false)
	require.Error(t, err, "the job is retried")
	records, _, _ := f.annict.snapshot()
	assert.Equal(t, []string{"E4"}, records, "only one episode reached Annict")
	assert.ElementsMatch(t, []string{annictThirdPending, annictFourthRecorded}, pendingRecords(t, f, f.alice.UserID))

	// 再試行では、送れなかったエピソードだけを送る。
	require.NoError(t, f.service.Record(t.Context(), f.pool, &jobs[0], false))
	records, _, _ = f.annict.snapshot()
	assert.Equal(t, []string{"E4", "E3"}, records)
	// もう一度動いても、送り直さない。
	require.NoError(t, f.service.Record(t.Context(), f.pool, &jobs[0], false))
	records, _, _ = f.annict.snapshot()
	assert.Equal(t, []string{"E4", "E3"}, records, "recorded episodes are never sent again")

	rows, err := f.pool.Query(t.Context(), `SELECT e.kind, e.payload->>'episodes', coalesce(e.payload->>'externalUrl', '') FROM notification_events e ORDER BY e.occurred_at, e.id`)
	require.NoError(t, err)
	type event struct{ Kind, Episodes, URL string }
	events, err := pgx.CollectRows(rows, pgx.RowToStructByPos[event])
	require.NoError(t, err)
	assert.Equal(t, []event{
		{Kind: "anime_recorded", Episodes: "#4", URL: f.annict.server.URL + "/works/10/episodes/104"},
		{Kind: "anime_recorded", Episodes: "#3", URL: f.annict.server.URL + "/works/10/episodes/103"},
	}, events)
	var audience []uuid.UUID
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT audience FROM notification_events LIMIT 1`).Scan(&audience))
	assert.Equal(t, []uuid.UUID{f.alice.UserID}, audience, "only the user who watched is notified")
}

// TestRecordNotifiesAfterFailedNotification は、通知を書けずにジョブが失敗しても、やり直したジョブが、前に送った結果を 1 件にまとめて
// 通知することを確認する (#3295)。通知した結果は、もう一度は通知しない。
func TestRecordNotifiesAfterFailedNotification(t *testing.T) {
	t.Parallel()

	third, fourth := fakeEpisode{ID: "E3", AnnictID: 103, Number: new(3)}, fakeEpisode{ID: "E4", AnnictID: 104, Number: new(4)}
	tests := []struct {
		name string
		// episodes は、Annict にあるエピソード。
		episodes []fakeEpisode
		want     []string
	}{
		{name: "すべて送れた", episodes: []fakeEpisode{third, fourth}, want: []string{"anime_recorded:#3、#4:/works/10/episodes/103"}},
		{name: "送れなかったエピソードがある", episodes: []fakeEpisode{third}, want: []string{"anime_record_failed:#4:the episode is not on Annict", "anime_recorded:#3:/works/10/episodes/103"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newRecordFixture(t)
			f.connect(t, f.alice, animerecord.DestinationAnnict)
			f.annict.mu.Lock()
			f.annict.works[annictWorkID].Episodes = tt.episodes
			f.annict.mu.Unlock()
			job := reportAndTakeJob(t, f)
			_, err := f.pool.Exec(t.Context(), `ALTER TABLE notification_events ADD CONSTRAINT injected CHECK (false) NOT VALID`)
			require.NoError(t, err)

			require.Error(t, f.service.Record(t.Context(), f.pool, job, false))
			_, err = f.pool.Exec(t.Context(), `ALTER TABLE notification_events DROP CONSTRAINT injected`)
			require.NoError(t, err)
			assert.Empty(t, recordNotifications(t, f))
			require.NoError(t, f.service.Record(t.Context(), f.pool, job, false))
			assert.ElementsMatch(t, tt.want, recordNotifications(t, f))
			require.NoError(t, f.service.Record(t.Context(), f.pool, job, false))
			assert.ElementsMatch(t, tt.want, recordNotifications(t, f), "the results are notified only once")
		})
	}
}

// recordNotifications は、記録の結果の通知を「種類:話数:エピソードのページのパスか理由」の形で返す。
func recordNotifications(t *testing.T, f *recordFixture) []string {
	t.Helper()
	rows, err := f.pool.Query(t.Context(), `SELECT kind || ':' || (payload->>'episodes') || ':' || COALESCE(regexp_replace(payload->>'externalUrl', '^https?://[^/]+', ''), payload->>'reason') FROM notification_events ORDER BY kind`)
	require.NoError(t, err)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)

	return got
}

// TestRecordGivesUp は、送り直しても記録できないエピソードと、最後の試行でも送れなかったエピソードを、記録できなかったと通知することを確認する。
func TestRecordGivesUp(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	// Annict には第 3 話しかなく、第 4 話は見つからない。
	f.annict.works[annictWorkID].Episodes = []fakeEpisode{{ID: "E3", AnnictID: 103, Number: new(3)}}
	_, err := f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, &animerecord.Target{ServiceID: new(serviceID()), RecordingID: nil},
		[]*animerecord.Interval{interval(12, 0, 12, 10)})
	require.NoError(t, err)
	jobs := f.inserter.taken()
	require.Len(t, jobs, 1)

	require.NoError(t, f.service.Record(t.Context(), f.pool, &jobs[0], false), "a missing episode is not retried")
	assert.Equal(t, []string{annictThirdRecorded, annictFourthFailed}, pendingRecords(t, f, f.alice.UserID))
	var message string
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT payload->>'reason' FROM notification_events WHERE kind = 'anime_record_failed'`).Scan(&message))
	assert.Contains(t, message, "not on Annict")

	// 連携を外した後に残った記録は、送らずに諦める。
	_, err = f.pool.Exec(t.Context(), `UPDATE anime_records SET state = 'pending' WHERE episode_number = 4`)
	require.NoError(t, err)
	require.NoError(t, f.service.Disconnect(t.Context(), f.pool, audit.User(f.alice.UserID), f.alice.UserID, animerecord.DestinationAnnict))
	assert.Equal(t, []string{"token-annict-" + f.alice.UserID.String()}, f.annict.revoked, "the Annict token is revoked")
	require.NoError(t, f.service.Record(t.Context(), f.pool, &jobs[0], false))
	assert.Equal(t, []string{annictThirdRecorded, annictFourthFailed}, pendingRecords(t, f, f.alice.UserID))
}

// failingDB は、名前が query のクエリだけを失敗させる DB。ほかのクエリは pool に流す。
type failingDB struct {
	*pgxpool.Pool

	query string
}

var errInjected = errors.New("injected database error")

func (d *failingDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if d.fails(sql) {
		return nil, errInjected
	}

	return d.Pool.Query(ctx, sql, args...)
}

func (d *failingDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if d.fails(sql) {
		return failedRow{}
	}

	return d.Pool.QueryRow(ctx, sql, args...)
}

func (d *failingDB) fails(sql string) bool {
	return strings.Contains(sql, "-- name: "+d.query+" ")
}

type failedRow struct{}

func (failedRow) Scan(...any) error { return errInjected }

// TestRecordLastAttemptDatabaseError は、最後の試行で、利用者の設定か作品の読み込みだけが DB エラーになったら、
// 送れなかったエピソードを記録できなかったことにすることを確認する (#1416)。最後でなければ、再試行に回す。
func TestRecordLastAttemptDatabaseError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		query string
		last  bool
		want  []string
	}{
		{name: "最後の試行で、利用者の設定を読めない", query: "GetAnimeRecordSettings", last: true, want: []string{annictThirdFailed, annictFourthFailed}},
		{name: "最後の試行で、作品を読めない", query: "ListAnimeWorks", last: true, want: []string{annictThirdFailed, annictFourthFailed}},
		{name: "最後でない試行で、利用者の設定を読めない", query: "GetAnimeRecordSettings", last: false, want: []string{annictThirdPending, annictFourthPending}},
		{name: "最後でない試行で、作品を読めない", query: "ListAnimeWorks", last: false, want: []string{annictThirdPending, annictFourthPending}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newRecordFixture(t)
			f.connect(t, f.alice, animerecord.DestinationAnnict)
			_, err := f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, &animerecord.Target{ServiceID: new(serviceID()), RecordingID: nil},
				[]*animerecord.Interval{interval(12, 0, 12, 10)})
			require.NoError(t, err)
			jobs := f.inserter.taken()
			require.Len(t, jobs, 1)

			err = f.service.Record(t.Context(), &failingDB{Pool: f.pool, query: tt.query}, &jobs[0], tt.last)

			if tt.last {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, errInjected, "the job is retried")
			}
			assert.Equal(t, tt.want, pendingRecords(t, f, f.alice.UserID))
		})
	}
}

// TestPrepareUserErasureRevokesTokens は、ユーザーを消すときに、連携のトークンを記録先で取り消すことを確認する (#1382)。
func TestPrepareUserErasureRevokesTokens(t *testing.T) {
	t.Parallel()

	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	tx, err := f.pool.Begin(t.Context())
	require.NoError(t, err)
	finish, err := f.service.PrepareUserErasure(t.Context(), tx, f.alice.UserID)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(t.Context()))
	assert.Empty(t, f.annict.revoked, "nothing is revoked before the user is deleted")

	finish(t.Context())

	assert.Equal(t, []string{"token-annict-" + f.alice.UserID.String()}, f.annict.revoked)
}

// reportAndTakeJob は、alice が 12:00 からの番組を 10 分見たことを報告し、入ったジョブを 1 つ返す。
func reportAndTakeJob(t *testing.T, f *recordFixture) *animerecord.RecordArgs {
	t.Helper()
	_, err := f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, &animerecord.Target{ServiceID: new(serviceID()), RecordingID: nil},
		[]*animerecord.Interval{interval(12, 0, 12, 10)})
	require.NoError(t, err)
	jobs := f.inserter.taken()
	require.Len(t, jobs, 1)

	return &jobs[0]
}

// watchingOnEpisode は、alice の設定を、最終話以外を見たら「見てる」にするようにする。
func watchingOnEpisode(t *testing.T, f *recordFixture) {
	t.Helper()
	_, err := f.service.SaveSettings(t.Context(), f.pool, f.alice.UserID, &animerecord.UserSettings{
		ThresholdPercent: animerecord.DefaultThresholdPercent,
		Rules:            &animerecord.StatusRules{WatchingOnFirst: false, WatchingOnEpisode: true, WatchedOnLast: false},
	})
	require.NoError(t, err)
}

// TestRecordStatusFailureDoesNotDuplicate は、記録を付けた後に作品の状態を変えられなくても、送り直しで記録を二重に付けず、
// 記録できなかったとも通知しないことを確認する。状態の変更は、記録とは別の、できたらよい操作にする。
func TestRecordStatusFailureDoesNotDuplicate(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	watchingOnEpisode(t, f)
	job := reportAndTakeJob(t, f)
	f.annict.mu.Lock()
	f.annict.failures[opUpdateStatus] = 1
	f.annict.mu.Unlock()

	_ = f.service.Record(t.Context(), f.pool, job, false)
	require.NoError(t, f.service.Record(t.Context(), f.pool, job, false))
	records, _, _ := f.annict.snapshot()
	assert.Equal(t, []string{"E3", "E4"}, records, "each episode is recorded once")
	assert.Equal(t, []string{annictThirdRecorded, annictFourthRecorded}, pendingRecords(t, f, f.alice.UserID))
	var failed int
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT count(*) FROM notification_events WHERE kind = 'anime_record_failed'`).Scan(&failed))
	assert.Zero(t, failed)
}

// TestRecordSurvivesCancelAfterCreate は、記録を付けた直後にジョブの期限が来ても、付けたことを残し、送り直しで二重に付けないことを確認する。
func TestRecordSurvivesCancelAfterCreate(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	watchingOnEpisode(t, f)
	job := reportAndTakeJob(t, f)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.annict.mu.Lock()
	f.annict.hooks[opUpdateStatus] = cancel
	f.annict.mu.Unlock()

	require.Error(t, f.service.Record(ctx, f.pool, job, false), "the job ran out of time")
	f.annict.mu.Lock()
	delete(f.annict.hooks, opUpdateStatus)
	f.annict.mu.Unlock()
	require.NoError(t, f.service.Record(t.Context(), f.pool, job, false))
	records, _, _ := f.annict.snapshot()
	assert.Equal(t, []string{"E3", "E4"}, records, "the episode recorded before the deadline is not recorded again")
}

// TestRecordGivesUpWhenCancelledOnLastAttempt は、最後の試行でジョブの期限が来るか、プロセスが止まるときも、送れなかったエピソードを
// 記録できなかったことにすることを確認する。最後でなければ、送る前のまま残し、再試行に回す。
func TestRecordGivesUpWhenCancelledOnLastAttempt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		last bool
		want []string
	}{
		{name: "最後の試行", last: true, want: []string{annictThirdFailed, annictFourthFailed}},
		{name: "最後でない試行", last: false, want: []string{annictThirdPending, annictFourthPending}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newRecordFixture(t)
			f.connect(t, f.alice, animerecord.DestinationAnnict)
			job := reportAndTakeJob(t, f)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()

			err := f.service.Record(ctx, f.pool, job, tt.last)

			if tt.last {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, context.Canceled)
			}
			assert.Equal(t, tt.want, pendingRecords(t, f, f.alice.UserID))
		})
	}
}

// TestRecordPicksUpRowsAddedWhileRunning は、ジョブが動いている間に増えたエピソード (照合し直しで結びついたときなど) も、同じジョブで送ることを確認する。
// 動いている間は、同じ番組と記録先のジョブを重ねて入れないので、送らないと送られないまま残る。
func TestRecordPicksUpRowsAddedWhileRunning(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	job := reportAndTakeJob(t, f)
	f.annict.mu.Lock()
	f.annict.works[annictWorkID].Episodes = append(f.annict.works[annictWorkID].Episodes, fakeEpisode{ID: "E5", AnnictID: 105, Number: new(5)})
	added := false
	f.annict.hooks[opCreateRecord] = func() {
		if added {
			return
		}
		added = true
		_, err := f.pool.Exec(context.Background(), `INSERT INTO anime_records (id, user_id, service_id, start_at, destination, syobocal_tid, episode_number,
			is_first, is_last, program_name, state, created_at, updated_at)
			VALUES (gen_random_uuid(), $1, $2, $3, 'annict', $4, 5, $5, $5, 'テスト', 'pending', now(), now())`,
			f.alice.UserID, serviceID(), at(12, 0), testTID, false)
		assert.NoError(t, err)
	}
	f.annict.mu.Unlock()

	require.NoError(t, f.service.Record(t.Context(), f.pool, job, false))
	assert.Equal(t, []string{annictThirdRecorded, annictFourthRecorded, "annict:5:recorded"}, pendingRecords(t, f, f.alice.UserID))
}

// TestRecordSendsRowsRetriedWhileRunning は、ジョブが記録できなかったエピソードを、同じジョブが動いている間に手で記録し直すと、同じジョブで送り直すことを
// 確認する (#3423)。動いている間は、同じ番組と記録先のジョブを重ねて入れないので、送らないと送られないまま残る。
func TestRecordSendsRowsRetriedWhileRunning(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// appears は、手で記録し直す前に、記録先に第 3 話が足されるかどうか。
		appears bool
		// failures は、手で記録し直した後に、記録先が一時的なエラーを返す回数。
		failures    int
		wantErr     assert.ErrorAssertionFunc
		wantRecords []string
		want        []string
	}{
		{
			name: "記録し直すと記録できる", appears: true, failures: 0, wantErr: assert.NoError,
			wantRecords: []string{"E4", "E3"}, want: []string{annictThirdRecorded, annictFourthRecorded},
		},
		{
			name: "記録し直しても記録できない", appears: false, failures: 0, wantErr: assert.NoError,
			wantRecords: []string{"E4"}, want: []string{annictThirdFailed, annictFourthRecorded},
		},
		{
			name: "記録し直すと一時的に送れないときは、同じジョブで送り直さず、ジョブの再試行に任せる", appears: true, failures: 1, wantErr: assert.Error,
			wantRecords: []string{"E4"}, want: []string{annictThirdPending, annictFourthRecorded},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newRecordFixture(t)
			f.connect(t, f.alice, animerecord.DestinationAnnict)
			f.inserter.unique = true
			job := reportAndTakeJob(t, f)
			// 第 3 話は記録先にまだないので、記録できない。続けて第 4 話を送っている間に、第 3 話を手で記録し直す。
			f.annict.mu.Lock()
			episodes := f.annict.works[annictWorkID].Episodes
			f.annict.works[annictWorkID].Episodes = []fakeEpisode{{ID: "E4", AnnictID: 104, Number: new(4)}}
			retried := false
			f.annict.hooks[opCreateRecord] = func() {
				if retried {
					return
				}
				retried = true
				if tt.appears {
					f.annict.works[annictWorkID].Episodes = episodes
				}
				f.annict.failures[opCreateRecord] = tt.failures
				f.clock.Advance(time.Second)
				result, err := f.service.RecordManuallyNow(context.Background(), f.pool, f.inserter, f.alice.UserID, noonProgramTarget())
				if assert.NoError(t, err) && assert.Len(t, result.Destinations, 1) {
					assert.Equal(t, 1, result.Destinations[0].Queued, "the running job sends the episode")
				}
			}
			f.annict.mu.Unlock()

			tt.wantErr(t, f.service.Record(t.Context(), f.pool, job, false))
			records, _, _ := f.annict.snapshot()
			assert.Equal(t, tt.wantRecords, records)
			assert.Equal(t, tt.want, pendingRecords(t, f, f.alice.UserID))
		})
	}
}

// TestRecordAdvancesWishlist は、エピソードを記録できたら、次に取り込むまで待たずに、見たいリストの進み具合をその話数まで進めることを確認する (#1230)。
// 進み具合は戻さず、記録したエピソードより前の「次に見るエピソード」は消す。ほかの作品は変えない。
func TestRecordAdvancesWishlist(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// progress と next は、記録する前の、作品の進み具合と次に見るエピソードの話数。nil なら NULL。
		progress *int32
		next     *int32
		// want は、記録した作品 (10) と、ほかの作品 (99) の、記録した後の様子。
		want []string
	}{
		{name: "the next episode is recorded", progress: new(int32(2)), next: new(int32(3)), want: []string{"10|-|-|-|-|4", "99|E3|3|第3話|-|2"}},
		{name: "a later next episode is kept", progress: nil, next: new(int32(6)), want: []string{"10|E6|6|第6話|-|4", "99|E6|6|第6話|-|-"}},
		{name: "the progress never goes back", progress: new(int32(7)), next: new(int32(8)), want: []string{"10|E8|8|第8話|-|7", "99|E8|8|第8話|-|7"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRecordFixture(t)
			f.connect(t, f.alice, animerecord.DestinationAnnict)
			for _, workID := range []int32{annictWorkID, 99} {
				var nextID, nextText *string
				if tt.next != nil {
					nextID, nextText = new(fmt.Sprintf("E%d", *tt.next)), new(fmt.Sprintf("第%d話", *tt.next))
				}
				_, err := f.pool.Exec(t.Context(), `INSERT INTO anime_wishlist_entries
  (user_id, destination, work_id, status, title, next_episode_id, next_episode_number, next_episode_number_text, progress, fetched_at)
VALUES ($1, 'annict', $2, 'watching', 'title', $3, $4, $5, $6, now())`, f.alice.UserID, workID, nextID, tt.next, nextText, tt.progress)
				require.NoError(t, err)
			}
			live := &animerecord.Target{ServiceID: new(serviceID()), RecordingID: nil}
			_, err := f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, live, []*animerecord.Interval{interval(12, 0, 12, 10)})
			require.NoError(t, err)
			jobs := f.inserter.taken()
			require.Len(t, jobs, 1)
			f.annict.mu.Lock()
			f.annict.works[annictWorkID].Episodes = []fakeEpisode{{ID: "E4", AnnictID: 104, Number: new(4)}, {ID: "E3", AnnictID: 103, Number: new(3)}}
			f.annict.mu.Unlock()

			require.NoError(t, f.service.Record(t.Context(), f.pool, &jobs[0], false))

			assert.Equal(t, tt.want, wishlistProgress(t, f))
		})
	}
}

// TestAdvanceWishlist は、記録先ごとに進み具合を進め、話数のないエピソードと整数でない話数では進めないことを確認する (#1230)。
func TestAdvanceWishlist(t *testing.T) {
	t.Parallel()
	// annictUnchanged と aniListUnchanged は、進めなかった作品の様子。
	const annictUnchanged, aniListUnchanged = "annict:2", "anilist:2"

	tests := []struct {
		name        string
		destination string
		number      *float64
		// workID は、記録した作品。見たいリストにあるのは 10 だけ。
		workID int32
		want   []string
		// advanced は、進めたことを、開いている画面に通知するかどうか。
		advanced bool
	}{
		{name: "AniList advances the progress", destination: animerecord.DestinationAniList, number: new(5.0), workID: 10, want: []string{annictUnchanged, "anilist:5"}, advanced: true},
		{name: "Annict advances only its own entry", destination: animerecord.DestinationAnnict, number: new(5.0), workID: 10, want: []string{"annict:5", aniListUnchanged}, advanced: true},
		{name: "an episode without a number does not advance", destination: animerecord.DestinationAniList, number: nil, workID: 10, want: []string{annictUnchanged, aniListUnchanged}, advanced: false},
		{name: "a fractional episode does not advance", destination: animerecord.DestinationAniList, number: new(12.5), workID: 10, want: []string{annictUnchanged, aniListUnchanged}, advanced: false},
		{name: "an earlier episode does not advance", destination: animerecord.DestinationAniList, number: new(1.0), workID: 10, want: []string{annictUnchanged, aniListUnchanged}, advanced: false},
		{name: "a work outside the wishlist is not told", destination: animerecord.DestinationAniList, number: new(5.0), workID: 99, want: []string{annictUnchanged, aniListUnchanged}, advanced: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRecordFixture(t)
			for _, destination := range []string{animerecord.DestinationAnnict, animerecord.DestinationAniList} {
				f.connect(t, f.alice, destination)
				_, err := f.pool.Exec(t.Context(), `INSERT INTO anime_wishlist_entries (user_id, destination, work_id, status, title, progress, fetched_at)
VALUES ($1, $2, 10, 'watching', 'title', 2, now())`, f.alice.UserID, destination)
				require.NoError(t, err)
			}

			before := f.wishlistVersion(t)

			f.service.AdvanceWishlist(t.Context(), f.pool, f.alice.UserID, tt.destination, []int32{tt.workID}, tt.number)

			assert.Equal(t, tt.advanced, f.wishlistVersion(t) > before, "the open screens are told only when the progress may have changed")

			rows, err := f.pool.Query(t.Context(), `SELECT destination || ':' || progress FROM anime_wishlist_entries ORDER BY destination DESC`)
			require.NoError(t, err)
			got, err := pgx.CollectRows(rows, pgx.RowTo[string])
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestRecordSplitWorksAdvancesOnlyTheRecordedWork は、1 つの TID に複数の AniList の作品が対応するとき、
// 記録した作品の見たいリストだけを、その作品での話数まで進めることを確認する (設計書 3.8)。
func TestRecordSplitWorksAdvancesOnlyTheRecordedWork(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAniList)
	const secondID = aniListID + 1
	_, err := f.pool.Exec(t.Context(), `INSERT INTO anime_works (source, syobocal_tid, position, annict_work_id, anilist_id, mal_id) VALUES ('arm', $1, 1, NULL, $2, NULL)`, testTID, secondID)
	require.NoError(t, err)
	// 番組は第 3 話と第 4 話なので、2 話で終わる 1 期の次の、2 期の第 1 話と第 2 話になる。
	f.anilist.media[aniListID], f.anilist.starts[aniListID] = new(2), [3]int{2025, 10, 4}
	f.anilist.media[secondID], f.anilist.starts[secondID] = new(12), [3]int{2026, 4, 4}
	for _, workID := range []int32{aniListID, secondID} {
		_, err := f.pool.Exec(t.Context(), `INSERT INTO anime_wishlist_entries (user_id, destination, work_id, status, title, progress, fetched_at)
VALUES ($1, $2, $3, 'watching', 'title', 0, now())`, f.alice.UserID, animerecord.DestinationAniList, workID)
		require.NoError(t, err)
	}
	live := &animerecord.Target{ServiceID: new(serviceID()), RecordingID: nil}
	_, err = f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, live, []*animerecord.Interval{interval(12, 0, 12, 10)})
	require.NoError(t, err)
	jobs := f.inserter.taken()
	require.Len(t, jobs, 1)

	require.NoError(t, f.service.Record(t.Context(), f.pool, &jobs[0], false))

	assert.Equal(t, []string{jsonID(aniListID) + "|-|-|-|-|0", jsonID(secondID) + "|-|-|-|-|2"}, wishlistProgress(t, f))
}

// wishlistProgress は、見たいリストの作品の、次に見るエピソードと進み具合を、作品 ID の順に返す。NULL は「-」にする。
func wishlistProgress(t *testing.T, f *recordFixture) []string {
	t.Helper()
	rows, err := f.pool.Query(t.Context(), `SELECT concat_ws('|', work_id, coalesce(next_episode_id, '-'), coalesce(next_episode_number::text, '-'),
  coalesce(next_episode_number_text, '-'), coalesce(next_episode_title, '-'), coalesce(progress::text, '-'))
FROM anime_wishlist_entries ORDER BY work_id`)
	require.NoError(t, err)
	result, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)

	return result
}

// TestLogSecrets は、ログの報告からマスクする値として、アプリのシークレット、全ユーザーのトークン、取り込みのトークンを返すことを確認する (#1521)。
func TestLogSecrets(t *testing.T) {
	t.Parallel()

	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	f.connect(t, f.bob, animerecord.DestinationAniList)
	require.NoError(t, f.service.UpdateImportToken(t.Context(), f.pool, audit.User(f.bob.UserID), "annict-import-token"))

	secrets, err := f.service.LogSecrets(t.Context(), f.pool)
	require.NoError(t, err)
	// 2 つの記録先のアプリのシークレット、2 人のトークン、取り込みのトークン。
	assert.Len(t, secrets, 5)
	for _, want := range []string{
		"token-" + animerecord.DestinationAnnict + "-" + f.alice.UserID.String(),
		"token-" + animerecord.DestinationAniList + "-" + f.bob.UserID.String(),
		"annict-import-token",
	} {
		assert.Contains(t, secrets, want)
	}
}

// TestUnwatchDramaDoesNotRecordAgain は、アニメとドラマの両方に結びついた番組で、ドラマの見たエピソードを取り消して見た区間を消し、
// もう一度割合まで見ても、記録先に送ったエピソードを送り直さないことを確認する。
func TestUnwatchDramaDoesNotRecordAgain(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	_, err := settings.NewStore(f.clock, audit.NewRecorder(f.clock)).Update(t.Context(), f.pool, audit.User(f.bob.UserID), &settings.Changes{DramaLinkingEnabled: new(true)})
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO program_drama_matches (service_id, start_at, event_id, title_key, tmdb_series_id, season_number,
		episode_number, series_source, episode_source, matched_at)
		SELECT service_id, start_at, event_id, 'テスト', 9001, 1, 4, 'search', 'air_date', now() FROM programs WHERE service_id = $1 AND start_at = $2`,
		serviceID(), at(12, 0))
	require.NoError(t, err)
	episode := &dramalibrary.Episode{SeriesID: 9001, Season: 1, Number: 4}
	// 画面からの報告と同じく、ドラマ、アニメの順に足す。
	watch := func() {
		live := &animerecord.Target{ServiceID: new(serviceID()), RecordingID: nil}
		intervals := []*animerecord.Interval{interval(12, 0, 12, 7)}
		_, err := dramalibrary.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, live, intervals, f.clock.Now())
		require.NoError(t, err)
		_, err = f.service.Report(t.Context(), f.pool, f.inserter, f.alice.UserID, live, intervals)
		require.NoError(t, err)
		watched, err := dramalibrary.Watched(t.Context(), f.pool, f.alice.UserID, episode)
		require.NoError(t, err)
		require.True(t, watched)
	}

	watch()
	jobs := f.inserter.taken()
	require.Len(t, jobs, 1)
	require.NoError(t, f.service.Record(t.Context(), f.pool, &jobs[0], false))
	require.Equal(t, []string{annictThirdRecorded, annictFourthRecorded}, pendingRecords(t, f, f.alice.UserID))

	require.NoError(t, dramalibrary.SetWatched(t.Context(), f.pool, f.alice.UserID, episode, false, f.clock.Now()))
	var spans int
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT count(*) FROM anime_watch_progress WHERE user_id = $1`, f.alice.UserID).Scan(&spans))
	require.Zero(t, spans, "the played spans are deleted")
	watch()

	assert.Len(t, f.inserter.taken(), 1, "no more jobs")
	require.NoError(t, f.service.Record(t.Context(), f.pool, &jobs[0], false))
	records, _, _ := f.annict.snapshot()
	assert.Equal(t, []string{"E3", "E4"}, records, "each episode is sent once")
}
