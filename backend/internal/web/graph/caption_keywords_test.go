package graph_test

import (
	"log/slog"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/usecase/captionkeyword"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const (
	varKeywordID         = "keywordId"
	captionKeywordFields = `id text regexp caseSensitive services { id }`
	createCaptionKeyword = `mutation($input: CaptionKeywordSettingsInput!) { createCaptionKeyword(input: $input) { ` + captionKeywordFields + ` } }`
	updateCaptionKeyword = `mutation($id: ID!, $input: CaptionKeywordSettingsInput!) { updateCaptionKeyword(id: $id, input: $input) { ` + captionKeywordFields + ` } }`
	deleteCaptionKeyword = `mutation($id: ID!) { deleteCaptionKeyword(id: $id) }`
	captionKeywordNode   = `query($id: ID!) { node(id: $id) { ... on CaptionKeyword { ` + captionKeywordFields + ` } } }`
	captionScenes        = `query($first: Int!, $after: String, $keywordId: ID) { captionScenes(first: $first, after: $after, keywordId: $keywordId) {
		edges { node { keyword { id } source from text textBefore textAfter expiresAt recording { id } timeshiftProgram { name startAt service { id } } } }
		pageInfo { hasNextPage endCursor } } }`
)

type captionKeywordResult struct {
	ID            string `json:"id"`
	Text          string `json:"text"`
	Regexp        bool   `json:"regexp"`
	CaseSensitive bool   `json:"caseSensitive"`
	Services      []struct {
		ID string `json:"id"`
	} `json:"services"`
}

type captionKeywordInputVars struct {
	Text       string   `json:"text"`
	Regexp     bool     `json:"regexp"`
	ServiceIDs []string `json:"serviceIds"`
}

func captionKeywordInput(text string, serviceIDs ...string) *captionKeywordInputVars {
	return &captionKeywordInputVars{Text: text, Regexp: false, ServiceIDs: append([]string{}, serviceIDs...)}
}

