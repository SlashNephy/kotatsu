//go:build wireinject

package cli

import (
	"log/slog"

	"github.com/goforj/wire"

	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/usecase/alternative"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/web/streamapi"
)

// このファイルは、wire が読む組み立ての宣言 (#1607)。ビルドには入らず、wire が wire_gen.go に内容を生成する。
// 宣言を変えたら、mise run //backend:generate で生成し直す。

// newSealedStores は、アプリの秘密キーで暗号化した秘密情報を扱う部品を作る。
func newSealedStores(deps *Deps, logger *slog.Logger) (*sealedStores, error) {
	panic(wire.Build(
		clockOf,
		appSecretOf,
		audit.NewRecorder,
		wire.Bind(new(audit.Recorder), new(*audit.DBRecorder)),
		newWebhookStore,
		newWebPush,
		jobInserterOf,
		newLinkedAnimeRecords,
		newDramaTokens,
		newLinkedDramaRecords,
		wire.Struct(new(sealedStores), "*"),
	))
}

// newKyusuParts は、kyusu のライブ視聴と録画の仮想 HLS のセッションと、tenban からのリクエストを確認するトークンを作る。
// トークンと、構成によってないことがあるストリームを開く先とトランスコーダーは、newKyusu が先に決めて渡す。
func newKyusuParts(
	deps *Deps, logger *slog.Logger, token *kyusu.Token, opener kyusu.ServiceOpener, transcoder *kyusu.Transcoder,
) (*kyusuParts, error) {
	panic(wire.Build(
		kyusuLoggerOf,
		newKyusuLive,
		newKyusuVOD,
		wire.Struct(new(kyusuParts), "*"),
	))
}

// newAccountParts は、ユーザーのアカウントとログインを扱う部品を作る。アプリの秘密キーがあるかは、newAPI が先に確認する。
func newAccountParts(deps *Deps, logger *slog.Logger) (*accountParts, error) {
	panic(wire.Build(
		clockOf,
		appSecretOf,
		poolOf,
		audit.NewRecorder,
		wire.Bind(new(audit.Recorder), new(*audit.DBRecorder)),
		newSessions,
		newSecondFactors,
		newPasskeys,
		newAccountPasswordPolicy,
		auth.NewUserAdmin,
		auth.NewPasswords,
		auth.NewAPITokens,
		wire.Struct(new(accountParts), "*"),
	))
}

// newAccessParts は、セッションの Cookie 以外で認可するのに使う部品を作る。アプリの秘密キーがあるかは、newAPI が先に確認する。
func newAccessParts(deps *Deps, logger *slog.Logger) (*accessParts, error) {
	panic(wire.Build(
		clockOf,
		appSecretOf,
		poolOf,
		networkOf,
		audit.NewRecorder,
		wire.Bind(new(audit.Recorder), new(*audit.DBRecorder)),
		newURLUsers,
		newStreamSigner,
		newCalendarFeeds,
		newIPTVFeeds,
		publicNetworkOf,
		newAuthorizationServer,
		wire.Struct(new(accessParts), "*"),
	))
}

// newJikkyoParts は、実況のコメントを扱う部品を作る。
func newJikkyoParts(deps *Deps, logger *slog.Logger) (*jikkyoParts, error) {
	panic(wire.Build(
		clockOf,
		networkOf,
		newJikkyoTable,
		newJikkyoClient,
		wire.Struct(new(jikkyoParts), "*"),
	))
}

// newStreamParts は、変換せずに流している配信を数える部品と、止める前につなぎ直すのを待つ部品を作る。
func newStreamParts(deps *Deps) *streamParts {
	panic(wire.Build(
		newStreamCounter,
		streamapi.NewDrainer,
		wire.Struct(new(streamParts), "*"),
	))
}

