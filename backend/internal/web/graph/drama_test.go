package graph_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

// DramaTitleOverrideInput の項目。
const (
	fieldProgramName  = "programName"
	fieldTitleKey     = "titleKey"
	fieldReset        = "reset"
	fieldTmdbSeriesID = "tmdbSeriesId"
)

type dramaTitleOverride struct {
	TitleKey     string `json:"titleKey"`
	TmdbSeriesID *int   `json:"tmdbSeriesId"`
}

// TestDramaTitleOverrides は、管理者だけが、ドラマの作品名ごとの TMDB の作品の上書きを読み、変えられることを確認する (#1651)。
// 上書きは家族の中で完結するので、再認証は求めない (設計書 9.5)。
func TestDramaTitleOverrides(t *testing.T) {
	t.Parallel()

	const (
		listQuery = `{ dramaLinking { tokenConfigured } dramaTitleOverrides { titleKey tmdbSeriesId } }`
		update    = `mutation($input: DramaTitleOverrideInput!) { updateDramaTitleOverride(input: $input) { titleKey tmdbSeriesId } }`
		program   = "もうパパ！　＃７　【心底ムカついています】"
		titleKey  = "もうパパ"
	)
	f := newFixture(t, nil)
	input := map[string]any{varInput: map[string]any{fieldProgramName: program, fieldTmdbSeriesID: 331304}}
	assert.Equal(t, []string{codeForbidden, codeForbidden}, f.query(t, listQuery, nil, nil), "only administrators can read the overrides")
	assert.Equal(t, []string{codeForbidden}, f.query(t, update, input, nil), "only administrators can change the overrides")

	admin := f.as(t, adminName, domain.RoleAdmin)
	f.clock.Advance(auth.RecentAuthenticationWindow * 2)
	var updated struct {
		UpdateDramaTitleOverride []dramaTitleOverride `json:"updateDramaTitleOverride"`
	}
	require.Empty(t, admin.query(t, update, input, &updated), "no reauthentication is needed")
	assert.Equal(t, []dramaTitleOverride{{TitleKey: titleKey, TmdbSeriesID: new(331304)}}, updated.UpdateDramaTitleOverride,
		"the title is read from the program name the same way as the matching")

	require.Empty(t, admin.query(t, update, map[string]any{varInput: map[string]any{fieldTitleKey: titleKey, "exclude": true}}, &updated))
	assert.Equal(t, []dramaTitleOverride{{TitleKey: titleKey, TmdbSeriesID: nil}}, updated.UpdateDramaTitleOverride)

	var listed struct {
		DramaLinking struct {
			TokenConfigured bool `json:"tokenConfigured"`
		} `json:"dramaLinking"`
		DramaTitleOverrides []dramaTitleOverride `json:"dramaTitleOverrides"`
	}
	require.Empty(t, admin.query(t, listQuery, nil, &listed))
	assert.False(t, listed.DramaLinking.TokenConfigured, "no TMDB token has been entered")
	assert.Len(t, listed.DramaTitleOverrides, 1)

	for _, bad := range []map[string]any{
		{fieldProgramName: program},
		{fieldProgramName: program, fieldTmdbSeriesID: 1, "exclude": true},
		{fieldProgramName: program, fieldTmdbSeriesID: 0},
		{fieldProgramName: program, fieldTmdbSeriesID: 1 << 40},
		{fieldProgramName: program, fieldTitleKey: titleKey, fieldReset: true},
		{fieldTitleKey: " ・ ", fieldReset: true},
	} {
		assert.Equal(t, []string{codeBadUserInput}, admin.query(t, update, map[string]any{varInput: bad}, nil), "%v", bad)
	}

	require.Empty(t, admin.query(t, update, map[string]any{varInput: map[string]any{fieldTitleKey: titleKey, fieldReset: true}}, &updated))
	assert.Empty(t, updated.UpdateDramaTitleOverride)
}

