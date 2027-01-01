package graph_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const (
	fieldDefaults = "recordingDefaults"
	fieldDays     = "archiveRetentionDays"
	// fieldNotificationDays は、通知の保持期間の項目 (#551)。
	fieldNotificationDays = "notificationRetentionDays"
	// fieldMCPEnabled は、MCP のクライアントに使わせるかどうかの項目 (#963)。
	fieldMCPEnabled = "mcpEnabled"
	// fieldDataBroadcastIPEnabled は、データ放送の通信をプロキシするかどうかの項目 (#501)。
	fieldDataBroadcastIPEnabled = "dataBroadcastIpEnabled"
	// fieldAnimeLinkingEnabled は、しょぼいカレンダー、Annict、AniList との連携を使うかどうかの項目 (設計書 3.8)。
	fieldAnimeLinkingEnabled = "animeLinkingEnabled"
	// fieldDramaLinkingEnabled は、TMDB との連携を使うかどうかの項目 (#1651)。
	fieldDramaLinkingEnabled = "dramaLinkingEnabled"
	// fieldCommentSources は、オプトインする実況のコメントのソースの項目 (#1405、設計書 7.4)。
	fieldCommentSources = "commentSources"
	// commentSourceNXJikkyo は、GraphQL の NX-Jikkyo のソース。
	commentSourceNXJikkyo = "NX_JIKKYO"
	settingsQuery         = `{ systemSettings { recordingDefaults { poolId fileNameTemplate startMarginSeconds endMarginSeconds priority transcodeFrameRate }
		archiveRetentionDays notificationRetentionDays mcpEnabled dataBroadcastIpEnabled animeLinkingEnabled dramaLinkingEnabled jikkyoEnabled } }`
	updateSettings = `mutation($input: SystemSettingsInput!) { updateSystemSettings(input: $input) {
		recordingDefaults { poolId fileNameTemplate startMarginSeconds endMarginSeconds priority transcodeFrameRate } archiveRetentionDays notificationRetentionDays mcpEnabled
		dataBroadcastIpEnabled animeLinkingEnabled dramaLinkingEnabled jikkyoEnabled } }`
)

type recordingSettings struct {
	PoolID             *string `json:"poolId"`
	FileNameTemplate   string  `json:"fileNameTemplate"`
	StartMarginSeconds int     `json:"startMarginSeconds"`
	EndMarginSeconds   int     `json:"endMarginSeconds"`
	Priority           int     `json:"priority"`
	// TranscodeFrameRate は、変換で出すフレームレート (#1509)。
	TranscodeFrameRate string `json:"transcodeFrameRate"`
}

type systemSettings struct {
	RecordingDefaults         recordingSettings `json:"recordingDefaults"`
	ArchiveRetentionDays      int               `json:"archiveRetentionDays"`
	NotificationRetentionDays int               `json:"notificationRetentionDays"`
	MCPEnabled                bool              `json:"mcpEnabled"`
	DataBroadcastIPEnabled    bool              `json:"dataBroadcastIpEnabled"`
	AnimeLinkingEnabled       bool              `json:"animeLinkingEnabled"`
	DramaLinkingEnabled       bool              `json:"dramaLinkingEnabled"`
	JikkyoEnabled             bool              `json:"jikkyoEnabled"`
}

func defaultSystemSettings() systemSettings {
	return systemSettings{
		RecordingDefaults: recordingSettings{
			PoolID: nil, FileNameTemplate: domain.DefaultFileNameTemplate,
			StartMarginSeconds: domain.DefaultMarginSeconds, EndMarginSeconds: domain.DefaultMarginSeconds, Priority: domain.DefaultPriority,
			TranscodeFrameRate: domain.DefaultTranscodeFrameRate,
		},
		ArchiveRetentionDays:      90,
		NotificationRetentionDays: 90,
		MCPEnabled:                false,
		DataBroadcastIPEnabled:    false,
		AnimeLinkingEnabled:       false,
		DramaLinkingEnabled:       false,
		JikkyoEnabled:             false,
	}
}