// newNotificationParts は、nekonote で通知を配信する部品を作る。inserter は、配信するときにジョブを入れる River のクライアント。
func newNotificationParts(deps *Deps, logger *slog.Logger, inserter *jobs.Client) (*notificationParts, error) {
	panic(wire.Build(
		clockOf,
		appSecretOf,
		poolOf,
		audit.NewRecorder,
		wire.Bind(new(audit.Recorder), new(*audit.DBRecorder)),
		locationOf,
		newWebhookStore,
		newWebPush,
		newEnricherOptions,
		alternative.NewEnricher,
		alternative.NewRebroadcastNotifier,
		alternative.NewRebroadcastWorker,
		newDispatcher,
		notification.NewDispatchWorker,
		newWebhookDeliverWorker,
		newWebPushDeliverWorker,
		newWatchNotifyWorker,
		wire.Struct(new(notificationParts), "*"),
	))
}

// newAnimeJobParts は、nekonote で、アニメの番組と作品を結びつけ、見たアニメを記録するジョブの部品を作る。
// inserter は、取り込んだ後の照合や、連携した後の見たいリストの取り込みのジョブを入れる River のクライアント。
func newAnimeJobParts(deps *Deps, logger *slog.Logger, inserter *jobs.Client) (*animeJobParts, error) {
	panic(wire.Build(
		clockOf,
		poolOf,
		animeLoggerOf,
		newSyobocalClient,
		newRecordingAnimeRecords,
		newRecordingDramaRecords,
		newAnimeImporter,
		newAnimeMatcher,
		newNicologMatcher,
		wire.Struct(new(animeJobParts), "*"),
	))
}

// newPruneJobParts は、保持期間を過ぎたものを消すジョブの Worker を作る。
func newPruneJobParts(deps *Deps) *pruneJobParts {
	panic(wire.Build(
		clockOf,
		poolOf,
		newAuditPruneWorker,
		newNotificationPruneWorker,
		newWatchProgressPruneWorker,
		newNetworkActivityPruneWorker,
		newSessionPruneWorker,
		newOAuthPruneWorker,
		wire.Struct(new(pruneJobParts), "*"),
	))
}

// newMediaJobParts は、録画の後処理のジョブの Worker を作る。inserter は、後のジョブを入れる River のクライアント。
func newMediaJobParts(deps *Deps, logger *slog.Logger, inserter *jobs.Client) *mediaJobParts {
	panic(wire.Build(
		clockOf,
		poolOf,
		mediaStoreOf,
		newLowerer,
		newThumbnailWorker,
		newLiveThumbnailWorker,
		newAnalyzeWorker,
		newJoinWorker,
		newFinalizeWorker,
		newSettleWorker,
		newSettleSweepWorker,
		newCMDetectWorker,
		newCaptionsWorker,
		newARIBCaptionsWorker,
		newCaptionModelWorker,
		newTranscodeWorker,
		newTvtplayWorker,
		newChaptersWorker,
		wire.Struct(new(mediaJobParts), "*"),
	))
}

// newStorageJobParts は、保存先プールの容量と、タイムシフトのバッファを扱うジョブの Worker を作る。
func newStorageJobParts(deps *Deps, logger *slog.Logger) (*storageJobParts, error) {
	panic(wire.Build(
		clockOf,
		poolOf,
		mediaStoreOf,
		locationOf,
		newCapacityCheckWorker,
		newTimeshiftPruneWorker,
		newPromoteWorker,
		newReapPromotionsWorker,
		wire.Struct(new(storageJobParts), "*"),
	))
}

// newMediaHandlers は、画像とファイル (/internal/media/*) のハンドラーのうち、Deps と互いだけで組めるものを作る。
// urlGate は、録画のダウンロードを有効にしているかを確認する部品で、newAPI が作って渡す。
func newMediaHandlers(deps *Deps, logger *slog.Logger, urlGate *settings.URLGate) *mediaHandlers {
	panic(wire.Build(
		clockOf,
		poolOf,
		mediaStoreOf,
		captureLoggerOf,
		newAvatarHandler,
		newAnimeImageHandler,
		newThumbnailImageHandler,
		newTvtplayChapterHandler,
		newDataBroadcastRelay,
		newCaptures,
		newCaptureUploadHandler,
		newCaptureImageHandler,
		wire.Struct(new(mediaHandlers), "*"),
	))
}
