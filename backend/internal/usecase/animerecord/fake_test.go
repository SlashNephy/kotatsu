package animerecord_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// モックの API が答える操作と、変数の名前。
const (
	opCreateRecord = "createRecord"
	opUpdateStatus = "updateStatus"
	opSaveEntry    = "SaveMediaListEntry"
	opEpisodes     = "episodes"
	opSearchWorks  = "searchWorks"
	opMedia        = "Media"
	keyProgress    = "progress"
	keyStatus      = "status"
	keyMediaID     = "mediaId"
	// opAniListViewer は、AniList のトークンの持ち主を取得する操作。Annict の viewer と大文字で分ける。
	opAniListViewer = "Viewer"
	opAnnictViewer  = "viewer"
	// opViewerRecords は、Annict のトークンの持ち主の、最近の記録を取得する操作。
	opViewerRecords = "records(first"
	// opLibrary と opMediaLists は、Annict と AniList の見たいリストを取得する操作 (#928)。
	opLibrary    = "libraryEntries"
	opMediaLists = "MediaListCollection"
	// opFollowing と opFollowingList は、Annict と AniList のフォロー中のユーザーの視聴状況を取得する操作 (#1372)。
	opFollowing     = "following"
	opFollowingList = "mediaList"
	// opFollowingWatching、opFollowingUsers、opWatchingList は、フォロー中のユーザーが見ている作品を取得する操作 (#1968)。
	// Annict の viewer.following と、AniList の Page.following と Page.mediaList に、別名を付けて見分ける。
	opFollowingWatching = "followingWatching"
	opFollowingUsers    = "followingUsers"
	opWatchingList      = "watchingList"
	// モックのフォロー中のユーザーの視聴状況の、項目の名前。
	keyName      = "name"
	keyAnnictID  = "annictId"
	keyEndCursor = "endCursor"
	keyWatching  = "watching"
	keyUser      = "user"
	keyHasNext   = "hasNextPage"
	keyPageInfo  = "pageInfo"
	// fakeAniListUserID は、モックの AniList のトークンの持ち主の ID。
	fakeAniListUserID = 77
	keyNodes          = "nodes"
	keyUsername       = "username"
	keyTitle          = "title"
	keyLarge          = "large"
	keyMedia          = "media"
	keyRomaji         = "romaji"
	keyPage           = "Page"
)

// fakeListEntry は、モックの見たいリストの作品。Status は、Annict なら WANNA_WATCH などの状態、AniList なら PLANNING などのリストの状態。
type fakeListEntry struct {
	ID     int32
	Title  string
	Status string
	// Next は、Annict の次に見るエピソード。Progress は、AniList の見終えた話数。
	Next     *fakeEpisode
	Progress *int
	// Episodes は全話数、Season と SeasonYear は放送の時期 (記録先の名前のまま)、Image は画像の URL。空なら返さない。
	Episodes   *int
	Season     string
	SeasonYear int
	Image      string
}

// orNull は、空の値を、GraphQL の null として返す。
func orNull[T comparable](value T) any {
	var zero T
	if value == zero {
		return nil
	}

	return value
}

// fakeEpisode は、モックの Annict のエピソード。
type fakeEpisode struct {
	ID         string  `json:"id"`
	AnnictID   int32   `json:"annictId"`
	Number     *int    `json:"number"`
	NumberText *string `json:"numberText"`
	Title      *string `json:"title"`
}

// fakeWork は、モックの Annict の作品。
type fakeWork struct {
	AnnictID   int32
	NoEpisodes bool
	Status     *string
	Episodes   []fakeEpisode
}

// fakeEntry は、モックの AniList のリストの項目。
type fakeEntry struct {
	Progress int
	Status   *string
}