// TestSystemSettings は、誰でも全体の設定を読め、管理者だけが変えられることを確認する (設計書 9.7、11.2)。
func TestSystemSettings(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	var unstamped struct {
		SystemSettings struct {
			UpdatedAt *time.Time `json:"updatedAt"`
		} `json:"systemSettings"`
	}
	require.Empty(t, f.query(t, `{ systemSettings { updatedAt } }`, nil, &unstamped))
	assert.Nil(t, unstamped.SystemSettings.UpdatedAt, "never changed")
	var got struct {
		SystemSettings systemSettings `json:"systemSettings"`
	}
	viewerFixture := f.as(t, "viewer", domain.RoleViewer)
	require.Empty(t, viewerFixture.query(t, settingsQuery, nil, &got))
	assert.Equal(t, defaultSystemSettings(), got.SystemSettings)

	change := map[string]any{varInput: map[string]any{fieldDefaults: map[string]any{
		"startMarginSeconds": 30, "poolId": poolMain, "transcodeFrameRate": domain.TranscodeFrameRate30,
	}, fieldDays: 0}}
	for _, user := range []*fixture{f, viewerFixture} {
		assert.Equal(t, []string{codeForbidden}, user.query(t, updateSettings, change, nil), "only administrators can change the settings")
	}

	admin := f.as(t, adminName, domain.RoleAdmin)
	var updated struct {
		UpdateSystemSettings systemSettings `json:"updateSystemSettings"`
	}
	require.Empty(t, admin.query(t, updateSettings, change, &updated))
	want := defaultSystemSettings()
	want.RecordingDefaults.StartMarginSeconds = 30
	want.RecordingDefaults.PoolID = new("main")
	want.RecordingDefaults.TranscodeFrameRate = domain.TranscodeFrameRate30
	want.ArchiveRetentionDays = 0
	assert.Equal(t, want, updated.UpdateSystemSettings)
	require.Empty(t, f.query(t, settingsQuery, nil, &got))
	assert.Equal(t, want, got.SystemSettings, "members read the changed settings")

	// 正しくない値は、BAD_USER_INPUT を返し、保存しない。
	for _, input := range []map[string]any{
		{fieldDays: -1},
		{fieldNotificationDays: -1},
		{fieldNotificationDays: 3651},
		{fieldDefaults: map[string]any{"fileNameTemplate": "{{.Unknown}}"}},
		{fieldDefaults: map[string]any{"priority": 11}},
		{fieldDefaults: map[string]any{"transcodeFrameRate": "24"}},
	} {
		assert.Equal(t, []string{codeBadUserInput}, admin.query(t, updateSettings, map[string]any{varInput: input}, nil), "%v", input)
	}
	require.Empty(t, f.query(t, settingsQuery, nil, &got))
	assert.Equal(t, want, got.SystemSettings)

	// 省いた項目は変えない。プールは空にすると、自動で選ぶのに戻る。
	var partial struct {
		UpdateSystemSettings systemSettings `json:"updateSystemSettings"`
	}
	require.Empty(t, admin.query(t, updateSettings, map[string]any{varInput: map[string]any{fieldDefaults: map[string]any{"poolId": ""}}}, &partial))
	want.RecordingDefaults.PoolID = nil
	assert.Equal(t, want, partial.UpdateSystemSettings)
	require.Empty(t, admin.query(t, updateSettings, map[string]any{varInput: map[string]any{fieldDays: 30}}, &partial))
	want.ArchiveRetentionDays = 30
	assert.Equal(t, want, partial.UpdateSystemSettings)
	// 通知の保持期間も変えられ、ほかの項目は変えない (#551)。
	require.Empty(t, admin.query(t, updateSettings, map[string]any{varInput: map[string]any{fieldNotificationDays: 30}}, &partial))
	want.NotificationRetentionDays = 30
	assert.Equal(t, want, partial.UpdateSystemSettings)
	// MCP は、既定では使わせず、管理者が有効にする (#963)。
	require.Empty(t, admin.query(t, updateSettings, map[string]any{varInput: map[string]any{fieldMCPEnabled: true}}, &partial))
	want.MCPEnabled = true
	assert.Equal(t, want, partial.UpdateSystemSettings)
	// データ放送の通信も、既定では中継せず、管理者が有効にする (#501)。
	require.Empty(t, admin.query(t, updateSettings, map[string]any{varInput: map[string]any{fieldDataBroadcastIPEnabled: true}}, &partial))
	want.DataBroadcastIPEnabled = true
	assert.Equal(t, want, partial.UpdateSystemSettings)
	require.Empty(t, viewerFixture.query(t, settingsQuery, nil, &got))
	assert.True(t, got.SystemSettings.DataBroadcastIPEnabled, "viewers read whether data broadcast communication is relayed")
	// しょぼいカレンダー、Annict、AniList との連携も、既定では使わず、管理者が有効にする (設計書 3.8)。
	require.Empty(t, admin.query(t, updateSettings, map[string]any{varInput: map[string]any{fieldAnimeLinkingEnabled: true}}, &partial))
	want.AnimeLinkingEnabled = true
	assert.Equal(t, want, partial.UpdateSystemSettings)
	// TMDB との連携も、既定では使わず、管理者が有効にする (#1651)。
	require.Empty(t, admin.query(t, updateSettings, map[string]any{varInput: map[string]any{fieldDramaLinkingEnabled: true}}, &partial))
	want.DramaLinkingEnabled = true
	assert.Equal(t, want, partial.UpdateSystemSettings)
	// ニコニコ実況も、外部と通信するので、既定では使わず、管理者が有効にする。実況の画面を出すかを決めるので、誰でも読める (設計書 7.4)。
	require.Empty(t, admin.query(t, updateSettings, map[string]any{varInput: map[string]any{fieldCommentSources: []string{commentSourceNXJikkyo}}}, &partial))
	want.JikkyoEnabled = true
	assert.Equal(t, want, partial.UpdateSystemSettings)
	require.Empty(t, viewerFixture.query(t, settingsQuery, nil, &got))
	assert.True(t, got.SystemSettings.JikkyoEnabled, "viewers read whether jikkyo is enabled")

	var stamped struct {
		SystemSettings struct {
			UpdatedAt *time.Time `json:"updatedAt"`
		} `json:"systemSettings"`
	}
	require.Empty(t, f.query(t, `{ systemSettings { updatedAt } }`, nil, &stamped))
	require.NotNil(t, stamped.SystemSettings.UpdatedAt)
	assert.True(t, stamped.SystemSettings.UpdatedAt.Equal(f.clock.Now()))

	// 録画設定の既定値に、全体の見分け方を入れたら、黙って無視せずに、エラーにする (#1505)。
	assert.Equal(t, []string{codeBadUserInput}, admin.query(t, updateSettings, map[string]any{varInput: map[string]any{
		fieldDefaults: map[string]any{"priority": 9, "cmDetector": "LOGO"},
	}}, nil))
	require.Empty(t, f.query(t, settingsQuery, nil, &got))
	assert.Equal(t, want.RecordingDefaults, got.SystemSettings.RecordingDefaults, "rejected changes are not saved")

	// 録画の既定値や保持期間は、第三者に影響しないので、再認証を求めない。
	// MCP のクライアントとの連携は、外部のサービスに読ませるかどうかを決めるので、直前の再認証を求め、変えない (設計書 9.5)。
	// データ放送の通信の中継も、受信機の情報を外部のサーバーへ送らせるかどうかを決めるので、同じく求める (#501)。
	f.clock.Advance(auth.RecentAuthenticationWindow + time.Second)
	require.Empty(t, admin.query(t, updateSettings, change, nil))
	// しょぼいカレンダー、Annict、AniList との連携も、外部へ問い合わせ始めるかどうかを決めるので、直前の再認証を求める。
	for _, field := range []string{fieldMCPEnabled, fieldDataBroadcastIPEnabled, fieldAnimeLinkingEnabled, fieldDramaLinkingEnabled} {
		assert.Equal(t, []string{codeReauthRequired}, admin.query(t, updateSettings, map[string]any{varInput: map[string]any{field: false}}, nil), field)
	}
	assert.Equal(t, []string{codeReauthRequired}, admin.query(t, updateSettings, map[string]any{varInput: map[string]any{fieldCommentSources: []string{}}}, nil), fieldCommentSources)
	require.Empty(t, f.query(t, settingsQuery, nil, &got))
	assert.True(t, got.SystemSettings.MCPEnabled, "rejected changes are not saved")
	assert.True(t, got.SystemSettings.DataBroadcastIPEnabled, "rejected changes are not saved")
	assert.True(t, got.SystemSettings.AnimeLinkingEnabled, "rejected changes are not saved")
	assert.True(t, got.SystemSettings.DramaLinkingEnabled, "rejected changes are not saved")
	assert.True(t, got.SystemSettings.JikkyoEnabled, "rejected changes are not saved")
}

