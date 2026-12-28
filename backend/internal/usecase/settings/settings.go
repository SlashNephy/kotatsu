// Package settings は、画面から変える全体の設定を扱う (設計書 11.2)。
//
// 起動とインフラに要るものは YAML と環境変数に置き、機能と外部の連携に関わるものを DB に置く (#1869)。
// ここでは、録画設定の全体の既定値、過去の番組と通知と監査ログの保持期間、チャンネル種別の表示などを扱う。
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/jobwindow"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/jikkyo"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
)

const (
	// DefaultArchiveRetentionDays は、過去の番組の保持期間の既定値 (付録 A)。
	DefaultArchiveRetentionDays = 90
	// DefaultNotificationRetentionDays は、配信し終えた通知の保持期間の既定値 (付録 A、#551)。
	DefaultNotificationRetentionDays = 90
	// DefaultWatchProgressRetentionDays は、録画の再生位置の保持期間の既定値 (付録 A、#1366)。
	DefaultWatchProgressRetentionDays = 365
	// DefaultNetworkActivityRetentionDays は、外部との通信の記録の保持期間の既定値 (付録 A、#1369)。
	DefaultNetworkActivityRetentionDays = 30
	// DefaultTimeshiftWhileWatchingRetentionSeconds は、視聴している間だけ録るタイムシフトの保持時間の既定値 (付録 A、#1408)。
	DefaultTimeshiftWhileWatchingRetentionSeconds = 3600
	// minTimeshiftRetentionSeconds と maxTimeshiftRetentionSeconds は、タイムシフトの保持時間の下限と上限。DB の制約と同じ。
	minTimeshiftRetentionSeconds = 600
	maxTimeshiftRetentionSeconds = 86400
	// DefaultHistoryMaxDrops は、重複の回避で「録画済み」とみなす、判定対象のドロップの数の上限の既定値 (付録 A)。
	// 判定対象にするのは映像と音声の PID のドロップだけなので、1 件でもあれば見たときに乱れる。既定では録画済みとみなさない。
	DefaultHistoryMaxDrops = 0
	// maxHistoryMaxDrops は、その上限の上限。DB の制約と同じ。
	maxHistoryMaxDrops = 1000
	// DefaultAuditRetentionDays は、監査ログの保持期間の既定値 (付録 A)。
	DefaultAuditRetentionDays = 365
	// DefaultAuditClientInfoRetentionDays は、監査ログの送信元の IP アドレスと User-Agent の保持期間の既定値 (付録 A、#1367)。
	DefaultAuditClientInfoRetentionDays = 90
	// DefaultCaptureMinFreeBytes は、キャプチャを残した後に、データディレクトリに残す空き容量の既定値 (#2826)。DB の既定値と同じ。
	DefaultCaptureMinFreeBytes = 1_000_000_000
	// maxCaptionThreads は、字幕の自動生成で whisper-cli に使わせるスレッドの数の上限。DB の制約と同じ。
	maxCaptionThreads = 256
	// DefaultWebPushSubject は、Web Push の送り手の連絡先を設定していないときに、プッシュサービスに示す URI (設計書 6.2)。
	DefaultWebPushSubject = "https://github.com/SlashNephy/kotatsu"
	// maxArchiveRetentionDays は、過去の番組と通知の保持期間の上限。無期限にするなら 0 にする。
	maxArchiveRetentionDays = 3650
	// auditTarget は、設定の監査ログの対象の種類。
	auditTarget = "system_settings"
	// maxDuplicateWindowDays は、重複を避ける期間の上限 (10 年)。ルールと同じ。
	maxDuplicateWindowDays = 3650
)

// CM の区間の見分け方の名前 (#1505)。cmdetect の見分け方 (Detector) の名前と同じにする。
const (
	// CMDetectorFFmpeg は、無音とシーンの切り替わりで見分ける、今までの見分け方。既定にする。
	CMDetectorFFmpeg = domain.CMDetectorFFmpeg
	// CMDetectorLogo は、局ロゴが出ているかで見分ける、精度の高い見分け方。
	CMDetectorLogo = domain.CMDetectorLogo
)

// ErrInvalidSettings は、設定の値が正しくないことを表す。
var ErrInvalidSettings = errors.New("invalid system settings")

