package graph_test

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/thumbnail"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const (
	recordingFields = `id name state protected drops gaps { from to } tags { name } files { kind poolId path size } watchPositionMs watched thumbnailUrl previewUrl streamUrl service { name }`
	listRecordings  = `query($first: Int!, $after: String, $filter: RecordingFilter) {
		recordings(first: $first, after: $after, filter: $filter) { edges { node { ` + recordingFields + ` } } pageInfo { hasNextPage endCursor } } }`
	deleteRecording    = `mutation($id: ID!) { deleteRecording(id: $id) }`
	varPositionMs      = "positionMs"
	protectRecording   = `mutation($id: ID!, $protected: Boolean!) { setRecordingProtected(id: $id, protected: $protected) { ` + recordingFields + ` } }`
	tagRecording       = `mutation($id: ID!, $tags: [String!]!) { setRecordingTags(id: $id, tags: $tags) { ` + recordingFields + ` } }`
	saveWatchPosition  = `mutation($id: ID!, $positionMs: Int64!) { saveWatchPosition(id: $id, positionMs: $positionMs) { ` + recordingFields + ` } }`
	codeConflict       = "CONFLICT"
	fieldGenres        = "genres"
	varProtected       = "protected"
	episode1           = "こたつ特集 第1話"
	episode2           = "こたつ特集 第2話"
	tagKotatsu         = "こたつ特集"
	varTags            = "tags"
	recordingServiceID = 3273601024
)

type recordingNode struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	State     string `json:"state"`
	Protected bool   `json:"protected"`
	Drops     int64  `json:"drops"`
	Gaps      []struct {
		From time.Time `json:"from"`
		To   time.Time `json:"to"`
	} `json:"gaps"`
	Tags []struct {
		Name string `json:"name"`
	} `json:"tags"`
	Files []struct {
		Kind   string `json:"kind"`
		PoolID string `json:"poolId"`
		Path   string `json:"path"`
		Size   int64  `json:"size"`
	} `json:"files"`
	WatchPositionMs *int64  `json:"watchPositionMs"`
	Watched         bool    `json:"watched"`
	ThumbnailURL    *string `json:"thumbnailUrl"`
	PreviewURL      *string `json:"previewUrl"`
	StreamURL       string  `json:"streamUrl"`
	Service         struct {
		Name string `json:"name"`
	} `json:"service"`
}

type recordingPage struct {
	Recordings struct {
		Edges []struct {
			Node recordingNode `json:"node"`
		} `json:"edges"`
		PageInfo struct {
			HasNextPage bool    `json:"hasNextPage"`
			EndCursor   *string `json:"endCursor"`
		} `json:"pageInfo"`
	} `json:"recordings"`
}

func (p *recordingPage) names() []string {
	names := make([]string, 0, len(p.Recordings.Edges))
	for _, edge := range p.Recordings.Edges {
		names = append(names, edge.Node.Name)
	}

	return names
}

// newRecordingFixture は、EPG を取り込み、プール main を一時ディレクトリに置いた fixture を返す。
// データディレクトリは、dataRootOf(dir) に置く。
func newRecordingFixture(t *testing.T) (*fixture, string) {
	t.Helper()

	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(dataRootOf(dir), 0o755))
	inserter := &lateInserter{client: nil}
	f := newFixture(t, &graph.Options{Pools: map[string]string{poolMain: dir}, DataDir: dataRootOf(dir), Jobs: inserter})
	client, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
	require.NoError(t, err)
	inserter.client = client
	f.syncEPG(t)

	return f, dir
}

// dataRootOf は、プールのディレクトリ dir の fixture が使う、データディレクトリを返す。t.TempDir の隣に置く。
func dataRootOf(dir string) string {
	return filepath.Join(filepath.Dir(dir), "data")
}

// writeImage は、第 1 話の録画 (episode1) のセグメントの、データディレクトリのディレクトリに、file を置く。更新日時は modifiedAt にする。
func (f *fixture) writeImage(t *testing.T, dir, file, body string, modifiedAt time.Time) {
	t.Helper()

	var segmentID uuid.UUID
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT id FROM recording_files WHERE path = $1", episode1+".m2ts").Scan(&segmentID))
	path := filepath.Join(dataRootOf(dir), kago.DataLocation(segmentID, file).Path)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	require.NoError(t, os.Chtimes(path, modifiedAt, modifiedAt))
}

