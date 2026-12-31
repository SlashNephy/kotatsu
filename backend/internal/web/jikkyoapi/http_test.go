package jikkyoapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/jikkyoclient"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/jikkyo"
	"github.com/SlashNephy/kotatsu/internal/web/jikkyoapi"
)

const (
	// grServiceID は、実況のチャンネル (jk1) がある地上波のサービス。bsServiceID は、対応表にない BS のサービス。
	grServiceID = 3273601024
	bsServiceID = 400999
)

// recordedFrom は、テストの録画を始めた時刻を返す。
func recordedFrom() time.Time {
	return time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
}

type commentsFixture struct {
	pool     *pgxpool.Pool
	handler  http.Handler
	mux      http.Handler
	fake     *fakeJikkyo
	userID   uuid.UUID
	comments *jikkyoapi.CommentsHandler
	logs     *bytes.Buffer
}

// setJikkyo は、全体の設定とユーザーの設定で、実況を使うかどうかを決める。
func (f *commentsFixture) setJikkyo(t *testing.T, system, user bool) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), `INSERT INTO system_settings (id, recording_defaults, archive_retention_days, comment_sources, updated_at)
		VALUES (1, '{}', 30, CASE WHEN $1::boolean THEN ARRAY['nx_jikkyo'] ELSE '{}'::text[] END, $2) ON CONFLICT (id) DO UPDATE SET comment_sources = EXCLUDED.comment_sources`, system, recordedFrom())
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO user_settings (user_id, comment_sources, updated_at) VALUES ($1, CASE WHEN $2::boolean THEN ARRAY['nx_jikkyo'] ELSE '{}'::text[] END, $3)
		ON CONFLICT (user_id) DO UPDATE SET comment_sources = EXCLUDED.comment_sources`, f.userID, user, recordedFrom())
	require.NoError(t, err)
}

func newCommentsFixture(t *testing.T, kakolog string) *commentsFixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	_, err = pool.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10), ('BS', 'BS', 20)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES ($1, 32736, 1024, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', $3, $3),
		       ($2, 4, 999, 'こたつ BS', 'こたつ BS', 1, 'BS', 'BS01_0', $3, $3)`, grServiceID, bsServiceID, recordedFrom())
	require.NoError(t, err)

	fake, server := newFakeJikkyo(t, channelsJSON, kakolog)
	table, err := jikkyo.NewTable(nil, clock.Real{}, nil)
	require.NoError(t, err)
	client := jikkyoclient.NewClient(&jikkyoclient.ClientOptions{NXJikkyoURL: server.URL, KakologURL: server.URL, HTTPClient: httpclienttest.New(t), Clock: nil})
	// 今は、録画を始めて 40 分後。録画中の録画は、今までの過去ログを取得する。
	clk := clocktest.NewFake(recordedFrom().Add(40 * time.Minute))
	logs := new(bytes.Buffer)
	handler := jikkyoapi.NewCommentsHandler(pool, table, client, clk, slog.New(slog.NewTextHandler(logs, nil)))
	mux := http.NewServeMux()
	mux.Handle("GET /internal/media/recordings/{id}/"+jikkyoapi.CommentsFileName, handler)
	mux.Handle("GET /internal/media/recordings/{id}/"+jikkyoapi.OtherCommentsFileName, jikkyoapi.NewOtherCommentsHandler(handler))
	f := &commentsFixture{pool: pool, fake: fake, userID: id.New(), mux: mux, handler: nil, comments: handler, logs: logs}
	_, err = pool.Exec(t.Context(), `INSERT INTO users (id, username, display_name, role, created_at, updated_at) VALUES ($1, 'member', 'member', 'member', $2, $2)`,
		f.userID, recordedFrom())
	require.NoError(t, err)
	f.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), &auth.Principal{UserID: f.userID, Role: domain.RoleMember, SessionID: uuid.Nil(), AuthenticatedAt: recordedFrom(), OAuthClientID: ""})))
	})
	f.setJikkyo(t, true, true)

	return f
}

// recording は、録画を作る。until が nil なら録画中にする。
func (f *commentsFixture) recording(t *testing.T, serviceID int64, from time.Time, until *time.Time) uuid.UUID {
	t.Helper()

	recordingID := id.New()
	state := "completed"
	if until == nil {
		state = "recording"
	}
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, protected, recorded_from, recorded_until, created_at, updated_at)
		VALUES ($1, NULL, $2, NULL, '録画', '', $3, $3, $4, false, $3, $5, $3, $3)`, recordingID, serviceID, from, state, until)
	require.NoError(t, err)

	return recordingID
}

// segment は、録画に、startedAt に書き始めたセグメントの行を作る。
func (f *commentsFixture) segment(t *testing.T, recordingID uuid.UUID, startedAt time.Time) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'segment', 'main', $3, 0, $4, NULL, $4)`, id.New(), recordingID, recordingID.String()+".m2ts", startedAt)
	require.NoError(t, err)
}