// System は、画面から変える全体の設定。
type System struct {
	// Recording は、録画設定の全体の既定値 (設計書 4.7)。Go の既定値に、画面で変えた項目を重ねたもの。
	Recording *domain.RecordingSettings
	// RecordingOverrides は、画面で変えた項目。変えていない項目は nil。
	RecordingOverrides *domain.RecordingOverrides
	// ArchiveRetentionDays は、過去の番組の保持期間 (日)。0 なら無期限。
	ArchiveRetentionDays int
	// NotificationRetentionDays は、配信し終えた通知の保持期間 (日)。既読か未読かにかかわらず消す。0 なら無期限。
	NotificationRetentionDays int
	// WatchProgressRetentionDays は、録画の再生位置の保持期間 (日)。0 なら無期限 (#1366)。
	WatchProgressRetentionDays int
	// NetworkActivityEnabled は、外部との通信を記録するかどうか (#1369)。既定は false。
	NetworkActivityEnabled bool
	// NetworkActivityEnabledAt は、記録を有効にした日時。無効の間は nil。
	NetworkActivityEnabledAt *time.Time
	// NetworkActivityRetentionDays は、外部との通信の記録の保持期間 (日)。
	NetworkActivityRetentionDays int
	// Rule は、ルールを作るときの既定値 (#470)。
	Rule *RuleDefaults
	// MCPEnabled は、MCP のクライアントに、認可サーバーと MCP サーバーを使わせるかどうか (#963)。既定は false。
	MCPEnabled bool
	// DataBroadcastIPEnabled は、データ放送の文書の双方向の通信を、tenban がプロキシするかどうか (#501)。既定は false。
	// プロキシすると、文書が送る受信機の情報 (郵便番号など) が、放送局などの外部のサーバーに届く。
	DataBroadcastIPEnabled bool
	// ExternalPlayerURLsEnabled は、外部プレイヤー用の署名付き URL を発行し、受け付けるかどうか (#1755、設計書 7.6)。既定は false。
	// URL は期限まで誰が開いても使えるので、漏れたときの影響を小さくするため、管理者が有効にしたときだけ使わせる。
	ExternalPlayerURLsEnabled bool
	// IPTVFeedsEnabled は、IPTV のクライアント用の URL を発行し、受け付けるかどうか (#1755、設計書 9.8)。既定は false。
	// URL は取り消すまで使えるので、漏れたときの影響を小さくするため、管理者が有効にしたときだけ使わせる。
	IPTVFeedsEnabled bool
	// RecordingDownloadsEnabled は、録画の詳細の「ダウンロード」で、録画を 1 本のファイルとして保存させるかどうか (#1762、設計書 7.6)。既定は false。
	// 録画を Kotatsu の外へ持ち出す機能なので、管理者が有効にしたときだけ使わせる。端末に保存 (設計書 7.8) は、Kotatsu の中でだけ再生するので含めない。
	RecordingDownloadsEnabled bool
	// TvtplayChaptersEnabled は、CM の区間を見分け終えたら、TS のセグメントの隣の chapters フォルダーに、TvtPlay のチャプターのファイルを書くかどうか
	// (#1737、設計書 6.1)。保存先にファイルを足すので、既定は false。
	TvtplayChaptersEnabled bool
	// CMDetector は、CM の区間の見分け方の名前 (#1505、設計書 6.1)。CMDetectorFFmpeg (既定) か CMDetectorLogo。
	CMDetector string
	// EPGStationAPIEnabled は、EPGStation 互換の API を提供し、API トークンを発行させるかどうか (#1769、設計書 9.8)。既定は false。
	// API は、トークンを持っている人なら誰でも映像を読めるので、管理者が有効にしたときだけ提供する。
	EPGStationAPIEnabled bool
	// AnimeLinkingEnabled は、しょぼいカレンダー、Annict、AniList との連携 (アニメの番組と作品の結びつき) を使うかどうか (設計書 3.8)。
	// 外部へ問い合わせるので、既定は false (設計書 0.3)。
	AnimeLinkingEnabled bool
	// DramaLinkingEnabled は、TMDB との連携 (ドラマの番組と作品の結びつき) を使うかどうか (#1651、設計書 3.9)。
	// 外部へ問い合わせるので、既定は false (設計書 0.3)。
	DramaLinkingEnabled bool
	// CommentSources は、管理者がオプトインした実況のコメントのソース (#1405、設計書 7.4)。外部へ問い合わせるので、既定は空 (設計書 0.3)。
	CommentSources []string
	// DRCSReplacements は、字幕の外字 (DRCS) を文字に置き換えるマップ (#825)。外字の画像の MD5 (小文字の 16 進) から文字へ。
	DRCSReplacements map[string]string
	// TimeshiftWhileWatching は、ライブ視聴しているサービスを、視聴している間だけタイムシフトで録るかどうか (#1408)。ディスクを使うので、既定は false。
	TimeshiftWhileWatching bool
	// TimeshiftWhileWatchingRetentionSeconds は、視聴している間だけ録るサービスの保持時間 (秒)。
	TimeshiftWhileWatchingRetentionSeconds int
	// HistoryMaxDrops は、重複の回避で「録画済み」とみなす、判定対象のドロップ (映像と音声の PID のもの) の数の上限 (設計書 4.4)。
	HistoryMaxDrops int
	// AuditRetentionDays は、監査ログの保持期間 (日。設計書 8.5)。1 以上。
	AuditRetentionDays int
	// AuditClientInfoRetentionDays は、監査ログの送信元の IP アドレスと User-Agent の保持期間 (日。#1367)。1 以上。
	AuditClientInfoRetentionDays int
	// HIBPEnabled は、パスワードを設定するときに、Have I Been Pwned に漏洩済みかを照会するかどうか (設計書 9.3)。
	// 外部へ問い合わせるので、既定は false (設計書 0.3)。
	HIBPEnabled bool
	// WebPushSubject は、Web Push で、プッシュサービスに示す送り手の連絡先 (mailto: か https: の URI。RFC 8292)。
	// 空なら DefaultWebPushSubject にする。
	WebPushSubject string
	// ThumbnailPreviewsEnabled は、録画のシークバー用のプレビュー画像を作るかどうか (設計書 6.1)。既定は true。
	ThumbnailPreviewsEnabled bool
	// SleepControlEnabled は、all の構成を Windows か macOS で動かすときに、OS のスリープを扱うかどうか (#1522、設計書 11.7)。既定は true。
	SleepControlEnabled bool
	// CaptionThreads は、字幕の自動生成で whisper-cli に使わせるスレッドの数 (#1682)。0 なら、CPU の数から決める。
	CaptionThreads int
	// JikkyoChannels は、同梱した対応表に重ねる、サービスとニコニコ実況のチャンネルの対応 (設計書 7.4、#1869)。
	// キーは「ネットワーク ID:サービス ID」、値は jk1 などの実況のチャンネルの ID。
	JikkyoChannels map[string]string
	// PostProcessingWindows は、後処理のジョブを始めてよい時間帯 (設計書 6.1、#2613)。書いていない種類は、いつでも始める。
	PostProcessingWindows map[jobwindow.Kind]jobwindow.Window
	// CaptureMinFreeBytes は、キャプチャを残した後に、データディレクトリに残す空き容量 (バイト。設計書 7.5、#2826)。0 なら確認しない。
	CaptureMinFreeBytes int64
	// UpdatedAt は、最後に変えた日時。一度も変えていなければ nil。
	UpdatedAt *time.Time
}

// AuditRetention は、監査ログの保持期間を返す。
func (s *System) AuditRetention() time.Duration {
	return time.Duration(s.AuditRetentionDays) * 24 * time.Hour
}

// AuditClientInfoRetention は、監査ログの送信元の IP アドレスと User-Agent の保持期間を返す。
func (s *System) AuditClientInfoRetention() time.Duration {
	return time.Duration(s.AuditClientInfoRetentionDays) * 24 * time.Hour
}

// WebPushSubjectOrDefault は、プッシュサービスに示す送り手の連絡先を返す。設定していなければ DefaultWebPushSubject を返す。
func (s *System) WebPushSubjectOrDefault() string {
	if s.WebPushSubject == "" {
		return DefaultWebPushSubject
	}

	return s.WebPushSubject
}

// ArchiveRetention は、過去の番組の保持期間を返す。無期限なら負の値を返す。
func (s *System) ArchiveRetention() time.Duration {
	if s.ArchiveRetentionDays == 0 {
		return -1
	}

	return time.Duration(s.ArchiveRetentionDays) * 24 * time.Hour
}

// WatchProgressRetention は、録画の再生位置の保持期間を返す。無期限なら負の値を返す。
func (s *System) WatchProgressRetention() time.Duration {
	if s.WatchProgressRetentionDays == 0 {
		return -1
	}

	return time.Duration(s.WatchProgressRetentionDays) * 24 * time.Hour
}

// NotificationRetention は、配信し終えた通知の保持期間を返す。無期限なら負の値を返す。
func (s *System) NotificationRetention() time.Duration {
	if s.NotificationRetentionDays == 0 {
		return -1
	}

	return time.Duration(s.NotificationRetentionDays) * 24 * time.Hour
}

// RuleDefaults は、ルールを作るときの既定値 (#470)。ルールは家族で共有するので、全体の設定に持つ。
type RuleDefaults struct {
	// AvoidDuplicates は、同じ番組名を録画済みなら予約しないかどうか (設計書 4.4)。既定は false。
	AvoidDuplicates bool
	// DuplicateWindowDays は、重複を避ける期間 (日)。nil なら期間を区切らない。
	DuplicateWindowDays *int
	// FollowEventRelay は、イベントリレーで続く番組も予約するかどうか。既定は true。
	FollowEventRelay bool
	// BundleSameEpisodes は、局をまたいで同じエピソードをまとめ、最初の放送だけを予約するかどうか (設計書 4.4、#1498)。既定は true。
	BundleSameEpisodes bool
}