// addRecording は、録画と、その録画ファイルを作る。古い順に作るよう、録画を始めた日時を ago だけ前にする。
func (f *fixture) addRecording(t *testing.T, dir, name, state string, ago time.Duration) string {
	t.Helper()

	recordingID := id.New()
	at := testNow().Add(-ago)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, protected, drops, recorded_from, created_at, updated_at)
		VALUES ($1, NULL, $2, NULL, $3, '', $4, $4, $5, false, 1, $4, $4, $4)`, recordingID, recordingServiceID, name, at, state)
	require.NoError(t, err)
	path := name + ".m2ts"
	require.NoError(t, os.WriteFile(filepath.Join(dir, path), []byte("ts"), 0o600))
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'segment', $3, $4, 2, $5, $5, $5)`, id.New(), recordingID, poolMain, path, at)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at)
		VALUES ($1, $2, $3, $3, $4, $4, $4)`, id.New(), recordingServiceID, name, at)
	require.NoError(t, err)

	return graph.GlobalID("Recording", recordingID.String())
}

func (f *fixture) recordings(t *testing.T, first int, after *string, filter map[string]any) *recordingPage {
	t.Helper()

	var page recordingPage
	require.Empty(t, f.query(t, listRecordings, map[string]any{varFirst: first, varAfter: after, varFilter: filter}, &page))

	return &page
}

// TestRecordingRemovedSeconds は、配信が再生の時間から除いた秒数を、途切れた区間ごとに返すことを確認する (#3286)。
func TestRecordingRemovedSeconds(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	f.addRecording(t, dir, episode1, "completed", 3*time.Hour)
	_, err := f.pool.Exec(t.Context(), `UPDATE recordings SET gaps = jsonb_build_array(
		jsonb_build_object('from', recorded_from + interval '10 minutes', 'to', recorded_from + interval '12 minutes'),
		jsonb_build_object('from', recorded_from + interval '20 minutes', 'to', recorded_from + interval '20 minutes 3 seconds'))`)
	require.NoError(t, err)

	var got struct {
		Recordings struct {
			Edges []struct {
				Node struct {
					Gaps []struct {
						RemovedSeconds float64 `json:"removedSeconds"`
					} `json:"gaps"`
				} `json:"node"`
			} `json:"edges"`
		} `json:"recordings"`
	}
	require.Empty(t, f.query(t, `{ recordings(first: 1) { edges { node { gaps { removedSeconds } } } } }`, nil, &got))
	require.Len(t, got.Recordings.Edges, 1)
	gaps := got.Recordings.Edges[0].Node.Gaps
	require.Len(t, gaps, 2)
	assert.InDelta(t, 120, gaps[0].RemovedSeconds, 0)
	assert.InDelta(t, 0, gaps[1].RemovedSeconds, 0, "the stream keeps the short gap")
}

// TestRecordings は、録画を新しい順にページを送って読み、タグや条件で絞り込めることを確認する (設計書 9.7)。
func TestRecordings(t *testing.T) {
	t.Parallel()

	const travelogue = "みかん紀行 ＳＰ"
	f, dir := newRecordingFixture(t)
	oldest := f.addRecording(t, dir, episode1, "completed", 3*time.Hour)
	f.addRecording(t, dir, travelogue, "failed", 2*time.Hour)
	newest := f.addRecording(t, dir, episode2, "partial", time.Hour)

	all := f.recordings(t, 10, nil, nil)
	assert.Equal(t, []string{episode2, travelogue, episode1}, all.names())
	first := all.Recordings.Edges[0].Node
	assert.Equal(t, "PARTIAL", first.State)
	assert.Equal(t, "こたつテスト1", first.Service.Name)
	require.Len(t, first.Files, 1)
	assert.Equal(t, "SEGMENT", first.Files[0].Kind)
	assert.Equal(t, int64(2), first.Files[0].Size)

	// nekonote が作った代表画像とプレビュー画像は、DB に記録せず、データディレクトリにあれば URL を返す。
	generatedAt := testNow().Add(-30 * time.Minute)
	f.writeImage(t, dir, "thumbnail.jpg", "jpeg", generatedAt)
	f.writeImage(t, dir, "preview.jpg", "jpeg", generatedAt)
	withImages := f.recordings(t, 10, nil, nil).Recordings.Edges[2].Node
	files := withImages.Files
	// 画像は /media で配信するので、その URL のパスを返す。画像のない録画では null にする。
	// 作り直したら URL が変わるよう、画像のファイルの更新日時を添える (#476)。
	var rawID string
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT id::text FROM recordings WHERE name = $1`, episode1).Scan(&rawID))
	suffix := "?v=" + strconv.FormatInt(generatedAt.Unix(), 10)
	assert.Equal(t, new("/internal/media/recordings/"+rawID+"/thumbnail.jpg"+suffix), withImages.ThumbnailURL)
	assert.Equal(t, new("/internal/media/recordings/"+rawID+"/preview.jpg"+suffix), withImages.PreviewURL)
	assert.Equal(t, "/internal/streams/recordings/"+rawID, withImages.StreamURL)
	assert.Nil(t, f.recordings(t, 10, nil, nil).Recordings.Edges[0].Node.ThumbnailURL)
	kinds := make([]string, 0, len(files))
	for _, file := range files {
		kinds = append(kinds, file.Kind)
	}
	assert.Equal(t, []string{"SEGMENT"}, kinds)

	page := f.recordings(t, 2, nil, nil)
	assert.True(t, page.Recordings.PageInfo.HasNextPage)
	next := f.recordings(t, 2, page.Recordings.PageInfo.EndCursor, nil)
	assert.Equal(t, []string{episode1}, next.names())

	// 古い順でも、ページを送って読める。
	oldestFirst := func(first int, after *string) *recordingPage {
		var page recordingPage
		require.Empty(t, f.query(t, `query($first: Int!, $after: String) {
			recordings(first: $first, after: $after, order: OLDEST_FIRST) { edges { node { `+recordingFields+` } } pageInfo { hasNextPage endCursor } } }`,
			map[string]any{varFirst: first, varAfter: after}, &page))

		return &page
	}
	oldPage := oldestFirst(2, nil)
	assert.Equal(t, []string{episode1, travelogue}, oldPage.names())
	assert.True(t, oldPage.Recordings.PageInfo.HasNextPage)
	assert.Equal(t, []string{episode2}, oldestFirst(2, oldPage.Recordings.PageInfo.EndCursor).names())

	var tagged struct {
		SetRecordingTags recordingNode `json:"setRecordingTags"`
	}
	require.Empty(t, f.query(t, tagRecording, map[string]any{varID: oldest, varTags: []string{tagKotatsu, " アニメ "}}, &tagged))
	assert.Len(t, tagged.SetRecordingTags.Tags, 2)
	// 別の録画にも同じタグを付けると、どちらの録画から見ても、タグの録画の数が 2 になる。
	var another struct {
		SetRecordingTags struct {
			Tags []struct {
				Name       string `json:"name"`
				Recordings int    `json:"recordings"`
			} `json:"tags"`
		} `json:"setRecordingTags"`
	}
	require.Empty(t, f.query(t, `mutation($id: ID!, $tags: [String!]!) { setRecordingTags(id: $id, tags: $tags) { tags { name recordings } } }`,
		map[string]any{varID: newest, varTags: []string{tagKotatsu}}, &another))
	assert.Equal(t, 2, another.SetRecordingTags.Tags[0].Recordings)
	require.Empty(t, f.query(t, tagRecording, map[string]any{varID: newest, varTags: []string{}}, nil))
	var tags struct {
		Tags []struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			Recordings int    `json:"recordings"`
		} `json:"tags"`
	}
	require.Empty(t, f.query(t, `{ tags { id name recordings } }`, nil, &tags))
	require.Len(t, tags.Tags, 2)
	assert.Equal(t, "アニメ", tags.Tags[0].Name)
	assert.Equal(t, 1, tags.Tags[0].Recordings)

	const filterKeyword = "keyword"
	// 番組名と概要の正規化したカラムは、録画を書くときに Go で作る (設計書 3.5)。ほかの録画は、カラムを知らない古いバイナリが書いたものとして NULL のまま残す。
	const travelogueDescription = "ＴＯＫＹＯ　ＭＸで放送"
	_, err := f.pool.Exec(t.Context(), `UPDATE recordings SET description = $2, name_normalized = $3, description_normalized = $4 WHERE name = $1`,
		travelogue, travelogueDescription, domain.Normalize(travelogue), domain.Normalize(travelogueDescription))
	require.NoError(t, err)

	tests := []struct {
		name   string
		filter map[string]any
		want   []string
	}{
		{name: "タグ", filter: map[string]any{"tagIds": []string{tags.Tags[1].ID}}, want: []string{episode1}},
		{name: "状態", filter: map[string]any{"states": []string{"COMPLETED", "PARTIAL"}}, want: []string{episode2, episode1}},
		{name: "番組名", filter: map[string]any{filterKeyword: "こたつ特集 第"}, want: []string{episode2, episode1}},
		{name: "正規化した番組名", filter: map[string]any{filterKeyword: "紀行 sp"}, want: []string{travelogue}},
		{name: "正規化した概要", filter: map[string]any{filterKeyword: "tokyo mx"}, want: []string{travelogue}},
		{name: "キーワードも正規化する", filter: map[string]any{filterKeyword: "ＴＯＫＹＯ"}, want: []string{travelogue}},
		{name: "LIKE の特別な文字は文字そのもの", filter: map[string]any{filterKeyword: "%"}, want: []string{}},
		{name: "放送の期間", filter: map[string]any{"since": testNow().Add(-150 * time.Minute)}, want: []string{episode2, travelogue}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, f.recordings(t, 10, nil, tt.filter).names())
		})
	}

	// node で引き直せる。
	var node struct {
		Node recordingNode `json:"node"`
	}
	require.Empty(t, f.query(t, `query($id: ID!) { node(id: $id) { ... on Recording { `+recordingFields+` } } }`, map[string]any{varID: newest}, &node))
	assert.Equal(t, episode2, node.Node.Name)
}

// TestRecordingOperations は、録画の保護、削除と、ユーザーごとの再生位置を確認する (設計書 9.7)。
func TestRecordingOperations(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	recordingID := f.addRecording(t, dir, "こたつ特集", "completed", time.Hour)
	viewerFixture := f.as(t, "viewer", domain.RoleViewer)

	// 視聴者ロールのユーザーは、消せず、保護できず、タグを付けられないが、再生位置は保存できる。
	assert.Equal(t, []string{codeForbidden}, viewerFixture.query(t, deleteRecording, map[string]any{varID: recordingID}, nil))
	assert.Equal(t, []string{codeForbidden}, viewerFixture.query(t, protectRecording, map[string]any{varID: recordingID, varProtected: true}, nil))
	assert.Equal(t, []string{codeForbidden}, viewerFixture.query(t, tagRecording, map[string]any{varID: recordingID, varTags: []string{"x"}}, nil))
	var saved struct {
		SaveWatchPosition recordingNode `json:"saveWatchPosition"`
	}
	require.Empty(t, viewerFixture.query(t, saveWatchPosition, map[string]any{varID: recordingID, varPositionMs: 90_000}, &saved))
	assert.Equal(t, new(int64(90_000)), saved.SaveWatchPosition.WatchPositionMs)
	// 再生位置は、ユーザーごとに持つ。
	assert.Nil(t, f.recordings(t, 1, nil, nil).Recordings.Edges[0].Node.WatchPositionMs)

	var protected struct {
		SetRecordingProtected recordingNode `json:"setRecordingProtected"`
	}
	require.Empty(t, f.query(t, protectRecording, map[string]any{varID: recordingID, varProtected: true}, &protected))
	assert.True(t, protected.SetRecordingProtected.Protected)
	// 保護した録画は消せない。
	assert.Equal(t, []string{codeConflict}, f.query(t, deleteRecording, map[string]any{varID: recordingID}, nil))
	require.Empty(t, f.query(t, protectRecording, map[string]any{varID: recordingID, varProtected: false}, nil))

	var deleted struct {
		DeleteRecording string `json:"deleteRecording"`
	}
	require.Empty(t, f.query(t, deleteRecording, map[string]any{varID: recordingID}, &deleted))
	assert.Equal(t, recordingID, deleted.DeleteRecording)
	assert.Empty(t, f.recordings(t, 10, nil, nil).names())
	_, err := os.Stat(filepath.Join(dir, "こたつ特集.m2ts"))
	require.ErrorIs(t, err, fs.ErrNotExist)
	var history int
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM recording_history").Scan(&history))
	assert.Equal(t, 1, history, "the history is kept")

	var actions []string
	rows, err := f.pool.Query(t.Context(), "SELECT action FROM audit_events WHERE target_type = 'recording' ORDER BY occurred_at, id")
	require.NoError(t, err)
	for rows.Next() {
		var action string
		require.NoError(t, rows.Scan(&action))
		actions = append(actions, action)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, []string{"recording.protected", "recording.unprotected", "recording.deleted"}, actions)

	missing := graph.GlobalID("Recording", uuid.New().String())
	assert.Equal(t, []string{codeNotFound}, f.query(t, deleteRecording, map[string]any{varID: missing}, nil))
	assert.Equal(t, []string{codeBadUserInput}, f.query(t, saveWatchPosition, map[string]any{varID: recordingID, varPositionMs: -1}, nil))
}

// lateInserter は、フィクスチャの DB ができてから River のクライアントを差し込む Inserter。
type lateInserter struct {
	client *jobs.Client
}

var _ thumbnail.Inserter = new(lateInserter)

func (l *lateInserter) InsertManyTx(ctx context.Context, tx pgx.Tx, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error) {
	return l.client.InsertManyTx(ctx, tx, params)
}