// fakeService は、Annict と AniList の OAuth と GraphQL の API を真似る。本物には問い合わせない。
type fakeService struct {
	t      *testing.T
	server *httptest.Server

	mu sync.Mutex
	// codes は、受け付ける認可コードから、発行するトークンへのテーブル。
	codes map[string]string
	// verifiers は、トークンの引き換えで受け取った code_verifier。
	verifiers []string
	// revoked は、取り消したトークン。
	revoked []string
	// works は、Annict の作品。
	works map[int32]*fakeWork
	// records は、Annict で記録したエピソードの ID。
	records []string
	// statuses は、Annict で変えた作品の状態 (作品の ID: 状態)。
	statuses []string
	// media は、AniList の作品の ID から、話数へのテーブル。entries は、リストの項目。
	media   map[int32]*int
	entries map[int32]*fakeEntry
	// saves は、AniList に送った SaveMediaListEntry の変数。
	saves []map[string]any
	// recordedAt は、records の記録を付けた日時。now が返す日時を使う。
	recordedAt []time.Time
	now        func() time.Time
	// failures は、GraphQL の操作の名前ごとに、あと何回 500 を返すか。
	failures map[string]int
	// lost は、GraphQL の操作の名前ごとに、あと何回、操作を済ませてから 502 を返すか。応答だけが失われた場合を真似る。
	lost map[string]int
	// refused は、403 で拒む GraphQL の操作の名前。トークンに権限がない場合を真似る。
	refused map[string]bool
	// tokens は、GraphQL で受け付けるトークン。
	tokens map[string]bool
	// hooks は、GraphQL の操作の名前ごとに、答える前に呼ぶ関数。ジョブの途中で何かを起こすのに使う。
	hooks map[string]func()
	// list は、見たいリストの作品。pageSize ずつ返す (0 なら 1 ページで返す)。
	list     []fakeListEntry
	pageSize int
	// rateLimits は、GraphQL の操作の名前ごとに、あと何回 429 を返すか。retryAfter は、そのときの Retry-After。
	rateLimits map[string]int
	retryAfter string
	// listRequests は、見たいリストを引いた回数。listVariables は、そのときの変数。
	listRequests  int
	listVariables []map[string]any
	// following は、フォロー中のユーザーの視聴状況。followingPageSize ずつ返す (0 なら 1 ページで返す)。
	following         []fakeFollowing
	followingPageSize int
	// followingRequests は、視聴状況を引いた回数。
	followingRequests int
}

// fakeFollowing は、モックのフォロー中のユーザーの、1 作品の状態。Status は、Annict なら WATCHING など、AniList なら CURRENT など。
type fakeFollowing struct {
	Username string
	Name     string
	Avatar   string
	WorkID   int32
	Status   string
	Progress int
	Score    float64
	Notes    string
	Episodes int
	// Title は、作品名。フォロー中のユーザーが見ている作品 (#1968) で返す。
	Title string
}

func newFakeService(t *testing.T) *fakeService {
	t.Helper()
	f := &fakeService{
		t: t, codes: map[string]string{}, works: map[int32]*fakeWork{}, media: map[int32]*int{}, entries: map[int32]*fakeEntry{},
		now: testNow, failures: map[string]int{}, lost: map[string]int{}, refused: map[string]bool{}, tokens: map[string]bool{}, hooks: map[string]func(){},
		list: []fakeListEntry{}, pageSize: 0, rateLimits: map[string]int{}, listVariables: []map[string]any{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/token", f.token)
	mux.HandleFunc("POST /api/v2/oauth/token", f.token)
	mux.HandleFunc("POST /oauth/revoke", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.revoked = append(f.revoked, r.FormValue("token"))
		_, _ = w.Write([]byte(`{}`))
	})
	mux.HandleFunc("POST /graphql", f.graphql)
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)

	return f
}

func (f *fakeService) token(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	token, ok := f.codes[r.FormValue("code")]
	if !ok || r.FormValue("code_verifier") == "" || r.FormValue("client_secret") != "secret" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))

		return
	}
	f.verifiers = append(f.verifiers, r.FormValue("code_verifier"))
	f.tokens[token] = true
	w.Header().Set("Content-Type", "application/json")
	f.write(w, map[string]any{"access_token": token, "token_type": "bearer"})
}