// ruleDefaultsJSON は、DB に保存する、ルールの既定値のうち変えた項目。変えていない項目は nil。
type ruleDefaultsJSON struct {
	AvoidDuplicates     *bool `json:"avoidDuplicates,omitempty"`
	DuplicateWindowDays *int  `json:"duplicateWindowDays,omitempty"`
	FollowEventRelay    *bool `json:"followEventRelay,omitempty"`
	BundleSameEpisodes  *bool `json:"bundleSameEpisodes,omitempty"`
}

// RuleChanges は、ルールの既定値の変える項目。nil の項目は変えない。
type RuleChanges struct {
	AvoidDuplicates *bool
	// DuplicateWindowDays は、重複を避ける期間 (1〜3650 日)。ClearDuplicateWindowDays なら、期間を区切らないようにする。
	DuplicateWindowDays      *int
	ClearDuplicateWindowDays bool
	FollowEventRelay         *bool
	BundleSameEpisodes       *bool
}

// defaultRuleDefaults は、ルールの既定値の既定値。ルールの入力の既定値 (設計書 4.2) と同じ。
// 同じエピソードをまとめるかどうかは、ルールの入力の既定値 (false) と違い、画面で新しく作るルールでは入にする (#1498)。
// 入力の既定値を false にしておくのは、設定を足す前からある API の呼び出しの動きを変えないためである。
func defaultRuleDefaults() *RuleDefaults {
	return &RuleDefaults{AvoidDuplicates: false, DuplicateWindowDays: nil, FollowEventRelay: true, BundleSameEpisodes: true}
}

// Changes は、変える項目。nil の項目は変えない。
type Changes struct {
	// Recording は、録画設定の既定値の変える項目。項目を既定値に戻すときは、既定値と同じ値を渡す。
	// Recording の CMDetector は変えられない。全体の見分け方は、この構造体の CMDetector で変える。
	Recording                    *domain.RecordingOverrides
	ArchiveRetentionDays         *int
	NotificationRetentionDays    *int
	WatchProgressRetentionDays   *int
	NetworkActivityEnabled       *bool
	NetworkActivityRetentionDays *int
	Rule                         *RuleChanges
	MCPEnabled                   *bool
	DataBroadcastIPEnabled       *bool
	ExternalPlayerURLsEnabled    *bool
	IPTVFeedsEnabled             *bool
	RecordingDownloadsEnabled    *bool
	TvtplayChaptersEnabled       *bool
	CMDetector                   *string
	EPGStationAPIEnabled         *bool
	AnimeLinkingEnabled          *bool
	DramaLinkingEnabled          *bool
	CommentSources               *[]string
	// DRCSReplacements は、外字の置き換えのマップの変更 (#825)。MD5 から、置き換える文字 (nil なら消す) へ。書いていない外字は変えない。
	DRCSReplacements                       map[string]*string
	TimeshiftWhileWatching                 *bool
	TimeshiftWhileWatchingRetentionSeconds *int
	HistoryMaxDrops                        *int
	AuditRetentionDays                     *int
	AuditClientInfoRetentionDays           *int
	HIBPEnabled                            *bool
	// WebPushSubject は、Web Push の送り手の連絡先。空にすると、DefaultWebPushSubject に戻す。
	WebPushSubject           *string
	ThumbnailPreviewsEnabled *bool
	SleepControlEnabled      *bool
	CaptionThreads           *int
	// JikkyoChannels は、実況のチャンネルの対応の変更。「ネットワーク ID:サービス ID」から、チャンネルの ID (nil なら消す) へ。書いていないサービスは変えない。
	JikkyoChannels map[string]*string
	// PostProcessingWindows は、後処理のジョブを始めてよい時間帯の変更 (#2613)。nil の種類は、時間帯を外していつでも始める。
	// 書いていない種類は変えない。
	PostProcessingWindows map[jobwindow.Kind]*jobwindow.Window
	// CaptureMinFreeBytes は、キャプチャを残した後に、データディレクトリに残す空き容量 (0 以上)。
	CaptureMinFreeBytes *int64
}