// TestRegenerateRecordingImages は、録画の画像を作り直すジョブを入れ、待っているジョブには重ねず、
// 終わったジョブがあっても、また入れられることを確認する (#476)。
func TestRegenerateRecordingImages(t *testing.T) {
	t.Parallel()

	inserter := &lateInserter{client: nil}
	dir := t.TempDir()
	f := newFixture(t, &graph.Options{Pools: map[string]string{poolMain: dir}, Jobs: inserter})
	f.syncEPG(t)
	client, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
	require.NoError(t, err)
	inserter.client = client
	recordingID := f.addRecording(t, dir, "こたつ特集", "completed", time.Hour)
	_, rawID, err := graph.ParseGlobalID(recordingID)
	require.NoError(t, err)
	const regenerate = `mutation($id: ID!) { regenerateRecordingImages(id: $id) }`
	queued := func() int {
		var n int
		require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT count(*) FROM river_job WHERE kind = 'thumbnail_generate' AND args->>'recordingId' = $1`,
			rawID).Scan(&n))

		return n
	}
	var got struct {
		RegenerateRecordingImages bool `json:"regenerateRecordingImages"`
	}

	assert.Equal(t, []string{codeForbidden}, f.as(t, "viewer", domain.RoleViewer).query(t, regenerate, map[string]any{varID: recordingID}, nil))
	missing := graph.GlobalID("Recording", uuid.New().String())
	assert.Equal(t, []string{codeNotFound}, f.query(t, regenerate, map[string]any{varID: missing}, nil))

	require.Empty(t, f.query(t, regenerate, map[string]any{varID: recordingID}, &got))
	assert.True(t, got.RegenerateRecordingImages)
	assert.Equal(t, 1, queued())

	// 待っているジョブがあれば、重ねて入れない。
	require.Empty(t, f.query(t, regenerate, map[string]any{varID: recordingID}, &got))
	assert.False(t, got.RegenerateRecordingImages)
	assert.Equal(t, 1, queued())

	// 作り終えた録画は、また作り直せる。
	_, err = f.pool.Exec(t.Context(), `UPDATE river_job SET state = 'completed', finalized_at = now() WHERE kind = 'thumbnail_generate'`)
	require.NoError(t, err)
	require.Empty(t, f.query(t, regenerate, map[string]any{varID: recordingID}, &got))
	assert.True(t, got.RegenerateRecordingImages)
	assert.Equal(t, 2, queued())
}

// TestRecordingsByRuleAndGenre は、録画を、録ったルールとジャンルで絞れることと、
// ルールを消しても、録画にはルールの名前が残ることを確認する (#468)。
func TestRecordingsByRuleAndGenre(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	ruleID := id.New()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO rules (id, name, memo, enabled, conditions, settings, avoid_duplicates, follow_event_relay, created_at, updated_at)
		VALUES ($1, 'アニメのルール', '', true, '{"version":1,"conditions":{}}', '{}', false, true, $2, $2)`, ruleID, testNow())
	require.NoError(t, err)
	byRule := f.addRecording(t, dir, "ルールの録画", "completed", 2*time.Hour)
	f.addRecording(t, dir, "手動の録画", "completed", time.Hour)
	_, rawID, err := graph.ParseGlobalID(byRule)
	require.NoError(t, err)
	// ルールで録った録画は、ルールとジャンル (アニメ・特撮、lv1 = 7) をコピーしてある。
	_, err = f.pool.Exec(t.Context(), `UPDATE recordings SET rule_id = $2, rule_name = 'アニメのルール', genres = '[{"lv1":7,"lv2":0}]' WHERE id = $1`,
		rawID, ruleID)
	require.NoError(t, err)

	ruleGlobalID := graph.GlobalID("Rule", ruleID.String())
	assert.Equal(t, []string{"ルールの録画"}, f.recordings(t, 10, nil, map[string]any{"ruleId": ruleGlobalID}).names())
	assert.Equal(t, []string{"ルールの録画"}, f.recordings(t, 10, nil, map[string]any{fieldGenres: []int{7}}).names())
	assert.Empty(t, f.recordings(t, 10, nil, map[string]any{fieldGenres: []int{0}}).names())
	assert.Equal(t, []string{codeBadUserInput}, f.query(t, listRecordings, map[string]any{varFirst: 10, "filter": map[string]any{fieldGenres: []int{16}}}, nil))

	const ruleOf = `query($id: ID!) { node(id: $id) { ... on Recording { ruleName genres { lv1 lv2 } rule { name } } } }`
	type result struct {
		Node struct {
			RuleName *string `json:"ruleName"`
			Genres   []struct {
				Lv1 int `json:"lv1"`
			} `json:"genres"`
			Rule *struct {
				Name string `json:"name"`
			} `json:"rule"`
		} `json:"node"`
	}
	var got result
	require.Empty(t, f.query(t, ruleOf, map[string]any{varID: byRule}, &got))
	require.NotNil(t, got.Node.Rule)
	assert.Equal(t, "アニメのルール", got.Node.Rule.Name)
	require.Len(t, got.Node.Genres, 1)
	assert.Equal(t, 7, got.Node.Genres[0].Lv1)

	// ルールを消すと、録画からルールは引けなくなるが、名前は残る。
	_, err = f.pool.Exec(t.Context(), "DELETE FROM rules WHERE id = $1", ruleID)
	require.NoError(t, err)
	got = result{}
	require.Empty(t, f.query(t, ruleOf, map[string]any{varID: byRule}, &got))
	assert.Nil(t, got.Node.Rule)
	require.NotNil(t, got.Node.RuleName)
	assert.Equal(t, "アニメのルール", *got.Node.RuleName)
}

// TestReanalyzeRecording は、録画の解析をやり直すジョブを、視聴者ロールでなければ入れられることを確認する (#476)。
// インポートした録画の解析より先に回し、録画中の録画は拒否し、待っているジョブには重ねない。
func TestReanalyzeRecording(t *testing.T) {
	t.Parallel()

	inserter := &lateInserter{client: nil}
	dir := t.TempDir()
	f := newFixture(t, &graph.Options{Pools: map[string]string{poolMain: dir}, Jobs: inserter})
	f.syncEPG(t)
	client, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
	require.NoError(t, err)
	inserter.client = client
	recordingID := f.addRecording(t, dir, "こたつ特集", "completed", time.Hour)
	recordingNow := f.addRecording(t, dir, "こたつ中継", "recording", time.Hour)
	_, rawID, err := graph.ParseGlobalID(recordingID)
	require.NoError(t, err)
	const reanalyze = `mutation($id: ID!) { reanalyzeRecording(id: $id) }`
	queued := func() []int {
		rows, err := f.pool.Query(t.Context(), `SELECT priority FROM river_job WHERE kind = 'recording_analyze' AND args->>'recordingId' = $1`, rawID)
		require.NoError(t, err)
		priorities, err := pgx.CollectRows(rows, pgx.RowTo[int])
		require.NoError(t, err)

		return priorities
	}
	var got struct {
		ReanalyzeRecording bool `json:"reanalyzeRecording"`
	}

	assert.Equal(t, []string{codeForbidden}, f.as(t, "viewer", domain.RoleViewer).query(t, reanalyze, map[string]any{varID: recordingID}, nil))
	assert.Equal(t, []string{codeConflict}, f.query(t, reanalyze, map[string]any{varID: recordingNow}, nil), "a recording in progress")

	require.Empty(t, f.query(t, reanalyze, map[string]any{varID: recordingID}, &got))
	assert.True(t, got.ReanalyzeRecording)
	assert.Equal(t, []int{jobs.PriorityDefault}, queued(), "requested jobs run before those of imported recordings")

	// 待っているジョブがあれば、重ねて入れない。
	require.Empty(t, f.query(t, reanalyze, map[string]any{varID: recordingID}, &got))
	assert.False(t, got.ReanalyzeRecording)
	assert.Len(t, queued(), 1)
}

