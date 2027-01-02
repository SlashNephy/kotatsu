package graph_test

import (
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const (
	ruleFields = `id name memo enabled validFrom validUntil avoidDuplicates duplicateWindowDays followEventRelay
		conditions { keywords { text regexp caseSensitive fields } keywordMatch channelTypes services { name } genres { lv1 lv2 } timeRanges { weekdays startMinute durationMinutes } freeOnly }
		settings { priority startMarginSeconds poolId }
		createdBy { username } updatedBy { username }`
	createRule  = `mutation($input: RuleInput!) { createRule(input: $input) { ` + ruleFields + ` } }`
	updateRule  = `mutation($id: ID!, $input: RuleInput!) { updateRule(id: $id, input: $input) { ` + ruleFields + ` } }`
	setEnabled  = `mutation($id: ID!, $enabled: Boolean!) { setRuleEnabled(id: $id, enabled: $enabled) { ` + ruleFields + ` } }`
	deleteRule  = `mutation($id: ID!) { deleteRule(id: $id) }`
	previewRule = `query($input: RuleInput!, $first: Int!, $after: String) {
		previewRule(input: $input, first: $first, after: $after) { edges { node { name startAt } } pageInfo { hasNextPage endCursor } }
	}`
)

type settingsInput struct {
	Priority *int `json:"priority,omitempty"`
}

type timeRangeInput struct {
	Weekdays        []int `json:"weekdays"`
	StartMinute     int   `json:"startMinute"`
	DurationMinutes int   `json:"durationMinutes"`
}

type ruleConditionsInput struct {
	conditionsInput

	TimeRanges []timeRangeInput `json:"timeRanges,omitempty"`
}

type ruleInput struct {
	Name                string              `json:"name"`
	Memo                string              `json:"memo,omitempty"`
	Enabled             *bool               `json:"enabled,omitempty"`
	Conditions          ruleConditionsInput `json:"conditions"`
	Settings            *settingsInput      `json:"settings,omitempty"`
	ValidFrom           string              `json:"validFrom,omitempty"`
	ValidUntil          string              `json:"validUntil,omitempty"`
	AvoidDuplicates     bool                `json:"avoidDuplicates"`
	DuplicateWindowDays *int                `json:"duplicateWindowDays,omitempty"`
}

type username struct {
	Username string `json:"username"`
}

type ruleResult struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Memo       string     `json:"memo"`
	Enabled    bool       `json:"enabled"`
	ValidFrom  *time.Time `json:"validFrom"`
	ValidUntil *time.Time `json:"validUntil"`
	Conditions struct {
		Keywords []struct {
			Text   string   `json:"text"`
			Fields []string `json:"fields"`
		} `json:"keywords"`
		KeywordMatch string   `json:"keywordMatch"`
		ChannelTypes []string `json:"channelTypes"`
		Services     []struct {
			Name string `json:"name"`
		} `json:"services"`
		TimeRanges []timeRangeInput `json:"timeRanges"`
	} `json:"conditions"`
	Settings struct {
		Priority *int `json:"priority"`
	} `json:"settings"`
	DuplicateWindowDays *int      `json:"duplicateWindowDays"`
	CreatedBy           *username `json:"createdBy"`
	UpdatedBy           *username `json:"updatedBy"`
}

type previewResult struct {
	PreviewRule struct {
		Edges []struct {
			Node struct {
				Name string `json:"name"`
			} `json:"node"`
		} `json:"edges"`
		PageInfo struct {
			HasNextPage bool    `json:"hasNextPage"`
			EndCursor   *string `json:"endCursor"`
		} `json:"pageInfo"`
	} `json:"previewRule"`
}

func (r *previewResult) names() []string {
	names := make([]string, 0, len(r.PreviewRule.Edges))
	for _, edge := range r.PreviewRule.Edges {
		names = append(names, edge.Node.Name)
	}

	return names
}

// testProgramRule は、こたつテスト1 のテスト番組に一致するルールの内容を返す。
func testProgramRule(services map[string]string) ruleInput {
	return ruleInput{
		Name: "テスト番組",
		Conditions: ruleConditionsInput{
			conditionsInput: conditionsInput{
				Keywords: []keywordInput{{Text: "テスト番組", Regexp: false, Fields: []string{fieldName}}},
				Services: []string{services["こたつテスト1"]},
			},
		},
	}
}