func (f *fakeService) graphql(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")] {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"errors":[{"message":"unauthorized"}]}`))

		return
	}
	var req struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)

		return
	}
	operation := operationOf(req.Query)
	if f.rateLimits[operation] > 0 {
		f.rateLimits[operation]--
		if f.retryAfter != "" {
			w.Header().Set("Retry-After", f.retryAfter)
		}
		w.WriteHeader(http.StatusTooManyRequests)

		return
	}
	if f.refused[operation] {
		w.WriteHeader(http.StatusForbidden)

		return
	}
	if f.failures[operation] > 0 {
		f.failures[operation]--
		w.WriteHeader(http.StatusInternalServerError)

		return
	}
	data, ok := f.resolveFollowingWatching(operation, req.Variables)
	if !ok {
		data = f.resolve(operation, req.Variables)
	}
	if hook, ok := f.hooks[operation]; ok {
		hook()
	}
	if f.lost[operation] > 0 {
		f.lost[operation]--
		w.WriteHeader(http.StatusBadGateway)

		return
	}
	w.Header().Set("Content-Type", "application/json")
	f.write(w, map[string]any{"data": data})
}

// write は、v を JSON で書く。
func (f *fakeService) write(w http.ResponseWriter, v any) {
	if err := json.NewEncoder(w).Encode(v); err != nil {
		f.t.Errorf("failed to write the response: %v", err)
	}
}

// number は、JSON の数を int32 にする。数でなければ 0 にする。
func number(value any) int32 {
	n, _ := value.(float64)

	return int32(n)
}

// text は、JSON の文字列を返す。文字列でなければ空にする。
func text(value any) string {
	s, _ := value.(string)

	return s
}

// operationOf は、query から、モックの API が答える操作を決める。
func operationOf(query string) string {
	for _, operation := range []string{
		opViewerRecords, opLibrary, opMediaLists, opFollowingWatching, opFollowingUsers, opWatchingList, opFollowing + "(", opFollowingList + "(", opCreateRecord, opUpdateStatus, opSaveEntry, opEpisodes + "(", opSearchWorks, opMedia + "(", opAniListViewer, opAnnictViewer,
	} {
		if strings.Contains(query, operation) {
			return strings.TrimSuffix(operation, "(")
		}
	}

	return ""
}

// resolveViewer は、トークンの持ち主の名前か、Annict の記録 (新しい順) を返す。
func (f *fakeService) resolveViewer(operation string) any {
	switch operation {
	case opAnnictViewer:
		return map[string]any{opAnnictViewer: map[string]any{keyUsername: "annict-user"}}
	case opAniListViewer:
		return map[string]any{opAniListViewer: map[string]any{"id": fakeAniListUserID, "name": "anilist-user"}}
	}
	nodes := []any{}
	for i, id := range slices.Backward(f.records) {
		nodes = append(nodes, map[string]any{"createdAt": f.recordedAt[i].Format(time.RFC3339), "episode": map[string]any{"id": id}})
	}

	return map[string]any{opAnnictViewer: map[string]any{"records": map[string]any{keyNodes: nodes}}}
}

func (f *fakeService) resolve(operation string, variables map[string]any) any {
	switch operation {
	case opViewerRecords, opAnnictViewer, opAniListViewer:
		return f.resolveViewer(operation)
	case opLibrary, opMediaLists:
		return f.listPage(operation, variables)
	case opFollowing:
		return f.followingPage(variables)
	case opFollowingList:
		return f.followingListPage(variables)
	case opSearchWorks, opEpisodes:
		nodes := []any{}
		ids, _ := variables["ids"].([]any)
		for _, raw := range ids {
			work, ok := f.works[number(raw)]
			if !ok {
				continue
			}
			node := map[string]any{"id": "W" + jsonID(work.AnnictID), "annictId": work.AnnictID, "noEpisodes": work.NoEpisodes, "viewerStatusState": work.Status}
			if operation == opEpisodes {
				node = map[string]any{opEpisodes: map[string]any{"nodes": work.Episodes, "pageInfo": map[string]any{"hasNextPage": false, "endCursor": nil}}}
			}
			nodes = append(nodes, node)
		}

		return map[string]any{"searchWorks": map[string]any{"nodes": nodes}}
	case opCreateRecord:
		f.records = append(f.records, text(variables["episodeId"]))
		f.recordedAt = append(f.recordedAt, f.now())

		return map[string]any{"createRecord": map[string]any{"record": map[string]any{"id": "R1"}}}
	case opUpdateStatus:
		f.statuses = append(f.statuses, text(variables["workId"])+":"+text(variables["state"]))

		return map[string]any{"updateStatus": map[string]any{"work": map[string]any{"id": variables["workId"]}}}
	case opMedia:
		id := number(variables["id"])
		episodes, ok := f.media[id]
		if !ok {
			return map[string]any{opMedia: nil}
		}
		var entry any
		if e, ok := f.entries[id]; ok {
			entry = map[string]any{keyProgress: e.Progress, keyStatus: e.Status}
		}

		return map[string]any{opMedia: map[string]any{"id": id, "siteUrl": nil, opEpisodes: episodes, "mediaListEntry": entry}}
	case opSaveEntry:
		f.saves = append(f.saves, variables)
		id := number(variables[keyMediaID])
		entry, ok := f.entries[id]
		if !ok {
			entry = &fakeEntry{Progress: 0, Status: nil}
			f.entries[id] = entry
		}
		if progress, ok := variables[keyProgress].(float64); ok {
			entry.Progress = int(progress)
		}
		if status, ok := variables[keyStatus].(string); ok {
			entry.Status = &status
		}

		return map[string]any{opSaveEntry: map[string]any{"id": 1, keyProgress: entry.Progress, keyStatus: entry.Status}}
	default:
		f.t.Errorf("unexpected GraphQL operation %q", operation)

		return nil
	}
}