// Load は、全体の設定を返す。一度も変えていなければ、既定値を返す。
func Load(ctx context.Context, db sqlc.DBTX) (*System, error) {
	row, err := sqlc.New(db).GetSystemSettings(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return Defaults(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get the system settings: %w", err)
	}

	return systemOf(&row)
}

// RecordingDefaults は、録画設定の全体の既定値を返す (assign.DefaultsFunc)。画面から変えられる (設計書 11.2) ので、使うたびに引く。
func RecordingDefaults(ctx context.Context, db sqlc.DBTX) (*domain.RecordingSettings, error) {
	system, err := Load(ctx, db)
	if err != nil {
		return nil, err
	}

	return system.Recording, nil
}

// Store は、全体の設定を変える。変えたことは監査ログに残す。
type Store struct {
	clock    clock.Clock
	recorder audit.Recorder
}

// NewStore は Store を返す。
func NewStore(clk clock.Clock, recorder audit.Recorder) *Store {
	return &Store{clock: clk, recorder: recorder}
}

// Database は、読み出しと、トランザクションでの書き込みに使う DB。*pgxpool.Pool が満たす。
type Database interface {
	sqlc.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// networkActivityEnabledAt は、外部との通信の記録を有効にした日時を返す (#1369)。無効の間は nil。
func networkActivityEnabledAt(current *System, enabled bool, now time.Time) *time.Time {
	switch {
	case enabled && current.NetworkActivityEnabled:
		return current.NetworkActivityEnabledAt
	case enabled:
		return &now
	default:
		return nil
	}
}

// resolvedRetention は、保存する保持期間 (日) と、時間で表す設定。
type resolvedRetention struct {
	archive, notification, watchProgress, networkActivity int32
	// timeshiftWhileWatching は、視聴している間だけ録るタイムシフトの保持時間 (秒)。
	timeshiftWhileWatching int32
	// historyMaxDrops は、録画済みとみなすドロップの数の上限。
	historyMaxDrops int32
	// audit と auditClientInfo は、監査ログと、その送信元の情報の保持期間 (日)。
	audit, auditClientInfo int32
	// captionThreads は、whisper-cli に使わせるスレッドの数。
	captionThreads int32
}

// resolveRetention は、変える項目を今の値に重ねた保持期間を返す。
func resolveRetention(current *System, changes *Changes) (resolvedRetention, error) {
	var result resolvedRetention
	var err error
	if result.archive, err = retentionDays("archiveRetentionDays", valueOr(changes.ArchiveRetentionDays, current.ArchiveRetentionDays)); err != nil {
		return result, err
	}
	if result.notification, err = retentionDays("notificationRetentionDays", valueOr(changes.NotificationRetentionDays, current.NotificationRetentionDays)); err != nil {
		return result, err
	}
	if result.watchProgress, err = retentionDays("watchProgressRetentionDays", valueOr(changes.WatchProgressRetentionDays, current.WatchProgressRetentionDays)); err != nil {
		return result, err
	}
	if result.networkActivity, err = retentionDays("networkActivityRetentionDays", valueOr(changes.NetworkActivityRetentionDays, current.NetworkActivityRetentionDays)); err != nil {
		return result, err
	}
	if result.timeshiftWhileWatching, err = timeshiftRetentionSeconds(valueOr(changes.TimeshiftWhileWatchingRetentionSeconds, current.TimeshiftWhileWatchingRetentionSeconds)); err != nil {
		return result, err
	}
	if result.historyMaxDrops, err = historyMaxDrops(valueOr(changes.HistoryMaxDrops, current.HistoryMaxDrops)); err != nil {
		return result, err
	}
	if result.audit, err = auditRetentionDays("auditRetentionDays", valueOr(changes.AuditRetentionDays, current.AuditRetentionDays)); err != nil {
		return result, err
	}
	if result.auditClientInfo, err = auditRetentionDays("auditClientInfoRetentionDays", valueOr(changes.AuditClientInfoRetentionDays, current.AuditClientInfoRetentionDays)); err != nil {
		return result, err
	}
	if result.captionThreads, err = captionThreads(valueOr(changes.CaptionThreads, current.CaptionThreads)); err != nil {
		return result, err
	}

	return result, nil
}

// validate は、変える項目を、DB に触れる前に確認する。
func validate(changes *Changes) error {
	if changes == nil {
		return fmt.Errorf("%w: changes is nil", ErrInvalidSettings)
	}
	if err := validateRecordingChanges(changes.Recording); err != nil {
		return err
	}
	if err := validateRetentionChanges(changes); err != nil {
		return err
	}

	return validateRuleChanges(changes.Rule)
}

// validateRecordingChanges は、録画設定の既定値として変えられない項目を拒む。項目の値は、重ねた後に reserve.EncodeOverrides で確認する。
// CM の区間の見分け方の全体の設定は Changes.CMDetector で変えるので、録画設定の既定値には持たない (#1505)。
func validateRecordingChanges(changes *domain.RecordingOverrides) error {
	if changes != nil && changes.CMDetector != nil {
		return fmt.Errorf("%w: cmDetector cannot be set in the recording defaults; use the top-level cmDetector", ErrInvalidSettings)
	}

	return nil
}

// validateRetentionChanges は、変える保持期間を確認する。
func validateRetentionChanges(changes *Changes) error {
	for _, field := range []struct {
		name string
		days *int
	}{
		{"archiveRetentionDays", changes.ArchiveRetentionDays},
		{"notificationRetentionDays", changes.NotificationRetentionDays},
		{"watchProgressRetentionDays", changes.WatchProgressRetentionDays},
	} {
		if field.days == nil {
			continue
		}
		if _, err := retentionDays(field.name, *field.days); err != nil {
			return err
		}
	}
	if detector := changes.CMDetector; detector != nil && *detector != CMDetectorFFmpeg && *detector != CMDetectorLogo {
		return fmt.Errorf("%w: cmDetector must be %q or %q", ErrInvalidSettings, CMDetectorFFmpeg, CMDetectorLogo)
	}
	if days := changes.NetworkActivityRetentionDays; days != nil && *days < 1 {
		return fmt.Errorf("%w: networkActivityRetentionDays must be at least 1", ErrInvalidSettings)
	}
	if seconds := changes.TimeshiftWhileWatchingRetentionSeconds; seconds != nil {
		if _, err := timeshiftRetentionSeconds(*seconds); err != nil {
			return err
		}
	}
	if drops := changes.HistoryMaxDrops; drops != nil {
		if _, err := historyMaxDrops(*drops); err != nil {
			return err
		}
	}

	return validateMovedChanges(changes)
}

// validateMovedChanges は、設定ファイルから画面に移した項目 (#1869) の変える値を確認する。
func validateMovedChanges(changes *Changes) error {
	if days := changes.AuditRetentionDays; days != nil {
		if _, err := auditRetentionDays("auditRetentionDays", *days); err != nil {
			return err
		}
	}
	if days := changes.AuditClientInfoRetentionDays; days != nil {
		if _, err := auditRetentionDays("auditClientInfoRetentionDays", *days); err != nil {
			return err
		}
	}
	if subject := changes.WebPushSubject; subject != nil {
		if err := validateWebPushSubject(*subject); err != nil {
			return err
		}
	}
	if threads := changes.CaptionThreads; threads != nil {
		if _, err := captionThreads(*threads); err != nil {
			return err
		}
	}
	if minFree := changes.CaptureMinFreeBytes; minFree != nil && *minFree < 0 {
		return fmt.Errorf("%w: captureMinFreeBytes must not be negative", ErrInvalidSettings)
	}

	return nil
}

// validateWebPushSubject は、Web Push の送り手の連絡先が、空か、空白を含まない mailto: か https:// の URI かを確認する (RFC 8292)。
func validateWebPushSubject(subject string) error {
	if subject == "" {
		return nil
	}
	rest, ok := strings.CutPrefix(subject, "mailto:")
	if !ok {
		rest, ok = strings.CutPrefix(subject, "https://")
	}
	// 接頭辞だけの URI は、プッシュサービスが送り手の連絡先として受け付けない。画面の確認方法と同じにする。
	if !ok || rest == "" {
		return fmt.Errorf("%w: webPushSubject must be a mailto: or https:// URI", ErrInvalidSettings)
	}
	if strings.IndexFunc(subject, unicode.IsSpace) >= 0 {
		return fmt.Errorf("%w: webPushSubject must not contain spaces", ErrInvalidSettings)
	}

	return nil
}

// auditRetentionDays は、監査ログの保持期間 name の日数が範囲 (1〜3650) にあるかを確認し、DB に保存する形にする。
// 監査ログは、ほかの保持期間と違い、無期限 (0) にできない。設定ファイルで決めていたときと同じである。
func auditRetentionDays(name string, days int) (int32, error) {
	if days < 1 || days > maxArchiveRetentionDays {
		return 0, fmt.Errorf("%w: %s must be between 1 and %d", ErrInvalidSettings, name, maxArchiveRetentionDays)
	}

	return int32(days), nil
}

// captionThreads は、whisper-cli に使わせるスレッドの数を確認し、DB に書く値にする。0 は、CPU の数から決める。
func captionThreads(threads int) (int32, error) {
	if threads < 0 || threads > maxCaptionThreads {
		return 0, fmt.Errorf("%w: captionThreads must be between 0 and %d", ErrInvalidSettings, maxCaptionThreads)
	}

	return int32(threads), nil
}

// Update は、changes の項目を変え、変えた後の設定を返す。
func (s *Store) Update(ctx context.Context, db Database, actor *audit.Actor, changes *Changes) (*System, error) {
	if err := validate(changes); err != nil {
		return nil, err
	}

	var updated *System
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		now := s.clock.Now()
		row, err := q.LockSystemSettings(ctx, sqlc.LockSystemSettingsParams{ArchiveRetentionDays: DefaultArchiveRetentionDays, Now: now})
		if err != nil {
			return fmt.Errorf("failed to lock the system settings: %w", err)
		}
		current, err := systemOf(&row)
		if err != nil {
			return err
		}
		overrides := merge(current.RecordingOverrides, changes.Recording)
		encoded, err := reserve.EncodeOverrides(overrides)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidSettings, err)
		}
		retention, err := resolveRetention(current, changes)
		if err != nil {
			return err
		}
		networkEnabled := valueOr(changes.NetworkActivityEnabled, current.NetworkActivityEnabled)
		networkEnabledAt := networkActivityEnabledAt(current, networkEnabled, now)
		// 無効に戻したら、それまでの記録を消す。
		if current.NetworkActivityEnabled && !networkEnabled {
			if err := q.DeleteAllNetworkActivity(ctx); err != nil {
				return fmt.Errorf("failed to delete the network activity: %w", err)
			}
		}
		ruleDefaults, err := decodeRuleDefaults(row.RuleDefaults)
		if err != nil {
			return err
		}
		ruleEncoded, err := json.Marshal(mergeRule(ruleDefaults, changes.Rule))
		if err != nil {
			return fmt.Errorf("failed to encode the rule defaults: %w", err)
		}
		replacementsEncoded, err := encodeDRCSReplacements(current.DRCSReplacements, changes.DRCSReplacements)
		if err != nil {
			return err
		}
		jikkyoEncoded, windowsEncoded, err := encodeEntries(current, changes)
		if err != nil {
			return err
		}
		saved, err := q.UpdateSystemSettings(ctx, sqlc.UpdateSystemSettingsParams{
			RecordingDefaults: encoded, ArchiveRetentionDays: retention.archive, NotificationRetentionDays: retention.notification, WatchProgressRetentionDays: retention.watchProgress,
			NetworkActivityEnabled: networkEnabled, NetworkActivityEnabledAt: networkEnabledAt, NetworkActivityRetentionDays: retention.networkActivity,
			RuleDefaults: ruleEncoded, MCPEnabled: valueOr(changes.MCPEnabled, current.MCPEnabled),
			DataBroadcastIPEnabled:                 valueOr(changes.DataBroadcastIPEnabled, current.DataBroadcastIPEnabled),
			ExternalPlayerURLsEnabled:              valueOr(changes.ExternalPlayerURLsEnabled, current.ExternalPlayerURLsEnabled),
			IPTVFeedsEnabled:                       valueOr(changes.IPTVFeedsEnabled, current.IPTVFeedsEnabled),
			RecordingDownloadsEnabled:              valueOr(changes.RecordingDownloadsEnabled, current.RecordingDownloadsEnabled),
			TvtplayChaptersEnabled:                 valueOr(changes.TvtplayChaptersEnabled, current.TvtplayChaptersEnabled),
			CMDetector:                             valueOr(changes.CMDetector, current.CMDetector),
			EPGStationAPIEnabled:                   valueOr(changes.EPGStationAPIEnabled, current.EPGStationAPIEnabled),
			AnimeLinkingEnabled:                    valueOr(changes.AnimeLinkingEnabled, current.AnimeLinkingEnabled),
			DramaLinkingEnabled:                    valueOr(changes.DramaLinkingEnabled, current.DramaLinkingEnabled),
			CommentSources:                         valueOr(changes.CommentSources, current.CommentSources),
			DrcsReplacements:                       replacementsEncoded,
			TimeshiftWhileWatching:                 valueOr(changes.TimeshiftWhileWatching, current.TimeshiftWhileWatching),
			TimeshiftWhileWatchingRetentionSeconds: retention.timeshiftWhileWatching,
			HistoryMaxDrops:                        retention.historyMaxDrops,
			AuditRetentionDays:                     retention.audit,
			AuditClientInfoRetentionDays:           retention.auditClientInfo,
			HibpEnabled:                            valueOr(changes.HIBPEnabled, current.HIBPEnabled),
			WebPushSubject:                         valueOr(changes.WebPushSubject, current.WebPushSubject),
			ThumbnailPreviewsEnabled:               valueOr(changes.ThumbnailPreviewsEnabled, current.ThumbnailPreviewsEnabled),
			SleepControlEnabled:                    valueOr(changes.SleepControlEnabled, current.SleepControlEnabled),
			CaptionThreads:                         retention.captionThreads,
			JikkyoChannels:                         jikkyoEncoded,
			PostProcessingWindows:                  windowsEncoded,
			CaptureMinFreeBytes:                    valueOr(changes.CaptureMinFreeBytes, current.CaptureMinFreeBytes),
			Now:                                    now,
		})
		if err != nil {
			return fmt.Errorf("failed to update the system settings: %w", err)
		}
		if updated, err = systemOf(&saved); err != nil {
			return err
		}

		return s.recorder.Record(ctx, tx, &audit.Event{
			Actor:      actor,
			Action:     "settings.updated",
			TargetType: auditTarget,
			TargetID:   "system",
			Summary: map[string]any{
				"recording":                    change(current.RecordingOverrides, updated.RecordingOverrides),
				"archiveRetentionDays":         change(current.ArchiveRetentionDays, updated.ArchiveRetentionDays),
				"notificationRetentionDays":    change(current.NotificationRetentionDays, updated.NotificationRetentionDays),
				"watchProgressRetentionDays":   change(current.WatchProgressRetentionDays, updated.WatchProgressRetentionDays),
				"networkActivityEnabled":       change(current.NetworkActivityEnabled, updated.NetworkActivityEnabled),
				"networkActivityRetentionDays": change(current.NetworkActivityRetentionDays, updated.NetworkActivityRetentionDays),
				"rule":                         change(current.Rule, updated.Rule),
				"mcpEnabled":                   change(current.MCPEnabled, updated.MCPEnabled),
				"dataBroadcastIpEnabled":       change(current.DataBroadcastIPEnabled, updated.DataBroadcastIPEnabled),
				"externalPlayerUrlsEnabled":    change(current.ExternalPlayerURLsEnabled, updated.ExternalPlayerURLsEnabled),
				"iptvFeedsEnabled":             change(current.IPTVFeedsEnabled, updated.IPTVFeedsEnabled),
				"recordingDownloadsEnabled":    change(current.RecordingDownloadsEnabled, updated.RecordingDownloadsEnabled),
				"tvtplayChaptersEnabled":       change(current.TvtplayChaptersEnabled, updated.TvtplayChaptersEnabled),
				"cmDetector":                   change(current.CMDetector, updated.CMDetector),
				"epgstationApiEnabled":         change(current.EPGStationAPIEnabled, updated.EPGStationAPIEnabled),
				"animeLinkingEnabled":          change(current.AnimeLinkingEnabled, updated.AnimeLinkingEnabled),
				"dramaLinkingEnabled":          change(current.DramaLinkingEnabled, updated.DramaLinkingEnabled),
				"commentSources":               change(current.CommentSources, updated.CommentSources),
				// マップは大きくなりうるので、監査ログには、変えた外字だけを残す。
				"drcsReplacements":                       drcsChanges(current.DRCSReplacements, updated.DRCSReplacements, changes.DRCSReplacements),
				"timeshiftWhileWatching":                 change(current.TimeshiftWhileWatching, updated.TimeshiftWhileWatching),
				"timeshiftWhileWatchingRetentionSeconds": change(current.TimeshiftWhileWatchingRetentionSeconds, updated.TimeshiftWhileWatchingRetentionSeconds),
				"historyMaxDrops":                        change(current.HistoryMaxDrops, updated.HistoryMaxDrops),
				"auditRetentionDays":                     change(current.AuditRetentionDays, updated.AuditRetentionDays),
				"auditClientInfoRetentionDays":           change(current.AuditClientInfoRetentionDays, updated.AuditClientInfoRetentionDays),
				"hibpEnabled":                            change(current.HIBPEnabled, updated.HIBPEnabled),
				"webPushSubject":                         change(current.WebPushSubject, updated.WebPushSubject),
				"thumbnailPreviewsEnabled":               change(current.ThumbnailPreviewsEnabled, updated.ThumbnailPreviewsEnabled),
				"sleepControlEnabled":                    change(current.SleepControlEnabled, updated.SleepControlEnabled),
				"captionThreads":                         change(current.CaptionThreads, updated.CaptionThreads),
				// 対応は多くなりうるので、監査ログには、変えたサービスだけを残す。
				"jikkyoChannels":        changedEntries(current.JikkyoChannels, updated.JikkyoChannels, changes.JikkyoChannels),
				"postProcessingWindows": change(current.PostProcessingWindows, updated.PostProcessingWindows),
				"captureMinFreeBytes":   change(current.CaptureMinFreeBytes, updated.CaptureMinFreeBytes),
			},
			// 送信元は、操作者 (actor) に持たせる。
			SourceIP:  netip.Addr{},
			UserAgent: "",
		})
	})
	if err != nil {
		return nil, err
	}

	return updated, nil
}