// TestMovedSystemSettings は、設定ファイルから画面に移した項目 (#1869) を、管理者が変えられ、Web Push の送り手の連絡先は
// 管理者だけが読め、Have I Been Pwned への照会を変えるには直前の再認証が要ることを確認する (設計書 9.5、11.2)。
func TestMovedSystemSettings(t *testing.T) {
	t.Parallel()

	const (
		movedQuery = `{ systemSettings { auditRetentionDays auditClientInfoRetentionDays hibpEnabled thumbnailPreviewsEnabled
			sleepControlEnabled captionThreads captureMinFreeBytes } }`
		subjectQuery = `{ systemSettings { webPushSubject } }`
		updateMoved  = `mutation($input: SystemSettingsInput!) { updateSystemSettings(input: $input) { auditRetentionDays
			auditClientInfoRetentionDays hibpEnabled webPushSubject thumbnailPreviewsEnabled sleepControlEnabled captionThreads captureMinFreeBytes } }`
		subject = "mailto:admin@kotatsu.example"
		// fieldCaptionThreads は、字幕の自動生成のスレッドの数の項目。
		fieldCaptionThreads = "captionThreads"
	)
	type moved struct {
		AuditRetentionDays           int     `json:"auditRetentionDays"`
		AuditClientInfoRetentionDays int     `json:"auditClientInfoRetentionDays"`
		HIBPEnabled                  bool    `json:"hibpEnabled"`
		WebPushSubject               *string `json:"webPushSubject"`
		ThumbnailPreviewsEnabled     bool    `json:"thumbnailPreviewsEnabled"`
		SleepControlEnabled          bool    `json:"sleepControlEnabled"`
		CaptionThreads               int     `json:"captionThreads"`
		CaptureMinFreeBytes          int64   `json:"captureMinFreeBytes"`
	}

	f := newFixture(t, nil)
	viewerFixture := f.as(t, "viewer", domain.RoleViewer)
	admin := f.as(t, adminName, domain.RoleAdmin)
	var got struct {
		SystemSettings moved `json:"systemSettings"`
	}
	require.Empty(t, viewerFixture.query(t, movedQuery, nil, &got))
	assert.Equal(t, moved{
		AuditRetentionDays: 365, AuditClientInfoRetentionDays: 90, HIBPEnabled: false, WebPushSubject: nil,
		ThumbnailPreviewsEnabled: true, SleepControlEnabled: true, CaptionThreads: 0, CaptureMinFreeBytes: 1_000_000_000,
	}, got.SystemSettings, "the defaults of the config file")

	var updated struct {
		UpdateSystemSettings moved `json:"updateSystemSettings"`
	}
	require.Empty(t, admin.query(t, updateMoved, map[string]any{varInput: map[string]any{
		"auditRetentionDays": 30, "auditClientInfoRetentionDays": 7, "hibpEnabled": true, "webPushSubject": subject,
		"thumbnailPreviewsEnabled": false, "sleepControlEnabled": false, fieldCaptionThreads: 4, "captureMinFreeBytes": 5_000_000_000,
	}}, &updated))
	assert.Equal(t, moved{
		AuditRetentionDays: 30, AuditClientInfoRetentionDays: 7, HIBPEnabled: true, WebPushSubject: new(subject),
		ThumbnailPreviewsEnabled: false, SleepControlEnabled: false, CaptionThreads: 4, CaptureMinFreeBytes: 5_000_000_000,
	}, updated.UpdateSystemSettings)

	// 送り手の連絡先は、管理者の連絡先を含みうるので、管理者のほかには読ませない。
	var subjects struct {
		SystemSettings struct {
			WebPushSubject *string `json:"webPushSubject"`
		} `json:"systemSettings"`
	}
	require.Empty(t, admin.query(t, subjectQuery, nil, &subjects))
	assert.Equal(t, new(subject), subjects.SystemSettings.WebPushSubject)
	for _, user := range []*fixture{f, viewerFixture} {
		assert.Equal(t, []string{codeForbidden}, user.query(t, subjectQuery, nil, nil))
	}

	// 正しくない値は、BAD_USER_INPUT を返す。
	for _, input := range []map[string]any{
		{"auditRetentionDays": 0}, {"auditClientInfoRetentionDays": 3651}, {"webPushSubject": "admin@kotatsu.example"}, {fieldCaptionThreads: -1}, {"captureMinFreeBytes": -1},
	} {
		assert.Equal(t, []string{codeBadUserInput}, admin.query(t, updateMoved, map[string]any{varInput: input}, nil), "%v", input)
	}

	// Have I Been Pwned への照会は、外部へ問い合わせ始めるかどうかを決めるので、直前の再認証を求める。ほかの項目は求めない。
	f.clock.Advance(auth.RecentAuthenticationWindow + time.Second)
	assert.Equal(t, []string{codeReauthRequired}, admin.query(t, updateMoved, map[string]any{varInput: map[string]any{"hibpEnabled": false}}, nil))
	require.Empty(t, admin.query(t, updateMoved, map[string]any{varInput: map[string]any{fieldCaptionThreads: 2, "sleepControlEnabled": true}}, &updated))
	assert.True(t, updated.UpdateSystemSettings.HIBPEnabled, "the rejected change is not saved")
	assert.Equal(t, 2, updated.UpdateSystemSettings.CaptionThreads)

	// 実況のチャンネルの対応は、書いたサービスだけを変え、ネットワーク ID とサービス ID の順に返す。同じサービスを 2 度書くと拒む。
	const (
		fieldJikkyoChannels = "jikkyoChannels"
		fieldChannelID      = "channelId"
	)
	// row は、実況のチャンネルの対応の変更の 1 行。
	row := func(networkID, serviceID int, channelID any) map[string]any {
		return map[string]any{"networkId": networkID, "serviceId": serviceID, fieldChannelID: channelID}
	}
	const updateJikkyo = `mutation($input: SystemSettingsInput!) { updateSystemSettings(input: $input) {
		jikkyoChannels { networkId serviceId channelId } } }`
	type channel struct {
		NetworkID int    `json:"networkId"`
		ServiceID int    `json:"serviceId"`
		ChannelID string `json:"channelId"`
	}
	var channels struct {
		UpdateSystemSettings struct {
			JikkyoChannels []channel `json:"jikkyoChannels"`
		} `json:"updateSystemSettings"`
	}
	require.Empty(t, admin.query(t, updateJikkyo, map[string]any{varInput: map[string]any{fieldJikkyoChannels: []map[string]any{
		row(32736, 1024, "jk2"), row(4, 101, "jk103"),
	}}}, &channels))
	require.Empty(t, admin.query(t, updateJikkyo, map[string]any{varInput: map[string]any{fieldJikkyoChannels: []map[string]any{
		row(32736, 1024, nil),
	}}}, &channels))
	assert.Equal(t, []channel{{NetworkID: 4, ServiceID: 101, ChannelID: "jk103"}}, channels.UpdateSystemSettings.JikkyoChannels)
	assert.Equal(t, []string{codeBadUserInput}, admin.query(t, updateJikkyo, map[string]any{varInput: map[string]any{fieldJikkyoChannels: []map[string]any{
		row(4, 101, "jk3"), row(4, 101, nil),
	}}}, nil))
}