func jsonID(id int32) string {
	return strconv.FormatInt(int64(id), 10)
}

// snapshot は、記録した内容 (Annict の記録、作品の状態、AniList に送った変数) を、ロックを取ってからコピーする。
func (f *fakeService) snapshot() ([]string, []string, []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]string{}, f.records...), append([]string{}, f.statuses...), append([]map[string]any{}, f.saves...)
}

// listPage は、見たいリストの 1 ページを返す。Annict は after の cursor (返した数) で、AniList は chunk の番号で続きを取得する。
func (f *fakeService) listPage(operation string, variables map[string]any) any {
	f.listRequests++
	f.listVariables = append(f.listVariables, variables)
	size := f.pageSize
	if size <= 0 {
		size = len(f.list)
	}
	start := 0
	if operation == opLibrary {
		if after, ok := variables["after"].(string); ok {
			start, _ = strconv.Atoi(after)
		}
	} else {
		if n := int(number(variables["chunk"])); n > 1 {
			start = (n - 1) * size
		}
		if number(variables["userId"]) != fakeAniListUserID {
			f.t.Errorf("unexpected AniList user %v", variables["userId"])
		}
	}
	end := min(start+size, len(f.list))
	start = min(start, end)
	hasNext := end < len(f.list)
	if operation == opLibrary {
		nodes := make([]any, 0, end-start)
		for _, entry := range f.list[start:end] {
			var image any
			if entry.Image != "" {
				image = map[string]any{"recommendedImageUrl": entry.Image}
			}
			nodes = append(nodes, map[string]any{
				"status": map[string]any{"state": entry.Status}, "nextEpisode": entry.Next,
				"work": map[string]any{
					"annictId": entry.ID, keyTitle: entry.Title, "seasonYear": orNull(entry.SeasonYear), "seasonName": orNull(entry.Season),
					"episodesCount": entry.Episodes, "image": image,
				},
			})
		}

		return map[string]any{opAnnictViewer: map[string]any{opLibrary: map[string]any{
			keyNodes: nodes, keyPageInfo: map[string]any{keyHasNext: hasNext, keyEndCursor: strconv.Itoa(end)},
		}}}
	}
	entries := []any{}
	for _, entry := range f.list[start:end] {
		var cover any
		if entry.Image != "" {
			// AniList は、大きさの違う画像を返す。高画質の extraLarge を選ぶことを確認するため、large は別の URL にする (#1315)。
			cover = map[string]any{"extraLarge": entry.Image, keyLarge: entry.Image + "?medium"}
		}
		entries = append(entries, map[string]any{"status": entry.Status, "progress": entry.Progress, keyMedia: map[string]any{
			"id": entry.ID, keyTitle: map[string]any{"native": entry.Title, keyRomaji: keyRomaji},
			"episodes": entry.Episodes, "season": orNull(entry.Season), "seasonYear": orNull(entry.SeasonYear), "coverImage": cover,
		}})
	}

	return map[string]any{opMediaLists: map[string]any{"hasNextChunk": hasNext, "lists": []any{map[string]any{"entries": entries}}}}
}