type commentsBody struct {
	Channel *struct {
		ID string `json:"id"`
	} `json:"channel"`
	Origin   *time.Time `json:"origin"`
	Comments []struct {
		Time    float64 `json:"time"`
		Mail    string  `json:"mail"`
		Content string  `json:"content"`
	} `json:"comments"`
}

func TestCommentsHandler(t *testing.T) {
	t.Parallel()

	// 録画を始める 0.5 秒前、始めて 1.25 秒後、31 分後 (30 分で終えた録画では、終えた後) のコメント。
	kakolog := `{"packet":[
		{"chat":{"date":"1791633599","date_usec":"500000","mail":"184","user_id":"a:x","content":"始まる前"}},
		{"chat":{"date":"1791633601","date_usec":"250000","mail":"184 shita","user_id":"a:y","content":"始まった"}},
		{"chat":{"date":"1791635460","date_usec":"0","mail":"184","user_id":"a:z","content":"終わった後"}}]}`
	finished := recordedFrom().Add(30 * time.Minute)
	const (
		started       = "始まった"
		finishedCache = "private, max-age=600"
	)
	tests := []struct {
		name      string
		serviceID int64
		// from は、録画を始めた時刻。ゼロなら recordedFrom。
		from time.Time
		// segmentDelay は、録画を始めてから、最初のセグメントを書き始めるまでの時間。0 ならセグメントを作らない。
		segmentDelay time.Duration
		until        *time.Time
		wantChannel  string
		wantContents []string
		wantTimes    []float64
		wantQuery    string
		wantCache    string
	}{
		{
			name: "録画した時間帯のコメントを、録画の始まりからの秒で返す", serviceID: grServiceID, until: &finished,
			wantChannel: jkNHK, wantContents: []string{started}, wantTimes: []float64{1.25},
			wantQuery: "jk1?endtime=1791635400&format=json&starttime=1791633600", wantCache: finishedCache,
		},
		{
			name: "コメントの時刻は、最初のセグメントを書き始めた時刻からの秒にする", serviceID: grServiceID, until: &finished, segmentDelay: time.Second,
			wantChannel: jkNHK, wantContents: []string{started}, wantTimes: []float64{0.25},
			wantQuery: "jk1?endtime=1791635400&format=json&starttime=1791633601", wantCache: finishedCache,
		},
		{
			name: "録画中なら、今までのコメントを引き、使い回させない", serviceID: grServiceID, until: nil,
			wantChannel: jkNHK, wantContents: []string{started, "終わった後"}, wantTimes: []float64{1.25, 1860},
			wantQuery: "jk1?endtime=1791636000&format=json&starttime=1791633600", wantCache: "no-store",
		},
		{
			name: "録画を始めた時刻が今より後なら、過去ログ API に問い合わせず空の一覧を返す", serviceID: grServiceID, from: recordedFrom().Add(time.Hour), until: nil,
			wantChannel: "jk1", wantContents: []string{}, wantTimes: []float64{}, wantQuery: "", wantCache: "no-store",
		},
		{
			name: "実況のチャンネルがないサービスは、過去ログ API に問い合わせず空の一覧を返す", serviceID: bsServiceID, until: &finished,
			wantChannel: "", wantContents: []string{}, wantTimes: []float64{}, wantQuery: "", wantCache: finishedCache,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newCommentsFixture(t, kakolog)
			from := tt.from
			if from.IsZero() {
				from = recordedFrom()
			}
			recordingID := f.recording(t, tt.serviceID, from, tt.until)
			if tt.segmentDelay > 0 {
				f.segment(t, recordingID, from.Add(tt.segmentDelay))
			}
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet,
				"/internal/media/recordings/"+recordingID.String()+"/"+jikkyoapi.CommentsFileName, http.NoBody))

			require.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, tt.wantCache, rec.Header().Get("Cache-Control"))
			var body commentsBody
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			if tt.wantChannel == "" {
				assert.Nil(t, body.Channel)
				assert.Nil(t, body.Origin)
			} else {
				require.NotNil(t, body.Channel)
				assert.Equal(t, tt.wantChannel, body.Channel.ID)
				// 時刻の基準は、最初のセグメントを書き始めた時刻。セグメントがまだなければ、録画を始めた時刻。
				require.NotNil(t, body.Origin)
				assert.True(t, from.Add(tt.segmentDelay).Equal(*body.Origin), "origin = %s", body.Origin)
			}
			contents, times := make([]string, 0, len(body.Comments)), make([]float64, 0, len(body.Comments))
			for _, comment := range body.Comments {
				contents, times = append(contents, comment.Content), append(times, comment.Time)
			}
			assert.Equal(t, tt.wantContents, contents)
			assert.InDeltaSlice(t, tt.wantTimes, times, 1e-6)
			// ミュートに使うので、ユーザー ID も返す (#488)。
			if slices.Contains(tt.wantContents, "始まった") {
				assert.Contains(t, rec.Body.String(), `"userId":"a:y"`)
			}
			query := ""
			if q := f.fake.query.Load(); q != nil {
				query = *q
			}
			assert.Equal(t, tt.wantQuery, query)
		})
	}
}

func TestCommentsHandlerErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		kakolog    string
		recording  bool
		path       string
		wantStatus int
	}{
		{name: "録画がない", recording: false, path: id.New().String(), wantStatus: http.StatusNotFound},
		{name: "ID の形でない", recording: false, path: "not-a-uuid", wantStatus: http.StatusBadRequest},
		{name: "過去ログ API が理由を返す", kakolog: `{"error":"取得開始時刻または取得終了時刻が不正です。"}`, recording: true, wantStatus: http.StatusBadGateway},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newCommentsFixture(t, tt.kakolog)
			path := tt.path
			if tt.recording {
				finished := recordedFrom().Add(time.Hour)
				path = f.recording(t, grServiceID, recordedFrom(), &finished).String()
			}
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet,
				"/internal/media/recordings/"+path+"/"+jikkyoapi.CommentsFileName, http.NoBody))
			assert.Equal(t, tt.wantStatus, rec.Code)
		})
	}
}

// TestCommentsHandlerLogs は、過去ログを取得できなければ警告を記録し、画面が要求を取り消したための失敗は記録しないことを確認する。
func TestCommentsHandlerLogs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		cancel  bool
		wantLog bool
	}{
		{name: "過去ログ API の失敗", cancel: false, wantLog: true},
		{name: "取り消した要求", cancel: true, wantLog: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newCommentsFixture(t, `{"error":"取得できません。"}`)
			finished := recordedFrom().Add(time.Hour)
			recordingID := f.recording(t, grServiceID, recordedFrom(), &finished)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.cancel {
				on := func() { cancel() }
				f.fake.onKakolog.Store(&on)
			}
			f.handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, http.MethodGet,
				"/internal/media/recordings/"+recordingID.String()+"/"+jikkyoapi.CommentsFileName, http.NoBody))
			if tt.wantLog {
				assert.Contains(t, f.logs.String(), "level=WARN")
			} else {
				assert.Empty(t, f.logs.String())
			}
		})
	}
}

// TestCommentsHandlerOptIn は、全体の設定かユーザーの設定で実況を切っていれば、過去ログ API へ問い合わせないことを確認する (設計書 0.3、7.4)。
func TestCommentsHandlerOptIn(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		system       bool
		user         bool
		anonymous    bool
		wantStatus   int
		wantUpstream bool
	}{
		{name: "両方が有効", system: true, user: true, wantStatus: http.StatusOK, wantUpstream: true},
		{name: "全体の設定で切っている", system: false, user: true, wantStatus: http.StatusNotFound, wantUpstream: false},
		{name: "ユーザーの設定で切っている", system: true, user: false, wantStatus: http.StatusNotFound, wantUpstream: false},
		{name: "誰の要求か分からない", system: true, user: true, anonymous: true, wantStatus: http.StatusNotFound, wantUpstream: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newCommentsFixture(t, `{"packet":[]}`)
			f.setJikkyo(t, tt.system, tt.user)
			finished := recordedFrom().Add(time.Hour)
			recordingID := f.recording(t, grServiceID, recordedFrom(), &finished)
			handler := f.handler
			if tt.anonymous {
				handler = f.mux
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet,
				"/internal/media/recordings/"+recordingID.String()+"/"+jikkyoapi.CommentsFileName, http.NoBody))
			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, tt.wantUpstream, f.fake.query.Load() != nil)
		})
	}
}