// TestDetectRecordingCM は、録画の CM の区間を見分けるジョブを、視聴者ロールでなければ、全体の設定にかかわらず入れられることを確認する (#1209)。
// 録画中の録画と、TS のセグメントのない録画は拒否し、待っているジョブには重ねず、見分け終えた録画は見分け直せる。
func TestDetectRecordingCM(t *testing.T) {
	t.Parallel()

	inserter := &lateInserter{client: nil}
	dir := t.TempDir()
	f := newFixture(t, &graph.Options{Pools: map[string]string{poolMain: dir}, Jobs: inserter})
	f.syncEPG(t)
	client, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
	require.NoError(t, err)
	inserter.client = client
	recordingID := f.addRecording(t, dir, "こたつ特集", "completed", time.Hour)
	recordingNow := f.addRecording(t, dir, "こたつ中継", "recording", time.Hour)
	// TS のない録画 (EPGStation からインポートした MP4 だけの録画など)。
	mp4Only := f.addRecording(t, dir, "こたつ再放送", "completed", 2*time.Hour)
	_, rawMP4Only, err := graph.ParseGlobalID(mp4Only)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE recording_files SET kind = 'other' WHERE recording_id = $1", rawMP4Only)
	require.NoError(t, err)
	_, rawID, err := graph.ParseGlobalID(recordingID)
	require.NoError(t, err)
	const detect = `mutation($id: ID!) { detectRecordingCm(id: $id) }`
	queued := func() []string {
		rows, err := f.pool.Query(t.Context(), `SELECT queue FROM river_job WHERE kind = 'recording_cm_detect' AND args->>'recordingId' = $1 ORDER BY id`, rawID)
		require.NoError(t, err)
		queues, err := pgx.CollectRows(rows, pgx.RowTo[string])
		require.NoError(t, err)

		return queues
	}
	var got struct {
		DetectRecordingCM bool `json:"detectRecordingCm"`
	}

	assert.Equal(t, []string{codeForbidden}, f.as(t, "viewer", domain.RoleViewer).query(t, detect, map[string]any{varID: recordingID}, nil))
	assert.Equal(t, []string{codeConflict}, f.query(t, detect, map[string]any{varID: recordingNow}, nil), "a recording in progress")
	assert.Equal(t, []string{codeConflict}, f.query(t, detect, map[string]any{varID: mp4Only}, nil), "a recording without TS segments")
	assert.Equal(t, []string{codeNotFound}, f.query(t, detect, map[string]any{varID: graph.GlobalID("Recording", uuid.New().String())}, nil))
	assert.Empty(t, queued())

	// 全体の設定は既定 (見分けない) のままでも、頼まれたら見分ける。メンバーも頼める。
	require.Empty(t, f.as(t, "member", domain.RoleMember).query(t, detect, map[string]any{varID: recordingID}, &got))
	assert.True(t, got.DetectRecordingCM)
	assert.Equal(t, []string{jobs.QueueCM}, queued())

	// 待っているジョブがあれば、重ねて入れない。
	require.Empty(t, f.query(t, detect, map[string]any{varID: recordingID}, &got))
	assert.False(t, got.DetectRecordingCM)
	assert.Len(t, queued(), 1)

	// 見分け終えた録画は、見分け直せる。
	_, err = f.pool.Exec(t.Context(), "UPDATE river_job SET state = 'completed', finalized_at = now() WHERE kind = 'recording_cm_detect'")
	require.NoError(t, err)
	require.Empty(t, f.query(t, detect, map[string]any{varID: recordingID}, &got))
	assert.True(t, got.DetectRecordingCM)
	assert.Len(t, queued(), 2)
}

// TestRecordingCMDetection は、録画の CM の区間の見分けの状態を、見分けを頼む前、待っている間、見分けている間、失敗した後で返すことを確認する (#1571)。
// 視聴者ロールのユーザーも読め、失敗の理由は返さない。
func TestRecordingCMDetection(t *testing.T) {
	t.Parallel()

	inserter := &lateInserter{client: nil}
	dir := t.TempDir()
	f := newFixture(t, &graph.Options{Pools: map[string]string{poolMain: dir}, Jobs: inserter})
	f.syncEPG(t)
	client, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
	require.NoError(t, err)
	inserter.client = client
	recordingID := f.addRecording(t, dir, "こたつ特集", "completed", time.Hour)
	_, rawID, err := graph.ParseGlobalID(recordingID)
	require.NoError(t, err)

	type detection struct {
		State      string     `json:"state"`
		DetectedAt *time.Time `json:"detectedAt"`
		Progress   *struct {
			Ratio            float64 `json:"ratio"`
			RemainingSeconds *int    `json:"remainingSeconds"`
		} `json:"progress"`
	}
	read := func(t *testing.T, f *fixture) detection {
		t.Helper()

		var got struct {
			Node struct {
				CMDetection detection `json:"cmDetection"`
			} `json:"node"`
		}
		require.Empty(t, f.query(t, `query($id: ID!) { node(id: $id) { ... on Recording { cmDetection { state detectedAt progress { ratio remainingSeconds } } } } }`,
			map[string]any{varID: recordingID}, &got))
		raw, err := json.Marshal(got)
		require.NoError(t, err)
		t.Logf("response: %s", raw)

		return got.Node.CMDetection
	}

	assert.Equal(t, "NOT_DETECTED", read(t, f).State)

	// 頼んだら、動くのを待っている。
	require.Empty(t, f.query(t, `mutation($id: ID!) { detectRecordingCm(id: $id) }`, map[string]any{varID: recordingID}, nil))
	assert.Equal(t, "QUEUED", read(t, f).State)

	// 動いている間は、今の試行の進み具合を返す。視聴者ロールのユーザーも読める。
	var jobID int64
	require.NoError(t, f.pool.QueryRow(t.Context(), `UPDATE river_job SET state = 'running', attempt = 1, attempted_at = $1
		WHERE kind = 'recording_cm_detect' RETURNING id`, testNow()).Scan(&jobID))
	_, err = f.pool.Exec(t.Context(), `INSERT INTO job_progress (job_id, attempt, ratio, remaining_ms, updated_at) VALUES ($1, 1, 0.25, 74600, $2)`, jobID, testNow())
	require.NoError(t, err)
	running := read(t, f.as(t, "viewer", domain.RoleViewer))
	assert.Equal(t, "RUNNING", running.State)
	require.NotNil(t, running.Progress)
	assert.InDelta(t, 0.25, running.Progress.Ratio, 1e-9)
	assert.Equal(t, new(75), running.Progress.RemainingSeconds)

	// 試す回数を使い切ったら、失敗。
	_, err = f.pool.Exec(t.Context(), `UPDATE river_job SET state = 'discarded', finalized_at = now() WHERE id = $1`, jobID)
	require.NoError(t, err)
	failed := read(t, f)
	assert.Equal(t, "FAILED", failed.State)
	assert.Nil(t, failed.Progress)

	// 見分けた記録があり、ジョブを River が消した後は、見分け終えている。
	_, err = f.pool.Exec(t.Context(), `DELETE FROM river_job WHERE id = $1`, jobID)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_cm_detections (recording_id, detector, detector_version, detected_at) VALUES ($1, 'ffmpeg', 1, $2)`,
		rawID, testNow())
	require.NoError(t, err)
	detected := read(t, f)
	assert.Equal(t, "DETECTED", detected.State)
	require.NotNil(t, detected.DetectedAt)
	assert.True(t, testNow().Equal(*detected.DetectedAt))
}

// TestRecordingCMReport は、録画の一覧で、録画ごとに、最後に見分け終えた見分けの、決められなかった理由と映像の欠けの長さを返すことを確認する (#1508)。
// 見分けていない録画と、理由のない録画は、理由を null にする。
func TestRecordingCMReport(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	f := newFixture(t, &graph.Options{Pools: map[string]string{poolMain: dir}})
	f.syncEPG(t)
	noted := f.addRecording(t, dir, "注記あり", "completed", 3*time.Hour)
	clean := f.addRecording(t, dir, "注記なし", "completed", 2*time.Hour)
	undetected := f.addRecording(t, dir, "見分けていない", "completed", time.Hour)
	detect := func(globalID, detector, note string, missingMs int64, at time.Time) {
		t.Helper()
		_, rawID, err := graph.ParseGlobalID(globalID)
		require.NoError(t, err)
		_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_cm_detections (recording_id, detector, detector_version, detected_at, note, video_missing_ms)
			VALUES ($1, $2, 1, $3, $4, $5)`, rawID, detector, at, note, missingMs)
		require.NoError(t, err)
	}
	// 前に見分けた結果は使わず、最後に見分けた結果を使う。
	detect(noted, "ffmpeg", "", 0, testNow().Add(-time.Hour))
	detect(noted, "logo", "the logo cannot be used", 7500, testNow())
	detect(clean, "logo", "", 0, testNow())

	var got struct {
		Recordings struct {
			Edges []struct {
				Node struct {
					ID                    string  `json:"id"`
					CMDetectionNote       *string `json:"cmDetectionNote"`
					CMVideoMissingSeconds float64 `json:"cmVideoMissingSeconds"`
					CMDetection           struct {
						Note                *string `json:"note"`
						VideoMissingSeconds float64 `json:"videoMissingSeconds"`
					} `json:"cmDetection"`
				} `json:"node"`
			} `json:"edges"`
		} `json:"recordings"`
	}
	require.Empty(t, f.query(t, `{ recordings(first: 10) { edges { node { id cmDetectionNote cmVideoMissingSeconds cmDetection { note videoMissingSeconds } } } } }`,
		nil, &got))
	byID := map[string]int{}
	for i, edge := range got.Recordings.Edges {
		byID[edge.Node.ID] = i
		// 一覧の項目は、録画の詳細の見分けの状態と同じ値を返す。
		assert.Equal(t, edge.Node.CMDetection.Note, edge.Node.CMDetectionNote)
		assert.InDelta(t, edge.Node.CMDetection.VideoMissingSeconds, edge.Node.CMVideoMissingSeconds, 1e-9)
	}
	require.Len(t, byID, 3)
	n := got.Recordings.Edges[byID[noted]].Node
	assert.Equal(t, new("the logo cannot be used"), n.CMDetectionNote)
	assert.InDelta(t, 7.5, n.CMVideoMissingSeconds, 1e-9)
	assert.Nil(t, got.Recordings.Edges[byID[clean]].Node.CMDetectionNote)
	assert.Nil(t, got.Recordings.Edges[byID[undetected]].Node.CMDetectionNote)
	assert.Zero(t, got.Recordings.Edges[byID[undetected]].Node.CMVideoMissingSeconds)
}