// change は、監査ログに残す、変える前と後の値。
func change(from, to any) map[string]any {
	return map[string]any{"from": from, "to": to}
}

// historyMaxDrops は、録画済みとみなすドロップの数の上限を確認し、DB に書く値にする。
func historyMaxDrops(drops int) (int32, error) {
	if drops < 0 || drops > maxHistoryMaxDrops {
		return 0, fmt.Errorf("%w: historyMaxDrops must be between 0 and %d", ErrInvalidSettings, maxHistoryMaxDrops)
	}

	return int32(drops), nil
}

// timeshiftRetentionSeconds は、視聴している間だけ録るタイムシフトの保持時間 (秒) を確認し、DB に書く値にする。
func timeshiftRetentionSeconds(seconds int) (int32, error) {
	if seconds < minTimeshiftRetentionSeconds || seconds > maxTimeshiftRetentionSeconds {
		return 0, fmt.Errorf("%w: timeshiftWhileWatchingRetentionSeconds must be between %d and %d", ErrInvalidSettings, minTimeshiftRetentionSeconds, maxTimeshiftRetentionSeconds)
	}

	return int32(seconds), nil
}

// retentionDays は、保持期間 name の日数が範囲にあるかを確認し、DB に保存する形にする。
func retentionDays(name string, days int) (int32, error) {
	if days < 0 || days > maxArchiveRetentionDays {
		return 0, fmt.Errorf("%w: %s must be between 0 and %d", ErrInvalidSettings, name, maxArchiveRetentionDays)
	}

	return int32(days), nil
}