func ruleVariables(id string, input ruleInput) map[string]any {
	variables := map[string]any{varInput: input}
	if id != "" {
		variables["id"] = id
	}

	return variables
}

// TestRules は、ルールを作り、取得し、変え、消せることと、その操作が操作者とともに監査ログに残ることを確認する。
func TestRules(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	services := f.serviceIDs(t)

	input := testProgramRule(services)
	input.Memo = "毎日"
	input.Settings = &settingsInput{Priority: new(3)}
	input.ValidFrom, input.ValidUntil = noon, "2026-12-31T15:00:00Z"
	input.DuplicateWindowDays = new(7)
	input.Conditions.TimeRanges = []timeRangeInput{{Weekdays: []int{6}, StartMinute: 1200, DurationMinutes: 120}}
	input.Conditions.KeywordMatch = keywordMatchAny
	var created struct {
		CreateRule ruleResult `json:"createRule"`
	}
	require.Empty(t, f.query(t, createRule, ruleVariables("", input), &created))
	got := created.CreateRule
	assert.Equal(t, "テスト番組", got.Name)
	assert.Equal(t, "毎日", got.Memo)
	assert.True(t, got.Enabled)
	assert.Equal(t, []string{fieldName}, got.Conditions.Keywords[0].Fields)
	assert.Equal(t, "ANY", got.Conditions.KeywordMatch)
	assert.Equal(t, "こたつテスト1", got.Conditions.Services[0].Name)
	assert.Equal(t, []timeRangeInput{{Weekdays: []int{6}, StartMinute: 1200, DurationMinutes: 120}}, got.Conditions.TimeRanges)
	assert.Equal(t, new(3), got.Settings.Priority)
	assert.Equal(t, new(7), got.DuplicateWindowDays)
	assert.Equal(t, &username{Username: testUsername}, got.CreatedBy)

	// 一覧と node で、同じルールを引ける。
	var listed struct {
		Rules []ruleResult `json:"rules"`
	}
	require.Empty(t, f.query(t, `{ rules { `+ruleFields+` } }`, nil, &listed))
	assert.Equal(t, []ruleResult{got}, listed.Rules)
	var node struct {
		Node ruleResult `json:"node"`
	}
	require.Empty(t, f.query(t, `query($id: ID!) { node(id: $id) { ... on Rule { `+ruleFields+` } } }`, map[string]any{"id": got.ID}, &node))
	assert.Equal(t, got, node.Node)

	// 別のメンバーが変える。ルールは家族で共有する (設計書 9.7)。
	other := f.as(t, "other", domain.RoleMember)
	var updated struct {
		UpdateRule ruleResult `json:"updateRule"`
	}
	input.Name, input.Settings = "テスト番組 (変更)", nil
	require.Empty(t, other.query(t, updateRule, ruleVariables(got.ID, input), &updated))
	assert.Equal(t, "テスト番組 (変更)", updated.UpdateRule.Name)
	assert.Nil(t, updated.UpdateRule.Settings.Priority)
	assert.Equal(t, &username{Username: testUsername}, updated.UpdateRule.CreatedBy)
	assert.Equal(t, &username{Username: "other"}, updated.UpdateRule.UpdatedBy)

	var disabled struct {
		SetRuleEnabled ruleResult `json:"setRuleEnabled"`
	}
	require.Empty(t, f.query(t, setEnabled, map[string]any{"id": got.ID, varEnabled: false}, &disabled))
	assert.False(t, disabled.SetRuleEnabled.Enabled)
	require.Empty(t, f.query(t, setEnabled, map[string]any{"id": got.ID, varEnabled: true}, &disabled))
	assert.True(t, disabled.SetRuleEnabled.Enabled)

	var deleted struct {
		DeleteRule string `json:"deleteRule"`
	}
	require.Empty(t, f.query(t, deleteRule, map[string]any{"id": got.ID}, &deleted))
	assert.Equal(t, got.ID, deleted.DeleteRule)
	require.Empty(t, f.query(t, `{ rules { id } }`, nil, &listed))
	assert.Empty(t, listed.Rules)

	var actions []string
	rows, err := f.pool.Query(t.Context(), `SELECT action FROM audit_events WHERE target_type = 'rule' AND user_agent = $1 ORDER BY occurred_at, action`, testUserAgent)
	require.NoError(t, err)
	for rows.Next() {
		var action string
		require.NoError(t, rows.Scan(&action))
		actions = append(actions, action)
	}
	require.NoError(t, rows.Err())
	assert.ElementsMatch(t, []string{"rule.create", "rule.update", "rule.disable", "rule.enable", "rule.delete"}, actions)
}