// TestDramaLinkingToken は、管理者だけが TMDB のトークンを入れられ、トークンそのものは返さず末尾の数文字だけを返すこと、
// 空にすれば消えること、変えるときは直近の再認証を求めることを確認する (#1651、設計書 9.5)。
func TestDramaLinkingToken(t *testing.T) {
	t.Parallel()

	const (
		status   = `{ dramaLinking { tokenConfigured tokenHint } }`
		update   = `mutation($token: String!) { updateDramaLinkingToken(token: $token) { tokenConfigured tokenHint } }`
		varToken = "token"
		entered  = "eyJhbGciOiJIUzI1NiJ9.eyJhdWQiOiJ0ZXN0In0.signature-wxyz"
	)
	type linking struct {
		TokenConfigured bool    `json:"tokenConfigured"`
		TokenHint       *string `json:"tokenHint"`
	}
	f := newFixture(t, nil)
	input := map[string]any{varToken: entered}
	assert.Equal(t, []string{codeForbidden}, f.query(t, status, nil, nil), "members cannot see the token")
	assert.Equal(t, []string{codeForbidden}, f.query(t, update, input, nil), "members cannot change the token")

	admin := f.as(t, adminName, domain.RoleAdmin)
	var got struct {
		DramaLinking linking `json:"dramaLinking"`
	}
	require.Empty(t, admin.query(t, status, nil, &got))
	assert.Equal(t, linking{TokenConfigured: false, TokenHint: nil}, got.DramaLinking)

	var updated struct {
		UpdateDramaLinkingToken linking `json:"updateDramaLinkingToken"`
	}
	require.Empty(t, admin.query(t, update, input, &updated))
	assert.Equal(t, linking{TokenConfigured: true, TokenHint: new("wxyz")}, updated.UpdateDramaLinkingToken)
	require.Empty(t, admin.query(t, status, nil, &got))
	assert.Equal(t, linking{TokenConfigured: true, TokenHint: new("wxyz")}, got.DramaLinking)

	assert.Equal(t, []string{codeBadUserInput}, admin.query(t, update, map[string]any{varToken: "two words"}, nil))

	require.Empty(t, admin.query(t, update, map[string]any{varToken: ""}, &updated))
	assert.Equal(t, linking{TokenConfigured: false, TokenHint: nil}, updated.UpdateDramaLinkingToken, "an empty token deletes it")

	f.clock.Advance(auth.RecentAuthenticationWindow * 2)
	assert.Equal(t, []string{codeReauthRequired}, admin.query(t, update, input, nil))
}

// TestDramaEpisodesInLists は、番組表と録画の一覧で結びついた作品を選んでも、番組と録画ごとに、そのものの作品だけを返すことを確認する (#2828)。
func TestDramaEpisodesInLists(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	var from, to time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT min(start_at), max(end_at) FROM programs`).Scan(&from, &to))
	wantPrograms := map[string]int{}
	wantRecordings := map[string]int{}
	for eventID, seriesID := range map[int]int{1: 100, 2: 200} {
		_, err := f.pool.Exec(t.Context(), `INSERT INTO program_drama_matches (service_id, start_at, event_id, title_key, tmdb_series_id, series_source, matched_at)
			SELECT service_id, start_at, event_id, 'key', $2, 'search', now() FROM programs WHERE service_id = 3273601024 AND event_id = $1`, eventID, seriesID)
		require.NoError(t, err)
		recordingID := id.New()
		_, err = f.pool.Exec(t.Context(), `INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
			SELECT $1, service_id, name, '', start_at, end_at, 'completed', start_at, now(), now() FROM programs WHERE service_id = 3273601024 AND event_id = $2`,
			recordingID, eventID)
		require.NoError(t, err)
		_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_drama_matches (recording_id, tmdb_series_id, series_source, matched_at)
			VALUES ($1, $2, 'search', now())`, recordingID, seriesID)
		require.NoError(t, err)
		wantPrograms[graph.GlobalID("Program", fmt.Sprintf("3273601024.%d", eventID))] = seriesID
		wantRecordings[graph.GlobalID("Recording", recordingID.String())] = seriesID
	}

	type linked struct {
		ID           string `json:"id"`
		DramaEpisode *struct {
			Series struct {
				TmdbID int `json:"tmdbId"`
			} `json:"series"`
		} `json:"dramaEpisode"`
	}
	var got struct {
		Guide []struct {
			Programs []linked `json:"programs"`
		} `json:"guide"`
		Recordings struct {
			Edges []struct {
				Node linked `json:"node"`
			} `json:"edges"`
		} `json:"recordings"`
	}
	require.Empty(t, f.query(t, `query($from: Time!, $to: Time!) {
		guide(from: $from, to: $to) { programs { id dramaEpisode { series { tmdbId } } } }
		recordings(first: 10) { edges { node { id dramaEpisode { series { tmdbId } } } } }
	}`, map[string]any{varFrom: from.Format(time.RFC3339), varTo: to.Format(time.RFC3339)}, &got))
	programs := map[string]int{}
	count := 0
	for _, row := range got.Guide {
		for _, program := range row.Programs {
			count++
			if program.DramaEpisode != nil {
				programs[program.ID] = program.DramaEpisode.Series.TmdbID
			}
		}
	}
	recordings := map[string]int{}
	for _, edge := range got.Recordings.Edges {
		require.NotNil(t, edge.Node.DramaEpisode)
		recordings[edge.Node.ID] = edge.Node.DramaEpisode.Series.TmdbID
	}
	assert.Equal(t, wantPrograms, programs)
	assert.Greater(t, count, len(programs), "the guide has programs without episodes")
	assert.Equal(t, wantRecordings, recordings)
}