type drcsReplacement struct {
	MD5  string `json:"md5"`
	Text string `json:"text"`
}

// TestDRCSReplacements は、管理者だけが字幕の外字の置き換えのテーブルを変えられ、ログインしていれば誰でも読めることを確認する (#825)。
// テーブルは、書いた外字だけを変えるので、別々に送った登録を互いに消さない。
func TestDRCSReplacements(t *testing.T) {
	t.Parallel()

	const (
		query    = `{ drcsReplacements { md5 text } }`
		md5Upper = "0123456789ABCDEF0123456789ABCDEF"
		md5Lower = "0123456789abcdef0123456789abcdef"
		md5Other = "ffffffffffffffffffffffffffffffff"
		md5Third = "00000000000000000000000000000000"
		// textJi は、字幕の「字」のマークを置き換える文字。
		textJi = "[字]"
		update = `mutation($input: SystemSettingsInput!) { updateSystemSettings(input: $input) { drcsReplacements { md5 text } } }`
	)
	type payload struct {
		DRCSReplacements []drcsReplacement `json:"drcsReplacements"`
	}
	// input は、外字のテーブルの変更。text が空なら、その外字を消す。
	input := func(rows ...drcsReplacement) map[string]any {
		values := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			var text any
			if row.Text != "" {
				text = row.Text
			}
			values = append(values, map[string]any{"md5": row.MD5, "text": text})
		}

		return map[string]any{varInput: map[string]any{"drcsReplacements": values}}
	}

	f := newFixture(t, nil)
	viewerFixture := f.as(t, "viewer", domain.RoleViewer)
	var got payload
	require.Empty(t, viewerFixture.query(t, query, nil, &got))
	assert.Empty(t, got.DRCSReplacements, "empty by default")

	change := input(drcsReplacement{MD5: md5Other, Text: "♪"}, drcsReplacement{MD5: md5Upper, Text: textJi})
	assert.Equal(t, []string{codeForbidden}, viewerFixture.query(t, update, change, nil), "only administrators can change the table")

	admin := f.as(t, adminName, domain.RoleAdmin)
	require.Empty(t, admin.query(t, update, change, nil))
	want := []drcsReplacement{{MD5: md5Lower, Text: textJi}, {MD5: md5Other, Text: "♪"}}
	require.Empty(t, viewerFixture.query(t, query, nil, &got))
	assert.Equal(t, want, got.DRCSReplacements, "MD5 is lowercased and sorted")

	// 別に送った登録は、前の登録を消さない。書いた外字だけを変える。
	require.Empty(t, admin.query(t, update, input(drcsReplacement{MD5: md5Third, Text: "三"}, drcsReplacement{MD5: md5Other, Text: "♫"}), nil))
	want = []drcsReplacement{{MD5: md5Third, Text: "三"}, {MD5: md5Lower, Text: textJi}, {MD5: md5Other, Text: "♫"}}
	require.Empty(t, viewerFixture.query(t, query, nil, &got))
	assert.Equal(t, want, got.DRCSReplacements)

	// 正しくない変更は、BAD_USER_INPUT を返し、保存しない。
	tooMany := make([]drcsReplacement, 0, 1998)
	for i := range 1998 {
		tooMany = append(tooMany, drcsReplacement{MD5: fmt.Sprintf("%032x", i+1), Text: "a"})
	}
	for name, rows := range map[string][]drcsReplacement{
		"not hex":    {{MD5: strings.Repeat("g", 32), Text: "a"}},
		"short":      {{MD5: "0123", Text: "a"}},
		"long text":  {{MD5: md5Lower, Text: "12345"}},
		"duplicated": {{MD5: md5Lower, Text: "a"}, {MD5: md5Upper, Text: "b"}},
		// 今の 3 件と合わせて、2000 件を超える。
		"too many rows": tooMany,
	} {
		assert.Equal(t, []string{codeBadUserInput}, admin.query(t, update, input(rows...), nil), name)
	}
	require.Empty(t, viewerFixture.query(t, query, nil, &got))
	assert.Equal(t, want, got.DRCSReplacements)

	// テーブルを省けば変えず、text を null にした外字は消す。
	require.Empty(t, admin.query(t, updateSettings, map[string]any{varInput: map[string]any{fieldDays: 30}}, nil))
	require.Empty(t, viewerFixture.query(t, query, nil, &got))
	assert.Equal(t, want, got.DRCSReplacements)
	require.Empty(t, admin.query(t, update, input(drcsReplacement{MD5: md5Upper, Text: ""}, drcsReplacement{MD5: md5Third, Text: ""}), nil))
	require.Empty(t, viewerFixture.query(t, query, nil, &got))
	assert.Equal(t, []drcsReplacement{{MD5: md5Other, Text: "♫"}}, got.DRCSReplacements)
}