// TestDeleteRecordings は、録画をまとめて消し、保護した録画、録画中の録画、見つからない録画は飛ばして数えることを確認する (#471)。
func TestDeleteRecordings(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	first := f.addRecording(t, dir, "消す録画 1", "completed", 4*time.Hour)
	second := f.addRecording(t, dir, "消す録画 2", "failed", 3*time.Hour)
	protected := f.addRecording(t, dir, "保護した録画", "completed", 2*time.Hour)
	recordingNow := f.addRecording(t, dir, "録画中の録画", "recording", time.Hour)
	_, rawProtected, err := graph.ParseGlobalID(protected)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET protected = true WHERE id = $1", rawProtected)
	require.NoError(t, err)
	missing := graph.GlobalID("Recording", uuid.New().String())
	const deleteMany = `mutation($ids: [ID!]!) { deleteRecordings(ids: $ids) { processed skipped } }`
	ids := []string{first, second, protected, recordingNow, missing}

	assert.Equal(t, []string{codeForbidden}, f.as(t, "viewer", domain.RoleViewer).query(t, deleteMany, map[string]any{varIDs: ids}, nil))
	tooMany := make([]string, 501)
	for i := range tooMany {
		tooMany[i] = missing
	}
	assert.Equal(t, []string{codeBadUserInput}, f.query(t, deleteMany, map[string]any{varIDs: tooMany}, nil))

	var got struct {
		DeleteRecordings struct {
			Processed int `json:"processed"`
			Skipped   int `json:"skipped"`
		} `json:"deleteRecordings"`
	}
	require.Empty(t, f.query(t, deleteMany, map[string]any{varIDs: ids}, &got))
	assert.Equal(t, 2, got.DeleteRecordings.Processed)
	assert.Equal(t, 3, got.DeleteRecordings.Skipped)
	assert.ElementsMatch(t, []string{"保護した録画", "録画中の録画"}, f.recordings(t, 10, nil, nil).names())
	assert.NoFileExists(t, filepath.Join(dir, "消す録画 1.m2ts"))
	assert.FileExists(t, filepath.Join(dir, "保護した録画.m2ts"))
	var audited int
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM audit_events WHERE action = 'recording.deleted'").Scan(&audited))
	assert.Equal(t, 2, audited, "each deletion is audited")
}

// TestRecordingWatchFrame は、前回見た位置に合うプレビュー画像のフレームを返すことを確認する。
func TestRecordingWatchFrame(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	recordingID := f.addRecording(t, dir, episode1, "completed", time.Hour)
	// 録画は 30 分。プレビュー画像は、0 秒、60 秒、120 秒の 3 フレーム (1 行に収まる)。
	_, err := f.pool.Exec(t.Context(), `UPDATE recordings SET recorded_until = recorded_from + interval '30 minutes' WHERE name = $1`, episode1)
	require.NoError(t, err)
	generatedAt := testNow().Add(-30 * time.Minute)
	f.writeImage(t, dir, "preview.jpg", "jpeg", generatedAt)
	f.writeImage(t, dir, "preview.json", `{"width":160,"height":90,"columns":10,"times":[0,60,120]}`, generatedAt)

	type frame struct {
		URL         string `json:"url"`
		X           int    `json:"x"`
		Y           int    `json:"y"`
		Width       int    `json:"width"`
		Height      int    `json:"height"`
		SheetWidth  int    `json:"sheetWidth"`
		SheetHeight int    `json:"sheetHeight"`
	}
	watchFrame := func(t *testing.T) *frame {
		t.Helper()

		var page struct {
			Recordings struct {
				Edges []struct {
					Node struct {
						WatchFrame *frame `json:"watchFrame"`
					} `json:"node"`
				} `json:"edges"`
			} `json:"recordings"`
		}
		require.Empty(t, f.query(t, `query { recordings(first: 1) { edges { node { watchFrame { url x y width height sheetWidth sheetHeight } } } } }`, nil, &page))
		require.Len(t, page.Recordings.Edges, 1)

		return page.Recordings.Edges[0].Node.WatchFrame
	}
	save := func(t *testing.T, positionMs int64) {
		t.Helper()

		var saved struct {
			SaveWatchPosition recordingNode `json:"saveWatchPosition"`
		}
		require.Empty(t, f.query(t, saveWatchPosition, map[string]any{varID: recordingID, varPositionMs: positionMs}, &saved))
	}

	// 再生していなければ、フレームを返さない。
	assert.Nil(t, watchFrame(t))

	// 再生位置より前で、いちばん近いフレームを返す。
	save(t, 119_000)
	got := watchFrame(t)
	require.NotNil(t, got)
	var rawID string
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT id::text FROM recordings WHERE name = $1`, episode1).Scan(&rawID))
	assert.Equal(t, &frame{
		URL: "/internal/media/recordings/" + rawID + "/preview.jpg?v=" + strconv.FormatInt(generatedAt.Unix(), 10), X: 160, Y: 0, Width: 160, Height: 90, SheetWidth: 480, SheetHeight: 90,
	}, got)

	// 終わりの近くまで見ていたら、見終えたとみなして返さない。
	save(t, 30*60*1000-5_000)
	assert.Nil(t, watchFrame(t))
}

// TestRecordingCMSections は、CM の区間を、録画を始めた日時に足した日時で、始まりの順に返すことを確認する (#479)。
func TestRecordingCMSections(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	f.addRecording(t, dir, episode1, "completed", time.Hour)
	var rawID string
	var recordedFrom time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT id::text, recorded_from FROM recordings WHERE name = $1`, episode1).Scan(&rawID, &recordedFrom))

	type section struct {
		From time.Time `json:"from"`
		To   time.Time `json:"to"`
	}
	sections := func(t *testing.T) []section {
		t.Helper()

		var page struct {
			Recordings struct {
				Edges []struct {
					Node struct {
						CMSections []section `json:"cmSections"`
					} `json:"node"`
				} `json:"edges"`
			} `json:"recordings"`
		}
		require.Empty(t, f.query(t, `query { recordings(first: 1) { edges { node { cmSections { from to } } } } }`, nil, &page))
		require.Len(t, page.Recordings.Edges, 1)

		return page.Recordings.Edges[0].Node.CMSections
	}

	// 見分けていなければ、空にする。
	assert.Empty(t, sections(t))

	_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_cm_detections (recording_id, detector, detector_version, detected_at) VALUES ($1, 'ffmpeg', 1, $2)`,
		rawID, testNow())
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_cm_sections (recording_id, detector, start_offset_ms, end_offset_ms) VALUES
		($1, 'ffmpeg', 600000, 690500), ($1, 'ffmpeg', 0, 59500)`, rawID)
	require.NoError(t, err)

	got := sections(t)
	require.Len(t, got, 2)
	assert.True(t, recordedFrom.Equal(got[0].From))
	assert.True(t, recordedFrom.Add(59500*time.Millisecond).Equal(got[0].To))
	assert.True(t, recordedFrom.Add(10*time.Minute).Equal(got[1].From))
	assert.True(t, recordedFrom.Add(690500*time.Millisecond).Equal(got[1].To))
}

