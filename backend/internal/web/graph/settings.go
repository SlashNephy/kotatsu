package graph

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/jobwindow"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/jikkyo"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// systemSettingsAdministrator は、全体の設定を変える管理者を確認し、操作者を返す。
// MCP のクライアントとの連携、データ放送の通信の中継 (#501)、外部プレイヤーと IPTV のクライアント用の URL (#1755)、
// しょぼいカレンダー、Annict、AniList との連携、TMDB との連携、ニコニコ実況、Have I Been Pwned への照会 (#1869) を変えるときだけ、
// 外部のサービスに読ませたり、受信機の情報を外部のサーバーへ送らせたり、URL を持つ人に映像を見せたり、外部へ問い合わせ始めたりするかどうかを決める操作なので、
// 直近 10 分以内の再認証を求める。録画やルールの既定値、保持期間は、第三者に影響しないので求めない (設計書 9.5)。
func (r *Resolver) systemSettingsAdministrator(ctx context.Context, input model.SystemSettingsInput) (*auth.Principal, *audit.Actor, error) {
	const message = "only administrators can change the system settings"
	if input.McpEnabled != nil || input.DataBroadcastIPEnabled != nil || input.ExternalPlayerUrlsEnabled != nil || input.IptvFeedsEnabled != nil || input.RecordingDownloadsEnabled != nil || input.EpgstationAPIEnabled != nil ||
		input.AnimeLinkingEnabled != nil || input.DramaLinkingEnabled != nil || input.CommentSources != nil || input.HibpEnabled != nil {
		return r.recentAdministrator(ctx, message)
	}

	return r.administratorActor(ctx, message)
}

// systemSettingsOf は、全体の設定を GraphQL の形にする。
func systemSettingsOf(system *settings.System) *model.SystemSettings {
	recording := &model.RecordingSettings{
		PoolID:             nil,
		FileNameTemplate:   system.Recording.FileNameTemplate,
		StartMarginSeconds: system.Recording.StartMarginSeconds,
		EndMarginSeconds:   system.Recording.EndMarginSeconds,
		Priority:           system.Recording.Priority,
		JoinSegments:       system.Recording.JoinSegments,
		DetectCM:           system.Recording.DetectCM,
		GenerateCaptions:   system.Recording.GenerateCaptions,
		TranscodePreset:    nil,
		TranscodeFrameRate: system.Recording.TranscodeFrameRate,
	}
	if system.Recording.PoolID != "" {
		recording.PoolID = new(system.Recording.PoolID)
	}
	if system.Recording.TranscodePreset != "" {
		recording.TranscodePreset = new(system.Recording.TranscodePreset)
	}

	return &model.SystemSettings{
		RecordingDefaults:          recording,
		ArchiveRetentionDays:       system.ArchiveRetentionDays,
		NotificationRetentionDays:  system.NotificationRetentionDays,
		WatchProgressRetentionDays: system.WatchProgressRetentionDays,
		NetworkActivityEnabled:     system.NetworkActivityEnabled, NetworkActivityRetentionDays: system.NetworkActivityRetentionDays,
		RuleDefaults: &model.RuleDefaults{
			AvoidDuplicates:     system.Rule.AvoidDuplicates,
			DuplicateWindowDays: system.Rule.DuplicateWindowDays,
			FollowEventRelay:    system.Rule.FollowEventRelay,
			BundleSameEpisodes:  system.Rule.BundleSameEpisodes,
		},
		McpEnabled:                system.MCPEnabled,
		DataBroadcastIPEnabled:    system.DataBroadcastIPEnabled,
		ExternalPlayerUrlsEnabled: system.ExternalPlayerURLsEnabled,
		IptvFeedsEnabled:          system.IPTVFeedsEnabled,
		RecordingDownloadsEnabled: system.RecordingDownloadsEnabled,
		TvtplayChaptersEnabled:    system.TvtplayChaptersEnabled,
		CMDetector:                cmDetectorOf(system.CMDetector),
		EpgstationAPIEnabled:      system.EPGStationAPIEnabled,
		AnimeLinkingEnabled:       system.AnimeLinkingEnabled,
		DramaLinkingEnabled:       system.DramaLinkingEnabled,
		JikkyoEnabled:             slices.Contains(system.CommentSources, domain.CommentSourceNXJikkyo),
		CommentSources:            commentSourcesOf(system.CommentSources),
		DrcsReplacements:          drcsReplacementsOf(system.DRCSReplacements),
		TimeshiftWhileWatching:    system.TimeshiftWhileWatching, TimeshiftWhileWatchingRetentionSeconds: system.TimeshiftWhileWatchingRetentionSeconds,
		HistoryMaxDrops:    system.HistoryMaxDrops,
		AuditRetentionDays: system.AuditRetentionDays, AuditClientInfoRetentionDays: system.AuditClientInfoRetentionDays,
		HibpEnabled: system.HIBPEnabled,
		// 管理者だけに返すので、リゾルバ (systemSettingsResolver.WebPushSubject) が確認してから出す。
		WebPushSubject:           new(system.WebPushSubject),
		ThumbnailPreviewsEnabled: system.ThumbnailPreviewsEnabled,
		SleepControlEnabled:      system.SleepControlEnabled,
		CaptionThreads:           system.CaptionThreads,
		JikkyoChannels:           jikkyoChannelsOf(system.JikkyoChannels),
		PostProcessingWindows:    postProcessingWindowsOf(system.PostProcessingWindows),
		CaptureMinFreeBytes:      system.CaptureMinFreeBytes,
		UpdatedAt:                system.UpdatedAt,
	}
}