type captionSceneNode struct {
	Keyword struct {
		ID string `json:"id"`
	} `json:"keyword"`
	Source     string     `json:"source"`
	From       time.Time  `json:"from"`
	Text       string     `json:"text"`
	TextBefore string     `json:"textBefore"`
	TextAfter  string     `json:"textAfter"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	Recording  *struct {
		ID string `json:"id"`
	} `json:"recording"`
	TimeshiftProgram *timeshiftProgram `json:"timeshiftProgram"`
}

type captionScenesResult struct {
	CaptionScenes struct {
		Edges []struct {
			Node captionSceneNode `json:"node"`
		} `json:"edges"`
		PageInfo struct {
			HasNextPage bool    `json:"hasNextPage"`
			EndCursor   *string `json:"endCursor"`
		} `json:"pageInfo"`
	} `json:"captionScenes"`
}

func (f *fixture) createCaptionKeyword(t *testing.T, input *captionKeywordInputVars) (captionKeywordResult, []string) {
	t.Helper()

	var got struct {
		CreateCaptionKeyword captionKeywordResult `json:"createCaptionKeyword"`
	}
	codes := f.query(t, createCaptionKeyword, map[string]any{varInput: input}, &got)

	return got.CreateCaptionKeyword, codes
}

func (f *fixture) captionKeywords(t *testing.T) []captionKeywordResult {
	t.Helper()

	var got struct {
		CaptionKeywords []captionKeywordResult `json:"captionKeywords"`
	}
	require.Empty(t, f.query(t, `{ captionKeywords { `+captionKeywordFields+` } }`, nil, &got))

	return got.CaptionKeywords
}

func (f *fixture) captionScenes(t *testing.T, variables map[string]any) captionScenesResult {
	t.Helper()

	var got captionScenesResult
	require.Empty(t, f.query(t, captionScenes, variables, &got))

	return got
}

// TestCaptionKeywords は、視聴者ロールのユーザーも、自分の字幕キーワードを作り、変え、消せることと、
// 変えるたびに同じユーザーのほかの端末に通知することを確認する (設計書 6.6、9.7)。
func TestCaptionKeywords(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	child := f.as(t, "child", domain.RoleViewer)
	version := func() int64 {
		v, err := query.New(f.pool).UserSettingsVersion(t.Context(), child.userID)
		require.NoError(t, err)

		return v
	}
	before := version()
	serviceID := timeshiftServiceID()
	created, codes := child.createCaptionKeyword(t, captionKeywordInput("みかん", serviceID))
	require.Empty(t, codes)
	assert.Equal(t, "みかん", created.Text)
	require.Len(t, created.Services, 1)
	assert.Equal(t, serviceID, created.Services[0].ID)
	assert.Greater(t, version(), before, "the other devices are told to reload")

	var updated struct {
		UpdateCaptionKeyword captionKeywordResult `json:"updateCaptionKeyword"`
	}
	require.Empty(t, child.query(t, updateCaptionKeyword, map[string]any{"id": created.ID, varInput: captionKeywordInput("こたつ")}, &updated))
	assert.Equal(t, "こたつ", updated.UpdateCaptionKeyword.Text)
	assert.Empty(t, updated.UpdateCaptionKeyword.Services)

	var node struct {
		Node captionKeywordResult `json:"node"`
	}
	require.Empty(t, child.query(t, captionKeywordNode, map[string]any{"id": created.ID}, &node))
	assert.Equal(t, updated.UpdateCaptionKeyword, node.Node)
	assert.Equal(t, []captionKeywordResult{updated.UpdateCaptionKeyword}, child.captionKeywords(t))

	var deleted struct {
		DeleteCaptionKeyword string `json:"deleteCaptionKeyword"`
	}
	require.Empty(t, child.query(t, deleteCaptionKeyword, map[string]any{"id": created.ID}, &deleted))
	assert.Equal(t, created.ID, deleted.DeleteCaptionKeyword)
	assert.Empty(t, child.captionKeywords(t))
}

// TestCaptionKeywordsOfOtherUsers は、管理者も、ほかのユーザーの字幕キーワードを一覧で見られず、読むことも変えることもできない (NOT_FOUND) ことを確認する (設計書 6.6)。
func TestCaptionKeywordsOfOtherUsers(t *testing.T) {
	t.Parallel()

	owner := newFixture(t, nil)
	created, codes := owner.createCaptionKeyword(t, captionKeywordInput("みかん"))
	require.Empty(t, codes)
	other := owner.as(t, "other", domain.RoleAdmin)

	for _, tt := range []struct {
		name      string
		query     string
		variables map[string]any
	}{
		{name: "読む", query: captionKeywordNode, variables: map[string]any{"id": created.ID}},
		{name: "変える", query: updateCaptionKeyword, variables: map[string]any{"id": created.ID, varInput: captionKeywordInput("乗っ取り")}},
		{name: "消す", query: deleteCaptionKeyword, variables: map[string]any{"id": created.ID}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got map[string]any
			assert.Equal(t, []string{codeNotFound}, other.query(t, tt.query, tt.variables, &got))
		})
	}
	assert.Empty(t, other.captionKeywords(t))
}

// TestCreateCaptionKeywordRejects は、正しくない字幕キーワードを BAD_USER_INPUT で、上限を超える字幕キーワードを CONFLICT で拒むことを確認する。
func TestCreateCaptionKeywordRejects(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	for _, input := range []*captionKeywordInputVars{captionKeywordInput(""), {Text: "(", Regexp: true, ServiceIDs: []string{}}, captionKeywordInput("みかん", "x")} {
		_, codes := f.createCaptionKeyword(t, input)
		assert.Equal(t, []string{codeBadUserInput}, codes)
	}
	for range captionkeyword.MaxPerUser {
		_, codes := f.createCaptionKeyword(t, captionKeywordInput("みかん"))
		require.Empty(t, codes)
	}
	_, codes := f.createCaptionKeyword(t, captionKeywordInput("みかん"))
	assert.Equal(t, []string{codeConflict}, codes)
}

// sceneSeed は、seedCaptionScenes が用意したもの。
type sceneSeed struct {
	// startedAt は、場面のあるチャンクと、その番組の始まり。
	startedAt   time.Time
	recordingID uuid.UUID
}

// seedCaptionScenes は、「みかん」と「お茶」が字幕に出るバッファの番組と、「みかん」が自動生成の字幕に出る録画を用意し、字幕キーワードと照合する。
func seedCaptionScenes(t *testing.T, f *fixture) *sceneSeed {
	t.Helper()

	now := f.clock.Now()
	exec := func(sql string, args ...any) {
		_, err := f.pool.Exec(t.Context(), sql, args...)
		require.NoError(t, err)
	}
	chunkID, recordingID := id.New(), id.New()
	startedAt, recordedFrom := now.Add(-10*time.Minute), now.Add(-3*time.Hour)
	exec(`INSERT INTO timeshift_channels (service_id, retention_seconds, created_at, updated_at) VALUES ($1, 7200, $2, $2)`, timeshiftServiceKey, startedAt)
	exec(`INSERT INTO timeshift_chunks (id, service_id, path, size, started_at, ended_at, created_at) VALUES ($1, $2, 'a', 1, $3, $4, $3)`,
		chunkID, timeshiftServiceKey, startedAt, startedAt.Add(5*time.Minute))
	exec(`INSERT INTO timeshift_programs (service_id, started_at, event_id, name, ended_at) VALUES ($1, $2, 1, 'こたつ', $3)`,
		timeshiftServiceKey, startedAt, startedAt.Add(5*time.Minute))
	exec(`INSERT INTO timeshift_arib_captions (chunk_id, extracted_at, cues) VALUES ($1, $2, '[{"startMs":0,"endMs":1000,"text":"次は"},{"startMs":1000,"endMs":2000,"text":"みかん"},{"startMs":2000,"endMs":3000,"text":"お茶"}]')`,
		chunkID, now)
	exec(`INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at, state, protected, drops, errors, scrambled, recorded_from, recorded_until, created_at, updated_at)
		VALUES ($1, NULL, $2, NULL, '録画', '', $3, $4, 'completed', false, 0, 0, 0, $3, $4, $3, $3)`, recordingID, timeshiftServiceKey, recordedFrom, recordedFrom.Add(time.Hour))
	exec(`INSERT INTO recording_auto_captions (recording_id, model, generator_version, generated_at, cues) VALUES ($1, 'm', 1, $2, '[{"startMs":5000,"endMs":6000,"text":"みかん畑"}]')`, recordingID, now)
	require.NoError(t, captionkeyword.NewWorker(f.pool, f.clock, slog.New(slog.DiscardHandler), graph.BroadcastPlaybackURL).RunOnce(t.Context()))

	return &sceneSeed{startedAt: startedAt, recordingID: recordingID}
}

// TestCaptionScenes は、字幕キーワードに一致した場面を、放送の新しい順に、元の録画かバッファの番組と一緒に、続きまで読めることを確認する (設計書 6.6)。
func TestCaptionScenes(t *testing.T) {
	t.Parallel()

	f := newFixture(t, &graph.Options{TimeshiftDir: t.TempDir()})
	f.syncEPG(t)
	created, codes := f.createCaptionKeyword(t, captionKeywordInput("みかん"))
	require.Empty(t, codes)
	other, codes := f.createCaptionKeyword(t, captionKeywordInput("お茶"))
	require.Empty(t, codes)
	seed := seedCaptionScenes(t, f)
	startedAt, recordingID := seed.startedAt, seed.recordingID

	first := f.captionScenes(t, map[string]any{varFirst: 1, varKeywordID: created.ID}).CaptionScenes
	require.Len(t, first.Edges, 1)
	shifted := first.Edges[0].Node
	assert.Equal(t, created.ID, shifted.Keyword.ID)
	assert.Equal(t, "ARIB", shifted.Source)
	assert.Equal(t, []string{"次は", "みかん", "お茶"}, []string{shifted.TextBefore, shifted.Text, shifted.TextAfter})
	assert.True(t, startedAt.Add(time.Second).Equal(shifted.From))
	assert.Nil(t, shifted.Recording)
	require.NotNil(t, shifted.TimeshiftProgram)
	assert.Equal(t, "こたつ", shifted.TimeshiftProgram.Name)
	require.NotNil(t, shifted.ExpiresAt)
	assert.True(t, startedAt.Add(5*time.Minute+2*time.Hour).Equal(*shifted.ExpiresAt))
	require.True(t, first.PageInfo.HasNextPage)

	rest := f.captionScenes(t, map[string]any{varFirst: 1, varAfter: first.PageInfo.EndCursor, varKeywordID: created.ID}).CaptionScenes
	require.Len(t, rest.Edges, 1)
	recorded := rest.Edges[0].Node
	assert.Equal(t, "AUTO", recorded.Source)
	assert.Equal(t, "みかん畑", recorded.Text)
	require.NotNil(t, recorded.Recording)
	assert.Equal(t, graph.GlobalID("Recording", recordingID.String()), recorded.Recording.ID)
	assert.Nil(t, recorded.TimeshiftProgram)
	assert.Nil(t, recorded.ExpiresAt)
	assert.False(t, rest.PageInfo.HasNextPage)

	assert.Len(t, f.captionScenes(t, map[string]any{varFirst: 10}).CaptionScenes.Edges, 3)
	assert.Len(t, f.captionScenes(t, map[string]any{varFirst: 10, varKeywordID: other.ID}).CaptionScenes.Edges, 1)
	assert.Empty(t, f.as(t, "admin", domain.RoleAdmin).captionScenes(t, map[string]any{varFirst: 10}).CaptionScenes.Edges)
}

// TestCaptionScenesWithoutTimeshift は、タイムシフトのディレクトリがなくバッファを再生できない tenban が、録画の場面だけを返すことを確認する (設計書 6.6)。
func TestCaptionScenesWithoutTimeshift(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	_, codes := f.createCaptionKeyword(t, captionKeywordInput("みかん"))
	require.Empty(t, codes)
	seed := seedCaptionScenes(t, f)

	edges := f.captionScenes(t, map[string]any{varFirst: 10}).CaptionScenes.Edges
	require.Len(t, edges, 1)
	require.NotNil(t, edges[0].Node.Recording)
	assert.Equal(t, graph.GlobalID("Recording", seed.recordingID.String()), edges[0].Node.Recording.ID)
}

// TestCaptionScenesRejects は、範囲の外の件数と、読めないカーソルと、字幕キーワードでない ID を BAD_USER_INPUT で拒むことを確認する。
func TestCaptionScenesRejects(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	for name, variables := range map[string]map[string]any{
		"0 件":           {varFirst: 0},
		"上限を超える件数":      {varFirst: 101},
		"読めないカーソル":      {varFirst: 1, varAfter: "x"},
		"字幕キーワードでない ID": {varFirst: 1, varKeywordID: graph.GlobalID("Recording", id.New().String())},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var got captionScenesResult
			assert.Equal(t, []string{codeBadUserInput}, f.query(t, captionScenes, variables, &got))
		})
	}
}

// TestBroadcastPlayback は、放送の時刻から再生する先として、録画があれば録画を、なければバッファの番組を返し、どちらもなければ何も返さないことを確認する (設計書 6.6)。
func TestBroadcastPlayback(t *testing.T) {
	t.Parallel()

	f := newFixture(t, &graph.Options{TimeshiftDir: t.TempDir()})
	f.syncEPG(t)
	seed := seedCaptionScenes(t, f)
	recordedFrom := f.clock.Now().Add(-3 * time.Hour)
	addFile := func(recordingID uuid.UUID, from time.Time) {
		_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
			VALUES ($1, $2, 'segment', 'main', $3, 1, $4, $5, $4)`, id.New(), recordingID, recordingID.String(), from, from.Add(time.Hour))
		require.NoError(t, err)
	}
	type result struct {
		Recording *struct {
			ID string `json:"id"`
		} `json:"recording"`
		TimeshiftProgram *timeshiftProgram `json:"timeshiftProgram"`
	}
	child := f.as(t, "child", domain.RoleViewer)
	playback := `query($serviceId: ID!, $at: Time!) { broadcastPlayback(serviceId: $serviceId, at: $at) { recording { id } timeshiftProgram { name startAt service { id } } } }`
	find := func(at time.Time) result {
		var got struct {
			BroadcastPlayback result `json:"broadcastPlayback"`
		}
		require.Empty(t, child.query(t, playback, map[string]any{keyServiceID: timeshiftServiceID(), "at": at}, &got))

		return got.BroadcastPlayback
	}

	assert.Equal(t, result{Recording: nil, TimeshiftProgram: nil}, find(recordedFrom), "a recording without files cannot be played")
	addFile(seed.recordingID, recordedFrom)
	recorded := find(recordedFrom)
	require.NotNil(t, recorded.Recording)
	assert.Equal(t, graph.GlobalID("Recording", seed.recordingID.String()), recorded.Recording.ID)
	assert.Nil(t, recorded.TimeshiftProgram)
	assert.Equal(t, result{Recording: nil, TimeshiftProgram: nil}, find(recordedFrom.Add(time.Hour)), "the end of the recording is exclusive")

	at := seed.startedAt.Add(time.Second)
	shifted := find(at)
	assert.Nil(t, shifted.Recording)
	require.NotNil(t, shifted.TimeshiftProgram)
	assert.Equal(t, "こたつ", shifted.TimeshiftProgram.Name)
	assert.True(t, seed.startedAt.Equal(shifted.TimeshiftProgram.StartAt))

	// 録り直して履歴の行が分かれ、先頭の行を破棄すると、番組の始まりが変わる。
	restarted := seed.startedAt.Add(500 * time.Millisecond)
	_, err := f.pool.Exec(t.Context(), "UPDATE timeshift_programs SET started_at = $1", restarted)
	require.NoError(t, err)
	moved := find(at)
	require.NotNil(t, moved.TimeshiftProgram)
	assert.True(t, restarted.Equal(moved.TimeshiftProgram.StartAt), "%s", moved.TimeshiftProgram.StartAt)

	// 録画の範囲に入っていても、その時刻を録れていなければ (途切れ)、バッファを再生する。
	_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET recorded_from = $2, recorded_until = $3 WHERE id = $1", seed.recordingID, seed.startedAt, seed.startedAt.Add(time.Hour))
	require.NoError(t, err)
	gap := find(at)
	assert.Nil(t, gap.Recording)
	assert.NotNil(t, gap.TimeshiftProgram)
	_, err = f.pool.Exec(t.Context(), "UPDATE recording_files SET started_at = $2, ended_at = $3 WHERE recording_id = $1", seed.recordingID, seed.startedAt, seed.startedAt.Add(time.Hour))
	require.NoError(t, err)
	both := find(at)
	assert.NotNil(t, both.Recording, "the recording lasts longer than the buffer")
	assert.Nil(t, both.TimeshiftProgram)

	assert.Equal(t, []string{codeBadUserInput}, child.query(t, playback, map[string]any{keyServiceID: "x", "at": at}, nil))
	_, err = f.pool.Exec(t.Context(), "DELETE FROM sessions WHERE user_id = $1", child.userID)
	require.NoError(t, err)
	assert.Equal(t, []string{codeUnauthenticated}, child.query(t, playback, map[string]any{keyServiceID: timeshiftServiceID(), "at": at}, nil))
}