// TestGenerateRecordingCaptions は、録画の字幕を自動生成するジョブを、視聴者ロールでなければ、全体の設定にかかわらず入れられることを確認する (#1682)。
// 録画中の録画と、TS のセグメントのない録画は拒否し、待っているジョブには重ねない。入れたら、状態は待っているになる。
func TestGenerateRecordingCaptions(t *testing.T) {
	t.Parallel()

	inserter := &lateInserter{client: nil}
	dir := t.TempDir()
	f := newFixture(t, &graph.Options{Pools: map[string]string{poolMain: dir}, Jobs: inserter})
	f.syncEPG(t)
	client, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
	require.NoError(t, err)
	inserter.client = client
	recordingID := f.addRecording(t, dir, "こたつ特集", "completed", time.Hour)
	recordingNow := f.addRecording(t, dir, "こたつ中継", "recording", time.Hour)
	mp4Only := f.addRecording(t, dir, "こたつ再放送", "completed", 2*time.Hour)
	_, rawMP4Only, err := graph.ParseGlobalID(mp4Only)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE recording_files SET kind = 'other' WHERE recording_id = $1", rawMP4Only)
	require.NoError(t, err)
	_, rawID, err := graph.ParseGlobalID(recordingID)
	require.NoError(t, err)
	const generate = `mutation($id: ID!) { generateRecordingCaptions(id: $id) }`
	queued := func() []string {
		rows, err := f.pool.Query(t.Context(), `SELECT queue FROM river_job WHERE kind = 'recording_auto_captions' AND args->>'recordingId' = $1 ORDER BY id`, rawID)
		require.NoError(t, err)
		queues, err := pgx.CollectRows(rows, pgx.RowTo[string])
		require.NoError(t, err)

		return queues
	}
	state := func() string {
		var got struct {
			Node struct {
				AutoCaptionsStatus struct {
					State string `json:"state"`
				} `json:"autoCaptionsStatus"`
			} `json:"node"`
		}
		require.Empty(t, f.query(t, `query($id: ID!) { node(id: $id) { ... on Recording { autoCaptionsStatus { state } } } }`, map[string]any{varID: recordingID}, &got))

		return got.Node.AutoCaptionsStatus.State
	}
	var got struct {
		GenerateRecordingCaptions bool `json:"generateRecordingCaptions"`
	}

	assert.Equal(t, []string{codeForbidden}, f.as(t, "viewer", domain.RoleViewer).query(t, generate, map[string]any{varID: recordingID}, nil))
	assert.Equal(t, []string{codeConflict}, f.query(t, generate, map[string]any{varID: recordingNow}, nil), "a recording in progress")
	assert.Equal(t, []string{codeConflict}, f.query(t, generate, map[string]any{varID: mp4Only}, nil), "a recording without TS segments")
	assert.Equal(t, []string{codeNotFound}, f.query(t, generate, map[string]any{varID: graph.GlobalID("Recording", uuid.New().String())}, nil))
	assert.Empty(t, queued())
	assert.Equal(t, "NOT_GENERATED", state())

	// 全体の設定は既定 (生成しない) のままでも、頼まれたら生成する。メンバーも頼める。
	require.Empty(t, f.as(t, "member", domain.RoleMember).query(t, generate, map[string]any{varID: recordingID}, &got))
	assert.True(t, got.GenerateRecordingCaptions)
	assert.Equal(t, []string{jobs.QueueCaptions}, queued())
	assert.Equal(t, "QUEUED", state())

	// 待っているジョブがあれば、重ねて入れない。
	require.Empty(t, f.query(t, generate, map[string]any{varID: recordingID}, &got))
	assert.False(t, got.GenerateRecordingCaptions)
	assert.Len(t, queued(), 1)
}

// TestRecordingAutoCaptions は、自動生成した字幕を、録画を始めた日時に足した日時で、始まりの順に返し、状態に数とモデルを返すことを確認する (#1682)。
// 視聴者ロールのユーザーも読める。
func TestRecordingAutoCaptions(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	f.addRecording(t, dir, episode1, "completed", time.Hour)
	var rawID string
	var recordedFrom time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT id::text, recorded_from FROM recordings WHERE name = $1`, episode1).Scan(&rawID, &recordedFrom))

	type caption struct {
		From time.Time `json:"from"`
		To   time.Time `json:"to"`
		Text string    `json:"text"`
	}
	type node struct {
		AutoCaptions       []caption `json:"autoCaptions"`
		AutoCaptionsStatus struct {
			State string  `json:"state"`
			Model *string `json:"model"`
			Count int     `json:"count"`
		} `json:"autoCaptionsStatus"`
	}
	viewer := f.as(t, "viewer", domain.RoleViewer)
	read := func(t *testing.T) node {
		t.Helper()

		var page struct {
			Recordings struct {
				Edges []struct {
					Node node `json:"node"`
				} `json:"edges"`
			} `json:"recordings"`
		}
		require.Empty(t, viewer.query(t,
			`query { recordings(first: 1) { edges { node { autoCaptions { from to text } autoCaptionsStatus { state model count } } } } }`, nil, &page))
		require.Len(t, page.Recordings.Edges, 1)

		return page.Recordings.Edges[0].Node
	}

	// 生成していなければ、空にする。
	got := read(t)
	assert.Empty(t, got.AutoCaptions)
	assert.Equal(t, "NOT_GENERATED", got.AutoCaptionsStatus.State)
	assert.Nil(t, got.AutoCaptionsStatus.Model)

	_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_auto_captions (recording_id, model, generator_version, generated_at, cues) VALUES
		($1, 'ggml-kotoba-whisper-v2.0-q5_0.bin', 1, $2, '[{"startMs":1500,"endMs":4000,"text":"こんにちは"},{"startMs":600000,"endMs":601000,"text":"1行目\n2行目"}]')`,
		rawID, testNow())
	require.NoError(t, err)

	got = read(t)
	require.Len(t, got.AutoCaptions, 2)
	assert.True(t, recordedFrom.Add(1500*time.Millisecond).Equal(got.AutoCaptions[0].From))
	assert.True(t, recordedFrom.Add(4*time.Second).Equal(got.AutoCaptions[0].To))
	assert.Equal(t, "こんにちは", got.AutoCaptions[0].Text)
	assert.True(t, recordedFrom.Add(10*time.Minute).Equal(got.AutoCaptions[1].From))
	assert.Equal(t, "1行目\n2行目", got.AutoCaptions[1].Text)
	assert.Equal(t, "GENERATED", got.AutoCaptionsStatus.State)
	assert.Equal(t, new("ggml-kotoba-whisper-v2.0-q5_0.bin"), got.AutoCaptionsStatus.Model)
	assert.Equal(t, 2, got.AutoCaptionsStatus.Count)
}

// TestRecordingFailureDetail は、失敗した理由に至ったエラーの本文を、管理者にだけ返し、
// ほかのユーザーには null を返すことを確認する (#1467)。本文は上流のチューナーのホスト名などを含む。
func TestRecordingFailureDetail(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	f.addRecording(t, dir, episode1, "failed", time.Hour)
	const detail = `tuner server responded 500 to GET http://tuner.example/api/services/1/stream?decode=1: upstream: context deadline exceeded`
	_, err := f.pool.Exec(t.Context(), `UPDATE recordings SET failure_reason = 'tuner_unavailable', failure_detail = $2 WHERE name = $1`, episode1, detail)
	require.NoError(t, err)

	tests := []struct {
		role domain.Role
		want *string
	}{
		{role: domain.RoleAdmin, want: new(detail)},
		{role: domain.RoleMember, want: nil},
		{role: domain.RoleViewer, want: nil},
	}
	for _, tt := range tests {
		t.Run(string(tt.role), func(t *testing.T) {
			t.Parallel()

			var page struct {
				Recordings struct {
					Edges []struct {
						Node struct {
							FailureDetail *string `json:"failureDetail"`
						} `json:"node"`
					} `json:"edges"`
				} `json:"recordings"`
			}
			require.Empty(t, f.as(t, "user-"+string(tt.role), tt.role).
				query(t, `query { recordings(first: 1) { edges { node { failureDetail } } } }`, nil, &page))
			require.Len(t, page.Recordings.Edges, 1)
			assert.Equal(t, tt.want, page.Recordings.Edges[0].Node.FailureDetail)
		})
	}
}

// TestRecordingExtended は、録画の番組の詳細を、見出しの順に並べて返すことを確認する (#1646)。
// 詳細を持たない録画 (カラムを足す前にインポートしたものなど) は、空の一覧を返す。
func TestRecordingExtended(t *testing.T) {
	t.Parallel()

	type item struct {
		Heading string `json:"heading"`
		Text    string `json:"text"`
	}
	f, dir := newRecordingFixture(t)
	f.addRecording(t, dir, episode1, "completed", 2*time.Hour)
	f.addRecording(t, dir, episode2, "completed", time.Hour)
	_, err := f.pool.Exec(t.Context(), `UPDATE recordings SET extended = '{"番組内容":"第1話","出演者":"炬燵の猫"}' WHERE name = $1`, episode1)
	require.NoError(t, err)

	var page struct {
		Recordings struct {
			Edges []struct {
				Node struct {
					Name     string `json:"name"`
					Extended []item `json:"extended"`
				} `json:"node"`
			} `json:"edges"`
		} `json:"recordings"`
	}
	require.Empty(t, f.query(t, `query { recordings(first: 2) { edges { node { name extended { heading text } } } } }`, nil, &page))
	got := map[string][]item{}
	for _, edge := range page.Recordings.Edges {
		got[edge.Node.Name] = edge.Node.Extended
	}
	assert.Equal(t, map[string][]item{
		episode1: {{Heading: "出演者", Text: "炬燵の猫"}, {Heading: "番組内容", Text: "第1話"}},
		episode2: {},
	}, got)
}

// TestRecordingFileTuner は、セグメントを書いたストリームを受信していたチューナーを、管理者にだけ返し、
// ほかのユーザーには null を返すことを確認する (#1467)。名前は上流のチューナーのホスト名を含むことがある。
func TestRecordingFileTuner(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	f.addRecording(t, dir, episode1, "completed", time.Hour)
	_, err := f.pool.Exec(t.Context(), `UPDATE recording_files SET tuner_index = -7, tuner_name = 'tuner.example / T0' WHERE path = $1`, episode1+".m2ts")
	require.NoError(t, err)

	type tuner struct {
		Index int    `json:"index"`
		Name  string `json:"name"`
	}
	tests := []struct {
		role domain.Role
		want *tuner
	}{
		{role: domain.RoleAdmin, want: &tuner{Index: -7, Name: "tuner.example / T0"}},
		{role: domain.RoleMember, want: nil},
		{role: domain.RoleViewer, want: nil},
	}
	for _, tt := range tests {
		t.Run(string(tt.role), func(t *testing.T) {
			t.Parallel()

			var page struct {
				Recordings struct {
					Edges []struct {
						Node struct {
							Files []struct {
								Tuner *tuner `json:"tuner"`
							} `json:"files"`
						} `json:"node"`
					} `json:"edges"`
				} `json:"recordings"`
			}
			require.Empty(t, f.as(t, "user-"+string(tt.role), tt.role).
				query(t, `query { recordings(first: 1) { edges { node { files { tuner { index name } } } } } }`, nil, &page))
			require.Len(t, page.Recordings.Edges, 1)
			require.Len(t, page.Recordings.Edges[0].Node.Files, 1)
			assert.Equal(t, tt.want, page.Recordings.Edges[0].Node.Files[0].Tuner)
		})
	}
}