// TestPostProcessingWindows は、管理者だけが後処理の時間帯を変えられ、書いた種類だけを変え、
// 正しくない時刻を拒むことを確認する (設計書 6.1、#2613)。
func TestPostProcessingWindows(t *testing.T) {
	t.Parallel()

	const (
		query  = `{ systemSettings { postProcessingWindows { kind start end } } }`
		update = `mutation($input: SystemSettingsInput!) { updateSystemSettings(input: $input) { postProcessingWindows { kind start end } } }`
	)
	type window struct {
		Kind  string `json:"kind"`
		Start string `json:"start"`
		End   string `json:"end"`
	}
	type payload struct {
		SystemSettings struct {
			PostProcessingWindows []window `json:"postProcessingWindows"`
		} `json:"systemSettings"`
	}
	input := func(rows ...map[string]any) map[string]any {
		return map[string]any{varInput: map[string]any{"postProcessingWindows": rows}}
	}
	row := func(kind string, start, end any) map[string]any {
		return map[string]any{"kind": kind, "start": start, "end": end}
	}

	f := newFixture(t, nil)
	viewerFixture := f.as(t, "viewer", domain.RoleViewer)
	var got payload
	require.Empty(t, viewerFixture.query(t, query, nil, &got))
	assert.Empty(t, got.SystemSettings.PostProcessingWindows, "jobs may start at any time by default")

	change := input(row("CM_DETECT", "09:00", "17:00"), row("TRANSCODE", "22:00", "06:00"))
	assert.Equal(t, []string{codeForbidden}, viewerFixture.query(t, update, change, nil), "only administrators can change the windows")

	admin := f.as(t, adminName, domain.RoleAdmin)
	require.Empty(t, admin.query(t, update, change, nil))
	want := []window{{Kind: "TRANSCODE", Start: "22:00", End: "06:00"}, {Kind: "CM_DETECT", Start: "09:00", End: "17:00"}}
	require.Empty(t, viewerFixture.query(t, query, nil, &got))
	assert.Equal(t, want, got.SystemSettings.PostProcessingWindows, "sorted by kind")

	// 正しくない変更は、BAD_USER_INPUT を返し、保存しない。
	tests := []struct {
		name string
		rows []map[string]any
	}{
		{name: "同じ時刻", rows: []map[string]any{row("AUTO_CAPTIONS", "01:00", "01:00")}},
		{name: "時刻の形が違う", rows: []map[string]any{row("AUTO_CAPTIONS", "25:00", "06:00")}},
		{name: "片方だけ", rows: []map[string]any{row("AUTO_CAPTIONS", "01:00", nil)}},
		{name: "同じ種類が 2 つ", rows: []map[string]any{row("TRANSCODE", "01:00", "02:00"), row("TRANSCODE", "03:00", "04:00")}},
	}
	for _, tt := range tests {
		assert.Equal(t, []string{codeBadUserInput}, admin.query(t, update, input(tt.rows...), nil), tt.name)
	}
	require.Empty(t, viewerFixture.query(t, query, nil, &got))
	assert.Equal(t, want, got.SystemSettings.PostProcessingWindows)

	// start と end を null にした種類は、時間帯を外す。
	require.Empty(t, admin.query(t, update, input(row("TRANSCODE", nil, nil)), nil))
	require.Empty(t, viewerFixture.query(t, query, nil, &got))
	assert.Equal(t, []window{{Kind: "CM_DETECT", Start: "09:00", End: "17:00"}}, got.SystemSettings.PostProcessingWindows)
}

