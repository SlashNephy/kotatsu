package graph_test

import (
	"bufio"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/persistedquery"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const (
	eventStream    = "text/event-stream"
	clientOutdated = `"code":"CLIENT_OUTDATED"`
	serverOutdated = `"code":"SERVER_OUTDATED"`
	unavailable    = `"code":"UNAVAILABLE"`
	depthExceeded  = `"code":"DEPTH_LIMIT_EXCEEDED"`
	// usernameBody と roleBody は、ログイン中のユーザーを返した応答の本文に含まれる文字列。
	usernameBody = `"username":"kotatsu"`
	roleBody     = `"role":"MEMBER"`
	// nullData は、gqlgen が実行せずに拒んだ応答の本文に含まれる文字列。
	nullData = `"data":null`
)

// register は、queries を DB に登録し、その tenban の対応表を返す。
func register(t *testing.T, pool *pgxpool.Pool, queries map[string]string) *graph.PersistedQueries {
	t.Helper()

	registeredAt, err := persistedquery.Register(t.Context(), pool, queries)
	require.NoError(t, err)

	return &graph.PersistedQueries{Bodies: queries, RegisteredAt: registeredAt, Path: ""}
}

// schemaWithout は、今のスキーマから、Query のフィールド queryField と Subscription のフィールド subscriptionField を除いたものを返す。
func schemaWithout(queryField, subscriptionField string) *ast.Schema {
	without := func(def *ast.Definition, name string) *ast.Definition {
		copied := *def
		copied.Fields = ast.FieldList{}
		for _, field := range def.Fields {
			if field.Name != name {
				copied.Fields = append(copied.Fields, field)
			}
		}

		return &copied
	}
	schema := *graph.Schema()
	schema.Query = without(schema.Query, queryField)
	schema.Subscription = without(schema.Subscription, subscriptionField)
	schema.Types = maps.Clone(schema.Types)
	schema.Types[schema.Query.Name] = schema.Query
	schema.Types[schema.Subscription.Name] = schema.Subscription

	return &schema
}

// behind は、f と同じユーザーのまま、f のサーバーの手前に、別のバージョンの tenban としての ID の解決を置いた fixture を返す。
func (f *fixture) behind(t *testing.T, own *graph.PersistedQueries, pool *pgxpool.Pool, schema *ast.Schema) *fixture {
	t.Helper()

	server := httptest.NewServer(graph.ResolvePersistedQueries(f.server.Config.Handler, own, pool, schema))
	t.Cleanup(server.Close)
	copied := *f
	copied.server = server

	return &copied
}

// first は、リクエストを送り、ステータスと、応答の最初の行を返す。SSE では、最初のイベントの行を返す。終わらない subscription にも使う。
func (f *fixture) first(t *testing.T, accept, body string) (int, string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, f.server.URL+"/graphql", strings.NewReader(body))
	require.NoError(t, err)
	r.Header.Set("Content-Type", contentTypeJSON)
	r.Header.Set("Accept", accept)
	r.Header.Set("Cookie", auth.CookieName+"="+f.token)
	resp, err := httpclienttest.New(t).Do(r)
	require.NoError(t, err)
	defer func() {
		_ = resp.Body.Close()
	}()
	isStream := strings.Contains(resp.Header.Get("Content-Type"), eventStream)
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		if line := scanner.Text(); !isStream || strings.HasPrefix(line, "data: ") {
			return resp.StatusCode, line
		}
	}
	require.NoError(t, scanner.Err())

	return resp.StatusCode, ""
}

func documentBody(id string) string {
	return `{"documentId":"` + id + `","variables":{}}`
}