// TestRecordingFileTranscodeFrameRate は、Kotatsu が変換した MP4 の記録に残したフレームレートを返し、セグメントでは null を返すことを
// 確認する (#1509)。
func TestRecordingFileTranscodeFrameRate(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	f.addRecording(t, dir, episode1, "completed", time.Hour)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at,
		transcode_frame_rate, created_at)
		SELECT gen_random_uuid(), recording_id, 'other', pool_id, $2, 1, started_at, ended_at, 60, created_at FROM recording_files WHERE path = $1`,
		episode1+".m2ts", episode1+".720p.mp4")
	require.NoError(t, err)

	var page struct {
		Recordings struct {
			Edges []struct {
				Node struct {
					Files []struct {
						Kind               string `json:"kind"`
						TranscodeFrameRate *int   `json:"transcodeFrameRate"`
					} `json:"files"`
				} `json:"node"`
			} `json:"edges"`
		} `json:"recordings"`
	}
	require.Empty(t, f.query(t, `query { recordings(first: 1) { edges { node { files { kind transcodeFrameRate } } } } }`, nil, &page))
	require.Len(t, page.Recordings.Edges, 1)
	rates := map[string]*int{}
	for _, file := range page.Recordings.Edges[0].Node.Files {
		rates[file.Kind] = file.TranscodeFrameRate
	}
	assert.Equal(t, map[string]*int{"SEGMENT": nil, "OTHER": new(60)}, rates)
}

// TestContinueWatching は、途中まで見た録画を、最後に見た新しい順に返し、少しだけ見た録画と見終えた録画を外すことを確認する (#478、#1301)。
func TestContinueWatching(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	ids := map[string]string{}
	for _, name := range []string{"前半", "後半", "冒頭だけ", "見終えた", "ほぼ見終えた"} {
		ids[name] = f.addRecording(t, dir, name, "completed", 2*time.Hour)
	}
	// 録画中の録画は、終わり (recorded_until) が決まっていない。
	ids["録画中"] = f.addRecording(t, dir, "録画中", "recording", 2*time.Hour)
	// 録画中のほかは、30 分の録画にする。
	_, err := f.pool.Exec(t.Context(), `UPDATE recordings SET recorded_until = recorded_from + interval '30 minutes' WHERE name <> '録画中'`)
	require.NoError(t, err)
	save := func(name string, positionMs int) {
		t.Helper()

		require.Empty(t, f.query(t, saveWatchPosition, map[string]any{varID: ids[name], varPositionMs: positionMs}, nil))
		f.clock.Advance(time.Minute)
	}
	save("前半", 60_000)
	// 続きから再生しても最初から始まる位置 (10 秒より前) は、含めない。
	save("冒頭だけ", 9_000)
	save("見終えた", 30*60_000-5_000)
	// 録画の長さの 90% 以上を見た録画も、見終えたものとして含めない (#1301)。終わりの 10 秒より前でも外す。
	save("ほぼ見終えた", 27*60_000)
	save("録画中", 60_000)
	save("後半", 20*60_000)

	var got struct {
		ContinueWatching []struct {
			Name string `json:"name"`
		} `json:"continueWatching"`
	}
	require.Empty(t, f.query(t, `{ continueWatching { ... on Recording { name } } }`, nil, &got))
	names := make([]string, 0, len(got.ContinueWatching))
	for _, recording := range got.ContinueWatching {
		names = append(names, recording.Name)
	}
	assert.Equal(t, []string{"後半", "録画中", "前半"}, names)

	// ほかのユーザーの再生位置は含めない。
	var other struct {
		ContinueWatching []struct {
			Name string `json:"name"`
		} `json:"continueWatching"`
	}
	otherFixture := f.as(t, "other", domain.RoleMember)
	require.Empty(t, otherFixture.query(t, `{ continueWatching { ... on Recording { name } } }`, nil, &other))
	assert.Empty(t, other.ContinueWatching)

	// 再生位置を消すと、一覧から外れる (#1074)。ほかのユーザーが消しても、自分の再生位置は消えない。
	const clearWatchPosition = `mutation($id: ID!) { clearWatchPosition(id: $id) { ` + recordingFields + ` } }`
	require.Empty(t, otherFixture.query(t, clearWatchPosition, map[string]any{varID: ids["後半"]}, nil))
	var cleared struct {
		ClearWatchPosition recordingNode `json:"clearWatchPosition"`
	}
	require.Empty(t, f.query(t, clearWatchPosition, map[string]any{varID: ids["後半"]}, &cleared))
	assert.Nil(t, cleared.ClearWatchPosition.WatchPositionMs)
	require.Empty(t, f.query(t, `{ continueWatching { ... on Recording { name } } }`, nil, &got))
	names = names[:0]
	for _, recording := range got.ContinueWatching {
		names = append(names, recording.Name)
	}
	assert.Equal(t, []string{"録画中", "前半"}, names)
}

// TestRecordingsLiveThumbnail は、書いている最中のセグメント (大きさ 0、終わりが NULL) にある代表画像の URL を返し、
// 閉じた空のセグメントの画像は返さないことを確認する (録画中の代表画像。#1236)。
func TestRecordingsLiveThumbnail(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		endedAt *time.Time
		want    bool
	}{
		{name: "書いている最中のセグメント", endedAt: nil, want: true},
		{name: "閉じた空のセグメント", endedAt: new(testNow()), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, dir := newRecordingFixture(t)
			f.addRecording(t, dir, episode1, "recording", time.Hour)
			_, err := f.pool.Exec(t.Context(), `UPDATE recording_files SET size = 0, ended_at = $2 WHERE path = $1`, episode1+".m2ts", tt.endedAt)
			require.NoError(t, err)
			f.writeImage(t, dir, "thumbnail.jpg", "jpeg", testNow())

			node := f.recordings(t, 10, nil, nil).Recordings.Edges[0].Node
			assert.Equal(t, tt.want, node.ThumbnailURL != nil)
			assert.Nil(t, node.PreviewURL, "the preview is made after the recording ends")
		})
	}
}

// keywordVar は、GraphQL の KeywordInput の変数。
type keywordVar struct {
	Text          string   `json:"text"`
	Regexp        bool     `json:"regexp"`
	CaseSensitive bool     `json:"caseSensitive"`
	Fields        []string `json:"fields"`
}

const (
	varKeywords        = "keywords"
	varExcludeKeywords = "excludeKeywords"
	lighthouse1        = "灯台の地図～霧笛の夜～ #1"
	lighthouse2        = "灯台の地図〜霧笛の夜〜 #2"
)

// TestRecordingsByKeywordConditions は、録画を、番組の検索と同じキーワードの条件で絞れることを確認する (#966)。
func TestRecordingsByKeywordConditions(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	// 新しい順に、灯台の地図 #2、灯台の地図 #1、港の朝。
	f.addRecording(t, dir, "港の朝", "completed", 3*time.Hour)
	first := f.addRecording(t, dir, lighthouse1, "completed", 2*time.Hour)
	f.addRecording(t, dir, lighthouse2, "completed", time.Hour)
	_, rawID, err := graph.ParseGlobalID(first)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET description = '港の灯台を守る一家の話' WHERE id = $1", rawID)
	require.NoError(t, err)
	// 録画を記録するときと同じく、正規化した番組名と概要を持たせる (設計書 3.5)。
	rows, err := f.pool.Query(t.Context(), "SELECT id, name, description FROM recordings")
	require.NoError(t, err)
	type text struct {
		id                uuid.UUID
		name, description string
	}
	texts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (text, error) {
		var tx text
		err := row.Scan(&tx.id, &tx.name, &tx.description)

		return tx, err
	})
	require.NoError(t, err)
	for _, tx := range texts {
		_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET name_normalized = $2, description_normalized = $3 WHERE id = $1",
			tx.id, domain.Normalize(tx.name), domain.Normalize(tx.description))
		require.NoError(t, err)
	}

	keyword := func(text string, fields ...string) keywordVar {
		return keywordVar{Text: text, Regexp: false, CaseSensitive: false, Fields: fields}
	}
	regexp := func(text string, fields ...string) keywordVar {
		return keywordVar{Text: text, Regexp: true, CaseSensitive: false, Fields: fields}
	}
	tests := []struct {
		name   string
		filter map[string]any
		want   []string
	}{
		{
			// 波ダッシュと全角チルダは、正規化で同じ文字になる (#2041)。
			name:   "a literal keyword in the name",
			filter: map[string]any{varKeywords: []keywordVar{keyword("灯台の地図〜霧笛の夜〜", "NAME")}},
			want:   []string{lighthouse2, lighthouse1},
		},
		{
			name:   "a regular expression",
			filter: map[string]any{varKeywords: []keywordVar{regexp(`#1$`, "NAME")}},
			want:   []string{lighthouse1},
		},
		{
			name:   "a keyword only in the description",
			filter: map[string]any{varKeywords: []keywordVar{keyword("一家", "DESCRIPTION")}},
			want:   []string{lighthouse1},
		},
		{
			name:   "the name does not have the description keyword",
			filter: map[string]any{varKeywords: []keywordVar{keyword("一家", "NAME")}},
			want:   []string{},
		},
		{
			name: "any of the keywords",
			filter: map[string]any{
				varKeywords: []keywordVar{keyword("港の朝", "NAME"), keyword("#2", "NAME")}, "keywordMatch": "ANY",
			},
			want: []string{lighthouse2, "港の朝"},
		},
		{
			name: "an excluded keyword",
			filter: map[string]any{
				varKeywords: []keywordVar{keyword("灯台", "NAME")}, varExcludeKeywords: []keywordVar{keyword("#2", "NAME")},
			},
			want: []string{lighthouse1},
		},
		{
			name:   "only an excluded keyword",
			filter: map[string]any{varExcludeKeywords: []keywordVar{keyword("灯台", "NAME")}},
			want:   []string{"港の朝"},
		},
		{
			name:   "case sensitive",
			filter: map[string]any{varKeywords: []keywordVar{{Text: "#1", Regexp: false, CaseSensitive: true, Fields: []string{"NAME"}}}},
			want:   []string{lighthouse1},
		},
		{
			name: "with the plain keyword",
			filter: map[string]any{
				"keyword": "灯台", varKeywords: []keywordVar{keyword("#1", "NAME")},
			},
			want: []string{lighthouse1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, f.recordings(t, 10, nil, tt.filter).names())
		})
	}

	t.Run("pages through the matched recordings", func(t *testing.T) {
		t.Parallel()

		filter := map[string]any{varKeywords: []keywordVar{keyword("灯台", "NAME")}}
		page := f.recordings(t, 1, nil, filter)
		assert.Equal(t, []string{lighthouse2}, page.names())
		assert.True(t, page.Recordings.PageInfo.HasNextPage)
		next := f.recordings(t, 1, page.Recordings.PageInfo.EndCursor, filter)
		assert.Equal(t, []string{lighthouse1}, next.names())
		assert.False(t, next.Recordings.PageInfo.HasNextPage)
	})

	t.Run("rejects a too large regular expression", func(t *testing.T) {
		t.Parallel()

		tooLarge := keyword(oversizedPattern, "NAME")
		tooLarge.Regexp = true
		filter := map[string]any{varKeywords: []keywordVar{tooLarge}}
		assert.Equal(t, []string{codeBadUserInput + ":keywords[0]"}, f.query(t, listRecordings, map[string]any{varFirst: 10, varFilter: filter}, nil))
	})

	t.Run("rejects the extended description", func(t *testing.T) {
		t.Parallel()

		filter := map[string]any{varKeywords: []keywordVar{keyword("灯台", "EXTENDED")}}
		assert.Equal(t, []string{codeBadUserInput}, f.query(t, listRecordings, map[string]any{varFirst: 10, varFilter: filter}, nil))
	})
}