const fieldSortOrder = "sortOrder"

const updateChannelType = `mutation($type: String!, $input: ChannelTypeInput!) {
	updateChannelType(type: $type, input: $input) { type displayName sortOrder } }`

type channelType struct {
	Type        string `json:"type"`
	DisplayName string `json:"displayName"`
	SortOrder   int    `json:"sortOrder"`
}

// TestUpdateChannelType は、管理者だけがチャンネル種別の表示名と並び順を変えられ、変えた順に並ぶことを確認する (設計書 3.1、11.2)。
func TestUpdateChannelType(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	list := func() []channelType {
		var got struct {
			ChannelTypes []channelType `json:"channelTypes"`
		}
		require.Empty(t, f.query(t, `{ channelTypes { type displayName sortOrder } }`, nil, &got))

		return got.ChannelTypes
	}
	before := list()
	require.NotEmpty(t, before)
	last := before[len(before)-1]

	variables := func(channel string, input map[string]any) map[string]any {
		return map[string]any{"type": channel, varInput: input}
	}
	// 最後の種別を、表示名を変えて先頭に動かす。表示名の前後の空白は落とす。
	change := variables(last.Type, map[string]any{fieldDisplay: " ちでじ ", fieldSortOrder: 0})
	assert.Equal(t, []string{codeForbidden}, f.query(t, updateChannelType, change, nil), "only administrators can change channel types")

	admin := f.as(t, adminName, domain.RoleAdmin)
	var updated struct {
		UpdateChannelType channelType `json:"updateChannelType"`
	}
	require.Empty(t, admin.query(t, updateChannelType, change, &updated))
	want := channelType{Type: last.Type, DisplayName: "ちでじ", SortOrder: 0}
	assert.Equal(t, want, updated.UpdateChannelType)
	assert.Equal(t, want, list()[0])

	// 省いた項目は変えない。
	require.Empty(t, admin.query(t, updateChannelType, variables(last.Type, map[string]any{fieldSortOrder: 10000}), &updated))
	want.SortOrder = 10000
	assert.Equal(t, want, updated.UpdateChannelType)

	var action string
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT action FROM audit_events WHERE target_type = 'channel_type' AND target_id = $1 ORDER BY occurred_at DESC, id DESC LIMIT 1", last.Type).Scan(&action))
	assert.Equal(t, "channel_type.updated", action)

	// 表示を変えるのは第三者に影響しないので、再認証を求めない (設計書 9.5)。
	f.clock.Advance(auth.RecentAuthenticationWindow + time.Second)
	assert.Empty(t, admin.query(t, updateChannelType, change, nil))
}

// TestUpdateChannelTypeRejectsInvalidInput は、正しくない値と、ない種別を拒み、保存しないことを確認する。
func TestUpdateChannelTypeRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	admin := f.as(t, adminName, domain.RoleAdmin)
	const query = `{ channelTypes { type displayName sortOrder } }`
	var before struct {
		ChannelTypes []channelType `json:"channelTypes"`
	}
	require.Empty(t, f.query(t, query, nil, &before))
	require.NotEmpty(t, before.ChannelTypes)
	target := before.ChannelTypes[0].Type

	tests := []struct {
		name    string
		channel string
		input   map[string]any
		want    string
	}{
		{name: "空の表示名", channel: target, input: map[string]any{fieldDisplay: " "}, want: codeBadUserInput},
		{name: "長すぎる表示名", channel: target, input: map[string]any{fieldDisplay: strings.Repeat("あ", 33)}, want: codeBadUserInput},
		{name: "負の並び順", channel: target, input: map[string]any{fieldSortOrder: -1}, want: codeBadUserInput},
		{name: "上限を超える並び順", channel: target, input: map[string]any{fieldSortOrder: 10001}, want: codeBadUserInput},
		{name: "ない種別", channel: "UNKNOWN", input: map[string]any{fieldSortOrder: 1}, want: codeNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			variables := map[string]any{"type": tt.channel, varInput: tt.input}
			assert.Equal(t, []string{tt.want}, admin.query(t, updateChannelType, variables, nil))
			var after struct {
				ChannelTypes []channelType `json:"channelTypes"`
			}
			require.Empty(t, f.query(t, query, nil, &after))
			assert.Equal(t, before.ChannelTypes, after.ChannelTypes, "rejected changes are not saved")
		})
	}
}

