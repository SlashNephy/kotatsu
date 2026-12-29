package domain

import "log/slog"

// Invariant は、守る条件の名前 (設計書 0.7)。テストの名前と、違反や拒否を見つけたときのログで、同じ名前を使う。
type Invariant string

const (
	// InvariantOneChannelPerTuner は「1チューナー1チャンネル」。
	InvariantOneChannelPerTuner Invariant = "one-channel-per-tuner"
	// InvariantRecordingFirst は「録画中の予約の優先」。
	InvariantRecordingFirst Invariant = "recording-first"
	// InvariantOrderIndependent は「並び順によらない割り当て」。
	InvariantOrderIndependent Invariant = "order-independent"
	// InvariantSingleHolder は「担当は1つ」。
	InvariantSingleHolder Invariant = "single-holder"
	// InvariantStaleGenerationRejected は「古い世代の拒否」。
	InvariantStaleGenerationRejected Invariant = "stale-generation-rejected"
	// InvariantNoFutileDeletion は「空きの増えない削除の停止」。
	InvariantNoFutileDeletion Invariant = "no-futile-deletion"
	// InvariantOwnFilesOnly は「自分のファイルだけの削除」。
	InvariantOwnFilesOnly Invariant = "own-files-only"
	// InvariantRelayAfterRecordedEnd は「録画の終わりからのリレー待ち」。
	InvariantRelayAfterRecordedEnd Invariant = "relay-after-recorded-end"
	// InvariantUnavailablePoolKept は「確認できないプールの記録の保持」。
	InvariantUnavailablePoolKept Invariant = "unavailable-pool-kept"
	// InvariantRemainingVideoKept は「動画が残る録画の保持」。
	InvariantRemainingVideoKept Invariant = "remaining-video-kept"
)

// Attr は、ログに条件の名前を付ける属性を返す。
func (i Invariant) Attr() slog.Attr {
	return slog.String("invariant", string(i))
}