// TestRecordingsByKeywordConditionsFoldCase は、大文字と小文字を区別しないキーワードを、SQL で粗く絞っても、
// 照合関数 (unicode.SimpleFold でたどれる文字を同じとみなす) が一致とみなす録画を落とさないことを確認する (#2382)。
// ς と σ と Σ は照合関数では同じ文字だが、PostgreSQL の ILIKE は ς と σ を別の文字とみなす。
func TestRecordingsByKeywordConditionsFoldCase(t *testing.T) {
	t.Parallel()

	const sigma, latin = "テストς", "ABC特集"
	f, dir := newRecordingFixture(t)
	f.addRecording(t, dir, sigma, "completed", 2*time.Hour)
	f.addRecording(t, dir, latin, "completed", time.Hour)
	// 録画を記録するときと同じく、正規化した番組名と概要を持たせる (設計書 3.5)。
	_, err := f.pool.Exec(t.Context(), "UPDATE recordings SET name_normalized = name, description_normalized = description")
	require.NoError(t, err)

	tests := []struct {
		name    string
		keyword keywordVar
		want    []string
	}{
		{name: "a lowercase sigma", keyword: keywordVar{Text: "σ", Regexp: false, CaseSensitive: false, Fields: []string{fieldName}}, want: []string{sigma}},
		{name: "mixed with caseless letters", keyword: keywordVar{Text: "テストΣ", Regexp: false, CaseSensitive: false, Fields: []string{fieldName}}, want: []string{sigma}},
		{name: "a case-sensitive keyword", keyword: keywordVar{Text: "σ", Regexp: false, CaseSensitive: true, Fields: []string{fieldName}}, want: []string{}},
		{name: "ASCII letters", keyword: keywordVar{Text: "abc", Regexp: false, CaseSensitive: false, Fields: []string{fieldName}}, want: []string{latin}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			filter := map[string]any{varKeywords: []keywordVar{tt.keyword}}
			assert.Equal(t, tt.want, f.recordings(t, 10, nil, filter).names())
		})
	}
}

// TestRecordingWatched は、録画を終わりの近くまで見ると視聴済みになり、手でも切り替えられ、
// 再生位置を消しても残ることを確認する (#2183)。視聴済みの記録はユーザーごとに持ち、視聴者ロールのユーザーも使える。
func TestRecordingWatched(t *testing.T) {
	t.Parallel()

	const setWatched = `mutation($id: ID!, $watched: Boolean!) { setRecordingWatched(id: $id, watched: $watched) { ` + recordingFields + ` } }`
	const (
		varWatched = "watched"
		byPlayback = "再生で付ける"
		byHand     = "手で付ける"
	)
	f, dir := newRecordingFixture(t)
	played := f.addRecording(t, dir, byPlayback, "completed", 2*time.Hour)
	manual := f.addRecording(t, dir, byHand, "completed", time.Hour)
	_, err := f.pool.Exec(t.Context(), `UPDATE recordings SET recorded_until = recorded_from + interval '30 minutes'`)
	require.NoError(t, err)
	viewerFixture := f.as(t, "viewer", domain.RoleViewer)
	// watched は、ユーザーの録画の一覧から、視聴済みの録画の名前を返す。
	watched := func(t *testing.T, as *fixture) []string {
		t.Helper()

		names := []string{}
		for _, edge := range as.recordings(t, 10, nil, nil).Recordings.Edges {
			if edge.Node.Watched {
				names = append(names, edge.Node.Name)
			}
		}

		return names
	}

	// 途中まで見ただけでは、視聴済みにしない。長さの 90% まで見たら、視聴済みにする。
	var saved struct {
		SaveWatchPosition recordingNode `json:"saveWatchPosition"`
	}
	require.Empty(t, viewerFixture.query(t, saveWatchPosition, map[string]any{varID: played, varPositionMs: 10 * 60_000}, &saved))
	assert.False(t, saved.SaveWatchPosition.Watched)
	require.Empty(t, viewerFixture.query(t, saveWatchPosition, map[string]any{varID: played, varPositionMs: 27 * 60_000}, &saved))
	assert.True(t, saved.SaveWatchPosition.Watched)

	var set struct {
		SetRecordingWatched recordingNode `json:"setRecordingWatched"`
	}
	require.Empty(t, viewerFixture.query(t, setWatched, map[string]any{varID: manual, varWatched: true}, &set))
	assert.True(t, set.SetRecordingWatched.Watched)
	assert.Nil(t, set.SetRecordingWatched.WatchPositionMs, "再生位置は作らない")
	assert.ElementsMatch(t, []string{byPlayback, byHand}, watched(t, viewerFixture))
	assert.Empty(t, watched(t, f), "視聴済みの記録は、ユーザーごとに持つ")

	// 再生位置を消しても、視聴済みの記録は残る。
	require.Empty(t, viewerFixture.query(t, `mutation($id: ID!) { clearWatchPosition(id: $id) { id } }`, map[string]any{varID: played}, nil))
	require.Empty(t, viewerFixture.query(t, `mutation { clearAllWatchPositions }`, nil, nil))
	assert.ElementsMatch(t, []string{byPlayback, byHand}, watched(t, viewerFixture))

	require.Empty(t, viewerFixture.query(t, setWatched, map[string]any{varID: played, varWatched: false}, &set))
	assert.False(t, set.SetRecordingWatched.Watched)
	assert.Equal(t, []string{byHand}, watched(t, viewerFixture))

	missing := graph.GlobalID("Recording", uuid.New().String())
	assert.Equal(t, []string{codeNotFound}, f.query(t, setWatched, map[string]any{varID: missing, varWatched: true}, nil))
	assert.Equal(t, []string{codeNotFound}, f.query(t, setWatched, map[string]any{varID: missing, varWatched: false}, nil))
}
