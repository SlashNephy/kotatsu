package graph_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const timeshiftCaptionSearch = `query($keywords: [CaptionKeywordInput!]!, $service: ID) {
	timeshiftCaptionSearch(keywords: $keywords, serviceId: $service) {
		truncated results { program { name startAt service { id } } matches { from to text } } } }`

type timeshiftCaptionSearchResult struct {
	TimeshiftCaptionSearch struct {
		Truncated bool `json:"truncated"`
		Results   []struct {
			Program timeshiftProgram `json:"program"`
			Matches []struct {
				From time.Time `json:"from"`
				To   time.Time `json:"to"`
				Text string    `json:"text"`
			} `json:"matches"`
		} `json:"results"`
	} `json:"timeshiftCaptionSearch"`
}

// TestTimeshiftCaptionSearch は、視聴者が、バッファの番組を字幕の文で探し、当たった字幕を放送の時刻で受け取ることを確認する (#3277)。
// サービスを絞ったときは、ほかのサービスの番組を返さない。
func TestTimeshiftCaptionSearch(t *testing.T) {
	t.Parallel()

	f := newFixture(t, &graph.Options{TimeshiftDir: t.TempDir()})
	f.syncEPG(t)
	startedAt := f.clock.Now().Add(-10 * time.Minute)
	chunkID := id.New()
	exec := func(sql string, args ...any) {
		_, err := f.pool.Exec(t.Context(), sql, args...)
		require.NoError(t, err)
	}
	exec(`INSERT INTO timeshift_channels (service_id, retention_seconds, created_at, updated_at) VALUES ($1, 7200, $2, $2)`, timeshiftServiceKey, startedAt)
	exec(`INSERT INTO timeshift_chunks (id, service_id, path, size, started_at, ended_at, created_at) VALUES ($1, $2, 'a', 1, $3, $4, $3)`,
		chunkID, timeshiftServiceKey, startedAt, startedAt.Add(5*time.Minute))
	exec(`INSERT INTO timeshift_programs (service_id, started_at, event_id, name, ended_at) VALUES ($1, $2, 1, 'こたつ', $3)`,
		timeshiftServiceKey, startedAt, startedAt.Add(5*time.Minute))
	exec(`INSERT INTO timeshift_arib_captions (chunk_id, extracted_at, cues) VALUES ($1, $2, '[{"startMs":1000,"endMs":2500,"text":"みかん"},{"startMs":3000,"endMs":4000,"text":"お茶"}]')`,
		chunkID, f.clock.Now())
	viewer := f.as(t, "viewer", domain.RoleViewer)
	keywords := func(text string) map[string]any {
		return map[string]any{varKeywords: []captionKeywordVar{{Text: text, Regexp: false, CaseSensitive: false}}}
	}

	var got timeshiftCaptionSearchResult
	require.Empty(t, viewer.query(t, timeshiftCaptionSearch, keywords("みかん"), &got))
	assert.False(t, got.TimeshiftCaptionSearch.Truncated)
	require.Len(t, got.TimeshiftCaptionSearch.Results, 1)
	result := got.TimeshiftCaptionSearch.Results[0]
	assert.Equal(t, "こたつ", result.Program.Name)
	assert.Equal(t, timeshiftServiceID(), result.Program.Service.ID)
	require.Len(t, result.Matches, 1)
	assert.Equal(t, "みかん", result.Matches[0].Text)
	assert.WithinDuration(t, startedAt.Add(time.Second), result.Matches[0].From, 0)
	assert.WithinDuration(t, startedAt.Add(2500*time.Millisecond), result.Matches[0].To, 0)

	other := keywords("みかん")
	other[varService] = graph.GlobalID("Service", "3273601025")
	got = timeshiftCaptionSearchResult{}
	require.Empty(t, viewer.query(t, timeshiftCaptionSearch, other, &got))
	assert.Empty(t, got.TimeshiftCaptionSearch.Results)

	assert.Equal(t, []string{codeBadUserInput}, viewer.query(t, timeshiftCaptionSearch, map[string]any{varKeywords: []captionKeywordVar{}}, nil))
}