// setList は、見たいリストの作品と、1 ページの数を、ロックを取ってから変える。
func (f *fakeService) setList(list []fakeListEntry, pageSize int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list, f.pageSize = list, pageSize
}

// failNext は、操作 operation に、次の n 回、状態コード status を返させる。
func (f *fakeService) failNext(operation string, status, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if status == http.StatusTooManyRequests {
		f.rateLimits[operation] = n

		return
	}
	f.failures[operation] = n
}

// requests は、見たいリストを引いた回数を返す。
func (f *fakeService) requests() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.listRequests
}

// rateLimitWith は、操作 operation に、次の 1 回、Retry-After に value を付けて 429 を返させる。
func (f *fakeService) rateLimitWith(operation, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rateLimits[operation] = 1
	f.retryAfter = value
}

// setFollowing は、フォロー中のユーザーの視聴状況を変える。
func (f *fakeService) setFollowing(following []fakeFollowing, pageSize int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.following, f.followingPageSize = following, pageSize
}

// followingCount は、視聴状況を引いた回数を返す。
func (f *fakeService) followingCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.followingRequests
}

// window は、offset から pageSize 件を切り出す範囲と、続きがあるかどうかを返す。pageSize が 0 なら、すべてを返す。
func window(total, offset, pageSize int) (int, bool) {
	if pageSize == 0 || offset+pageSize >= total {
		return total, false
	}

	return offset + pageSize, true
}

// followingPage は、Annict の viewer.following の 1 ページを返す。作品に状態を付けていない人も、本物と同じく返す。
func (f *fakeService) followingPage(variables map[string]any) any {
	f.followingRequests++
	offset, _ := strconv.Atoi(text(variables["cursor"]))
	end, hasNext := window(len(f.following), offset, f.followingPageSize)
	requested := map[int32]bool{}
	ids, _ := variables["workIds"].([]any)
	for _, raw := range ids {
		requested[number(raw)] = true
	}
	nodes := make([]any, 0, end-offset)
	for _, user := range f.following[offset:end] {
		node := map[string]any{keyName: user.Name, keyUsername: user.Username, "avatarUrl": orNull(user.Avatar)}
		for alias, state := range map[string]string{
			"watched": stateWatched, keyWatching: stateWatching, "onHold": "ON_HOLD", "stopWatching": "STOP_WATCHING", "wannaWatch": stateWannaWatch,
		} {
			works := []any{}
			if user.Status == state && requested[user.WorkID] {
				works = append(works, map[string]any{keyAnnictID: user.WorkID})
			}
			node[alias] = map[string]any{keyNodes: works}
		}
		nodes = append(nodes, node)
	}

	return map[string]any{opAnnictViewer: map[string]any{opFollowing: map[string]any{
		keyNodes: nodes, keyPageInfo: map[string]any{keyHasNext: hasNext, keyEndCursor: strconv.Itoa(end)},
	}}}
}

// followingListPage は、AniList の Page.mediaList の 1 ページを返す。
func (f *fakeService) followingListPage(variables map[string]any) any {
	f.followingRequests++
	matched := []fakeFollowing{}
	for _, entry := range f.following {
		if entry.WorkID == number(variables[keyMediaID]) {
			matched = append(matched, entry)
		}
	}
	offset := 0
	if f.followingPageSize > 0 {
		offset = (int(number(variables["page"])) - 1) * f.followingPageSize
	}
	end, hasNext := window(len(matched), offset, f.followingPageSize)
	list := make([]any, 0, end-offset)
	for _, entry := range matched[offset:end] {
		list = append(list, map[string]any{
			keyStatus: entry.Status, keyProgress: entry.Progress, "notes": orNull(entry.Notes), "score": entry.Score,
			keyUser:  map[string]any{keyName: entry.Username, "avatar": map[string]any{keyLarge: orNull(entry.Avatar)}},
			keyMedia: map[string]any{opEpisodes: orNull(entry.Episodes)},
		})
	}

	return map[string]any{keyPage: map[string]any{opFollowingList: list, keyPageInfo: map[string]any{keyHasNext: hasNext}}}
}

// followingUsernames は、モックのフォロー中のユーザーの名前を、最初に出た順に返す。
func (f *fakeService) followingUsernames() []string {
	names := []string{}
	for _, entry := range f.following {
		if !slices.Contains(names, entry.Username) {
			names = append(names, entry.Username)
		}
	}

	return names
}

