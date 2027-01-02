package domain

import (
	"errors"
	"slices"
	"strings"
	"time"
	"uuid"
)

//go:generate go tool go-enum --values --nocomments --sql

// NotificationKind は、通知するイベントの種類 (設計書 6.2)。値を並べた順が、画面に並べる順になる。
//
// ENUM(
// recording_started
// recording_completed
// recording_stopped // 録画中にユーザーが中止したこと。やめた本人が知っているので、ユーザーには届けず、Webhook でだけ送る。
// recording_failed
// reservation_conflict
// storage_low
// tuner_server_unreachable
// watch_reminder // 視聴予約した番組の放送が近いことを通知する (設計書 4.8)。予約したユーザーだけに届け、Webhook では送らない。
// caption_keyword_found // 字幕キーワードに一致した字幕が放送に出たことを通知する (設計書 6.6、#3277)。登録したユーザーだけに届け、Webhook では送らない。
// anime_recorded // 見たアニメを Annict や AniList に記録したことを通知する (#927)。見たユーザーだけに届け、Webhook では送らない。
// anime_record_failed // 見たアニメを記録できなかったことを通知する (#927)。見たユーザーだけに届け、Webhook では送らない。
// drama_recorded // 見たドラマを Simkl に記録したことを通知する (#1649)。見たユーザーだけに届け、Webhook では送らない。
// drama_record_failed // 見たドラマを記録できなかったことを通知する (#1649)。見たユーザーだけに届け、Webhook では送らない。
// scrambled_recordings // スクランブルされたまま録れた録画が続いたことを通知する (#1517)。B-CAS カードを確認できるのは管理者なので、管理者にだけ届ける。管理者が設定する Webhook でも送る。
// lineup_changed // 放送の衛星の局のラインナップが、チューナーサーバーのチャンネルと食い違ったことを通知する (#1519)。チューナーサーバーをスキャンし直せるのは管理者なので、管理者にだけ届ける。管理者が設定する Webhook でも送る。
// )
type NotificationKind string

// WebhookNotificationKinds は、Webhook で送れるイベントの種類を、画面に並べる順に返す。
// 視聴予約、字幕キーワード、アニメとドラマの記録の通知は個人に届けるものなので、管理者が設定する全体向けの Webhook では送らない。
func WebhookNotificationKinds() []NotificationKind {
	return slices.DeleteFunc(NotificationKindValues(), func(kind NotificationKind) bool {
		return kind == NotificationKindWatchReminder || kind == NotificationKindCaptionKeywordFound || kind == NotificationKindAnimeRecorded || kind == NotificationKindAnimeRecordFailed ||
			kind == NotificationKindDramaRecorded || kind == NotificationKindDramaRecordFailed
	})
}

// UserNotificationKinds は、ユーザーに届けるイベントの種類を、画面に並べる順に返す。
func UserNotificationKinds() []NotificationKind {
	return slices.DeleteFunc(NotificationKindValues(), func(kind NotificationKind) bool {
		return kind == NotificationKindRecordingStopped
	})
}

// NotificationExternalURL は、イベントが示す外部のページ (記録した Annict のページなど) の URL を返す。
// payload に externalUrl がないか、https の URL でなければ空文字列を返す。
func NotificationExternalURL(payload map[string]any) string {
	url, _ := payload["externalUrl"].(string)
	if !strings.HasPrefix(url, "https://") {
		return ""
	}

	return url
}

// NotificationURL は、イベントを押したときに開く画面のパスを返す。payload に url がなければ空文字列を返す。
func NotificationURL(payload map[string]any) string {
	url, _ := payload["url"].(string)

	return url
}

// Notification は、ユーザーに届いた画面内の通知。
type Notification struct {
	ID         uuid.UUID
	Kind       NotificationKind
	OccurredAt time.Time
	Payload    map[string]any
	CreatedAt  time.Time
	// ReadAt は、既読にした日時。未読なら nil。
	ReadAt *time.Time
}

// NotificationPosition は、通知の一覧での位置。通知を作った日時と ID で並べる。
type NotificationPosition struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

// ErrInvalidNotificationLimit は、一覧の件数の上限が 1 未満であることを表す。
var ErrInvalidNotificationLimit = errors.New("the limit must be positive")

// NotificationPreference は、イベントの種類ごとの通知設定。
type NotificationPreference struct {
	Kind    NotificationKind
	InApp   bool
	WebPush bool
	// RuleReservations は、ルール予約の通知も受け取るかどうか。録画の通知と競合の通知でだけ使う。
	RuleReservations bool
}