// valueOr は、変える値 change があればそれを、なければ今の値 current を返す。
func valueOr[T any](change *T, current T) T {
	if change != nil {
		return *change
	}

	return current
}

// merge は、base に changes の nil でない項目を重ねる。CMDetector は、validateRecordingChanges で拒むので重ねない。
func merge(base, changes *domain.RecordingOverrides) *domain.RecordingOverrides {
	merged := *base
	if changes == nil {
		return &merged
	}
	if changes.PoolID != nil {
		merged.PoolID = changes.PoolID
	}
	if changes.FileNameTemplate != nil {
		merged.FileNameTemplate = changes.FileNameTemplate
	}
	if changes.StartMarginSeconds != nil {
		merged.StartMarginSeconds = changes.StartMarginSeconds
	}
	if changes.EndMarginSeconds != nil {
		merged.EndMarginSeconds = changes.EndMarginSeconds
	}
	if changes.Priority != nil {
		merged.Priority = changes.Priority
	}
	if changes.JoinSegments != nil {
		merged.JoinSegments = changes.JoinSegments
	}
	if changes.DetectCM != nil {
		merged.DetectCM = changes.DetectCM
	}
	if changes.GenerateCaptions != nil {
		merged.GenerateCaptions = changes.GenerateCaptions
	}
	if changes.TranscodePreset != nil {
		merged.TranscodePreset = changes.TranscodePreset
	}
	if changes.TranscodeFrameRate != nil {
		merged.TranscodeFrameRate = changes.TranscodeFrameRate
	}

	return &merged
}

// validateRuleChanges は、ルールの既定値の変える項目が正しいかを確認する。
func validateRuleChanges(changes *RuleChanges) error {
	if changes == nil {
		return nil
	}
	if changes.ClearDuplicateWindowDays && changes.DuplicateWindowDays != nil {
		return fmt.Errorf("%w: duplicateWindowDays and clearDuplicateWindowDays cannot be used together", ErrInvalidSettings)
	}
	if days := changes.DuplicateWindowDays; days != nil && (*days < 1 || *days > maxDuplicateWindowDays) {
		return fmt.Errorf("%w: duplicateWindowDays must be between 1 and %d", ErrInvalidSettings, maxDuplicateWindowDays)
	}

	return nil
}

// mergeRule は、保存しているルールの既定値の変えた項目に、changes を重ねる。
func mergeRule(base *ruleDefaultsJSON, changes *RuleChanges) *ruleDefaultsJSON {
	merged := *base
	if changes == nil {
		return &merged
	}
	if changes.AvoidDuplicates != nil {
		merged.AvoidDuplicates = changes.AvoidDuplicates
	}
	if changes.DuplicateWindowDays != nil {
		merged.DuplicateWindowDays = changes.DuplicateWindowDays
	}
	if changes.ClearDuplicateWindowDays {
		merged.DuplicateWindowDays = nil
	}
	if changes.FollowEventRelay != nil {
		merged.FollowEventRelay = changes.FollowEventRelay
	}
	if changes.BundleSameEpisodes != nil {
		merged.BundleSameEpisodes = changes.BundleSameEpisodes
	}

	return &merged
}