// fakeAniListFollowingID は、モックの AniList のフォロー中のユーザーの ID。名前の順の添字から作る。
func fakeAniListFollowingID(index int) int {
	return 1000 + index
}

// followingWatchingPage は、Annict の、フォロー中のユーザーと、その人が見ている作品の 1 ページを返す (#1968)。
func (f *fakeService) followingWatchingPage(variables map[string]any) any {
	f.followingRequests++
	users := f.followingUsernames()
	offset, _ := strconv.Atoi(text(variables["cursor"]))
	end, hasNext := window(len(users), offset, f.followingPageSize)
	nodes := make([]any, 0, end-offset)
	for _, username := range users[offset:end] {
		works := []any{}
		node := map[string]any{keyUsername: username}
		for _, entry := range f.following {
			if entry.Username != username {
				continue
			}
			node[keyName], node["avatarUrl"] = entry.Name, orNull(entry.Avatar)
			if entry.Status == stateWatching && len(works) < int(number(variables["works"])) {
				works = append(works, map[string]any{keyAnnictID: entry.WorkID, keyTitle: entry.Title})
			}
		}
		node["watchingWorks"] = map[string]any{keyNodes: works}
		nodes = append(nodes, node)
	}

	return map[string]any{opAnnictViewer: map[string]any{opFollowingWatching: map[string]any{
		keyNodes: nodes, keyPageInfo: map[string]any{keyHasNext: hasNext, keyEndCursor: strconv.Itoa(end)},
	}}}
}

// followingUsersPage は、AniList の Page.following の 1 ページを返す (#1968)。
func (f *fakeService) followingUsersPage(variables map[string]any) any {
	f.followingRequests++
	users := f.followingUsernames()
	offset := 0
	if f.followingPageSize > 0 {
		offset = (int(number(variables["page"])) - 1) * f.followingPageSize
	}
	end, hasNext := window(len(users), offset, f.followingPageSize)
	list := make([]any, 0, end-offset)
	for i := offset; i < end; i++ {
		list = append(list, map[string]any{"id": fakeAniListFollowingID(i)})
	}

	return map[string]any{keyPage: map[string]any{opFollowingUsers: list, keyPageInfo: map[string]any{keyHasNext: hasNext}}}
}

// watchingListPage は、AniList の Page.mediaList (userId_in) の 1 ページを返す (#1968)。
func (f *fakeService) watchingListPage(variables map[string]any) any {
	f.followingRequests++
	requested := map[int]bool{}
	ids, _ := variables["userIds"].([]any)
	for _, raw := range ids {
		requested[int(number(raw))] = true
	}
	users := f.followingUsernames()
	matched := []fakeFollowing{}
	for _, entry := range f.following {
		if entry.Status == "CURRENT" && requested[fakeAniListFollowingID(slices.Index(users, entry.Username))] {
			matched = append(matched, entry)
		}
	}
	offset := 0
	if f.followingPageSize > 0 {
		offset = (int(number(variables["page"])) - 1) * f.followingPageSize
	}
	end, hasNext := window(len(matched), offset, f.followingPageSize)
	list := make([]any, 0, end-offset)
	for _, entry := range matched[offset:end] {
		list = append(list, map[string]any{
			keyUser:  map[string]any{keyName: entry.Username, "avatar": map[string]any{keyLarge: orNull(entry.Avatar)}},
			keyMedia: map[string]any{"id": entry.WorkID, keyTitle: map[string]any{"native": orNull(entry.Title), keyRomaji: nil}},
		})
	}

	return map[string]any{keyPage: map[string]any{opWatchingList: list, keyPageInfo: map[string]any{keyHasNext: hasNext}}}
}

// resolveFollowingWatching は、フォロー中のユーザーが見ている作品を取得する操作に答える (#1968)。ほかの操作なら ok は false。
func (f *fakeService) resolveFollowingWatching(operation string, variables map[string]any) (any, bool) {
	switch operation {
	case opFollowingWatching:
		return f.followingWatchingPage(variables), true
	case opFollowingUsers:
		return f.followingUsersPage(variables), true
	case opWatchingList:
		return f.watchingListPage(variables), true
	default:
		return nil, false
	}
}