// TestRuleActivity は、毎週録っていたルールに一致する番組がなくなると、止まったルールの状態と最後に録った録画を返すことを確認する (#3276)。
// 録れているルールでは null を返す。
func TestRuleActivity(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	services := f.serviceIDs(t)
	var created struct {
		CreateRule ruleResult `json:"createRule"`
	}
	require.Empty(t, f.query(t, createRule, ruleVariables("", testProgramRule(services)), &created))
	_, rawID, err := graph.ParseGlobalID(created.CreateRule.ID)
	require.NoError(t, err)

	type activity struct {
		State         string    `json:"state"`
		IntervalWeeks int       `json:"intervalWeeks"`
		MissedCount   int       `json:"missedCount"`
		ExpectedAt    time.Time `json:"expectedAt"`
		LastRecorded  struct {
			Service struct {
				Name string `json:"name"`
			} `json:"service"`
			Name        string    `json:"name"`
			RuleKeyword string    `json:"ruleKeyword"`
			StartAt     time.Time `json:"startAt"`
			RecordingID *string   `json:"recordingId"`
		} `json:"lastRecorded"`
	}
	var got struct {
		Rules []struct {
			Activity *activity `json:"activity"`
		} `json:"rules"`
	}
	const query = `{ rules { activity { state intervalWeeks missedCount expectedAt lastRecorded { service { name } name ruleKeyword startAt recordingId } } } }`
	require.Empty(t, f.query(t, query, nil, &got))
	require.Len(t, got.Rules, 1)
	assert.Nil(t, got.Rules[0].Activity)

	now := f.clock.Now().UTC()
	slot := now.Truncate(time.Hour)
	for n := 1; n <= 3; n++ {
		_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at, rule_id)
			SELECT gen_random_uuid(), id, '毎週の番組', '毎週の番組 #1', $1, $1, $1, $2 FROM services WHERE name = 'こたつテスト1'`, slot.AddDate(0, 0, -7*n), rawID)
		require.NoError(t, err)
	}
	_, err = f.pool.Exec(t.Context(), "UPDATE rules SET updated_at = $1", slot.AddDate(0, 0, -28))
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "INSERT INTO rule_matches (rule_id) VALUES ($1)", rawID)
	require.NoError(t, err)

	require.Empty(t, f.query(t, query, nil, &got))
	require.Len(t, got.Rules, 1)
	stalled := got.Rules[0].Activity
	require.NotNil(t, stalled)
	assert.Equal(t, "STALLED", stalled.State)
	assert.Equal(t, 1, stalled.IntervalWeeks)
	assert.Equal(t, 1, stalled.MissedCount)
	assert.Equal(t, slot, stalled.ExpectedAt.UTC())
	assert.Equal(t, "こたつテスト1", stalled.LastRecorded.Service.Name)
	assert.Equal(t, "毎週の番組 #1", stalled.LastRecorded.Name)
	assert.Equal(t, "毎週の番組", stalled.LastRecorded.RuleKeyword)
	assert.Equal(t, slot.AddDate(0, 0, -7), stalled.LastRecorded.StartAt.UTC())
	assert.Nil(t, stalled.LastRecorded.RecordingID)
}

func TestRuleErrors(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	services := f.serviceIDs(t)
	var created struct {
		CreateRule ruleResult `json:"createRule"`
	}
	require.Empty(t, f.query(t, createRule, ruleVariables("", testProgramRule(services)), &created))
	ruleID := created.CreateRule.ID
	viewer := f.as(t, "child", domain.RoleViewer)

	invalid := func(modify func(*ruleInput)) map[string]any {
		input := testProgramRule(services)
		modify(&input)

		return ruleVariables("", input)
	}
	invalidPreview := func(modify func(*ruleInput)) map[string]any {
		variables := invalid(modify)
		variables[varFirst] = 1

		return variables
	}
	tests := []struct {
		name      string
		f         *fixture
		query     string
		variables map[string]any
		want      string
	}{
		{name: "viewer cannot create", f: viewer, query: createRule, variables: ruleVariables("", testProgramRule(services)), want: codeForbidden},
		{name: "viewer cannot update", f: viewer, query: updateRule, variables: ruleVariables(ruleID, testProgramRule(services)), want: codeForbidden},
		{name: "viewer cannot disable", f: viewer, query: setEnabled, variables: map[string]any{"id": ruleID, varEnabled: false}, want: codeForbidden},
		{name: "viewer cannot delete", f: viewer, query: deleteRule, variables: map[string]any{"id": ruleID}, want: codeForbidden},
		{name: "blank name", f: f, query: createRule, variables: invalid(func(in *ruleInput) { in.Name = " " }), want: codeBadUserInput},
		{name: "invalid regular expression", f: f, query: createRule, variables: invalid(func(in *ruleInput) {
			in.Conditions.Keywords = []keywordInput{{Text: "(", Regexp: true, Fields: []string{fieldName}}}
		}), want: codeBadUserInput + ":keywords[0]"},
		{name: "too large regular expression", f: f, query: createRule, variables: invalid(func(in *ruleInput) {
			in.Conditions.Keywords = []keywordInput{keyword(oversizedPattern, true)}
		}), want: codeBadUserInput + ":keywords[0]"},
		{name: "invalid duplicate window", f: f, query: createRule, variables: invalid(func(in *ruleInput) { in.DuplicateWindowDays = new(0) }), want: codeBadUserInput},
		{name: "invalid priority", f: f, query: createRule, variables: invalid(func(in *ruleInput) { in.Settings = &settingsInput{Priority: new(11)} }), want: codeBadUserInput},
		{name: "empty valid period", f: f, query: createRule, variables: invalid(func(in *ruleInput) { in.ValidFrom, in.ValidUntil = noon, noon }), want: codeBadUserInput},
		{name: "preview without programs to return", f: f, query: previewRule, variables: map[string]any{varInput: testProgramRule(services), varFirst: 0}, want: codeBadUserInput},
		{name: "preview with too many programs to return", f: f, query: previewRule, variables: map[string]any{varInput: testProgramRule(services), varFirst: 101}, want: codeBadUserInput},
		{name: "preview with an empty valid period", f: f, query: previewRule, variables: invalidPreview(func(in *ruleInput) { in.ValidFrom, in.ValidUntil = noon, noon }), want: codeBadUserInput},
		{name: "invalid rule ID", f: f, query: deleteRule, variables: map[string]any{"id": "invalid"}, want: codeBadUserInput},
		{
			name: "unknown rule", f: f, query: setEnabled,
			variables: map[string]any{"id": "UnVsZTowMWExMjI4MC0wN2IwLTc1NzYtYWQwMC0xMWYzYjM3MGVkY2E", varEnabled: true}, want: codeNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, []string{tt.want}, tt.f.query(t, tt.query, tt.variables, nil))
		})
	}

	// 視聴者ロールのユーザーも、ルールの一覧とプレビューは見られる。
	t.Run("viewer can read", func(t *testing.T) {
		t.Parallel()

		var listed struct {
			Rules []ruleResult `json:"rules"`
		}
		require.Empty(t, viewer.query(t, `{ rules { id } }`, nil, &listed))
		assert.Len(t, listed.Rules, 1)
		var preview previewResult
		require.Empty(t, viewer.query(t, previewRule, map[string]any{varInput: testProgramRule(services), varFirst: 1}, &preview))
		assert.Len(t, preview.PreviewRule.Edges, 1)
	})
}

// TestStoredOversizedRule は、上限を付ける前に保存した大きな正規表現のルールを、無効にして消せることを確認する (設計書 3.5)。
// 重いルールを止められなくならないようにするため。条件も保存し直す編集は拒む。
func TestStoredOversizedRule(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	input := testProgramRule(f.serviceIDs(t))
	var created struct {
		CreateRule ruleResult `json:"createRule"`
	}
	require.Empty(t, f.query(t, createRule, ruleVariables("", input), &created))
	id := created.CreateRule.ID
	tag, err := f.pool.Exec(t.Context(), `UPDATE rules SET conditions = jsonb_set(jsonb_set(conditions,
		'{conditions,keywords,0,text}', to_jsonb($1::text)), '{conditions,keywords,0,regexp}', 'true')`, oversizedPattern)
	require.NoError(t, err)
	require.Equal(t, int64(1), tag.RowsAffected())

	var disabled struct {
		SetRuleEnabled ruleResult `json:"setRuleEnabled"`
	}
	require.Empty(t, f.query(t, setEnabled, map[string]any{"id": id, varEnabled: false}, &disabled))
	assert.False(t, disabled.SetRuleEnabled.Enabled)
	assert.Equal(t, oversizedPattern, disabled.SetRuleEnabled.Conditions.Keywords[0].Text)

	input.Conditions.Keywords = []keywordInput{keyword(oversizedPattern, true)}
	assert.Equal(t, []string{codeBadUserInput + ":keywords[0]"}, f.query(t, updateRule, ruleVariables(id, input), nil))
	assert.Empty(t, f.query(t, deleteRule, map[string]any{"id": id}, nil))
}

// TestPreviewRule は、プレビューが、ルールの照合と同じく、放送が始まった番組、終了時刻が未定の番組、有効期間の外の番組を含めないことを確認する。
func TestPreviewRule(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	services := f.serviceIDs(t)
	// 14:30 の番組 (eventId 8) の終了時刻を未定にする。
	_, err := f.pool.Exec(t.Context(), `UPDATE programs SET end_undecided = true
		WHERE event_id = 8 AND service_id = (SELECT id FROM services WHERE name = 'こたつテスト1')`)
	require.NoError(t, err)

	tests := []struct {
		name   string
		modify func(*ruleInput)
		first  int
		want   []string
	}{
		{
			// 今は 12:10 なので、12:00 に始まった番組 (eventId 3) は含めない。
			name:   "programs after now",
			modify: func(*ruleInput) {},
			first:  3,
			want:   []string{programName(4), programName(5), programName(6)},
		},
		{
			name:   "programs in the valid period",
			modify: func(in *ruleInput) { in.ValidFrom, in.ValidUntil = onePM, "2026-10-10T14:00:00Z" },
			first:  10,
			want:   []string{programName(5), programName(6)},
		},
		{
			name:   "programs whose end is undecided",
			modify: func(in *ruleInput) { in.ValidFrom, in.ValidUntil = "2026-10-10T14:00:00Z", "2026-10-10T15:30:00Z" },
			first:  10,
			want:   []string{programName(7), programName(9)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			input := testProgramRule(services)
			tt.modify(&input)
			var got previewResult
			require.Empty(t, f.query(t, previewRule, map[string]any{varInput: input, varFirst: tt.first}, &got))
			assert.Equal(t, tt.want, got.names())
		})
	}

	// プレビューはルールを保存しない。
	var listed struct {
		Rules []ruleResult `json:"rules"`
	}
	require.Empty(t, f.query(t, `{ rules { id } }`, nil, &listed))
	assert.Empty(t, listed.Rules)
}

// TestRuleWarnings は、詳細まで探す正規表現のうち、前段で絞り込めないキーワードを、警告として返すことを確認する (#904)。
func TestRuleWarnings(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	input := testProgramRule(f.serviceIDs(t))
	extended := []string{fieldName, fieldExtended}
	input.Conditions.Keywords = []keywordInput{
		{Text: "みかん紀行", Regexp: true, Fields: extended},
		{Text: "[0-9]+", Regexp: true, Fields: extended},
	}
	input.Conditions.ExcludeKeywords = []keywordInput{{Text: "[0-9]+", Regexp: true, Fields: []string{fieldName}}}
	var got struct {
		RuleWarnings []struct {
			Kind    string `json:"kind"`
			Exclude bool   `json:"exclude"`
			Index   int    `json:"index"`
		} `json:"ruleWarnings"`
	}
	require.Empty(t, f.query(t, `query($input: RuleInput!) { ruleWarnings(input: $input) { kind exclude index } }`,
		map[string]any{varInput: input}, &got))
	require.Len(t, got.RuleWarnings, 1)
	assert.Equal(t, "UNFILTERABLE_REGEXP", got.RuleWarnings[0].Kind)
	assert.False(t, got.RuleWarnings[0].Exclude)
	assert.Equal(t, 1, got.RuleWarnings[0].Index)
}

// TestPreviewRulePages は、プレビューを続きから読むと、同じ番組を 2 回返さずに読み進められることを確認する。
func TestPreviewRulePages(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	input := testProgramRule(f.serviceIDs(t))
	input.ValidUntil = "2026-10-10T14:30:00Z"

	got := []string{}
	variables := map[string]any{varInput: input, varFirst: 2}
	for {
		var page previewResult
		require.Empty(t, f.query(t, previewRule, variables, &page))
		got = append(got, page.names()...)
		if !page.PreviewRule.PageInfo.HasNextPage {
			break
		}
		variables["after"] = *page.PreviewRule.PageInfo.EndCursor
	}
	assert.Equal(t, []string{programName(4), programName(5), programName(6), programName(7)}, got)
}

// TestRuleConnection は、ルールを件数で分けて読むと、作った順に、同じルールを 2 回返さず、読み飛ばしもしないことを確認する。
// 作った時刻が同じルールがページの境目にまたがる場合も含める。
func TestRuleConnection(t *testing.T) {
	t.Parallel()

	const list = `query($first: Int!, $after: String) {
		ruleConnection(first: $first, after: $after) { edges { cursor node { id } } pageInfo { hasNextPage hasPreviousPage startCursor endCursor } }
	}`
	type connection struct {
		RuleConnection struct {
			Edges []struct {
				Cursor string `json:"cursor"`
				Node   struct {
					ID string `json:"id"`
				} `json:"node"`
			} `json:"edges"`
			PageInfo struct {
				HasNextPage     bool    `json:"hasNextPage"`
				HasPreviousPage bool    `json:"hasPreviousPage"`
				StartCursor     *string `json:"startCursor"`
				EndCursor       *string `json:"endCursor"`
			} `json:"pageInfo"`
		} `json:"ruleConnection"`
	}
	f := newFixture(t, nil)
	f.syncEPG(t)

	var empty connection
	require.Empty(t, f.query(t, list, map[string]any{varFirst: 1}, &empty))
	assert.Empty(t, empty.RuleConnection.Edges)
	assert.False(t, empty.RuleConnection.PageInfo.HasNextPage)
	assert.Nil(t, empty.RuleConnection.PageInfo.EndCursor)

	services := f.serviceIDs(t)
	for i := range 5 {
		// 後ろの 2 件だけ、作った時刻を変える。
		if i >= 3 {
			f.clock.Advance(time.Second)
		}
		require.Empty(t, f.query(t, createRule, ruleVariables("", testProgramRule(services)), nil))
	}
	var listed struct {
		Rules []struct {
			ID string `json:"id"`
		} `json:"rules"`
	}
	require.Empty(t, f.query(t, `{ rules { id } }`, nil, &listed))
	want := make([]string, 0, len(listed.Rules))
	for _, r := range listed.Rules {
		want = append(want, r.ID)
	}
	require.Len(t, want, 5)

	for _, tt := range []struct {
		name  string
		first int
		pages []int
	}{
		{name: "1 件ずつ", first: 1, pages: []int{1, 1, 1, 1, 1}},
		{name: "最後のページが半端", first: 2, pages: []int{2, 2, 1}},
		{name: "ちょうど全部", first: 5, pages: []int{5}},
		{name: "上限の件数", first: 50, pages: []int{5}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, sizes := []string{}, []int{}
			variables := map[string]any{varFirst: tt.first}
			for {
				var page connection
				require.Empty(t, f.query(t, list, variables, &page))
				edges, info := page.RuleConnection.Edges, page.RuleConnection.PageInfo
				require.NotEmpty(t, edges)
				assert.Equal(t, len(sizes) > 0, info.HasPreviousPage)
				assert.Equal(t, &edges[0].Cursor, info.StartCursor)
				assert.Equal(t, &edges[len(edges)-1].Cursor, info.EndCursor)
				for _, edge := range edges {
					got = append(got, edge.Node.ID)
				}
				sizes = append(sizes, len(edges))
				if !info.HasNextPage {
					break
				}
				variables["after"] = *info.EndCursor
			}
			assert.Equal(t, want, got)
			assert.Equal(t, tt.pages, sizes)
		})
	}

	for _, variables := range []map[string]any{{varFirst: 0}, {varFirst: 51}, {varFirst: 1, "after": "broken"}} {
		assert.Equal(t, []string{codeBadUserInput}, f.query(t, list, variables, nil), variables)
	}
}

// TestBulkRules は、ルールをまとめて有効、無効にし、まとめて消せることと、見つからないルールは飛ばして数えることを確認する (#471)。
func TestBulkRules(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	services := f.serviceIDs(t)
	ids := make([]string, 0, 3)
	for range 2 {
		var created struct {
			CreateRule ruleResult `json:"createRule"`
		}
		require.Empty(t, f.query(t, createRule, ruleVariables("", testProgramRule(services)), &created))
		ids = append(ids, created.CreateRule.ID)
	}
	ids = append(ids, graph.GlobalID("Rule", uuid.New().String()))
	type payload struct {
		Processed int `json:"processed"`
		Skipped   int `json:"skipped"`
	}
	const (
		setEnabled = `mutation($ids: [ID!]!, $enabled: Boolean!) { setRulesEnabled(ids: $ids, enabled: $enabled) { processed skipped } }`
		deleteMany = `mutation($ids: [ID!]!) { deleteRules(ids: $ids) { processed skipped } }`
	)
	enabled := func() []bool {
		var got struct {
			Rules []struct {
				Enabled bool `json:"enabled"`
			} `json:"rules"`
		}
		require.Empty(t, f.query(t, `{ rules { enabled } }`, nil, &got))
		flags := make([]bool, 0, len(got.Rules))
		for _, r := range got.Rules {
			flags = append(flags, r.Enabled)
		}

		return flags
	}

	assert.Equal(t, []string{codeForbidden}, f.as(t, "viewer", domain.RoleViewer).query(t, deleteMany, map[string]any{varIDs: ids}, nil))

	var disabled struct {
		SetRulesEnabled payload `json:"setRulesEnabled"`
	}
	require.Empty(t, f.query(t, setEnabled, map[string]any{varIDs: ids, varEnabled: false}, &disabled))
	assert.Equal(t, payload{Processed: 2, Skipped: 1}, disabled.SetRulesEnabled)
	assert.Equal(t, []bool{false, false}, enabled())

	var deleted struct {
		DeleteRules payload `json:"deleteRules"`
	}
	require.Empty(t, f.query(t, deleteMany, map[string]any{varIDs: ids}, &deleted))
	assert.Equal(t, payload{Processed: 2, Skipped: 1}, deleted.DeleteRules)
	assert.Empty(t, enabled())
	var audited int
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM audit_events WHERE action = 'rule.delete'").Scan(&audited))
	assert.Equal(t, 2, audited, "each deletion is audited")
}

// TestRuleURL は、止まったルールの通知から開く URL に、画面がルールを探せる ID を入れることを確認する (#3276)。
func TestRuleURL(t *testing.T) {
	t.Parallel()

	ruleID := id.New()
	globalID, found := strings.CutPrefix(graph.RuleURL(ruleID), "/rules/")
	require.True(t, found)
	typeName, raw, err := graph.ParseGlobalID(globalID)
	require.NoError(t, err)
	assert.Equal(t, "Rule", typeName)
	assert.Equal(t, ruleID.String(), raw)
}