// TestPersistedQueriesDuringRollingUpdate は、対応表とスキーマの違う新旧の tenban を同じ DB につなぎ、
// 新旧の画面の ID を、どちらの tenban でも扱えることを確認する (#2830)。subscription のエラーも、200 でなくエラーのステータスで返す。
//
// スキーマの違いは、今のスキーマから、旧 tenban では新しいフィールドを、新 tenban では消したフィールドを除いて作る。
func TestPersistedQueriesDuringRollingUpdate(t *testing.T) {
	t.Parallel()

	const (
		removedID = "old-removed"
		addedID   = "new-added"
		unknownID = "not-registered"
	)
	oldQueries := map[string]string{
		"old":             "query OldQuery { viewer { username } }",
		removedID:         "query OldRemovedQuery { timeZone }",
		"old-sub":         "subscription OldSubscription { viewerSettingsChanged }",
		"old-sub-removed": "subscription OldRemovedSubscription { unreadNotificationCount }",
	}
	newQueries := map[string]string{
		"new":           "query NewQuery { viewer { username role } }",
		addedID:         "query NewAddedQuery { version { version } }",
		"new-sub":       "subscription NewSubscription { version: viewerSettingsChanged }",
		"new-sub-added": "subscription NewAddedSubscription { playersChanged }",
	}
	const (
		oldTenban = "old"
		newTenban = "new"
	)
	tests := []struct {
		name string
		// rollback は、新 tenban の後に旧 tenban が登録し直したこと (前のバージョンに戻したとき)。
		rollback   bool
		tenban     string
		accept     string
		id         string
		wantStatus int
		wantBody   string
	}{
		{name: "旧画面のクエリを、旧 tenban が実行する", tenban: oldTenban, accept: contentTypeJSON, id: removedID, wantStatus: http.StatusOK, wantBody: `"timeZone":"UTC"`},
		{name: "旧画面のクエリを、新 tenban が実行する", tenban: newTenban, accept: contentTypeJSON, id: "old", wantStatus: http.StatusOK, wantBody: usernameBody},
		{name: "新画面のクエリを、旧 tenban が実行する", tenban: oldTenban, accept: contentTypeJSON, id: "new", wantStatus: http.StatusOK, wantBody: roleBody},
		{name: "消したフィールドを使う旧画面には、新 tenban が読み込み直しを求める", tenban: newTenban, accept: contentTypeJSON, id: removedID, wantStatus: http.StatusBadRequest, wantBody: clientOutdated},
		{name: "足したフィールドを使う新画面には、旧 tenban が送り直しを求める", tenban: oldTenban, accept: contentTypeJSON, id: addedID, wantStatus: http.StatusServiceUnavailable, wantBody: serverOutdated},
		{name: "旧画面の subscription を、新 tenban が流す", tenban: newTenban, accept: eventStream, id: "old-sub", wantStatus: http.StatusOK, wantBody: `"viewerSettingsChanged":0`},
		{name: "新画面の subscription を、旧 tenban が流す", tenban: oldTenban, accept: eventStream, id: "new-sub", wantStatus: http.StatusOK, wantBody: `"version":0`},
		{name: "消したフィールドの subscription には、新 tenban が読み込み直しを求める", tenban: newTenban, accept: eventStream, id: "old-sub-removed", wantStatus: http.StatusBadRequest, wantBody: clientOutdated},
		{name: "足したフィールドの subscription には、旧 tenban が送り直しを求める", tenban: oldTenban, accept: eventStream, id: "new-sub-added", wantStatus: http.StatusServiceUnavailable, wantBody: serverOutdated},
		{name: "どの tenban も登録していない ID には、読み込み直しを求める", tenban: newTenban, accept: contentTypeJSON, id: unknownID, wantStatus: http.StatusBadRequest, wantBody: clientOutdated},
		{name: "どの tenban も登録していない ID の subscription にも、読み込み直しを求める", tenban: oldTenban, accept: eventStream, id: unknownID, wantStatus: http.StatusBadRequest, wantBody: clientOutdated},
		{name: "前のバージョンに戻した後の新画面には、読み込み直しを求める", rollback: true, tenban: oldTenban, accept: contentTypeJSON, id: addedID, wantStatus: http.StatusBadRequest, wantBody: clientOutdated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// 変更の通知は、subscription を流す場面でだけ見張る。
			f := newFixtureWith(t, nil, tt.accept == eventStream && tt.wantStatus == http.StatusOK)
			oldOwn := register(t, f.pool, oldQueries)
			newOwn := register(t, f.pool, newQueries)
			if tt.rollback {
				oldOwn = register(t, f.pool, oldQueries)
			}
			server := f.behind(t, oldOwn, f.pool, schemaWithout("version", "playersChanged"))
			if tt.tenban == newTenban {
				server = f.behind(t, newOwn, f.pool, schemaWithout("timeZone", "unreadNotificationCount"))
			}
			status, got := server.first(t, tt.accept, documentBody(tt.id))
			assert.Equal(t, tt.wantStatus, status, got)
			assert.Contains(t, got, tt.wantBody)
		})
	}
}

