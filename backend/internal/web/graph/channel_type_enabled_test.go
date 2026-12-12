package graph_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

// TestDisabledChannelType は、管理者が無効にしたチャンネル種別を、種別の一覧、サービスの一覧、番組の検索から外し、
// ルールのプレビューからは外さないことと、有効に戻すと元に戻ることを確認する (設計書 3.1)。
func TestDisabledChannelType(t *testing.T) {
	t.Parallel()

	const bsProgram = "こたつ BS テスト番組"
	f := newFixture(t, nil)
	f.syncEPG(t)
	admin := f.as(t, adminName, domain.RoleAdmin)

	type listed struct {
		ChannelTypes []struct {
			Type    string `json:"type"`
			Enabled bool   `json:"enabled"`
		} `json:"channelTypes"`
		AllChannelTypes []struct {
			Type    string `json:"type"`
			Enabled bool   `json:"enabled"`
		} `json:"allChannelTypes"`
		Services []struct {
			Name string `json:"name"`
		} `json:"services"`
		AllServices []struct {
			Name string `json:"name"`
		} `json:"allServices"`
	}
	type names struct {
		types, allTypes, services, allServices []string
		enabled                                map[string]bool
	}
	list := func(t *testing.T) names {
		t.Helper()

		var got listed
		require.Empty(t, f.query(t, `{
			channelTypes { type enabled }
			allChannelTypes: channelTypes(includeDisabled: true) { type enabled }
			services { name }
			allServices: services(includeHidden: true) { name }
		}`, nil, &got))
		n := names{types: []string{}, allTypes: []string{}, services: []string{}, allServices: []string{}, enabled: map[string]bool{}}
		for _, c := range got.ChannelTypes {
			n.types = append(n.types, c.Type)
		}
		for _, c := range got.AllChannelTypes {
			n.allTypes = append(n.allTypes, c.Type)
			n.enabled[c.Type] = c.Enabled
		}
		for _, s := range got.Services {
			n.services = append(n.services, s.Name)
		}
		for _, s := range got.AllServices {
			n.allServices = append(n.allServices, s.Name)
		}

		return n
	}
	search := func(t *testing.T) []string {
		t.Helper()

		var got searchResult
		require.Empty(t, f.query(t, searchQuery, map[string]any{
			varConditions: conditionsInput{Keywords: nameKeywords(bsProgram)}, varFirst: 3,
		}, &got))

		return got.names()
	}
	preview := func(t *testing.T) int {
		t.Helper()

		var got struct {
			PreviewRule struct {
				Edges []struct {
					Node struct {
						Name string `json:"name"`
					} `json:"node"`
				} `json:"edges"`
			} `json:"previewRule"`
		}
		input := ruleInput{Name: bsProgram, Conditions: ruleConditionsInput{conditionsInput: conditionsInput{Keywords: nameKeywords(bsProgram)}}}
		require.Empty(t, f.query(t, previewRule, map[string]any{varInput: input, varFirst: 3}, &got))

		return len(got.PreviewRule.Edges)
	}
	setEnabled := func(t *testing.T, enabled bool) {
		t.Helper()

		var got struct {
			UpdateChannelType struct {
				Enabled bool `json:"enabled"`
			} `json:"updateChannelType"`
		}
		require.Empty(t, admin.query(t, `mutation($type: String!, $input: ChannelTypeInput!) {
			updateChannelType(type: $type, input: $input) { enabled } }`,
			map[string]any{keyCommandType: "BS", varInput: map[string]any{varEnabled: enabled}}, &got))
		assert.Equal(t, enabled, got.UpdateChannelType.Enabled)
	}

	require.NotEmpty(t, search(t))
	setEnabled(t, false)

	disabled := list(t)
	assert.Equal(t, []string{"GR"}, disabled.types)
	assert.Equal(t, []string{"GR", "BS"}, disabled.allTypes)
	assert.Equal(t, map[string]bool{"GR": true, "BS": false}, disabled.enabled)
	// 無効な種別のサービスは、非表示のサービスと同じく、includeHidden を指定したときだけ返す。
	assert.NotContains(t, disabled.services, bsServiceName)
	assert.Contains(t, disabled.allServices, bsServiceName)
	// 番組の検索からは外し、ルールのプレビューからは外さない。ルールの照合と録画は続けるので。
	assert.Empty(t, search(t))
	assert.Positive(t, preview(t))

	// 有効に戻すと、元に戻る。
	setEnabled(t, true)
	enabled := list(t)
	assert.Equal(t, []string{"GR", "BS"}, enabled.types)
	assert.Contains(t, enabled.services, bsServiceName)
	assert.NotEmpty(t, search(t))

	// 一般のユーザーは、種別を有効にも無効にもできない。
	assert.Equal(t, []string{codeForbidden}, f.query(t, `mutation { updateChannelType(type: "BS", input: {enabled: false}) { enabled } }`, nil, nil))
}