// TestTimeshiftCaptionSearchTruncated は、当たった番組が 100 を超えたら、新しい 100 番組だけを返し、返していない番組があることを示すことを確認する。
func TestTimeshiftCaptionSearchTruncated(t *testing.T) {
	t.Parallel()

	f := newFixture(t, &graph.Options{TimeshiftDir: t.TempDir()})
	f.syncEPG(t)
	startedAt := f.clock.Now().Add(-101 * time.Minute)
	chunkID := id.New()
	exec := func(sql string, args ...any) {
		_, err := f.pool.Exec(t.Context(), sql, args...)
		require.NoError(t, err)
	}
	exec(`INSERT INTO timeshift_channels (service_id, retention_seconds, created_at, updated_at) VALUES ($1, 7200, $2, $2)`, timeshiftServiceKey, startedAt)
	exec(`INSERT INTO timeshift_chunks (id, service_id, path, size, started_at, ended_at, created_at) VALUES ($1, $2, 'a', 1, $3, $4, $3)`,
		chunkID, timeshiftServiceKey, startedAt, f.clock.Now())
	// 1 分ずつの番組を 101 個並べ、どれにも同じ字幕を 1 つ出す。
	exec(`INSERT INTO timeshift_programs (service_id, started_at, event_id, name, ended_at)
		SELECT $1, $2::timestamptz + n * interval '1 minute', n + 1, '番組' || n, $2::timestamptz + (n + 1) * interval '1 minute' FROM generate_series(0, 100) n`, timeshiftServiceKey, startedAt)
	exec(`INSERT INTO timeshift_arib_captions (chunk_id, extracted_at, cues)
		SELECT $1, $2, jsonb_agg(jsonb_build_object('startMs', n * 60000 + 1000, 'endMs', n * 60000 + 2000, 'text', 'みかん') ORDER BY n) FROM generate_series(0, 100) n`, chunkID, f.clock.Now())

	var got timeshiftCaptionSearchResult
	variables := map[string]any{varKeywords: []captionKeywordVar{{Text: "みかん", Regexp: false, CaseSensitive: false}}}
	require.Empty(t, f.as(t, "viewer", domain.RoleViewer).query(t, timeshiftCaptionSearch, variables, &got))
	assert.True(t, got.TimeshiftCaptionSearch.Truncated)
	require.Len(t, got.TimeshiftCaptionSearch.Results, 100)
	assert.Equal(t, "番組100", got.TimeshiftCaptionSearch.Results[0].Program.Name)
	assert.Equal(t, "番組1", got.TimeshiftCaptionSearch.Results[99].Program.Name)
}

// TestTimeshiftServices は、視聴者にも、タイムシフトで録っているサービスを返すことを確認する。タイムシフトのディレクトリがなければ、録る設定が残っていても返さない。
func TestTimeshiftServices(t *testing.T) {
	t.Parallel()

	const subServiceKey = timeshiftServiceKey + 1
	sub := graph.GlobalID("Service", "3273601025")
	for _, tt := range []struct {
		name     string
		dir      string
		services []int64
		want     []string
	}{
		{name: "サービス ID の順に返す", dir: t.TempDir(), services: []int64{subServiceKey, timeshiftServiceKey}, want: []string{timeshiftServiceID(), sub}},
		{name: "録っている放送局がない", dir: t.TempDir(), services: []int64{}, want: []string{}},
		{name: "ディレクトリがない", dir: "", services: []int64{timeshiftServiceKey}, want: []string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, &graph.Options{TimeshiftDir: tt.dir})
			f.syncEPG(t)
			for _, service := range tt.services {
				_, err := f.pool.Exec(t.Context(), `INSERT INTO timeshift_channels (service_id, retention_seconds, while_watching, created_at, updated_at) VALUES ($1, 7200, true, $2, $2)`, service, f.clock.Now())
				require.NoError(t, err)
			}

			var got struct {
				TimeshiftServices []struct {
					ID string `json:"id"`
				} `json:"timeshiftServices"`
			}
			require.Empty(t, f.as(t, "viewer", domain.RoleViewer).query(t, `{ timeshiftServices { id } }`, nil, &got))
			// 空のときに null でなく [] を返すことも見るので、nil にならない形で集める。
			require.NotNil(t, got.TimeshiftServices)
			ids := make([]string, 0, len(got.TimeshiftServices))
			for _, service := range got.TimeshiftServices {
				ids = append(ids, service.ID)
			}
			assert.Equal(t, tt.want, ids)
		})
	}
}