const (
	// orderOldestFirst は、録画を古い順に並べる値。録画の並び順と、保存先プールで録画を消す順の、どちらにもある。
	orderOldestFirst = "OLDEST_FIRST"

	poolMain     = "main"
	poolSub      = "sub"
	mountMain    = "/mnt/main"
	mountSub     = "/mnt/sub"
	fieldMinFree = "minFreeBytes"
)

const updateStoragePool = `mutation($id: String!, $input: StoragePoolInput!) {
	updateStoragePool(id: $id, input: $input) { id path priority minFreeBytes deletionOrder freeBytes totalBytes } }`

type storagePool struct {
	ID            string `json:"id"`
	Path          string `json:"path"`
	Priority      int    `json:"priority"`
	MinFreeBytes  int    `json:"minFreeBytes"`
	DeletionOrder string `json:"deletionOrder"`
	FreeBytes     *int   `json:"freeBytes"`
	TotalBytes    *int   `json:"totalBytes"`
}

// TestUpdateStoragePool は、管理者だけが保存先プールの優先順位と容量の閾値を変えられ、システムの状態で読めることを確認する (設計書 5.6、6.1)。
func TestUpdateStoragePool(t *testing.T) {
	t.Parallel()

	f := newFixture(t, &graph.Options{
		Pools:     map[string]string{poolMain: mountMain, poolSub: mountSub},
		FreeSpace: func(path string) (uint64, error) { return map[string]uint64{mountMain: 100 << 30}[path], nil },
		// sub の容量は取得できない。
		TotalSpace: func(path string) (uint64, error) {
			if path != mountMain {
				return 0, errors.ErrUnsupported
			}

			return 400 << 30, nil
		},
	})
	pools := func(user *fixture) []storagePool {
		var got struct {
			SystemStatus struct {
				Pools []storagePool `json:"pools"`
			} `json:"systemStatus"`
		}
		require.Empty(t, user.query(t, `{ systemStatus { pools { id path priority minFreeBytes deletionOrder freeBytes totalBytes } } }`, nil, &got))

		return got.SystemStatus.Pools
	}
	admin := f.as(t, adminName, domain.RoleAdmin)
	// 設定していないプールは、優先順位 0、容量の閾値 0 で、録画を消さない。
	assert.Equal(t, []storagePool{
		{ID: poolMain, Path: mountMain, Priority: 0, MinFreeBytes: 0, DeletionOrder: orderOldestFirst, FreeBytes: new(100 << 30), TotalBytes: new(400 << 30)},
		{ID: poolSub, Path: mountSub, Priority: 0, MinFreeBytes: 0, DeletionOrder: orderOldestFirst, FreeBytes: new(0), TotalBytes: nil},
	}, pools(admin))

	change := map[string]any{"id": poolMain, varInput: map[string]any{varPriority: 10, fieldMinFree: 50 << 30}}
	assert.Equal(t, []string{codeForbidden}, f.query(t, updateStoragePool, change, nil), "only administrators can change storage pools")
	var updated struct {
		UpdateStoragePool storagePool `json:"updateStoragePool"`
	}
	require.Empty(t, admin.query(t, updateStoragePool, change, &updated))
	want := storagePool{ID: poolMain, Path: mountMain, Priority: 10, MinFreeBytes: 50 << 30, DeletionOrder: orderOldestFirst, FreeBytes: new(100 << 30), TotalBytes: new(400 << 30)}
	assert.Equal(t, want, updated.UpdateStoragePool)
	assert.Equal(t, want, pools(admin)[0])

	// 省いた項目は変えない。
	require.Empty(t, admin.query(t, updateStoragePool, map[string]any{"id": poolMain, varInput: map[string]any{fieldMinFree: 0}}, &updated))
	want.MinFreeBytes = 0
	assert.Equal(t, want, updated.UpdateStoragePool)

	// 消す順だけを変える (#3274)。
	require.Empty(t, admin.query(t, updateStoragePool, map[string]any{"id": poolMain, varInput: map[string]any{"deletionOrder": "WATCHED_FIRST"}}, &updated))
	want.DeletionOrder = "WATCHED_FIRST"
	assert.Equal(t, want, updated.UpdateStoragePool)
	assert.Equal(t, want, pools(admin)[0])

	var action string
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT action FROM audit_events WHERE target_type = 'storage_pool' AND target_id = 'main' ORDER BY occurred_at DESC, id DESC LIMIT 1").Scan(&action))
	assert.Equal(t, "storage_pool.updated", action)

	tests := []struct {
		name  string
		id    string
		input map[string]any
		want  string
	}{
		{name: "マウントされていないプール", id: "elsewhere", input: map[string]any{varPriority: 1}, want: codeNotFound},
		{name: "優先順位が範囲の外", id: poolMain, input: map[string]any{varPriority: 1001}, want: codeBadUserInput},
		{name: "負の容量の閾値", id: poolMain, input: map[string]any{fieldMinFree: -1}, want: codeBadUserInput},
	}
	for _, tt := range tests {
		assert.Equal(t, []string{tt.want}, admin.query(t, updateStoragePool, map[string]any{"id": tt.id, varInput: tt.input}, nil), tt.name)
	}
	assert.Equal(t, want, pools(admin)[0], "rejected changes are not saved")

	// 保存先プールの設定は第三者に影響しないので、再認証を求めない (設計書 9.5)。
	f.clock.Advance(auth.RecentAuthenticationWindow + time.Second)
	assert.Empty(t, admin.query(t, updateStoragePool, change, nil))
}

