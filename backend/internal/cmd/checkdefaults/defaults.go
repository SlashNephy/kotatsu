package main

import (
	"fmt"
	"strconv"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/usecase/backup"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

// expected は、設計書の一覧にあるはずの既定値。
type expected struct {
	// item は、一覧の「項目」の文。後ろの括弧の補足は書かない。
	item string
	// value は、実装の既定値を、一覧の「既定値」の書き方にしたもの。
	value string
}

// implemented は、実装の既定値を返す。設定を足して一覧に行を足したら、ここにも足す。
func implemented() []expected {
	c := config.Default()
	s := settings.Defaults()

	return []expected{
		// 設定ファイル
		{item: "表示のタイムゾーン", value: c.TimeZone},
		{item: "`/metrics`の待ち受けアドレス", value: code(c.Metrics.Listen)},
		{item: "APIの待ち受けアドレス", value: code(c.Server.Listen)},
		{item: "EDCBのNetworkTVで、Kotatsuが使うIDの範囲", value: fmt.Sprintf("%dから%d個", c.Tuner.EDCB.NetworkTVIDStart, c.Tuner.EDCB.NetworkTVIDCount)},
		{item: "OTLPでメトリクスを送る間隔", value: fmt.Sprintf("%d秒", c.Telemetry.OTLPMetricsIntervalSeconds)},
		{item: "受け付ける`Host`のホスト名", value: choice(len(c.Server.AllowedHosts) == 0, "制限しません", "制限します")},
		{item: "新しいリリースを確認するか", value: choice(c.UpdateCheck.Enabled, "確認する", "確認しない")},
		{item: "OTLPでメトリクスを送る方法", value: protocol(c.Telemetry.OTLPMetricsProtocol)},

		// 画面から変える全体の設定
		{item: "過去の番組の保持期間", value: days(s.ArchiveRetentionDays)},
		{item: "配信し終えた通知の保持期間", value: days(s.NotificationRetentionDays)},
		{item: "録画の再生位置の保持期間", value: days(s.WatchProgressRetentionDays)},
		{item: "外部との通信の記録の保持期間", value: days(s.NetworkActivityRetentionDays)},
		{item: "監査ログの保持期間", value: days(s.AuditRetentionDays)},
		{item: "監査ログのIPアドレスとUser-Agentの保持期間", value: days(s.AuditClientInfoRetentionDays)},
		{item: "ライブ視聴している間だけ録るタイムシフト", value: choice(s.TimeshiftWhileWatching, "有効", "無効")},
		{item: "ライブ視聴している間だけ録るタイムシフトの保持時間", value: hours(s.TimeshiftWhileWatchingRetentionSeconds)},
		{item: "録画の開始マージン", value: fmt.Sprintf("%d秒", s.Recording.StartMarginSeconds)},
		{item: "録画の終了マージン", value: fmt.Sprintf("%d秒", s.Recording.EndMarginSeconds)},
		{item: "重複の回避で「録画済み」とみなすドロップの閾値", value: fmt.Sprintf("%d件", s.HistoryMaxDrops)},
		{item: "字幕の自動生成のスレッドの数", value: strconv.Itoa(s.CaptionThreads)},
		{item: "キャプチャを残した後に、データディレクトリに残す空き容量", value: fmt.Sprintf("%g GB", float64(s.CaptureMinFreeBytes)/1e9)},
		{item: "CMの区間の見分け方", value: code(s.CMDetector)},
		{item: "録画が終わったらCMの区間を見分けるか", value: choice(s.Recording.DetectCM, "使う", "使わない")},
		{item: "録画が終わったら字幕を自動生成するか", value: choice(s.Recording.GenerateCaptions, "使う", "使わない")},
		{item: "録画が終わったら変換するか", value: choice(s.Recording.TranscodePreset != "", "変換する", "変換しない")},
		{item: "録画の変換で出すフレームレート", value: frameRate(s.Recording.TranscodeFrameRate)},
		{
			item:  "止まったルールを見分けるときに、続いている枠とみなす条件",
			value: fmt.Sprintf("1〜%d週の間隔で、%d回のうち%d回以上録れている", rule.ActivityMaxWeeks, rule.ActivitySlots, rule.ActivityRecordedSlots),
		},
		{item: "止まったルールを見分けるときに、同じ枠とみなす、開始の時刻のずれの最大", value: fmt.Sprintf("%g時間", rule.ActivityStartTolerance.Hours())},
		{item: "ルールを作るときの既定値", value: ruleDefaults(s.Rule)},
		{item: "シークバー用のプレビュー画像を作るか", value: choice(s.ThumbnailPreviewsEnabled, "作る", "作らない")},
		{item: "CMの区間からTvtPlayのチャプターのファイルを書くか", value: choice(s.TvtplayChaptersEnabled, "書く", "書かない")},
		{item: "WindowsとmacOSでOSのスリープを扱うか", value: choice(s.SleepControlEnabled, "扱う", "扱わない")},
		{item: "MCPのクライアントに使わせるか", value: choice(s.MCPEnabled, "使わせる", "使わせない")},
		{item: "データ放送の双方向の通信をプロキシするか", value: choice(s.DataBroadcastIPEnabled, "プロキシする", "プロキシしない")},
		{item: "外部プレイヤー用のURLを発行させるか", value: choice(s.ExternalPlayerURLsEnabled, "発行させる", "発行させない")},
		{item: "IPTVのクライアント用のURLを発行させるか", value: choice(s.IPTVFeedsEnabled, "発行させる", "発行させない")},
		{item: "録画のダウンロードを使わせるか", value: choice(s.RecordingDownloadsEnabled, "使わせる", "使わせない")},
		{item: "EPGStation互換のAPIを提供するか", value: choice(s.EPGStationAPIEnabled, "提供する", "提供しない")},
		{item: "しょぼいカレンダー、Annict、AniListとの連携", value: choice(s.AnimeLinkingEnabled, "使う", "使わない")},
		{item: "TMDBとの連携", value: choice(s.DramaLinkingEnabled, "使う", "使わない")},
		{item: "実況のコメントのソース（全体の設定）", value: choice(len(s.CommentSources) > 0, "使う", "どのソースも使わない")},
		{item: "Web Pushの送り手の連絡先", value: choice(s.WebPushSubjectOrDefault() == settings.DefaultWebPushSubject, "KotatsuのリポジトリのURL", s.WebPushSubjectOrDefault())},
		{item: "定期のバックアップする間隔", value: fmt.Sprintf("%d時間", backup.DefaultIntervalHours)},
		{item: "定期のバックアップを残す世代の数", value: strconv.Itoa(backup.DefaultGenerations)},
		{item: "Have I Been Pwnedに照会するか", value: choice(s.HIBPEnabled, "照会する", "照会しない")},
	}
}

func code(v string) string {
	return "`" + v + "`"
}

func days(n int) string {
	return fmt.Sprintf("%d日", n)
}

func hours(seconds int) string {
	return fmt.Sprintf("%g時間", (time.Duration(seconds) * time.Second).Hours())
}

func choice(enabled bool, on, off string) string {
	if enabled {
		return on
	}

	return off
}

// ruleDefaults は、ルールを作るときの既定値を、一覧の書き方にする。
func ruleDefaults(r *settings.RuleDefaults) string {
	window := "期間を区切らない"
	if r.DuplicateWindowDays != nil {
		window = days(*r.DuplicateWindowDays)
	}

	return fmt.Sprintf("重複の回避は%s（%s）、イベントリレーへの追従は%s、同じエピソードのグループ化は%s",
		choice(r.AvoidDuplicates, "入れる", "切る"), window, choice(r.FollowEventRelay, "入れる", "切る"), choice(r.BundleSameEpisodes, "入れる", "切る"))
}

// frameRate は、出すフレームレートの設定を、一覧の書き方にする。
func frameRate(rate string) string {
	if rate == domain.TranscodeFrameRateAuto {
		return "自動"
	}

	return rate + "fps"
}

// protocol は、OTLP の送り方の名前を、一覧の書き方にする。知らない値はそのまま返し、一覧と食い違わせる。
func protocol(p string) string {
	if p == config.OTLPProtocolGRPC {
		return "gRPC"
	}

	return p
}