// TestPersistedQueryRequests は、画面のハンドラーが、ID を送るリクエストだけを、内部のハンドラーと同じ制限で実行することを確認する。
// 拒否するときの応答は、SSE を求めるリクエストでも変わらない。
func TestPersistedQueryRequests(t *testing.T) {
	t.Parallel()

	const (
		ownID        = "own"
		ownSearchID  = "own-search"
		ownHeavyID   = "own-heavy"
		ownLongID    = "own-long"
		otherID      = "other"
		otherHeavyID = "other-heavy"
		otherLongID  = "other-long"
	)
	heavy := "{ " + strings.Repeat("ALIAS: searchPrograms(conditions: {}) { pageInfo { hasNextPage } } ", 4) + "}"
	for _, alias := range []string{"a", "b", "c", "d"} {
		heavy = strings.Replace(heavy, "ALIAS", alias, 1)
	}
	long := "{" + strings.Repeat("__typename ", graph.MaxQueryTokens) + "}"
	own := map[string]string{
		ownID:       "query OwnQuery { viewer { username } }",
		ownSearchID: "query OwnSearchQuery($id: ID!) { node(id: $id) { __typename } viewer { username } }",
		ownHeavyID:  heavy,
		ownLongID:   long,
	}
	other := map[string]string{
		otherID:      "query OtherQuery { viewer { role } }",
		otherHeavyID: heavy + " ",
		otherLongID:  long + " ",
	}
	tests := []struct {
		name       string
		maxDepth   int
		body       string
		wantStatus int
		wantBody   string
	}{
		{name: "自分の対応表の ID", body: documentBody(ownID), wantStatus: http.StatusOK, wantBody: usernameBody},
		{name: "variables を省いた ID", body: `{"documentId":"own"}`, wantStatus: http.StatusOK, wantBody: usernameBody},
		{name: "変数を渡す ID", body: `{"documentId":"own-search","variables":{"id":"` + graph.GlobalID("Rule", uuid.New().String()) + `"}}`, wantStatus: http.StatusOK, wantBody: usernameBody},
		{name: "変数の誤りは、本文を送ったときと同じく検証のエラーにする", body: documentBody(ownSearchID), wantStatus: http.StatusUnprocessableEntity, wantBody: validationFailed},
		{name: "本文にない操作の名前を渡すと、本文を送ったときと同じく検証のエラーにする", body: `{"documentId":"own","operationName":"Other"}`, wantStatus: http.StatusUnprocessableEntity, wantBody: validationFailed},
		{name: "DB から引いた ID", body: documentBody(otherID), wantStatus: http.StatusOK, wantBody: roleBody},
		{name: "本文だけを送ると拒否する", body: viewerQuery, wantStatus: http.StatusBadRequest, wantBody: badUserInput},
		{name: "ログイン中でも、スキーマの公開のクエリを受け付けない", body: introspectionQuery, wantStatus: http.StatusBadRequest, wantBody: badUserInput},
		{name: "ID と本文の両方を送ると拒否する", body: `{"documentId":"own","query":"{ timeZone }"}`, wantStatus: http.StatusBadRequest, wantBody: badUserInput},
		{name: "名前の大文字と小文字を変えても、本文を紛れ込ませられない", body: `{"documentId":"own","Query":"{ timeZone }"}`, wantStatus: http.StatusBadRequest, wantBody: badUserInput},
		{name: "空の ID", body: documentBody(""), wantStatus: http.StatusBadRequest, wantBody: clientOutdated},
		{name: "NUL を含む ID", body: documentBody(`\u0000`), wantStatus: http.StatusBadRequest, wantBody: clientOutdated},
		{name: "文字列でない ID", body: `{"documentId":1}`, wantStatus: http.StatusBadRequest, wantBody: badUserInput},
		{name: "JSON でないリクエスト", body: `{`, wantStatus: http.StatusBadRequest, wantBody: badUserInput},
		{name: "空のリクエスト", body: "", wantStatus: http.StatusBadRequest, wantBody: badUserInput},
		{name: "大きすぎるリクエスト", body: `{"documentId":"` + strings.Repeat("a", 1<<20) + `"}`, wantStatus: http.StatusRequestEntityTooLarge, wantBody: badUserInput},
		// gqlgen は、先頭の JSON の値だけを読み、documentId を知らない。次の 2 つをそのまま渡すと、本文を実行してしまう。
		{name: "JSON の後ろに文字を付けても、本文を実行しない", body: viewerQuery + "x", wantStatus: http.StatusBadRequest, wantBody: badUserInput},
		{name: "文字列でない ID を付けても、本文を実行しない", body: `{"documentId":1,"query":"{ viewer { username } }"}`, wantStatus: http.StatusBadRequest, wantBody: badUserInput},
		{name: "深さの上限を、自分の対応表の ID でも確認する", maxDepth: 1, body: documentBody(ownID), wantStatus: http.StatusOK, wantBody: depthExceeded},
		{name: "深さの上限を、DB から引いた ID でも確認する", maxDepth: 1, body: documentBody(otherID), wantStatus: http.StatusOK, wantBody: depthExceeded},
		{name: "複雑度の上限を、自分の対応表の ID でも確認する", body: documentBody(ownHeavyID), wantStatus: http.StatusOK, wantBody: complexityLimitExceeded},
		{name: "複雑度の上限を、DB から引いた ID でも確認する", body: documentBody(otherHeavyID), wantStatus: http.StatusOK, wantBody: complexityLimitExceeded},
		{name: "字句の数の上限を、自分の対応表の ID でも確認する", body: documentBody(ownLongID), wantStatus: http.StatusUnprocessableEntity, wantBody: parseFailed},
		{name: "字句の数の上限を、DB から引いた ID でも確認する", body: documentBody(otherLongID), wantStatus: http.StatusBadRequest, wantBody: clientOutdated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			opts := &graph.Options{MaxDepth: tt.maxDepth, PersistedQueries: &graph.PersistedQueries{Bodies: own, RegisteredAt: time.Now().Add(time.Hour)}}
			f := newFixture(t, opts)
			register(t, f.pool, other)
			status, got := f.do(t, request{path: screenPath, method: http.MethodPost, contentType: contentTypeJSON, body: tt.body, loggedIn: true})
			assert.Equal(t, tt.wantStatus, status, got)
			assert.Contains(t, got, tt.wantBody)
			if tt.wantBody != badUserInput {
				return
			}
			status, got = f.do(t, request{path: screenPath, method: http.MethodPost, contentType: contentTypeJSON, accept: eventStream, body: tt.body, loggedIn: true})
			assert.Equal(t, tt.wantStatus, status, got)
			assert.Contains(t, got, tt.wantBody)
		})
	}
}