// drcsReplacementsOf は、外字の置き換えのテーブルを、MD5 の順に並べた GraphQL の形にする (#825)。
func drcsReplacementsOf(replacements map[string]string) []*model.DrcsReplacement {
	result := make([]*model.DrcsReplacement, 0, len(replacements))
	for _, md5 := range slices.Sorted(maps.Keys(replacements)) {
		result = append(result, &model.DrcsReplacement{Md5: md5, Text: replacements[md5]})
	}

	return result
}

// toDRCSReplacements は、外字の置き換えのテーブルの変更の入力を、MD5 から文字 (nil なら消す) へのマップにする。
// 同じ MD5 が 2 度出てきたら、どちらを採るか決められないので拒む。
func toDRCSReplacements(input []*model.DrcsReplacementInput) (map[string]*string, error) {
	replacements := make(map[string]*string, len(input))
	for _, row := range input {
		key := strings.ToLower(row.Md5)
		if _, ok := replacements[key]; ok {
			return nil, NewError(CodeBadUserInput, "drcsReplacements has a duplicated MD5: "+key)
		}
		replacements[key] = row.Text
	}

	return replacements, nil
}

// jikkyoChannelsOf は、実況のチャンネルの対応を、ネットワーク ID とサービス ID の順に並べた GraphQL の形にする (#1869)。
// 読めないキーと、ID が 16 ビットに収まらないキーは除く。保存するときに確認しているので、ふつうはない。
func jikkyoChannelsOf(channels map[string]string) []*model.JikkyoChannelOverride {
	result := make([]*model.JikkyoChannelOverride, 0, len(channels))
	for key, id := range channels {
		networkID, serviceID, ok := jikkyo.ParseServiceKey(key)
		if !ok || networkID < 0 || networkID > math.MaxUint16 || serviceID < 0 || serviceID > math.MaxUint16 {
			continue
		}
		result = append(result, &model.JikkyoChannelOverride{NetworkID: int(networkID), ServiceID: int(serviceID), ChannelID: id})
	}
	slices.SortFunc(result, func(a, b *model.JikkyoChannelOverride) int {
		return cmp.Or(cmp.Compare(a.NetworkID, b.NetworkID), cmp.Compare(a.ServiceID, b.ServiceID))
	})

	return result
}

// toJikkyoChannels は、実況のチャンネルの対応の変更の入力を、「ネットワーク ID:サービス ID」からチャンネルの ID (nil なら消す) へのマップにする。
// 同じサービスが 2 度出てきたら、どちらを採るか決められないので拒む。
func toJikkyoChannels(input []*model.JikkyoChannelOverrideInput) (map[string]*string, error) {
	channels := make(map[string]*string, len(input))
	for _, row := range input {
		key := fmt.Sprintf("%d:%d", row.NetworkID, row.ServiceID)
		if _, ok := channels[key]; ok {
			return nil, NewError(CodeBadUserInput, "jikkyoChannels has a duplicated service: "+key)
		}
		channels[key] = row.ChannelID
	}

	return channels, nil
}

// toRuleChanges は、ルールの既定値の入力を、変える項目にする。
func toRuleChanges(input *model.RuleDefaultsInput) *settings.RuleChanges {
	if input == nil {
		return nil
	}

	return &settings.RuleChanges{
		AvoidDuplicates:          input.AvoidDuplicates,
		DuplicateWindowDays:      input.DuplicateWindowDays,
		ClearDuplicateWindowDays: input.ClearDuplicateWindowDays,
		FollowEventRelay:         input.FollowEventRelay,
		BundleSameEpisodes:       input.BundleSameEpisodes,
	}
}

// settingsError は、設定のエラーを、エラーコードを持つエラーにする。
func settingsError(err error) error {
	if errors.Is(err, settings.ErrInvalidSettings) {
		return NewError(CodeBadUserInput, err.Error())
	}
	if errors.Is(err, settings.ErrChannelTypeNotFound) {
		return NewError(CodeNotFound, "channel type not found")
	}
	if errors.Is(err, settings.ErrServiceNotFound) {
		return NewError(CodeNotFound, "service not found")
	}

	return err
}