// decodeRuleDefaults は、DB に保存したルールの既定値を読む。
func decodeRuleDefaults(raw []byte) (*ruleDefaultsJSON, error) {
	var stored ruleDefaultsJSON
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, fmt.Errorf("failed to decode the rule defaults: %w", err)
	}

	return &stored, nil
}

// resolveRule は、ルールの既定値の既定値に、保存した項目を重ねる。
func resolveRule(stored *ruleDefaultsJSON) *RuleDefaults {
	resolved := defaultRuleDefaults()
	if stored.AvoidDuplicates != nil {
		resolved.AvoidDuplicates = *stored.AvoidDuplicates
	}
	resolved.DuplicateWindowDays = stored.DuplicateWindowDays
	if stored.FollowEventRelay != nil {
		resolved.FollowEventRelay = *stored.FollowEventRelay
	}
	if stored.BundleSameEpisodes != nil {
		resolved.BundleSameEpisodes = *stored.BundleSameEpisodes
	}

	return resolved
}

// Defaults は、一度も変えていないときの全体の設定を返す。値は設計書 付録 A と DB の既定値に合わせる。
func Defaults() *System {
	return &System{
		Recording:                  domain.DefaultRecordingSettings(),
		RecordingOverrides:         new(domain.RecordingOverrides),
		ArchiveRetentionDays:       DefaultArchiveRetentionDays,
		NotificationRetentionDays:  DefaultNotificationRetentionDays,
		WatchProgressRetentionDays: DefaultWatchProgressRetentionDays,
		NetworkActivityEnabled:     false, NetworkActivityEnabledAt: nil, NetworkActivityRetentionDays: DefaultNetworkActivityRetentionDays,
		Rule:                      defaultRuleDefaults(),
		MCPEnabled:                false,
		DataBroadcastIPEnabled:    false,
		ExternalPlayerURLsEnabled: false,
		IPTVFeedsEnabled:          false,
		RecordingDownloadsEnabled: false,
		TvtplayChaptersEnabled:    false,
		CMDetector:                CMDetectorFFmpeg,
		EPGStationAPIEnabled:      false,
		AnimeLinkingEnabled:       false,
		DramaLinkingEnabled:       false,
		CommentSources:            []string{},
		DRCSReplacements:          map[string]string{},
		TimeshiftWhileWatching:    false, TimeshiftWhileWatchingRetentionSeconds: DefaultTimeshiftWhileWatchingRetentionSeconds,
		HistoryMaxDrops:    DefaultHistoryMaxDrops,
		AuditRetentionDays: DefaultAuditRetentionDays, AuditClientInfoRetentionDays: DefaultAuditClientInfoRetentionDays,
		HIBPEnabled:              false,
		WebPushSubject:           "",
		ThumbnailPreviewsEnabled: true,
		SleepControlEnabled:      true,
		CaptionThreads:           0,
		JikkyoChannels:           map[string]string{},
		PostProcessingWindows:    map[jobwindow.Kind]jobwindow.Window{},
		CaptureMinFreeBytes:      DefaultCaptureMinFreeBytes,
		UpdatedAt:                nil,
	}
}

func systemOf(row *sqlc.SystemSetting) (*System, error) {
	overrides, err := domain.DecodeOverrides(row.RecordingDefaults)
	if err != nil {
		return nil, err
	}
	rule, err := decodeRuleDefaults(row.RuleDefaults)
	if err != nil {
		return nil, err
	}

	replacements := map[string]string{}
	if err := json.Unmarshal(row.DrcsReplacements, &replacements); err != nil {
		return nil, fmt.Errorf("failed to decode the DRCS replacements: %w", err)
	}
	jikkyoChannels := map[string]string{}
	if err := json.Unmarshal(row.JikkyoChannels, &jikkyoChannels); err != nil {
		return nil, fmt.Errorf("failed to decode the jikkyo channels: %w", err)
	}
	windows, err := DecodePostProcessingWindows(row.PostProcessingWindows)
	if err != nil {
		return nil, err
	}

	return &System{
		DRCSReplacements:           replacements,
		Recording:                  domain.DefaultRecordingSettings().Resolve(overrides),
		RecordingOverrides:         overrides,
		ArchiveRetentionDays:       int(row.ArchiveRetentionDays),
		NotificationRetentionDays:  int(row.NotificationRetentionDays),
		WatchProgressRetentionDays: int(row.WatchProgressRetentionDays),
		NetworkActivityEnabled:     row.NetworkActivityEnabled, NetworkActivityEnabledAt: row.NetworkActivityEnabledAt, NetworkActivityRetentionDays: int(row.NetworkActivityRetentionDays),
		Rule:                      resolveRule(rule),
		MCPEnabled:                row.MCPEnabled,
		DataBroadcastIPEnabled:    row.DataBroadcastIPEnabled,
		ExternalPlayerURLsEnabled: row.ExternalPlayerURLsEnabled,
		IPTVFeedsEnabled:          row.IPTVFeedsEnabled,
		RecordingDownloadsEnabled: row.RecordingDownloadsEnabled,
		TvtplayChaptersEnabled:    row.TvtplayChaptersEnabled,
		CMDetector:                row.CMDetector,
		EPGStationAPIEnabled:      row.EPGStationAPIEnabled,
		AnimeLinkingEnabled:       row.AnimeLinkingEnabled,
		DramaLinkingEnabled:       row.DramaLinkingEnabled,
		CommentSources:            row.CommentSources,
		TimeshiftWhileWatching:    row.TimeshiftWhileWatching, TimeshiftWhileWatchingRetentionSeconds: int(row.TimeshiftWhileWatchingRetentionSeconds),
		HistoryMaxDrops:    int(row.HistoryMaxDrops),
		AuditRetentionDays: int(row.AuditRetentionDays), AuditClientInfoRetentionDays: int(row.AuditClientInfoRetentionDays),
		HIBPEnabled:              row.HibpEnabled,
		WebPushSubject:           row.WebPushSubject,
		ThumbnailPreviewsEnabled: row.ThumbnailPreviewsEnabled,
		SleepControlEnabled:      row.SleepControlEnabled,
		CaptionThreads:           int(row.CaptionThreads),
		JikkyoChannels:           jikkyoChannels,
		PostProcessingWindows:    windows,
		CaptureMinFreeBytes:      row.CaptureMinFreeBytes,
		UpdatedAt:                &row.UpdatedAt,
	}, nil
}

const (
	// maxDRCSReplacements は、外字の置き換えのマップに書ける数の上限 (#825)。
	maxDRCSReplacements = 2000
	// maxDRCSReplacementLength は、外字を置き換える文字の長さ (文字数) の上限。aribb24.js は、置き換えた文字を外字の 1 文字の枠に縮めて描くので、長いと読めない。
	maxDRCSReplacementLength = 4
)