// TestPersistedQueriesWhileDatabaseIsDown は、DB に届かない間も、自分の対応表の ID と、前に引いた ID を解決でき、
// ほかの ID には、送り直せば通ることを伝えることを確認する。
func TestPersistedQueriesWhileDatabaseIsDown(t *testing.T) {
	t.Parallel()

	const notFoundYetID = "not-found-yet"
	f := newFixture(t, nil)
	register(t, f.pool, map[string]string{"found": "{ viewer { role } }", notFoundYetID: "{ viewer { id } }"})
	own := register(t, f.pool, map[string]string{"own": "{ viewer { username } }"})
	db := databasetest.NewSwitch(t, f.pool)
	server := f.behind(t, own, db.Pool, graph.Schema())
	status, got := server.first(t, contentTypeJSON, documentBody("found"))
	require.Equal(t, http.StatusOK, status, got)
	db.Down()

	tests := []struct {
		name       string
		accept     string
		id         string
		wantStatus int
		wantBody   string
	}{
		{name: "自分の対応表の ID", accept: contentTypeJSON, id: "own", wantStatus: http.StatusOK, wantBody: usernameBody},
		{name: "前に引いた ID", accept: contentTypeJSON, id: "found", wantStatus: http.StatusOK, wantBody: roleBody},
		{name: "まだ引いていない ID", accept: contentTypeJSON, id: notFoundYetID, wantStatus: http.StatusServiceUnavailable, wantBody: unavailable},
		{name: "まだ引いていない ID の subscription", accept: eventStream, id: notFoundYetID, wantStatus: http.StatusServiceUnavailable, wantBody: unavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			status, got := server.first(t, tt.accept, documentBody(tt.id))
			assert.Equal(t, tt.wantStatus, status, got)
			assert.Contains(t, got, tt.wantBody)
			assert.True(t, json.Valid([]byte(got)))
		})
	}
}