// commentSourcesOf は、DB の実況のコメントのソースを GraphQL の形にする。知らないソースは除く。
func commentSourcesOf(sources []string) []model.CommentSource {
	converted := make([]model.CommentSource, 0, len(sources))
	for _, source := range sources {
		if value := model.CommentSource(strings.ToUpper(source)); value.IsValid() {
			converted = append(converted, value)
		}
	}

	return converted
}

// commentSourcesInput は、GraphQL の実況のコメントのソースを DB の形にする。重複は除く。省いた項目 (nil) は nil のままにする。
func commentSourcesInput(sources []model.CommentSource) []string {
	if sources == nil {
		return nil
	}
	converted := make([]string, 0, len(sources))
	for _, source := range sources {
		if value := strings.ToLower(string(source)); !slices.Contains(converted, value) {
			converted = append(converted, value)
		}
	}

	return converted
}

// optionalCommentSources は、全体の設定の変更の形にする。省いた項目 (nil) は変えない。
func optionalCommentSources(sources []model.CommentSource) *[]string {
	converted := commentSourcesInput(sources)
	if converted == nil {
		return nil
	}

	return &converted
}

// cmDetectorOf は、設定の見分け方の名前を、GraphQL の値にする。知らない名前は、既定の FFMPEG にする。
func cmDetectorOf(name string) model.CMDetector {
	if name == settings.CMDetectorLogo {
		return model.CMDetectorLogo
	}

	return model.CMDetectorFfmpeg
}

// cmDetectorModel は、予約とルールの上書きの見分け方の名前を、GraphQL の値にする。nil なら nil を返す (上書きしない)。
func cmDetectorModel(name *string) *model.CMDetector {
	if name == nil {
		return nil
	}

	return new(cmDetectorOf(*name))
}

// cmDetectorName は、GraphQL の見分け方を、設定の名前にする。nil なら nil を返す (変えない)。
func cmDetectorName(detector *model.CMDetector) *string {
	switch {
	case detector == nil:
		return nil
	case *detector == model.CMDetectorLogo:
		return new(settings.CMDetectorLogo)
	default:
		return new(settings.CMDetectorFFmpeg)
	}
}

// postProcessingWindowsOf は、後処理の時間帯を、種類の決まった順に並べて返す (#2613)。
func postProcessingWindowsOf(windows map[jobwindow.Kind]jobwindow.Window) []*model.PostProcessingWindow {
	result := make([]*model.PostProcessingWindow, 0, len(windows))
	for _, kind := range jobwindow.Kinds() {
		window, ok := windows[kind]
		if !ok {
			continue
		}
		result = append(result, &model.PostProcessingWindow{
			Kind:  model.PostProcessingKind(strings.ToUpper(string(kind))),
			Start: clockOf(window.Start),
			End:   clockOf(window.End),
		})
	}

	return result
}

// clockOf は、0 時からの分を HH:MM にする。
func clockOf(minutes int) string {
	return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60)
}

// minutesOf は、HH:MM を 0 時からの分にする。形が違えば false。
func minutesOf(clock string) (int, bool) {
	parsed, err := time.Parse("15:04", clock)
	if err != nil {
		return 0, false
	}

	return parsed.Hour()*60 + parsed.Minute(), true
}

// toPostProcessingWindows は、後処理の時間帯の変更の入力を、種類から時間帯 (nil なら外す) へのマップにする (#2613)。
func toPostProcessingWindows(input []*model.PostProcessingWindowInput) (map[jobwindow.Kind]*jobwindow.Window, error) {
	windows := make(map[jobwindow.Kind]*jobwindow.Window, len(input))
	for _, row := range input {
		kind := jobwindow.Kind(strings.ToLower(string(row.Kind)))
		if _, ok := windows[kind]; ok {
			return nil, NewError(CodeBadUserInput, "postProcessingWindows has a duplicated kind: "+string(row.Kind))
		}
		if row.Start == nil && row.End == nil {
			windows[kind] = nil

			continue
		}
		if row.Start == nil || row.End == nil {
			return nil, NewError(CodeBadUserInput, "postProcessingWindows needs both start and end: "+string(row.Kind))
		}
		start, startOK := minutesOf(*row.Start)
		end, endOK := minutesOf(*row.End)
		if !startOK || !endOK {
			return nil, NewError(CodeBadUserInput, "postProcessingWindows must be HH:MM: "+string(row.Kind))
		}
		windows[kind] = &jobwindow.Window{Start: start, End: end}
	}

	return windows, nil
}