// TestBroadcastPlaybackWithoutTimeshift は、タイムシフトのディレクトリがなくバッファを再生できない tenban が、バッファの番組を返さないことを確認する (設計書 6.6)。
func TestBroadcastPlaybackWithoutTimeshift(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	seed := seedCaptionScenes(t, f)
	var got struct {
		BroadcastPlayback struct {
			TimeshiftProgram *timeshiftProgram `json:"timeshiftProgram"`
		} `json:"broadcastPlayback"`
	}
	require.Empty(t, f.query(t, `query($serviceId: ID!, $at: Time!) { broadcastPlayback(serviceId: $serviceId, at: $at) { timeshiftProgram { name } } }`,
		map[string]any{keyServiceID: timeshiftServiceID(), "at": seed.startedAt.Add(time.Second)}, &got))
	assert.Nil(t, got.BroadcastPlayback.TimeshiftProgram)
}

// TestBroadcastPlaybackURL は、再生の画面のパスに、サービスの素の ID と、秒より細かい UTC の時刻を入れることを確認する。
// 始まったばかりの番組の最初の字幕では、秒に丸めると、番組の始まりより前の時刻になる。
func TestBroadcastPlaybackURL(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 10, 10, 21, 3, 5, 402176000, time.FixedZone("JST", 9*60*60))
	assert.Equal(t, "/play/at/1024?at=2026-10-10T12%3A03%3A05.402176Z", graph.BroadcastPlaybackURL(1024, at))
}