// TestPersistedQueriesFile は、開発のときに、対応表にない ID をファイルから探し、書き直された後の内容を使うことを確認する (#2864)。
func TestPersistedQueriesFile(t *testing.T) {
	t.Parallel()

	const addedID = "added"
	tests := []struct {
		name       string
		file       string
		id         string
		wantStatus int
		wantBody   string
	}{
		{name: "ファイルに足した ID", file: `{"added":"query AddedQuery { viewer { role } }"}`, id: addedID, wantStatus: http.StatusOK, wantBody: roleBody},
		{name: "ファイルにない ID は、DB から探す", file: `{}`, id: "registered", wantStatus: http.StatusOK, wantBody: usernameBody},
		{name: "ファイルにも DB にもない ID", file: `{}`, id: addedID, wantStatus: http.StatusBadRequest, wantBody: clientOutdated},
		{name: "今のスキーマで実行できない本文には、送り直しを求める", file: `{"added":"query AddedQuery { nope }"}`, id: addedID, wantStatus: http.StatusServiceUnavailable, wantBody: serverOutdated},
		{name: "書き直している途中のファイルには、送り直しを求める", file: `{"added":`, id: addedID, wantStatus: http.StatusServiceUnavailable, wantBody: serverOutdated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "queries.json")
			require.NoError(t, os.WriteFile(path, []byte(`{}`), 0o600))
			f := newFixture(t, nil)
			own := register(t, f.pool, map[string]string{"registered": "{ viewer { username } }"})
			server := f.behind(t, &graph.PersistedQueries{Bodies: map[string]string{}, RegisteredAt: own.RegisteredAt, Path: path}, f.pool, graph.Schema())
			status, got := server.first(t, contentTypeJSON, documentBody(addedID))
			require.Equal(t, http.StatusBadRequest, status, got)

			require.NoError(t, os.WriteFile(path, []byte(tt.file), 0o600))
			status, got = server.first(t, contentTypeJSON, documentBody(tt.id))
			assert.Equal(t, tt.wantStatus, status, got)
			assert.Contains(t, got, tt.wantBody)
		})
	}
}