// fieldHidden は、ServiceInput の非表示のマーク。
const fieldHidden = "hidden"

const updateService = `mutation($id: ID!, $input: ServiceInput!) { updateService(id: $id, input: $input) { id name hidden sortOrder } }`

type serviceRow struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Hidden    bool   `json:"hidden"`
	SortOrder *int   `json:"sortOrder"`
}

// TestUpdateService は、管理者だけがサービスの非表示のマークと並び順の上書きを変えられ、EPG の同期で上書きされないことを確認する (#309)。
func TestUpdateService(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	list := func(includeHidden bool) []serviceRow {
		var got struct {
			Services []serviceRow `json:"services"`
		}
		require.Empty(t, f.query(t, `query($all: Boolean!) { services(includeHidden: $all) { id name hidden sortOrder } }`,
			map[string]any{"all": includeHidden}, &got))

		return got.Services
	}
	before := list(false)
	require.Greater(t, len(before), 1)
	// 並びは、チャンネル種別の順が先に来るので、先頭の種別の中で、最後のサービスを動かす。
	var types struct {
		Services []struct {
			ChannelType struct {
				Type string `json:"type"`
			} `json:"channelType"`
		} `json:"services"`
	}
	require.Empty(t, f.query(t, `{ services { channelType { type } } }`, nil, &types))
	lastIndex := 0
	for i, service := range types.Services {
		if service.ChannelType.Type == types.Services[0].ChannelType.Type {
			lastIndex = i
		}
	}
	require.Positive(t, lastIndex)
	last := before[lastIndex]
	variables := func(input map[string]any) map[string]any {
		return map[string]any{"id": last.ID, varInput: input}
	}

	// 最後のサービスを、並び順を上書きして先頭に動かす。
	change := variables(map[string]any{fieldSortOrder: 0})
	assert.Equal(t, []string{codeForbidden}, f.query(t, updateService, change, nil), "only administrators can change services")
	admin := f.as(t, adminName, domain.RoleAdmin)
	var updated struct {
		UpdateService serviceRow `json:"updateService"`
	}
	require.Empty(t, admin.query(t, updateService, change, &updated))
	assert.Equal(t, serviceRow{ID: last.ID, Name: last.Name, Hidden: false, SortOrder: new(0)}, updated.UpdateService)
	assert.Equal(t, last.ID, list(false)[0].ID)

	// 非表示にすると、番組表のサービスから外れる。省いた並び順は変えない。
	require.Empty(t, admin.query(t, updateService, variables(map[string]any{fieldHidden: true}), &updated))
	assert.Equal(t, serviceRow{ID: last.ID, Name: last.Name, Hidden: true, SortOrder: new(0)}, updated.UpdateService)
	assert.NotContains(t, list(false), updated.UpdateService)
	assert.Contains(t, list(true), updated.UpdateService)

	// EPG を同期し直しても、管理者が変えた値は残る。
	f.syncEPG(t)
	assert.Contains(t, list(true), updated.UpdateService)

	// 並び順の上書きを消すと、元の並びに戻る。
	require.Empty(t, admin.query(t, updateService, variables(map[string]any{fieldHidden: false, "resetSortOrder": true}), &updated))
	assert.Equal(t, last, updated.UpdateService)
	assert.Equal(t, before, list(false))

	var action string
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT action FROM audit_events WHERE target_type = 'service' ORDER BY occurred_at DESC, id DESC LIMIT 1").Scan(&action))
	assert.Equal(t, "service.updated", action)

	// 表示を変えるのは第三者に影響しないので、再認証を求めない (設計書 9.5)。
	f.clock.Advance(auth.RecentAuthenticationWindow + time.Second)
	assert.Empty(t, admin.query(t, updateService, change, nil))
}

// TestUpdateServiceRejectsInvalidInput は、正しくない値と、ないサービスを拒み、保存しないことを確認する。
func TestUpdateServiceRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	admin := f.as(t, adminName, domain.RoleAdmin)
	const query = `{ services(includeHidden: true) { id name hidden sortOrder } }`
	var before struct {
		Services []serviceRow `json:"services"`
	}
	require.Empty(t, f.query(t, query, nil, &before))
	require.NotEmpty(t, before.Services)
	target := before.Services[0].ID

	tests := []struct {
		name  string
		id    string
		input map[string]any
		want  string
	}{
		{name: "負の並び順", id: target, input: map[string]any{fieldSortOrder: -1}, want: codeBadUserInput},
		{name: "上限を超える並び順", id: target, input: map[string]any{fieldSortOrder: 10001}, want: codeBadUserInput},
		{name: "並び順の上書きと消去を一緒に指定する", id: target, input: map[string]any{fieldSortOrder: 1, "resetSortOrder": true}, want: codeBadUserInput},
		{name: "ないサービス", id: graph.GlobalID("Service", "999999"), input: map[string]any{fieldHidden: true}, want: codeNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, []string{tt.want}, admin.query(t, updateService, map[string]any{"id": tt.id, varInput: tt.input}, nil))
			var after struct {
				Services []serviceRow `json:"services"`
			}
			require.Empty(t, f.query(t, query, nil, &after))
			assert.Equal(t, before.Services, after.Services, "rejected changes are not saved")
		})
	}
}