// encodeDRCSReplacements は、外字の置き換えのマップに changes を当てたあとの、保存する JSON を返す。
// changes は、MD5 から、置き換える文字 (nil ならマップから消す) へのマップ。書いていない外字は変えない。
// マップを丸ごと送らせないのは、別の画面や管理者が同時に登録したものを、古いマップで上書きして消さないためである。
func encodeDRCSReplacements(current map[string]string, changes map[string]*string) ([]byte, error) {
	replacements := maps.Clone(current)
	if replacements == nil {
		replacements = map[string]string{}
	}
	for md5, text := range changes {
		key := strings.ToLower(md5)
		if len(key) != 32 || strings.Trim(key, "0123456789abcdef") != "" {
			return nil, fmt.Errorf("%w: %q is not an MD5 hash", ErrInvalidSettings, md5)
		}
		if text == nil {
			delete(replacements, key)

			continue
		}
		if n := utf8.RuneCountInString(*text); n == 0 || n > maxDRCSReplacementLength {
			return nil, fmt.Errorf("%w: the replacement of %s must be 1 to %d characters", ErrInvalidSettings, key, maxDRCSReplacementLength)
		}
		replacements[key] = *text
	}
	if len(replacements) > maxDRCSReplacements {
		return nil, fmt.Errorf("%w: drcsReplacements must have at most %d entries", ErrInvalidSettings, maxDRCSReplacements)
	}
	encoded, err := json.Marshal(replacements)
	if err != nil {
		return nil, fmt.Errorf("failed to encode the DRCS replacements: %w", err)
	}

	return encoded, nil
}

// maxJikkyoChannels は、実況のチャンネルの対応に書ける数の上限 (#1869)。サービスの数より十分に多くする。
const maxJikkyoChannels = 1000

// encodeJikkyoChannels は、実況のチャンネルの対応に changes を当てたあとの、保存する JSON を返す (#1869)。
// changes は、「ネットワーク ID:サービス ID」から、チャンネルの ID (nil なら対応から消す) へのマップ。書いていないサービスは変えない。
// 対応を丸ごと送らせないのは、別の管理者が同時に変えたものを、古い対応で上書きして消さないためである。
func encodeJikkyoChannels(current map[string]string, changes map[string]*string) ([]byte, error) {
	channels := maps.Clone(current)
	if channels == nil {
		channels = map[string]string{}
	}
	for key, id := range changes {
		networkID, serviceID, ok := jikkyo.ParseServiceKey(key)
		if !ok || networkID < 0 || networkID > 0xFFFF || serviceID < 0 || serviceID > 0xFFFF {
			return nil, fmt.Errorf("%w: %q is not a pair of a network ID and a service ID", ErrInvalidSettings, key)
		}
		// 同じサービスを別の書き方 (0x などの書き方) で 2 つ持たないよう、10 進にそろえる。
		normalized := fmt.Sprintf("%d:%d", networkID, serviceID)
		if id == nil {
			delete(channels, normalized)

			continue
		}
		if !jikkyo.IsChannelID(*id) {
			return nil, fmt.Errorf("%w: the jikkyo channel of %s must be like jk1", ErrInvalidSettings, normalized)
		}
		channels[normalized] = *id
	}
	if len(channels) > maxJikkyoChannels {
		return nil, fmt.Errorf("%w: jikkyoChannels must have at most %d entries", ErrInvalidSettings, maxJikkyoChannels)
	}
	encoded, err := json.Marshal(channels)
	if err != nil {
		return nil, fmt.Errorf("failed to encode the jikkyo channels: %w", err)
	}

	return encoded, nil
}

// changedEntries は、監査ログに残す、変えた実況のチャンネルの対応の、変える前と後の値。消した対応は、後を空にする。
func changedEntries(current, updated map[string]string, changes map[string]*string) map[string]any {
	result := make(map[string]any, len(changes))
	for key := range changes {
		if networkID, serviceID, ok := jikkyo.ParseServiceKey(key); ok {
			key = fmt.Sprintf("%d:%d", networkID, serviceID)
		}
		result[key] = change(current[key], updated[key])
	}

	return result
}

// drcsChanges は、監査ログに残す、変えた外字の、変える前と後の文字。消した外字は、後を空にする。
func drcsChanges(current, updated map[string]string, changes map[string]*string) map[string]any {
	result := make(map[string]any, len(changes))
	for md5 := range changes {
		key := strings.ToLower(md5)
		result[key] = change(current[key], updated[key])
	}

	return result
}

// DecodePostProcessingWindows は、保存した後処理の時間帯の JSON を読む (#2613)。知らない種類は読み飛ばす。
func DecodePostProcessingWindows(encoded []byte) (map[jobwindow.Kind]jobwindow.Window, error) {
	raw := map[string]jobwindow.Window{}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		return nil, fmt.Errorf("failed to decode the post-processing windows: %w", err)
	}
	windows := make(map[jobwindow.Kind]jobwindow.Window, len(raw))
	for kind, window := range raw {
		if jobwindow.IsKind(kind) {
			windows[jobwindow.Kind(kind)] = window
		}
	}

	return windows, nil
}

// encodePostProcessingWindows は、後処理の時間帯に changes を当てたあとの、保存する JSON を返す (#2613)。
func encodePostProcessingWindows(current map[jobwindow.Kind]jobwindow.Window, changes map[jobwindow.Kind]*jobwindow.Window) ([]byte, error) {
	windows := maps.Clone(current)
	if windows == nil {
		windows = map[jobwindow.Kind]jobwindow.Window{}
	}
	for kind, window := range changes {
		if !jobwindow.IsKind(string(kind)) {
			return nil, fmt.Errorf("%w: unknown post-processing kind %q", ErrInvalidSettings, kind)
		}
		if window == nil {
			delete(windows, kind)

			continue
		}
		if err := window.Validate(); err != nil {
			return nil, fmt.Errorf("%w: the window of %s: %w", ErrInvalidSettings, kind, err)
		}
		windows[kind] = *window
	}
	encoded, err := json.Marshal(windows)
	if err != nil {
		return nil, fmt.Errorf("failed to encode the post-processing windows: %w", err)
	}

	return encoded, nil
}

// encodeEntries は、種類やサービスごとに持つ設定 (実況のチャンネルの対応と、後処理の時間帯) に changes を当て、保存する JSON を返す。
// 返すのは、実況のチャンネルの対応、後処理の時間帯の順。
func encodeEntries(current *System, changes *Changes) ([]byte, []byte, error) {
	jikkyoChannels, err := encodeJikkyoChannels(current.JikkyoChannels, changes.JikkyoChannels)
	if err != nil {
		return nil, nil, err
	}
	postProcessingWindows, err := encodePostProcessingWindows(current.PostProcessingWindows, changes.PostProcessingWindows)
	if err != nil {
		return nil, nil, err
	}

	return jikkyoChannels, postProcessingWindows, nil
}
