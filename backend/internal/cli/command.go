package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/labstack/echo/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/spf13/cobra"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"golang.org/x/sync/errgroup"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/animedata"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/jikkyoclient"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/infra/nicolog"
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/infra/power"
	"github.com/SlashNephy/kotatsu/internal/infra/registry"
	"github.com/SlashNephy/kotatsu/internal/infra/telemetry"
	"github.com/SlashNephy/kotatsu/internal/infra/update"
	"github.com/SlashNephy/kotatsu/internal/infra/workids"
	"github.com/SlashNephy/kotatsu/internal/lib/buildinfo"
	"github.com/SlashNephy/kotatsu/internal/lib/clientinfo"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/lib/logring"
	"github.com/SlashNephy/kotatsu/internal/lib/netactivity"
	"github.com/SlashNephy/kotatsu/internal/lib/publicnet"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
	"github.com/SlashNephy/kotatsu/internal/usecase/animerecord"
	"github.com/SlashNephy/kotatsu/internal/usecase/aribcaption"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/backup"
	"github.com/SlashNephy/kotatsu/internal/usecase/capacity"
	"github.com/SlashNephy/kotatsu/internal/usecase/captionkeyword"
	"github.com/SlashNephy/kotatsu/internal/usecase/drama"
	"github.com/SlashNephy/kotatsu/internal/usecase/dramarecord"
	"github.com/SlashNephy/kotatsu/internal/usecase/filelib"
	"github.com/SlashNephy/kotatsu/internal/usecase/google"
	"github.com/SlashNephy/kotatsu/internal/usecase/jikkyo"
	"github.com/SlashNephy/kotatsu/internal/usecase/keyrebuild"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
	"github.com/SlashNephy/kotatsu/internal/usecase/library"
	"github.com/SlashNephy/kotatsu/internal/usecase/logreport"
	"github.com/SlashNephy/kotatsu/internal/usecase/metrics"
	"github.com/SlashNephy/kotatsu/internal/usecase/nabe"
	"github.com/SlashNephy/kotatsu/internal/usecase/networkactivity"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
	"github.com/SlashNephy/kotatsu/internal/usecase/oauth"
	"github.com/SlashNephy/kotatsu/internal/usecase/persistedquery"
	"github.com/SlashNephy/kotatsu/internal/usecase/player"
	"github.com/SlashNephy/kotatsu/internal/usecase/postprocess"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
	"github.com/SlashNephy/kotatsu/internal/usecase/scramble"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
	"github.com/SlashNephy/kotatsu/internal/usecase/servicelogo"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
	"github.com/SlashNephy/kotatsu/internal/usecase/thumbnail"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
	"github.com/SlashNephy/kotatsu/internal/usecase/tvtplay"
	"github.com/SlashNephy/kotatsu/internal/usecase/watch"
	"github.com/SlashNephy/kotatsu/internal/web/animerecordapi"
	"github.com/SlashNephy/kotatsu/internal/web/calendarapi"
	"github.com/SlashNephy/kotatsu/internal/web/databroadcastapi"
	"github.com/SlashNephy/kotatsu/internal/web/dramarecordapi"
	"github.com/SlashNephy/kotatsu/internal/web/epgstationapi"
	"github.com/SlashNephy/kotatsu/internal/web/googleapi"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
	"github.com/SlashNephy/kotatsu/internal/web/graph/persisted"
	"github.com/SlashNephy/kotatsu/internal/web/httpserver"
	"github.com/SlashNephy/kotatsu/internal/web/iptvapi"
	"github.com/SlashNephy/kotatsu/internal/web/jikkyoapi"
	"github.com/SlashNephy/kotatsu/internal/web/kyusuapi"
	"github.com/SlashNephy/kotatsu/internal/web/mcpserver"
	"github.com/SlashNephy/kotatsu/internal/web/metricsapi"
	"github.com/SlashNephy/kotatsu/internal/web/spa"
	"github.com/SlashNephy/kotatsu/internal/web/streamapi"
	"github.com/SlashNephy/kotatsu/internal/web/webui"
)

const (
	// displayNameAnnotation は、--help のコマンド一覧に Name の代わりに出す名前を持つ Annotation のキー。
	displayNameAnnotation = "kotatsu.displayName"
	// configPathEnv は、--config を省略したときに設定ファイルのパスを取得する環境変数。
	configPathEnv = "KOTATSU_CONFIG"
)

// Options は NewCommand に渡す依存。テストでは DB の操作を差し替える。
type Options struct {
	Logger    *slog.Logger
	Roles     []*Role
	LookupEnv config.LookupEnv
	Clock     clock.Clock

	OpenDatabase func(ctx context.Context, cfg *config.Database) (*pgxpool.Pool, error)
	// CheckSchema は、ロールを起動する前に、DB のスキーマでこのバイナリが動けるかを確認する。
	CheckSchema func(ctx context.Context, pool *pgxpool.Pool) error
	// Migrate は kotatsu migrate の本体。
	Migrate func(ctx context.Context, logger *slog.Logger, clk clock.Clock, pool *pgxpool.Pool) error
	// RunRegistry は、ctx が終わるまで roles のインスタンスを登録簿に載せておく。
	// listenAddr は API の HTTP サーバーが実際に待ち受けているアドレス。
	RunRegistry func(ctx context.Context, logger *slog.Logger, deps *Deps, roles []string, listenAddr string) error
	// JobWorkers は、nekonote で実行するジョブの Worker と定期ジョブを返す。
	JobWorkers func(deps *Deps, logger *slog.Logger) (*river.Workers, []*river.PeriodicJob, error)
	// WatchChanges は、tenban が subscription に通知する変更の通知を見張るものを作る。
	WatchChanges func(ctx context.Context, logger *slog.Logger, deps *Deps) (ChangeFeed, error)
	// RegisterPersistedQueries は、画面のクエリの対応表を DB に登録し、登録した時刻を返す (#2830、設計書 9.1)。
	RegisterPersistedQueries func(ctx context.Context, deps *Deps, queries map[string]string) (time.Time, error)
	// LogSetupToken は、all の起動時に、管理者がいなければセットアップトークンを発行してログに出す (設計書 9.2)。
	LogSetupToken func(ctx context.Context, logger *slog.Logger, clk clock.Clock, pool *pgxpool.Pool) error
	// SleepSystem は、all の構成で、OS にスリープの抑止と起こす予約を伝える口を作る (#1522、設計書 11.7)。
	// この OS でスリープを扱わなければ、power.ErrUnsupported を返す。
	SleepSystem func(opts *power.Options) (SleepSystem, error)
	// Logs は、管理の画面で読む、このプロセスのログのバッファ (#1521)。nil なら、空のバッファにする。
	Logs *logring.Buffer
	// PasswordStrengthTimeout は、パスワードの強度の判定の時間の上限。0 なら既定値にする。
	// テストは、-race で遅くなるので長くする。
	PasswordStrengthTimeout time.Duration
}

// DefaultOptions は、本番で使う依存を返す。
func DefaultOptions(logger *slog.Logger) *Options {
	return &Options{
		Logger:       logger,
		Roles:        DefaultRoles(),
		LookupEnv:    os.LookupEnv,
		Clock:        new(clock.Real),
		OpenDatabase: database.Open,
		CheckSchema:  checkSchema,
		Migrate:      migrate,
		RunRegistry:  runRegistry,
		JobWorkers:   jobWorkers,
		WatchChanges: watchChanges,
		SleepSystem:  newSleepSystem,

		RegisterPersistedQueries: registerPersistedQueries,

		LogSetupToken: logSetupToken,
		// main で、ログをコピーするよう包んだ logger を渡す (#1521)。
		Logs:                    logring.BufferOf(logger.Handler()),
		PasswordStrengthTimeout: 0,
	}
}

// jobWorkers は、nekonote で実行するジョブの Worker と定期ジョブを返す。ジョブを足したら、ここに登録する。
func jobWorkers(deps *Deps, logger *slog.Logger) (*river.Workers, []*river.PeriodicJob, error) {
	workers := river.NewWorkers()
	// 保持期間を過ぎたものを消す (#551、#963、#1366、#1369)。期間は、設定と、画面から変えられる値で決める。組み方は prunejobs.go に置く。
	prune := newPruneJobParts(deps)
	river.AddWorker(workers, prune.audit)
	river.AddWorker(workers, prune.sessions)
	river.AddWorker(workers, prune.oauth)
	river.AddWorker(workers, prune.notifications)
	river.AddWorker(workers, prune.watchProgress)
	river.AddWorker(workers, prune.networkActivity)

	// Webhook の配信のジョブは、イベントを配信するトランザクションの中で投入する。
	// 投入に使う River のクライアントは、ここで作る Worker を必要とするので、投入だけを行うクライアントを別に作る。
	inserter, err := jobs.NewClient(deps.DB, logger, &jobs.Options{PollOnly: deps.Config.Database.Pooler, Workers: nil, PeriodicJobs: nil, Middleware: nil})
	if err != nil {
		return nil, nil, err
	}
	// 通知を配信し、Webhook と Web Push で送る。視聴予約は、放送の少し前に通知する (設計書 4.8)。組み方は notifications.go に置く。
	notifications, err := newNotificationParts(deps, inserter)
	if err != nil {
		return nil, nil, err
	}
	river.AddWorker(workers, notifications.dispatch)
	river.AddWorker(workers, notifications.webhookDelivery)
	river.AddWorker(workers, notifications.webPushDelivery)
	river.AddWorker(workers, notifications.watchNotify)
	// 保存先プールの容量と、タイムシフトのバッファ (設計書 5.7、6.1)。組み方は storagejobs.go に置く。
	storage, err := newStorageJobParts(deps, logger)
	if err != nil {
		return nil, nil, err
	}
	river.AddWorker(workers, storage.capacity)
	river.AddWorker(workers, storage.timeshiftPrune)
	river.AddWorker(workers, storage.promote)
	river.AddWorker(workers, storage.reapPromotions)
	// 録画の後処理 (代表画像、解析、セグメントのつなぎ、CM の区間の見分け、字幕の自動生成、ARIB 字幕の文の取り出し、変換、チャプター)。組み方は mediajobs.go に置く。
	media := newMediaJobParts(deps, logger, inserter)
	river.AddWorker(workers, media.thumbnails)
	river.AddWorker(workers, media.liveThumbnails)
	river.AddWorker(workers, media.analyze)
	river.AddWorker(workers, media.join)
	river.AddWorker(workers, media.finalize)
	river.AddWorker(workers, media.settle)
	river.AddWorker(workers, media.settleSweep)
	river.AddWorker(workers, media.cmDetect)
	river.AddWorker(workers, media.captions)
	river.AddWorker(workers, media.aribCaptions)
	river.AddWorker(workers, aribcaption.NewTimeshiftWorker(media.aribCaptions))
	// 取り出した字幕と生成した字幕を、ユーザーが登録した字幕キーワードと照合する (#3277、設計書 6.6)。
	river.AddWorker(workers, captionkeyword.NewWorker(deps.DB, deps.Clock, logger.With(slog.String("component", "captionkeyword")), graph.BroadcastPlaybackURL))
	river.AddWorker(workers, media.captionModels)
	river.AddWorker(workers, media.transcode)
	river.AddWorker(workers, media.tvtplay)
	river.AddWorker(workers, library.NewRenameCheckWorker(poolOf(deps), mediaStoreOf(deps),
		logger.With(slog.String("component", "library")), tvtplay.NewEnqueuer(inserter)))
	river.AddWorker(workers, media.chapters)
	// ライブラリのファイルの代表画像とプレビュー画像と CM の区間 (設計書 5.8)。ライブラリとデータディレクトリをマウントした nekonote で作る。
	// インデックスは tenban が作るので、ここでは読むだけにする。
	libraryParts := newLibraryParts(deps, logger, false)
	river.AddWorker(workers, filelib.NewImagesWorker(libraryParts.libraries, libraryParts.indexer, func(ctx context.Context) (bool, error) {
		// 録画の画像と同じく、管理者が画面で選んだプレビュー画像の設定に従う。
		system, err := settings.Load(ctx, poolOf(deps))
		if err != nil {
			return false, err
		}

		return system.ThumbnailPreviewsEnabled, nil
	}))
	// CM の区間も、録画と同じ見分け方で見分ける。FFmpeg は、録画の見分けと同じく、最低の優先度で動かす。
	libraryLowerer := newLowerer(logger)
	river.AddWorker(workers, filelib.NewCMWorker(libraryParts.libraries, libraryParts.indexer, poolOf(deps), deps.Clock,
		logger.With(slog.String("component", "library_cm")), libraryLowerer))
	// 字幕の自動生成も、録画と同じ部品で、頼まれたときに生成する。
	river.AddWorker(workers, newLibraryCaptionsWorker(deps, libraryParts, libraryLowerer, logger))
	// 管理者が連携を有効にしていれば、アニメの番組と作品を結びつけるための連携先の情報を、1 日ごとに取り込む (設計書 3.8)。
	// 番組を、しょぼいカレンダーで作品とエピソードに結びつけ、上映会のコメント (NICOLOG) とも結びつける。見たアニメは、ユーザーが連携した
	// Annict と AniList に記録する (#927)。
	animeJobs, err := newAnimeJobParts(deps, logger, inserter)
	if err != nil {
		return nil, nil, err
	}
	river.AddWorker(workers, anime.NewImportWorker(animeJobs.importer))
	river.AddWorker(workers, anime.NewMatchWorker(animeJobs.matcher))
	river.AddWorker(workers, anime.NewNicologWorker(animeJobs.nicolog))
	river.AddWorker(workers, animerecord.NewRecordWorker(animeJobs.records, deps.DB))
	river.AddWorker(workers, animerecord.NewPruneWorker(animeJobs.records, deps.DB))
	// ユーザーが Annict と AniList で「見たい」「見てる」にした作品を、記録の連携のトークンで取り込む (#928)。
	river.AddWorker(workers, animerecord.NewWishlistWorker(animeJobs.records, deps.DB))
	// フォロー中のユーザーの視聴状況を、画面を開いたときに、記録の連携のトークンで取得する (#1372)。
	river.AddWorker(workers, animerecord.NewFollowingWorker(animeJobs.records, deps.DB))
	// 管理者が連携を有効にし、連携の画面で TMDB のトークンを入れていれば、ドラマの番組を TMDB の作品とエピソードに結びつける (#1651、設計書 3.9)。
	dramaMatcher, err := newDramaMatcher(deps, logger)
	if err != nil {
		return nil, nil, err
	}
	river.AddWorker(workers, drama.NewMatchWorker(dramaMatcher))
	// 見たドラマを、ユーザーが連携した Simkl に記録し、Simkl のウォッチリストを取り込む (#1649)。取り込みは、画面を開いたときと
	// 連携したときにだけ入れ、定期のジョブでは問い合わせない (Simkl の求め)。
	river.AddWorker(workers, dramarecord.NewRecordWorker(animeJobs.dramaRecords, deps.DB))
	river.AddWorker(workers, dramarecord.NewWatchlistWorker(animeJobs.dramaRecords, deps.DB))
	river.AddWorker(workers, dramarecord.NewPruneWorker(animeJobs.dramaRecords, deps.DB))
	// 管理者が画面で公開鍵を登録していれば、DB とキャプチャを backup.dir に定期に出力する (#1926、設計書 11.4)。
	river.AddWorker(workers, backup.NewWorker(&backup.WorkerOptions{
		DB: poolOf(deps), Store: storeOf(deps.Config), SecretKey: deps.Config.Auth.SecretKey.Value(), Dir: deps.Config.Backup.Dir,
		Clock: deps.Clock, Logger: logger.With(slog.String("component", "backup")),
	}))

	return workers, append([]*river.PeriodicJob{
		audit.PrunePeriodicJob(), library.PruneProgressPeriodicJob(), networkactivity.PrunePeriodicJob(), auth.PruneSessionsPeriodicJob(), notification.DispatchPeriodicJob(), notification.PrunePeriodicJob(), capacity.CheckPeriodicJob(),
		watch.NotifyPeriodicJob(), oauth.PrunePeriodicJob(), timeshift.PrunePeriodicJob(), aribcaption.TimeshiftPeriodicJob(), captionkeyword.PeriodicJob(),
		recording.ReapPromotionsPeriodicJob(), segjoin.SweepPeriodicJob(), anime.ImportPeriodicJob(), anime.NicologPeriodicJob(), animerecord.PrunePeriodicJob(),
		animerecord.WishlistPeriodicJob(), dramarecord.PrunePeriodicJob(), thumbnail.LivePeriodicJob(), backup.PeriodicJob(),
	}, slices.Concat(anime.MatchPeriodicJobs(), drama.MatchPeriodicJobs())...), nil
}

// newAnimeRecords は、見たアニメを Annict と AniList に記録する部品を作る (#927)。
// 問い合わせ先は決まったホストだけにし、設定で向け直したときだけ、そのオリジンへ向ける (検証用)。
// inserter は、連携したときに見たいリストを取り込むジョブ (#928) を入れる River のクライアント。nil なら入れない。
func newAnimeRecords(deps *Deps, logger *slog.Logger, inserter anime.Inserter, purpose netactivity.Purpose) (*animerecord.Service, error) {
	client := animerecord.NewHTTPClient(deps.Network, purpose)

	return animerecord.NewService(&animerecord.Options{
		Clock: deps.Clock, Recorder: audit.NewRecorder(deps.Clock), AppSecret: deps.Config.Auth.SecretKey.Value(),
		Destinations: []animerecord.Destination{
			animerecord.NewAnnict(client, deps.Clock, deps.Config.AnimeRecords.AnnictURL),
			animerecord.NewAniList(client, deps.Clock, deps.Config.AnimeRecords.AniListURL),
		},
		Logger:           logger.With(slog.String("component", "anime_record")),
		Inserter:         inserter,
		WishlistInterval: animerecord.DefaultWishlistRequestInterval,
		Artworks: workids.NewClient(&workids.Options{
			HTTPClient: workids.NewHTTPClient(deps.Network, netactivity.PurposeAnimeArtworks), AnnictBaseURL: deps.Config.AnimeRecords.AnnictURL, AniListBaseURL: deps.Config.AnimeRecords.AniListURL,
			JikanBaseURL: deps.Config.AnimeRecords.JikanURL,
		}),
	})
}

// addAnimeRecordCallbacks は、Annict と AniList から戻ってくる認可のハンドラーを、記録先ごとに routes に足す (#927)。
func addAnimeRecordCallbacks(routes sessionRoutes, deps *Deps, service *animerecord.Service, logger *slog.Logger) {
	logger = logger.With(slog.String("component", "anime_record"))
	for _, name := range service.Destinations() {
		routes.add(http.MethodGet, animerecord.CallbackPath(name), animerecordapi.CallbackHandler(service, deps.DB, clientInfo, name, logger))
	}
}

// addDramaRecordCallbacks は、Simkl から戻ってくる認可のハンドラーを、記録先ごとに routes に足す (#1649)。
func addDramaRecordCallbacks(routes sessionRoutes, deps *Deps, service *dramarecord.Service, logger *slog.Logger) {
	logger = logger.With(slog.String("component", "drama_record"))
	for _, name := range service.Destinations() {
		routes.add(http.MethodGet, dramarecord.CallbackPath(name), dramarecordapi.CallbackHandler(service, deps.DB, clientInfo, name, logger))
	}
}

// warnIgnoredSettings は、画面に移した項目 (#1869) が設定ファイルか環境変数に書いてあれば、効かないことを警告する。
// 値は読んでいないので、ログにも出さない。
func warnIgnoredSettings(ctx context.Context, logger *slog.Logger, ignored []config.IgnoredSetting) {
	for _, setting := range ignored {
		attrs := []any{slog.String("setting", setting.Key), slog.String("screen", setting.Screen)}
		if setting.Env != "" {
			attrs = append(attrs, slog.String("env", setting.Env))
		}
		logger.WarnContext(ctx, "ignoring a setting that is now changed on the admin screen; set it there and remove it from the config file or the environment", attrs...)
	}
}

// migrate は、Kotatsu のスキーマと River のテーブルのマイグレーションを適用し、番組名から計算して保存したキーを作り直す (keyrebuild)。
// 同時に実行されても安全なよう、どれもマイグレーションのロックの中で行う。
func migrate(ctx context.Context, logger *slog.Logger, clk clock.Clock, pool *pgxpool.Pool) error {
	return database.WithMigrationLock(ctx, logger, pool, func(ctx context.Context) error {
		if err := database.Migrate(ctx, logger, clk, pool); err != nil {
			return err
		}
		if err := keyrebuild.Run(ctx, logger, pool); err != nil {
			return err
		}

		return jobs.Migrate(ctx, logger, pool)
	})
}

// migrateUpTo は、Kotatsu のスキーマを version まで上げ、River のテーブルを最新まで上げる (#1926)。
// 正規化したカラムを埋める処理は、最新のスキーマのカラムを読み書きするので行わない。最新まで上げるときに、kotatsu migrate が行う。
func migrateUpTo(ctx context.Context, logger *slog.Logger, pool *pgxpool.Pool, version int64) error {
	return database.WithMigrationLock(ctx, logger, pool, func(ctx context.Context) error {
		if err := database.MigrateTo(ctx, logger, pool, version); err != nil {
			return err
		}

		return jobs.Migrate(ctx, logger, pool)
	})
}

// checkSchema は、Kotatsu のスキーマと River のテーブルで、このバイナリが動けるかを確認する。
func checkSchema(ctx context.Context, pool *pgxpool.Pool) error {
	if err := database.CheckSchema(ctx, pool); err != nil {
		return err
	}

	return jobs.CheckSchema(ctx, pool)
}

func runRegistry(ctx context.Context, logger *slog.Logger, deps *Deps, roles []string, listenAddr string) error {
	address, err := advertiseAddress(listenAddr, deps.Config.Server.AdvertiseHost)
	if err != nil {
		return err
	}

	return registry.New(deps.DB, deps.Clock, deps.InstanceID).Run(ctx, logger, roles, address)
}

// advertiseAddress は、他のインスタンスからこのインスタンスに届くアドレスを、待ち受けのアドレスから決める。
// advertiseHost があれば、そのホストを使う。なければ、待ち受けのホストを使い、それが空か 0.0.0.0 や :: などの全アドレスなら、
// ホスト名を使う。ポートに 0 を指定したときも実際に割り当てられたポートを載せるよう、設定値ではなく待ち受けたアドレスを渡す。
func advertiseAddress(listen, advertiseHost string) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", fmt.Errorf("invalid listen address %s: %w", listen, err)
	}
	if advertiseHost != "" {
		return net.JoinHostPort(advertiseHost, port), nil
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host, err = os.Hostname()
		if err != nil {
			return "", fmt.Errorf("failed to get the hostname: %w", err)
		}
	}

	return net.JoinHostPort(host, port), nil
}

// NewCommand は kotatsu のルートコマンドを組み立てる。
func NewCommand(opts *Options) *cobra.Command {
	root := &cobra.Command{
		Use:     "kotatsu",
		Short:   "Kotatsu is a web application to reserve, record, and watch Japanese TV broadcasts",
		Version: buildinfo.Get().String(),
		// エラーは main でログに出す。cobra にも出させると二重になる。
		SilenceErrors: true,
		SilenceUsage:  true,
	}

	var configPath string
	root.PersistentFlags().StringVar(
		&configPath,
		"config",
		"",
		"path to the YAML config file (defaults to $"+configPathEnv+"; optional when every required setting is given by environment variables)",
	)

	// loadConfig は、--config か環境変数の設定ファイルと、環境変数から設定を読み込む。
	loadConfig := func(ctx context.Context) (*config.Config, error) {
		path := configPath
		if path == "" {
			path, _ = opts.LookupEnv(configPathEnv)
		}

		cfg, err := config.Load(path, opts.LookupEnv)
		if err != nil {
			return nil, fmt.Errorf("failed to load the config: %w", err)
		}
		build := buildinfo.Get()
		opts.Logger.InfoContext(ctx, "kotatsu version",
			slog.String("version", build.Version), slog.String("revision", build.Revision), slog.Bool("modified", build.Modified))
		opts.Logger.InfoContext(ctx, "config loaded", slog.String("path", path), slog.Any("config", cfg))
		warnIgnoredSettings(ctx, opts.Logger, cfg.Ignored)

		return cfg, nil
	}

	// connect は設定を読み込み、DB に接続する。返した pool は呼び出し側で閉じる。
	connect := func(ctx context.Context) (*config.Config, *pgxpool.Pool, error) {
		cfg, err := loadConfig(ctx)
		if err != nil {
			return nil, nil, err
		}

		pool, err := opts.OpenDatabase(ctx, &cfg.Database)
		if err != nil {
			return nil, nil, err
		}

		return cfg, pool, nil
	}

	// start は targets のロールを起動する。all は、all の構成かどうか。
	// all の構成では、管理者がいないときに、セットアップトークンを発行してログに出し (設計書 9.2)、OS のスリープを扱う (設計書 11.7)。
	start := func(ctx context.Context, targets []*Role, all bool) error {
		cfg, pool, err := connect(ctx)
		if err != nil {
			return err
		}
		defer closePool(pool)

		if err := opts.CheckSchema(ctx, pool); err != nil {
			return fmt.Errorf("refusing to start: %w", err)
		}
		if all {
			if err := opts.LogSetupToken(ctx, opts.Logger, opts.Clock, pool); err != nil {
				return err
			}
		}

		deps := &Deps{
			Config:         cfg,
			DB:             pool,
			Metrics:        telemetry.NewRegistry(),
			ClusterMetrics: prometheus.NewRegistry(),
			Clock:          opts.Clock,
			Network:        netactivity.NewRecorder(opts.Clock),
			PublicNetwork:  publicnet.NewGuard(opts.Logger.With(slog.String("component", "public_network"))),
			InstanceID:     id.New(),
			Jobs:           nil,
			JobWorkers:     nil,
			Roles:          roleNames(targets),
			LookupEnv:      opts.LookupEnv,
			Logs:           opts.Logs,
			edcb:           &sharedEDCB{once: sync.Once{}, server: nil, err: nil, stopped: ctx.Done()},
		}
		// 録画、チューナー、ジョブのキューの状態は、DB から読む (設計書 11.3)。どのインスタンスでも同じ値なので、クラスターのレジストリに登録する。
		// neko のリースを持っているかは、インスタンスごとに違うので、インスタンスのレジストリに登録する。
		metricsLogger := opts.Logger.With(slog.String("component", "metrics"))
		deps.ClusterMetrics.MustRegister(metrics.NewDBCollector(pool, opts.Clock, metricsLogger))
		deps.Metrics.MustRegister(metrics.NewLeaderCollector(pool, opts.Clock, deps.InstanceID, metricsLogger))

		// ジョブを実行するのは nekonote だけで、他のロールは投入だけを行う。
		periodicJobs := []*river.PeriodicJob{}
		if slices.ContainsFunc(targets, func(role *Role) bool { return role.Name == nekonoteRoleName }) {
			// Webhook の署名用の秘密キーは、アプリの秘密キーで暗号化して保存する (設計書 8.4)。秘密キーがなければ、署名できない。
			if cfg.Auth.SecretKey.Value() == "" {
				return errSecretKeyRequired
			}
			deps.JobWorkers, periodicJobs, err = opts.JobWorkers(deps, opts.Logger)
			if err != nil {
				return err
			}
		}
		// 後処理のジョブは、管理者が決めた時間帯にだけ始める (設計書 6.1、#2613)。
		location, err := cfg.Location()
		if err != nil {
			return err
		}
		deps.Jobs, err = jobs.NewClient(pool, opts.Logger, &jobs.Options{
			PollOnly:     cfg.Database.Pooler,
			Workers:      deps.JobWorkers,
			PeriodicJobs: periodicJobs,
			Middleware:   []rivertype.Middleware{postprocess.NewWindowMiddleware(pool, deps.Clock, location)},
		})
		if err != nil {
			return err
		}

		return serve(ctx, opts, deps, targets, all)
	}

	for _, role := range opts.Roles {
		root.AddCommand(&cobra.Command{
			Use:         role.Name,
			Aliases:     []string{role.Alias},
			Short:       role.Short,
			Args:        cobra.NoArgs,
			Annotations: map[string]string{displayNameAnnotation: role.DisplayName()},
			RunE: func(cmd *cobra.Command, _ []string) error {
				return start(cmd.Context(), []*Role{role}, false)
			},
		})
	}

	root.AddCommand(&cobra.Command{
		Use:   "all",
		Short: "Run all roles in a single process",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// all の構成では、初回セットアップのトークンを起動時にログへ出す (設計書 9.2)。
			return start(cmd.Context(), opts.Roles, true)
		},
	})

	root.AddCommand(newMigrateCommand(opts, connect))

	root.AddCommand(newImportCommand(opts, loadConfig, connect))
	root.AddCommand(newUserCommand(opts, connect))
	root.AddCommand(newAdminCommand(opts, connect))

	// cobra の既定のテンプレートはコマンド一覧に Name だけを出すので、役割名を併記した名前に差し替える。
	// NamePadding は Name の長さから計算されるため、併記した名前に合わせた固定幅にする。
	root.SetUsageTemplate(strings.Replace(
		root.UsageTemplate(),
		"{{rpad .Name .NamePadding }}",
		`{{rpad (or (index .Annotations "`+displayNameAnnotation+`") .Name) 24}}`,
		1,
	))

	return root
}

// newMigrateCommand は kotatsu migrate を作る。--to を渡すと、Kotatsu のマイグレーションをそのバージョンまでで止める (#1926)。
func newMigrateCommand(opts *Options, connect func(ctx context.Context) (*config.Config, *pgxpool.Pool, error)) *cobra.Command {
	var migrateTo int64
	migrateCmd := &cobra.Command{
		Use:   "migrate",
		Short: "Apply database migrations",
		Long: "Apply database migrations. With --to, apply the migrations of Kotatsu only up to that version, " +
			"for example to load rows written with an older schema (kotatsu admin restore does this by itself).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, pool, err := connect(cmd.Context())
			if err != nil {
				return err
			}
			defer closePool(pool)

			if cmd.Flags().Changed("to") {
				return migrateUpTo(cmd.Context(), opts.Logger, pool, migrateTo)
			}

			return opts.Migrate(cmd.Context(), opts.Logger, opts.Clock, pool)
		},
	}
	migrateCmd.Flags().Int64Var(&migrateTo, "to", 0, "apply the migrations of Kotatsu only up to this version (the River tables are always migrated to the latest)")

	return migrateCmd
}

// newMeterProviders は、送信先を設定していれば、メトリクスを OTLP で送り始める (設計書 11.3)。
// クラスター全体の値は、neko のリースを持つインスタンスだけが送る。送信の失敗は、ロールを止めずに、ログに出す。
func newMeterProviders(ctx context.Context, logger *slog.Logger, deps *Deps, roles []*Role) (func(context.Context) error, error) {
	if deps.Config.Telemetry.OTLPMetricsEndpoint == "" {
		return func(context.Context) error { return nil }, nil
	}
	// トレースとメトリクスの exporter は、送れなかったことをここに通知する。
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		logger.Warn("failed to export telemetry", slog.Any("error", err))
	}))
	names := make([]string, 0, len(roles))
	for _, role := range roles {
		names = append(names, role.Name)
	}

	return telemetry.NewMeterProviders(ctx, &deps.Config.Telemetry, &telemetry.MeterOptions{
		Instance: deps.Metrics,
		Cluster:  deps.ClusterMetrics,
		IsLeader: func(ctx context.Context) (bool, error) {
			return metrics.HoldsLeaderLease(ctx, deps.DB, deps.Clock, deps.InstanceID)
		},
		InstanceID: deps.InstanceID,
		Roles:      names,
		Version:    buildinfo.Get().Version,
		Logger:     logger.With(slog.String("component", "metrics")),
		Recorder:   deps.Network,
	})
}

// serve は、roles と HTTP サーバーを並行に動かす。
//
// HTTP サーバーは 2 つある。server.listen では /healthz と /readyz を、metrics.listen では /metrics を公開する。
// どれかが失敗すると、残りも止める。ロールがすべて終わったときも、HTTP サーバーを止めて終わる。
func serve(ctx context.Context, opts *Options, deps *Deps, roles []*Role, all bool) error {
	logger := opts.Logger
	tracerProvider, shutdownTracing, err := telemetry.NewTracerProvider(ctx, &deps.Config.Telemetry, deps.Network)
	if err != nil {
		return err
	}
	defer func() {
		// 終了のシグナルで ctx は終わっているので、送り残したトレースを送るための context を別に作る。
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), httpserver.ShutdownTimeout)
		defer cancel()
		if err := shutdownTracing(shutdownCtx); err != nil {
			logger.WarnContext(shutdownCtx, "failed to flush traces", slog.Any("error", err))
		}
	}()
	shutdownMetrics, err := newMeterProviders(ctx, logger, deps, roles)
	if err != nil {
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), httpserver.ShutdownTimeout)
		defer cancel()
		if err := shutdownMetrics(shutdownCtx); err != nil {
			logger.WarnContext(shutdownCtx, "failed to flush metrics", slog.Any("error", err))
		}
	}()

	apiListener, err := httpserver.Listen(ctx, deps.Config.Server.Listen)
	if err != nil {
		return err
	}
	metricsListener, err := httpserver.Listen(ctx, deps.Config.Metrics.Listen)
	if err != nil {
		_ = apiListener.Close()

		return err
	}

	// DB が止まっても、キャッシュした結果で視聴を続けられる間は、Service から外さない (#1084)。
	health := httpserver.HealthHandlers(logger, deps.Clock, deps.DB, database.FallbackTTL)
	// kyusu と nabe は、パスの先頭の下を受け持つ。
	subtrees := map[string]http.Handler{}
	var app http.Handler
	var api *apiHandler
	// API は tenban が受け持つ (設計書 1.2、9.1)。
	if slices.ContainsFunc(roles, func(role *Role) bool { return role.Name == tenbanRoleName }) {
		api, err = newTenban(ctx, logger, deps, opts)
		if err != nil {
			_ = apiListener.Close()
			_ = metricsListener.Close()

			return err
		}
		// ヘルスチェックは、Kubernetes などがプライベートでないアドレスから叩くこともあるので、接続元の制限に含めない。
		app = api.handler
	}
	var live *kyusu.Live
	var vod *kyusu.VOD
	// サーバー側でのトランスコードは kyusu が受け持つ (設計書 7.3)。tenban が、インスタンスの登録簿で検索してプロキシする。
	if slices.ContainsFunc(roles, func(role *Role) bool { return role.Name == kyusuRoleName }) {
		var token *kyusu.Token
		live, vod, token, err = newKyusu(ctx, logger, deps)
		if err != nil {
			_ = apiListener.Close()
			_ = metricsListener.Close()

			return err
		}
		kyusuLogger := logger.With(slog.String("component", "kyusu"))
		subtrees[kyusu.LivePathPrefix] = kyusuapi.LiveHandler(kyusuLogger, live, token)
		vodHandler := kyusuapi.VODHandler(kyusuLogger, vod, token)
		subtrees[kyusu.RecordingPathPrefix] = vodHandler
		subtrees[kyusu.TimeshiftPathPrefix] = vodHandler
		subtrees[kyusu.LibraryPathPrefix] = vodHandler
	}
	// EDCB の NetworkTV の TS は nabe が配信する (#1535)。ほかのロールが、インスタンスの登録簿で検索して受け取る。
	if serveNabe(deps, roles) {
		nabeHandler, err := newNabeHandler(deps, logger)
		if err != nil {
			_ = apiListener.Close()
			_ = metricsListener.Close()

			return err
		}
		subtrees[nabe.PathPrefix] = nabeHandler
	}
	router := httpserver.NewAPIRouter(logger.With(slog.String("server", "api")), health, subtrees, app)
	handler := otelhttp.NewHandler(router, "kotatsu", otelhttp.WithTracerProvider(tracerProvider), otelhttp.WithFilter(traceable))
	metricsLogger := logger.With(slog.String("server", "metrics"))
	// 同じホストからしか読めない待ち受けでは、server.allowed_hosts が空でも、DNS リバインディングで外部のサイトに読ませない (#2829)。
	// ほかのホストに公開する待ち受けは、Prometheus が Service の名前などで読むことがあるので、server.allowed_hosts を書いたときだけ確認する。
	metricsHosts := httpserver.NewHostFilter(deps.Config.Server.AllowedHosts, deps.Config.Metrics.ListensOnLoopback(), metricsLogger)
	metricsHandler := metricsapi.NewHandler(
		metricsLogger, prometheus.Gatherers{deps.Metrics, deps.ClusterMetrics}, deps.Metrics, metricsHosts, deps.Config.Metrics.Pprof)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	eg, ctx := errgroup.WithContext(ctx)
	eg.Go(func() error {
		defer cancel()

		return runRoles(ctx, logger, deps, roles)
	})
	// 外部との通信の記録は、書けなくても通信を止めないので、エラーを返さない (#1369)。
	if deps.DB != nil {
		eg.Go(func() error {
			deps.Network.Run(ctx, networkactivity.NewStore(deps.DB), logger.With(slog.String("component", "network_activity")))

			return nil
		})
	}
	// tenban は、止まる前に、流している視聴者に、新しい接続を張ってから切り替えてもらう (設計書 11.4、#1085)。
	// 通知は変更の購読 (SSE) で届けるので、HTTP サーバーと変更の購読は、視聴者がつなぎ直すまで止めない。
	apiServer := httpserver.NewServer(logger.With(slog.String("server", "api")), handler)
	apiCtx := ctx
	if api != nil {
		var stopAPI context.CancelFunc
		apiCtx, stopAPI = context.WithCancel(context.WithoutCancel(ctx))
		eg.Go(func() error {
			defer stopAPI()
			<-ctx.Done()
			logger.InfoContext(apiCtx, "asking viewers to reconnect before stopping")
			// 開けたままの接続を使い回すと、つなぎ直しても、この tenban にまたつながる。通知する前に閉じる。
			apiServer.DisableKeepAlives()
			api.drainer.Drain(apiCtx, streamapi.DrainTimeout)

			return nil
		})
	}
	eg.Go(func() error {
		return apiServer.Serve(apiCtx, apiListener)
	})
	if api != nil {
		eg.Go(func() error {
			return api.changes.Run(apiCtx)
		})
		eg.Go(func() error {
			return api.libraryIndexer.Run(ctx)
		})
		if api.updates != nil {
			eg.Go(func() error {
				return api.updates.Run(apiCtx)
			})
		}
	}
	if live != nil {
		eg.Go(func() error {
			return live.Run(ctx)
		})
		eg.Go(func() error {
			return vod.Run(ctx)
		})
	}
	eg.Go(func() error {
		names := registeredRoles(deps, roles, live)

		return opts.RunRegistry(ctx, logger.With(slog.Any("roles", displayNames(roles, names))), deps, names, apiListener.Addr().String())
	})
	eg.Go(func() error {
		return httpserver.Serve(ctx, metricsLogger, metricsListener, metricsHandler)
	})
	eg.Go(func() error {
		runSleepControl(ctx, logger, opts, deps, all, api, live)

		return nil
	})

	err = eg.Wait()
	waitEDCBStreams(ctx, logger, deps)

	return err
}

// registeredRoles は、インスタンスの登録簿に載せるロールの名前を返す。
func registeredRoles(deps *Deps, roles []*Role, live *kyusu.Live) []string {
	names := make([]string, 0, len(roles))
	for _, role := range roles {
		// トランスコードできない kyusu は、登録簿に載せない。画面は、登録簿に kyusu がいるかで、
		// サーバー側でのトランスコードを使えるかを判断する (設計書 7.1)。
		if role.Name == kyusuRoleName && (live == nil || !live.CanTranscode()) {
			continue
		}
		// EDCB を使わない nabe は、配信するものがないので、登録簿に載せない。
		if role.Name == nabe.Role && !serveNabe(deps, roles) {
			continue
		}
		names = append(names, role.Name)
	}

	return names
}

// displayNames は、roles のうち names にあるロールの、ログに出す名前を返す。
func displayNames(roles []*Role, names []string) []string {
	result := make([]string, 0, len(names))
	for _, role := range roles {
		if slices.Contains(names, role.Name) {
			result = append(result, role.DisplayName())
		}
	}

	return result
}

// newAPI は、tenban の API と SPA のハンドラーを返す。
//
// どのリクエストも、まず接続元を確認する (設計書 9.5)。
// API は、ログイン中のユーザーをサーバー側のセッションから引く。/internal/auth/* の状態を変えるリクエストは、Origin が同じでなければ拒否する。
// SPA は、ログイン画面も含むので、セッションを引かずに配信する。
// ChangeFeed は、変更の通知を見張り、subscription の購読者に通知する。API を配信する間、Run で動かし続ける。
type ChangeFeed interface {
	graph.Changes
	Run(ctx context.Context) error
}

var _ ChangeFeed = new(notify.Broadcaster)

// apiHandler は、tenban の API のハンドラーと、subscription に変更を通知する ChangeFeed。
type apiHandler struct {
	handler http.Handler
	changes ChangeFeed
	// updates は、新しいリリースを確認する。確認しない設定なら nil。
	updates *update.Checker
	// drainer は、tenban を止める前に、視聴者につなぎ直してもらう (#1085)。
	drainer *streamapi.Drainer
	// streams は、tenban が変換せずに流している配信を数える。
	streams *streamapi.StreamCounter
	// libraryIndexer は、ライブラリのファイルのインデックスを裏で作る (設計書 5.8)。tenban を止めたら、作るのをやめる。
	libraryIndexer *filelib.Indexer
}

var _ graph.Updates = new(update.Checker)

var _ graph.Drain = new(streamapi.Drainer)

// newUpdates は、新しいリリースを確認する Checker と、GraphQL に渡すそれを返す。
// 外部への通信になるので、設定で入れたときだけ確認する (設計書 11.1、#506)。入れていなければ、どちらも nil。
// GraphQL には、nil の *update.Checker でなく nil のインターフェースを渡す。
func newUpdates(logger *slog.Logger, deps *Deps) (*update.Checker, graph.Updates) {
	if !deps.Config.UpdateCheck.Enabled {
		return nil, nil
	}
	checker := update.NewChecker(&update.Options{
		Current: buildinfo.Get().Version, URL: "", Interval: 0,
		HTTPClient: netactivity.NewClient(deps.Network, netactivity.PurposeUpdateCheck, netactivity.ClientOptions{Transport: nil, Timeout: 0, CheckRedirect: nil}), Logger: logger.With(slog.String("component", "update")),
	})

	return checker, checker
}

// watchChanges は、subscription で通知するデータの変更の通知を見張る。
func watchChanges(ctx context.Context, logger *slog.Logger, deps *Deps) (ChangeFeed, error) {
	watcher, err := notify.NewWatcher(ctx, deps.DB, logger.With(slog.String("component", "changes")), graph.WatchedChannels(), notify.WatcherOptions{
		UseListen: !deps.Config.Database.Pooler, PollInterval: notify.DefaultPollInterval,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to watch changes: %w", err)
	}

	return notify.NewBroadcaster(watcher), nil
}

// registerPersistedQueries は、画面のクエリの対応表を DB に登録する。
func registerPersistedQueries(ctx context.Context, deps *Deps, queries map[string]string) (time.Time, error) {
	return persistedquery.Register(ctx, deps.DB, queries)
}

// newPersistedQueries は、バイナリに埋め込んだ、画面のクエリの対応表を DB に登録する (#2830、設計書 9.1)。
// この画面がほかのバージョンの tenban に ID を送っても引けるよう、リクエストを受け始める前に済ませる。
func newPersistedQueries(ctx context.Context, deps *Deps, opts *Options) (*graph.PersistedQueries, error) {
	bodies, err := persisted.Queries()
	if err != nil {
		return nil, err
	}
	registeredAt, err := opts.RegisterPersistedQueries(ctx, deps, bodies)
	if err != nil {
		return nil, err
	}

	return &graph.PersistedQueries{Bodies: bodies, RegisteredAt: registeredAt, Path: deps.Config.Server.PersistedQueriesPath}, nil
}

// newTenban は、画面のクエリの対応表を登録してから、tenban のハンドラーを作る。
func newTenban(ctx context.Context, logger *slog.Logger, deps *Deps, opts *Options) (*apiHandler, error) {
	persistedQueries, err := newPersistedQueries(ctx, deps, opts)
	if err != nil {
		return nil, err
	}

	return newAPI(ctx, logger, deps, opts.WatchChanges, persistedQueries)
}

func newAPI(ctx context.Context, logger *slog.Logger, deps *Deps, watch func(context.Context, *slog.Logger, *Deps) (ChangeFeed, error), persistedQueries *graph.PersistedQueries) (*apiHandler, error) {
	policy, err := httpserver.NewAccessPolicy(&deps.Config.Server, logger.With(slog.String("component", "access")))
	if err != nil {
		return nil, err
	}
	// 表示のタイムゾーンは設定で決める (設計書 8.1)。
	location, err := deps.Config.Location()
	if err != nil {
		return nil, err
	}

	// TOTP の秘密キーは、アプリの秘密キーで暗号化して保存する (設計書 8.4)。秘密キーがなければ、ログインを受け付けられない。
	if deps.Config.Auth.SecretKey.Value() == "" {
		return nil, errSecretKeyRequired
	}
	accounts, err := newAccountParts(deps, logger)
	if err != nil {
		return nil, err
	}
	sessions, factors, passkeys, passwordPolicy := accounts.sessions, accounts.factors, accounts.passkeys, accounts.passwordPolicy
	access, err := newAccessParts(deps, logger)
	if err != nil {
		return nil, err
	}
	urlUsers, signer, authorizationServer := access.urlUsers, access.signer, access.authorizationServer
	sealed, err := newSealedStores(deps, logger)
	if err != nil {
		return nil, err
	}
	webhooks, webPush, animeRecords := sealed.webhooks, sealed.webPush, sealed.animeRecords
	// subscription は、どの tenban で起きた変更も届けるため、変更の通知のチャンネルを見張る (設計書 1.4、9.1)。
	changes, err := watch(ctx, logger, deps)
	if err != nil {
		return nil, err
	}
	// 実況のチャンネルの対応表と、NX-Jikkyo と過去ログ API への問い合わせ (設計書 7.4)。
	jikkyoParts, err := newJikkyoParts(deps, logger)
	if err != nil {
		return nil, err
	}
	jikkyoTable, jikkyoClient := jikkyoParts.table, jikkyoParts.client
	updates, graphUpdates := newUpdates(logger, deps)
	// HLS の中継と、kyusu が数えた内訳の取得 (#2665) が、同じ登録簿から同じ kyusu を選ぶ。
	relay, err := newKyusuRelayParts(deps, logger.With(slog.String("component", "stream")))
	if err != nil {
		return nil, err
	}
	streamLogger := relay.logger
	apiTokens := accounts.apiTokens
	// 変換せずに流す配信を数える。tenban を止める前に、視聴者がつなぎ直したかを、これで見る (#1085)。
	streamParts := newStreamParts(deps)
	streams, drainer := streamParts.streams, streamParts.drainer
	// 映像の配信 (設計書 7.2、7.6、9.6) と、チャンネルの調査 (#830) に使うチューナーサーバー。
	tuner, err := newTunerUses(ctx, deps, logger)
	if err != nil {
		return nil, err
	}
	opener, logos := tuner.opener, tuner.logos
	libraries := newLibraryParts(deps, logger, true)
	graphQL := graph.NewHandlers(&graph.Options{
		DB:                deps.DB,
		Recorder:          audit.NewRecorder(deps.Clock),
		SecondFactors:     factors,
		Passkeys:          passkeys,
		APITokens:         apiTokens,
		CalendarFeeds:     access.calendarFeeds.Feeds,
		IPTVFeeds:         access.iptvFeeds.Feeds,
		OAuth:             authorizationServer,
		Players:           player.NewService(deps.DB, deps.Clock),
		UserAdmin:         accounts.userAdmin,
		Passwords:         accounts.passwords,
		Sessions:          sessions,
		URLUsers:          urlUsers,
		Drain:             drainer,
		Settings:          settings.NewStore(deps.Clock, audit.NewRecorder(deps.Clock)),
		Webhooks:          webhooks,
		WebPush:           webPush,
		StreamSigner:      signer,
		KyusuRates:        kyusu.NewRatesClient(relay.instances, relay.token, relay.logger, 0),
		ChannelInspector:  stream.NewChannelInspector(tuner.channels, deps.Clock),
		JikkyoTable:       jikkyoTable,
		JikkyoClient:      jikkyoClient,
		Changes:           changes,
		Pools:             deps.Config.Storage.Pools,
		DataDir:           deps.Config.Storage.DataDir,
		Libraries:         libraries.libraries,
		LibrarySource:     libraries.source,
		LibraryJobs:       libraryJobsOf(deps),
		TimeshiftDir:      deps.Config.Storage.TimeshiftDir,
		Captions:          &deps.Config.Captions,
		FreeSpace:         nil,
		Jobs:              deps.Jobs,
		JobAdmin:          jobAdminOf(deps),
		AnimeRecords:      animeRecords,
		DramaTokens:       sealed.dramaTokens,
		DramaRecords:      sealed.dramaRecords,
		Google:            libraries.google,
		TotalSpace:        nil,
		Clock:             deps.Clock,
		Location:          location,
		Logger:            logger.With(slog.String("component", "graphql")),
		MaxDepth:          0,
		MaxComplexity:     0,
		HeartbeatInterval: 0,
		Updates:           graphUpdates,
		Logs:              newLogReport(deps, sealed, libraries.google, location, tuner.logs),
		PersistedQueries:  persistedQueries,
		// neko の割り当てと同じく、EDCB では相乗りの単位をサービスにする (#1536)。
		ShareTunersByService: deps.Config.Tuner.Kind == config.TunerKindEDCB,
	})
	// 変更の購読 (SSE) は終わらないので、停止を始めたら打ち切る。
	graphQLHandler := httpserver.StopEventStreamsOnShutdown(graphQL.Screen)
	// ログインやログアウトなどの手続き (/internal/auth/*) は、echo のルーターで受ける (#1606)。
	authRoutes := sessionRoutes{}
	authRoutes.add(http.MethodPost, "/internal/auth/logout", sessions.LogoutHandler(deps.DB))
	logins := auth.NewLogins(&auth.LoginsOptions{
		Clock:         deps.Clock,
		Recorder:      audit.NewRecorder(deps.Clock),
		Logger:        logger.With(slog.String("component", "login")),
		Sessions:      sessions,
		SecondFactors: factors,
		ChallengeTTL:  0,
		// パスワードを同時に確認する数は、CPU の数と、DB の接続の上限の半分の小さいほうにする (#542、#2377)。
		MaxConcurrentVerifications: verificationLimit(deps.DB),
		VerificationWait:           0,
	})
	setup := auth.NewSetup(deps.Clock, audit.NewRecorder(deps.Clock), passwordPolicy, logger.With(slog.String("component", "setup")))
	authRoutes.add(http.MethodGet, "/internal/auth/setup", setup.StatusHandler(deps.DB))
	// 重要な操作ができるか。画面が、重要な操作の入力を始める前に確認する (設計書 9.5)。
	authRoutes.add(http.MethodGet, "/internal/auth/reauth", auth.ReauthenticationStatusHandler(deps.Clock))
	// OIDC でのログイン (設計書 9.4)。IdP からのリダイレクトは GET なので、Origin を確認せずに受け付ける。
	oidc := newOIDC(deps.Clock, logger, deps.Config, sessions, deps.Network)
	authRoutes.add(http.MethodGet, "/internal/auth/oidc", oidc.StatusHandler(deps.DB))
	authRoutes.add(http.MethodGet, auth.OIDCCallbackPath, oidc.CallbackHandler(deps.DB, clientInfo))
	// Annict と AniList から戻ってくる認可 (#927)。記録先からのリダイレクトは GET なので、Origin を確認せずに受け付ける。
	addAnimeRecordCallbacks(authRoutes, deps, animeRecords, logger)
	// Simkl から戻ってくる認可 (#1649)。アニメの記録先と同じく、Origin を確認せずに受け付ける。
	addDramaRecordCallbacks(authRoutes, deps, sealed.dramaRecords, logger)
	// Google から戻ってくる認可 (#1902)。Google の連携で 1 つのリダイレクト URI を共有し、目的は認可の途中の状態から決める。
	if libraries.google != nil {
		authRoutes.add(http.MethodGet, google.CallbackPath,
			googleapi.CallbackHandler(libraries.google, deps.DB, clientInfo, logger.With(slog.String("component", "google"))))
	}
	for path, handler := range map[string]http.Handler{
		"/internal/auth/setup":                         setup.CreateHandler(deps.DB, clientInfo),
		"/internal/auth/login":                         logins.PasswordHandler(deps.DB, clientInfo),
		"/internal/auth/login/totp":                    logins.TOTPHandler(deps.DB, clientInfo),
		"/internal/auth/login/recovery-code":           logins.RecoveryCodeHandler(deps.DB, clientInfo),
		"/internal/auth/login/totp/enrollment":         logins.EnrollmentHandler(deps.DB),
		"/internal/auth/login/totp/enrollment/confirm": logins.EnrollmentConfirmHandler(deps.DB, clientInfo),
		"/internal/auth/login/passkey":                 logins.PasskeySecondFactorHandler(deps.DB, clientInfo),
		"/internal/auth/login/passkey/confirm":         logins.PasskeySecondFactorConfirmHandler(deps.DB, clientInfo),
		"/internal/auth/passkey/login":                 logins.PasskeyLoginHandler(deps.DB, clientInfo),
		"/internal/auth/passkey/login/confirm":         logins.PasskeyLoginConfirmHandler(deps.DB, clientInfo),
		"/internal/auth/passkey/registration":          passkeys.RegistrationHandler(deps.DB, clientInfo),
		"/internal/auth/passkey/registration/confirm":  passkeys.RegistrationConfirmHandler(deps.DB, clientInfo),
		"/internal/auth/oidc":                          oidc.BeginHandler(deps.DB, clientInfo),
		"/internal/auth/reauth":                        logins.ReauthenticateHandler(deps.DB, clientInfo),
		"/internal/auth/reauth/passkey":                logins.PasskeyReauthenticationHandler(deps.DB, clientInfo),
		"/internal/auth/reauth/passkey/confirm":        logins.PasskeyReauthenticationConfirmHandler(deps.DB, clientInfo),
		"/internal/auth/reauth/oidc":                   oidc.ReauthenticationHandler(deps.DB, clientInfo),
		"/internal/auth/oidc/link":                     oidc.LinkHandler(deps.DB, clientInfo),
	} {
		authRoutes.add(http.MethodPost, path, handler)
	}
	// 外部プレイヤーと IPTV のクライアントに渡す URL は、管理者が有効にしている間だけ受け付ける (#1755)。
	urlGate := settings.NewURLGate(deps.DB, deps.Clock, logger.With(slog.String("component", "url_gate")))
	// セッションの Cookie で開いた配信も、流している間にセッションを確認し直す (設計書 9.5、#2375)。
	authorizer := streamapi.NewAuthorizer(signer, urlUsers, urlGate, func(ctx context.Context, sessionID uuid.UUID) (domain.Role, error) {
		return sessions.CurrentRole(ctx, deps.DB, sessionID)
	}, deps.Clock)
	streamRoutes := newStreamRoutes(deps, authorizer, urlGate, opener, streams, libraries.source, relay)
	registerFallbacks(deps, map[string]func() int64{
		"session": sessions.FallbackUsed, "signed_url": urlUsers.FallbackUsed, "url_gate": urlGate.FallbackUsed,
		"kyusu_instances": relay.instances.FallbackUsed,
	})
	mediaRoutes := newMediaRoutes(deps, logger, authorizer, logos, jikkyoTable, jikkyoClient, sessions, urlGate, libraries)

	app, err := spa.NewHandler(webui.App(), logger.With(slog.String("component", "spa")))
	if err != nil {
		return nil, err
	}
	public := &publicAPI{
		apiTokens: apiTokens, iptvFeeds: access.iptvFeeds.Feeds, urlGate: urlGate, authorizer: authorizer,
		opener: opener, logos: logos, streams: streams, streamLogger: streamLogger,
	}
	// echo のルートに当たらないリクエストは、画面を返す。ただし、画面がセッションの Cookie で使う端点 (/internal/*) と、
	// ブラウザ以外から叩く端点 (/api/*) の下のパスには、画面を返さずに 404 にする (設計書 9.1、#1605)。
	// kyusu のロールの間の経路 (/internal/kyusu/*) は、外側の mux に登録するので、ここには届かない。
	root := notFoundOrApp(app)
	router := newRouter(logger, root, deps, access.calendarFeeds.Feeds, public)
	handleOAuth(router, authorizationServer, graphQL.Internal, logger)
	handleAuth(router, sessions.Middleware(deps.DB), authRoutes)
	handleSessionRoutes(router, sessions.Middleware(deps.DB), mediaRoutes, "media")
	// 映像の配信は GET だけでチューナーを開くので、ほかのサイトからの遷移は、セッションを確認する前に拒否する (設計書 9.5、#2372)。
	streamSession := sessions.Middleware(deps.DB)
	handleSessionRoutes(router, func(next http.Handler) http.Handler {
		return httpserver.RejectCrossSite(streamSession(next))
	}, streamRoutes, "stream")
	handleGraphQL(router, sessions.Middleware(deps.DB), graphQLHandler)

	return &apiHandler{
		handler: policy.Middleware(router), changes: changes, updates: updates, drainer: drainer, streams: streams, libraryIndexer: libraries.indexer,
	}, nil
}

// newRouter は、tenban の一番外側の echo のルーターを返す (#1606)。どのルートにも当たらないリクエストは、notFound に渡す。
// http.ServeMux と同じく、ルートを探す前に崩れたパスを整え、/api と /internal は末尾にスラッシュを付けた先へリダイレクトする。
func newRouter(logger *slog.Logger, notFound http.Handler, deps *Deps, calendarFeeds *auth.Feeds, public *publicAPI) *echo.Echo {
	router := httpserver.NewRouter(logger, notFound)
	router.Pre(httpserver.CanonicalPath(apiPathPrefix, internalPathPrefix))
	handleCalendar(router, deps, calendarFeeds)
	handleIPTV(router, deps, public.iptvFeeds, public.urlGate, public.opener, public.logos, public.streams, public.streamLogger)
	handleSignedStreams(router, deps, public.authorizer, public.urlGate, public.opener, public.streams, public.streamLogger)
	handleEPGStationAPI(router, deps, public.apiTokens, public.urlGate, public.opener, public.logos, public.streams, public.streamLogger)

	return router
}

// sessionRoutes は、echo のルーターに移す、画面がセッションの Cookie で使う端点 (/internal/*) のハンドラーを、パスとメソッドで検索するもの。
// パスは echo の書き方 (:id) で書く。
type sessionRoutes map[string]map[string]http.Handler

// add は、パスとメソッドのハンドラーを足す。
func (r sessionRoutes) add(method, path string, handler http.Handler) {
	if r[path] == nil {
		r[path] = map[string]http.Handler{}
	}
	r[path][method] = handler
}

// handleSessionRoutes は、routes を、セッションの Cookie を読むミドルウェア (session) で包んで、echo のルーターに登録する (#1606)。
// component は、リクエストのロガーに付ける部品の名前。
func handleSessionRoutes(router *echo.Echo, session func(http.Handler) http.Handler, routes sessionRoutes, component string) {
	for path, handlers := range routes {
		wrapped := make(map[string]http.Handler, len(handlers))
		for method, handler := range handlers {
			wrapped[method] = session(handler)
		}
		httpserver.Handle(router, path, wrapped, httpserver.Component(component))
	}
}

// handleGraphQL は、GraphQL (/internal/graphql) を echo のルーターに登録する (#1606)。セッションの Cookie を読む。
// メソッドの扱いは GraphQL のハンドラーに任せるので (GET でのクエリは受け付けない。設計書 9.5)、どのメソッドも渡す。
// 番組表のように大きい応答があるので、圧縮する。秘密の値を返す操作は、GraphQL のハンドラーが圧縮から外す (設計書 9.1、9.5)。
func handleGraphQL(router *echo.Echo, session func(http.Handler) http.Handler, graphQL http.Handler) {
	router.Any("/internal/graphql", echo.WrapHandler(session(httpserver.Compress(graphQL))), httpserver.Component("graphql"))
}

// echoPattern は、http.ServeMux のパスの書き方 ({channel}) を、echo の書き方 (:channel) に直す。
func echoPattern(pattern string) string {
	return muxWildcardPattern.ReplaceAllString(pattern, ":$1")
}

// muxWildcardPattern は、http.ServeMux のパスの名前付きの部分 ({channel})。
var muxWildcardPattern = regexp.MustCompile(`\{(\w+)\}`)

// handleAuth は、ログインやログアウトなどの手続き (/internal/auth/*) を、echo のルーターに登録する (設計書 9.1、#1606)。
// mux のときと同じく、セッションの Cookie を読み、状態を変える POST では Origin を確認する (設計書 9.5)。
// GET は RequireSameOrigin を素通りするので、状態を返すものと IdP や記録先から戻るリダイレクトは、Origin を確認せずに受け付ける。
func handleAuth(router *echo.Echo, session func(http.Handler) http.Handler, routes sessionRoutes) {
	sameOrigin := func(next http.Handler) http.Handler { return session(httpserver.RequireSameOrigin(next)) }
	handleSessionRoutes(router, sameOrigin, routes, "auth")
}

// publicAPI は、/api の下の端点を登録するのに使うもの。
type publicAPI struct {
	apiTokens    *auth.APITokens
	iptvFeeds    *auth.Feeds
	urlGate      *settings.URLGate
	authorizer   *streamapi.Authorizer
	opener       streamapi.ServiceOpener
	logos        streamapi.LogoFetcher
	streams      *streamapi.StreamCounter
	streamLogger *slog.Logger
}

// notFoundOrApp は、echo のルートに当たらないリクエストに答えるハンドラーを返す。/api と /internal の下のパスは 404 にし、
// ほかは画面 (app) を返す (設計書 9.1、#1605)。どちらの下の端点も、echo のルーターで受ける (#1606)。
func notFoundOrApp(app http.Handler) http.Handler {
	compressed := httpserver.Compress(app)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, apiPathPrefix) || strings.HasPrefix(r.URL.Path, internalPathPrefix) {
			http.NotFound(w, r)

			return
		}
		compressed.ServeHTTP(w, r)
	})
}

// compressPlaylist は、kyusu への中継 (relay) のうち、プレイリストの応答だけを圧縮するハンドラーを返す (設計書 7.3)。
// 仮想 HLS のプレイリストは番組の長さに比例して大きくなり、再生している間、繰り返し再取得される。
// セグメントは映像なので縮まない。包まずに、届いた順に流す。
func compressPlaylist(relay http.Handler) http.Handler {
	compressed := httpserver.Compress(relay)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("file") == kyusu.PlaylistName {
			compressed.ServeHTTP(w, r)

			return
		}
		relay.ServeHTTP(w, r)
	})
}

// newStreamRoutes は、映像の配信 (/internal/streams/*) のハンドラーを返す。echo のルーターで受ける (#1606)。どれも、セッションで認可し、
// 流している間も、セッションを確認し直す (設計書 9.5、#2375)。
// 変換せずに流す配信を、streams に数える。EPGStation 互換の配信も、同じものに数える。
// kyusu への中継には、relay の登録簿とトークンを使う。
func newStreamRoutes(
	deps *Deps, authorizer *streamapi.Authorizer, urlGate *settings.URLGate, opener streamapi.ServiceOpener,
	streams *streamapi.StreamCounter, librarySource *filelib.Source, relay *kyusuRelayParts,
) sessionRoutes {
	routes := sessionRoutes{}
	instances, kyusuToken, streamLogger := relay.instances, relay.token, relay.logger
	// ライブ視聴と録画の配信は終わらないので、停止を始めたら打ち切り、待たない。
	// 配信は、認可を通ったものだけを数える。
	// ライブ視聴とバッファの再生の間は、視聴している間だけ録るタイムシフトのために、サービスの視聴が続いていることを記録する (設計書 5.7)。
	// 配信を流し終えたとみなすまで待つ時間は、1 つのリクエストのまま続く TS の配信と、セグメントごとにリクエストが来る HLS の配信で分ける。
	watches := timeshift.NewWatches(deps.DB, deps.Clock, streamLogger)
	liveWatch := func(id string) (int64, bool) {
		serviceID, err := strconv.ParseInt(id, 10, 64)

		return serviceID, err == nil
	}
	bufferWatch := func(id string) (int64, bool) {
		serviceID, _, ok := kyusu.ParseTimeshiftID(id)

		return serviceID, ok
	}
	routes.add(http.MethodGet, "/internal/streams/services/:id", httpserver.StopOnShutdown(authorizer.SessionStream(
		watches.Track(liveWatch, timeshift.StreamLinger, streams.Count(streamapi.StreamKindLive,
			// 画面のプレイヤーに流す中継では、スクランブルされたまま届いていないかを確認する (設計書 7.1、#1517)。
			streamapi.NewLiveHandler(opener, streamLogger).WithScramble(scramble.NewReporter(deps.DB, deps.Clock, streamLogger)))))))
	routes.add(http.MethodGet, "/internal/streams/services/:id/data-broadcast", httpserver.StopOnShutdown(authorizer.SessionStream(
		streams.Count(streamapi.StreamKindDataBroadcast, streamapi.NewDataBroadcastHandler(opener, streamLogger)))))
	// サーバー側でのトランスコードは、インスタンスの登録簿で検索した kyusu にプロキシする (設計書 7.3)。
	routes.add(http.MethodGet, "/internal/streams/services/:id/hls/:preset/:audio/:file",
		authorizer.SessionStream(watches.Track(liveWatch, timeshift.SegmentLinger, compressPlaylist(kyusu.NewRelay(instances, kyusuToken, streamLogger)))))
	routes.add(http.MethodGet, "/internal/streams/recordings/:id/hls/:preset/:audio/:file",
		authorizer.SessionStream(compressPlaylist(kyusu.NewRecordingRelay(instances, kyusuToken, streamLogger))))
	routes.add(http.MethodGet, "/internal/streams/timeshift/:id/hls/:preset/:audio/:file",
		authorizer.SessionStream(watches.Track(bufferWatch, timeshift.SegmentLinger, compressPlaylist(kyusu.NewTimeshiftRelay(instances, kyusuToken, streamLogger)))))
	routes.add(http.MethodGet, "/internal/streams/library/:id/hls/:preset/:audio/:file",
		authorizer.SessionStream(compressPlaylist(kyusu.NewLibraryRelay(instances, kyusuToken, streamLogger))))
	// ライブラリのファイルは、このインスタンスに設定したライブラリのものだけ流せる (設計書 5.8)。
	routes.add(http.MethodGet, "/internal/streams/library/:id", httpserver.StopOnShutdown(authorizer.SessionStream(
		streams.Count(streamapi.StreamKindLibrary, streamapi.NewLibraryHandler(librarySource, streamLogger)))))
	// 録画型の再生元のデータ放送は、映像の配信から、データ放送の描画に要るパケットだけを流す (設計書 7.4、#2270)。
	routes.add(http.MethodGet, "/internal/streams/library/:id/data-broadcast", httpserver.StopOnShutdown(authorizer.SessionStream(
		streams.Count(streamapi.StreamKindDataBroadcast, streamapi.NewVODDataBroadcastHandler(streamapi.NewLibraryHandler(librarySource, streamLogger))))))
	// 録画は、このインスタンスにマウントしたプールのものだけ流せる。
	routes.add(http.MethodGet, "/internal/streams/recordings/:id", httpserver.StopOnShutdown(authorizer.SessionStream(
		streams.Count(streamapi.StreamKindRecording, streamapi.NewRecordingHandler(deps.DB, storeOf(deps.Config), urlGate, streamLogger, 0)))))
	routes.add(http.MethodGet, "/internal/streams/recordings/:id/data-broadcast", httpserver.StopOnShutdown(authorizer.SessionStream(
		streams.Count(streamapi.StreamKindDataBroadcast, streamapi.NewVODDataBroadcastHandler(streamapi.NewRecordingHandler(deps.DB, storeOf(deps.Config), urlGate, streamLogger, 0))))))
	// タイムシフトのバッファは、このインスタンスにタイムシフトのディレクトリを設定したときだけ流せる (設計書 7.2)。
	routes.add(http.MethodGet, "/internal/streams/timeshift/:id", httpserver.StopOnShutdown(authorizer.SessionStream(
		watches.Track(liveWatch, timeshift.StreamLinger, streams.Count(streamapi.StreamKindTimeshift, streamapi.NewTimeshiftHandler(deps.DB, storeOf(deps.Config), streamLogger, 0))))))
	routes.add(http.MethodGet, "/internal/streams/timeshift/:id/data-broadcast", httpserver.StopOnShutdown(authorizer.SessionStream(
		streams.Count(streamapi.StreamKindDataBroadcast, streamapi.NewVODDataBroadcastHandler(streamapi.NewTimeshiftHandler(deps.DB, storeOf(deps.Config), streamLogger, 0))))))
	// 画質を上げる前に回線の余裕を確認する、プローブのデータ (設計書 7.3、#1513)。配信ではないので、streams に数えない。
	routes.add(http.MethodGet, streamapi.ProbePath, authorizer.SessionStream(streamapi.NewProbeHandler(deps.Clock)))
	// インポートした録画の、TS 以外のファイルも、このインスタンスにマウントしたプールのものだけ流せる (設計書 6.3)。
	routes.add(http.MethodGet, "/internal/streams/recordings/:id/files/:file", httpserver.StopOnShutdown(authorizer.SessionStream(
		streams.Count(streamapi.StreamKindRecording, streamapi.NewOtherFileHandler(deps.DB, storeOf(deps.Config), streamLogger)))))

	return routes
}

// kyusuRelayParts は、tenban が kyusu にプロキシするときに使うもの。
type kyusuRelayParts struct {
	// instances は、インスタンスの登録簿。
	instances *kyusu.LastKnownInstances
	// token は、kyusu へのリクエストに付けるトークン。
	token  *kyusu.Token
	logger *slog.Logger
}

// newKyusuRelayParts は kyusuRelayParts を返す。DB に届かない間は、最後に引けた登録簿で中継を続ける (#1084)。
func newKyusuRelayParts(deps *Deps, logger *slog.Logger) (*kyusuRelayParts, error) {
	token, err := kyusu.NewToken(deps.Config.Auth.SecretKey.Value())
	if err != nil {
		return nil, err
	}
	instances := kyusu.NewLastKnownInstances(registry.New(deps.DB, deps.Clock, deps.InstanceID), deps.Clock, logger)

	return &kyusuRelayParts{instances: instances, token: token, logger: logger}, nil
}

// handleSignedStreams は、外部プレイヤーに渡す署名付き URL の配信 (/api/streams/*) を、echo のルーターに登録する (設計書 7.6、9.6、#1605、#1606)。
// 署名だけで認可し、セッションは見ない。画面のプレイヤーではないので、スクランブルの判定 (設計書 7.1) と、
// 視聴している間だけ録るタイムシフトの記録 (設計書 5.7) には数えない。変換せずに流すので、streams には数える。
// 配信のハンドラーは、ほかの配信と共有するので、ロガーを渡したまま包む。:id は、包んだハンドラーに r.PathValue("id") で渡る。
func handleSignedStreams(
	router *echo.Echo, deps *Deps, authorizer *streamapi.Authorizer, urlGate *settings.URLGate, opener streamapi.ServiceOpener,
	streams *streamapi.StreamCounter, streamLogger *slog.Logger,
) {
	live := echo.WrapHandler(httpserver.StopOnShutdown(authorizer.Signed(
		streams.Count(streamapi.StreamKindLive, streamapi.NewLiveHandler(opener, streamLogger)))))
	recording := echo.WrapHandler(httpserver.StopOnShutdown(authorizer.Signed(
		streams.Count(streamapi.StreamKindRecording, streamapi.NewRecordingHandler(deps.DB, storeOf(deps.Config), urlGate, streamLogger, 0)))))
	// http.ServeMux の GET のパターンは HEAD にも答えたので、HEAD のルートも登録する。
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		router.Add(method, stream.SignedPathPrefix+"services/:id", live, httpserver.Component("stream"))
		router.Add(method, stream.SignedPathPrefix+"recordings/:id", recording, httpserver.Component("stream"))
	}
}

// registerFallbacks は、tenban が DB に届かずに、キャッシュした結果を使った回数を、種類ごとに /metrics に出す (設計書 11.3、#1084)。
func registerFallbacks(deps *Deps, used map[string]func() int64) {
	for kind, count := range used {
		deps.Metrics.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{
			Namespace: metrics.Namespace, Name: "tenban_database_fallbacks_total",
			Help:        "Number of times tenban used a cached result because the database was unreachable.",
			ConstLabels: prometheus.Labels{kindLabel: kind},
		}, func() float64 { return float64(count()) }))
	}
}

// newMediaRoutes は、画像と実況の過去ログ (/internal/media/*) のハンドラーを返す。echo のルーターで受ける (#1606)。
// 画像と過去ログは、セッションで認可する。状態を変える POST と、WebSocket の接続は、ほかのオリジンからは受け付けない。
func newMediaRoutes(
	deps *Deps, logger *slog.Logger, authorizer *streamapi.Authorizer, logos streamapi.LogoFetcher,
	jikkyoTable *jikkyo.Table, jikkyoClient *jikkyoclient.Client, sessions *auth.Sessions, urlGate *settings.URLGate, libraries *libraryParts,
) sessionRoutes {
	routes := sessionRoutes{}
	streamLogger := logger.With(slog.String("component", "stream"))
	// Deps と互いだけで組めるハンドラーは、wire で組む (#1607)。組み方は mediahandlers.go に置く。
	handlers := newMediaHandlers(deps, logger, urlGate)
	// サービスのロゴは、チューナーサーバーから取ってプロキシする。
	routes.add(http.MethodGet, "/internal/media/services/:id/logo", authorizer.Session(streamapi.NewLogoHandler(logos, servicelogo.NewStore(deps.DB), streamLogger)))
	// ユーザーのアイコンは、IdP から取ってプロキシする (#778)。
	routes.add(http.MethodGet, "/internal/media/users/:id/avatar",
		authorizer.Session(handlers.avatars))
	// 見たいリストの作品の画像は、記録先が示した URL から取ってプロキシする (#1235)。
	routes.add(http.MethodGet, "/internal/media/anime-works/:destination/:workId/image", authorizer.Session(handlers.animeImages))
	// フォロー中のユーザーのアバターも、記録先が示した URL から取ってプロキシする (#1372)。
	routes.add(http.MethodGet, "/internal/media/anime-following/:destination/:username/avatar",
		authorizer.Session(http.HandlerFunc(handlers.animeImages.ServeFollowingAvatar)))
	// 録画の代表画像とプレビュー画像も、このインスタンスにマウントしたプールのものだけ配信できる。
	routes.add(http.MethodGet, "/internal/media/recordings/:id/:file",
		authorizer.Session(handlers.thumbnails))
	// 録画をダウンロードした TS と組で使う、TvtPlay の CM のチャプターのファイル (#1737)。
	routes.add(http.MethodGet, "/internal/media/recordings/:id/"+tvtplay.ChapterFileName,
		authorizer.Session(handlers.tvtplay))
	// 録画の時間帯の実況の過去ログは、過去ログ API から取ってプロキシする (設計書 7.4)。
	jikkyoComments := jikkyoapi.NewCommentsHandler(deps.DB, jikkyoTable, jikkyoClient, deps.Clock, logger.With(slog.String("component", "jikkyo")))
	routes.add(http.MethodGet, "/internal/media/recordings/:id/"+jikkyoapi.CommentsFileName, authorizer.Session(httpserver.Compress(jikkyoComments)))
	// ライブラリのファイルの過去ログも、TS から読んだ局と時間帯で、同じくプロキシする (設計書 5.8)。
	routes.add(http.MethodGet, "/internal/media/library/:id/"+jikkyoapi.CommentsFileName,
		authorizer.Session(httpserver.Compress(jikkyoapi.NewLibraryCommentsHandler(jikkyoComments, libraries.source))))
	// ライブラリのファイルの代表画像とプレビュー画像も、データディレクトリから配信する (設計書 5.8)。
	routes.add(http.MethodGet, "/internal/media/library/:id/:file",
		authorizer.Session(filelib.NewImageHandler(libraries.source, libraries.indexer, streamLogger)))
	// 同じエピソードの別の放送の過去ログも、過去ログ API から取ってプロキシする (#1361)。
	// 上映会のコメント (NICOLOG) も、tenban が取得してプロキシする (#1363)。
	routes.add(http.MethodGet, "/internal/media/recordings/:id/"+jikkyoapi.NicologCommentsFileName, authorizer.Session(httpserver.Compress(jikkyoapi.NewNicologCommentsHandler(jikkyoComments,
		nicolog.NewClient(&nicolog.Options{HTTPClient: nicolog.NewHTTPClient(deps.Network), URL: ""})))))
	routes.add(http.MethodGet, "/internal/media/recordings/:id/"+jikkyoapi.OtherCommentsFileName, authorizer.Session(httpserver.Compress(jikkyoapi.NewOtherCommentsHandler(jikkyoComments))))
	// ライブの実況のコメントは、tenban が NX-Jikkyo との間をプロキシする (設計書 7.4)。視聴者の IP アドレスを第三者に渡さないためである。
	routes.add(http.MethodGet, echoPattern(jikkyoapi.LivePath), httpserver.RequireSameOriginUpgrade(jikkyoapi.NewLiveHandler(&jikkyoapi.LiveOptions{
		Pool: deps.DB, Table: jikkyoTable, Client: jikkyoClient, Relay: jikkyo.NewRelay(jikkyoClient),
		Sessions: func(ctx context.Context, sessionID uuid.UUID) (bool, error) {
			return sessions.Usable(ctx, deps.DB, sessionID)
		},
		Secret: deps.Config.Auth.SecretKey.Value(), Clock: deps.Clock, Logger: logger.With(slog.String("component", "jikkyo")), RevalidateInterval: 0,
	})))
	// データ放送の文書の双方向の通信は、管理者が有効にしたときだけ、tenban がプロキシする (#501、設計書 7.4)。
	// 外部へ送るのは、ログイン中のユーザーの操作に限るので、セッションでだけ受け付け、ほかのオリジンからは受け付けない。
	routes.add(http.MethodPost, databroadcastapi.RequestPath, httpserver.RequireSameOrigin(handlers.dataBroadcast.RequestHandler()))
	routes.add(http.MethodPost, databroadcastapi.ConnectivityPath, httpserver.RequireSameOrigin(handlers.dataBroadcast.ConnectivityHandler()))
	// キャプチャは、データディレクトリに置く (設計書 5.6、7.5)。受け取るのは状態を変えるので、ほかのオリジンからは受け付けない。
	routes.add(http.MethodPost, "/internal/media/captures", httpserver.RequireSameOrigin(handlers.captureUpload))
	routes.add(http.MethodGet, "/internal/media/captures/:id", handlers.captureImage)

	return routes
}

// handleOAuth は、MCP のクライアントにトークンを発行する認可サーバーのエンドポイント (#963、設計書 9.9) と、
// MCP サーバー (/mcp、#964、設計書 9.10) を、echo のルーターに登録する (#1606)。どれもセッションの Cookie を使わない。
// 同意は、ログインした後の GraphQL で行う。MCP のツールは、ログイン中のユーザーとして、クエリの本文を受け付ける内部の GraphQL のハンドラー (graph.Handlers.Internal) で操作する。
// メソッドの違うリクエストは、http.ServeMux のときと同じく、405 にせずに画面のハンドラー (notFound) に渡す。
func handleOAuth(router *echo.Echo, server *oauth.Server, graphQL http.Handler, logger *slog.Logger) {
	oauthLogger := logger.With(slog.String("component", "oauth"))
	get := func(path string, handler http.Handler) {
		// http.ServeMux の GET のパターンは HEAD にも答えたので、HEAD のルートも登録する。
		router.GET(path, echo.WrapHandler(handler), httpserver.Component("oauth"))
		router.HEAD(path, echo.WrapHandler(handler), httpserver.Component("oauth"))
	}
	get(oauth.MetadataPath, server.MetadataHandler(oauthLogger))
	get(oauth.ProtectedResourceMetadataPath, server.ProtectedResourceMetadataHandler(oauthLogger))
	get(oauth.AuthorizePath, server.AuthorizeHandler(oauthLogger))
	router.POST(oauth.ExchangePath, echo.WrapHandler(server.TokenHandler(oauthLogger)), httpserver.Component("oauth"))
	router.POST(oauth.RevokePath, echo.WrapHandler(server.RevokeHandler(oauthLogger)), httpserver.Component("oauth"))
	mcpHandler, err := mcpserver.NewHandler(server, graphQL, graph.Schema(), logger.With(slog.String("component", "mcp")))
	if err != nil {
		// ツールの GraphQL の操作は、ソースに書いた固定のものなので、ここで失敗するのはプログラムの誤り。テストで防ぐ。
		panic(err)
	}
	router.Any(oauth.ResourcePath, echo.WrapHandler(mcpHandler), httpserver.Component("mcp"))
}

// streamParts は、tenban が変換せずに流している配信を数える部品と、tenban を止める前に、視聴者がつなぎ直すのを待つ部品 (#1085)。
type streamParts struct {
	streams *streamapi.StreamCounter
	drainer *streamapi.Drainer
}

// newStreamCounter は、tenban が変換せずに流している配信を数える StreamCounter を返し、その数を種類ごとに /metrics に出す (設計書 11.3)。
// kyusu への中継は、kyusu が kotatsu_kyusu_sessions で数えるので、ここでは数えない。
func newStreamCounter(deps *Deps) *streamapi.StreamCounter {
	streams := streamapi.NewStreamCounter()
	for _, kind := range streamapi.StreamKindValues() {
		deps.Metrics.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Namespace: metrics.Namespace, Name: "tenban_streams", Help: "Number of responses that tenban is streaming without transcoding on this instance.",
			ConstLabels: prometheus.Labels{kindLabel: string(kind)},
		}, func() float64 { return float64(streams.Streams(kind)) }))
	}

	return streams
}

const (
	// internalPathPrefix は、画面がセッションの Cookie で使う端点と、内部の通信の端点のパスの先頭 (設計書 9.1、#1605)。
	internalPathPrefix = "/internal/"
	// apiPathPrefix は、前段の認証のプロキシから外す、ブラウザ以外から叩く端点のパスの先頭 (設計書 9.1、#1605)。
	apiPathPrefix = "/api/"
	// epgstationPathPrefix は、EPGStation 互換の API のベース URL のパス。クライアントは、この後ろに /api/... を付けて呼ぶ (#431)。
	epgstationPathPrefix = apiPathPrefix + "epgstation/"
	// calendarPathPrefix は、予約の iCalendar のパスの先頭。パスに購読用の URL の秘密の値を含む (#1255)。
	calendarPathPrefix = calendarapi.PathPrefix
	// iptvPathPrefix は、ライブ視聴の M3U と番組表の XMLTV のパスの先頭。パスに配信の URL の秘密の値を含む (#1324)。
	iptvPathPrefix = iptvapi.PathPrefix
)

// traceable は、リクエストをトレースに残してよいかを返す。予約の iCalendar と IPTV の配信はパスに秘密の値を含むので、
// トレースの属性 (URL のパス) に残さないよう、トレースしない。
// ServeMux は、整っていないパス (//api//calendar/... など) を、整えたパスへのリダイレクトで返すので、そのリクエストも外せるよう、
// パスを整えてから比較する。
func traceable(r *http.Request) bool {
	cleaned := path.Clean("/"+r.URL.Path) + "/"

	return !strings.HasPrefix(cleaned, calendarPathPrefix) && !strings.HasPrefix(cleaned, iptvPathPrefix)
}

// jobAdminOf は、管理者向けのジョブの画面 (#1279) に使う River のクライアントを返す。なければ nil を返す。
// nil のポインタを interface に入れると nil と比較できなくなるので、ここで分ける。
func jobAdminOf(deps *Deps) graph.JobAdmin {
	if deps.Jobs == nil {
		return nil
	}

	return deps.Jobs
}

// handleCalendar は、予約の iCalendar (#1255、設計書 9.8) を、echo のルーターに登録する (#1606)。
// カレンダーのアプリは Cookie を送れないので、パスの秘密の値だけで認証する。
func handleCalendar(router *echo.Echo, deps *Deps, feeds *auth.Feeds) {
	h := calendarapi.NewHandler(feeds, query.New(deps.DB), deps.Clock)
	// http.ServeMux の GET のパターンは HEAD にも答えたので、HEAD のルートも登録する。
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		router.Add(method, calendarapi.Route, h.Serve, httpserver.Component("calendar"))
	}
}

// tunerUses は、tenban がチューナーサーバーを使う先ごとの口。チューナーサーバーを設定していなければ、どれも nil。
// nil のポインタを interface に入れると nil と比較できなくなるので、設定していなければ interface のまま nil にする。
type tunerUses struct {
	opener   streamapi.ServiceOpener
	logos    streamapi.LogoFetcher
	channels stream.ChannelOpener
	// logs は、チューナーサーバーのログとバージョンを読む (#1521)。チューナーサーバーを設定していなければ nil。
	logs logreport.TunerServer
}

// newTunerUses は、映像の配信 (設計書 7.2、7.6、9.6) と、チャンネルの調査 (#830) と、ロゴに使うチューナーサーバーの口を返す。
func newTunerUses(ctx context.Context, deps *Deps, logger *slog.Logger) (*tunerUses, error) {
	uses := &tunerUses{opener: nil, logos: nil, channels: nil, logs: nil}
	if !deps.Config.Tuner.UsesTunerServer() {
		return uses, nil
	}
	client, err := newTunerClient(ctx, deps, logger)
	if err != nil {
		return nil, err
	}
	uses.opener, uses.logos, uses.channels = client, client, client
	// ログの画面で、チューナーサーバーのログとバージョンを読む (#1521)。
	if logs, ok := client.(logreport.TunerServer); ok {
		uses.logs = logs
	}

	return uses, nil
}

// handleIPTV は、ライブ視聴の M3U と番組表の XMLTV (#1324、設計書 9.8) と、そこから参照するストリームとロゴを mux に登録する。
// IPTV のクライアントは Cookie を送れないので、パスの秘密の値だけで認証する。ストリームは、EPGStation 互換の API と同じく無変換の TS にする。
func handleIPTV(
	router *echo.Echo, deps *Deps, feeds *auth.Feeds, gate iptvapi.URLGate, opener streamapi.ServiceOpener, logos streamapi.LogoFetcher,
	streams *streamapi.StreamCounter, logger *slog.Logger,
) {
	h := iptvapi.NewHandler(feeds, gate, query.New(deps.DB), deps.Clock, func(r *http.Request) string { return clientInfo(r).Origin() })
	// 配信とロゴのハンドラーは、ほかの配信と共有するので、ロガーを渡したまま包む。:id は、包んだハンドラーに r.PathValue("id") で渡る。
	iptvLogger := logger.With(slog.String("component", "iptv"))
	// echo の Group にミドルウェアを掛けると、見つからないパスを受けるルートも足されて、ほかのパスが mux に届かなくなる。
	// そのため、ルートごとにミドルウェアを掛ける。
	middlewares := []echo.MiddlewareFunc{httpserver.Component("iptv"), h.Authenticate}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		router.Add(method, iptvapi.PlaylistRoute, h.Playlist, middlewares...)
		router.Add(method, iptvapi.GuideRoute, h.Guide, middlewares...)
		router.Add(method, iptvapi.StreamRoute, echo.WrapHandler(
			streams.Count(streamapi.StreamKindLive, httpserver.StopOnShutdown(h.StopWhenRevoked(streamapi.NewLiveHandler(opener, iptvLogger))))), middlewares...)
		router.Add(method, iptvapi.LogoRoute, echo.WrapHandler(streamapi.NewLogoHandler(logos, servicelogo.NewStore(deps.DB), iptvLogger)), middlewares...)
	}
}

// handleEPGStationAPI は、EPGStation 互換の読み取り専用 API (/api/epgstation/api/*) を、echo のルーターに登録する (#431、設計書 9.1、#1606)。
// セッションの Cookie は使わず、API トークン (Bearer) だけで認証する (設計書 9.8)。トークンがなければ 401 を返す。
// ハンドラーは net/http のまま包み、:id は r.PathValue("id") で渡る。用意していない API も、認証を通してから 404 にする。
func handleEPGStationAPI(
	router *echo.Echo, deps *Deps, tokens *auth.APITokens, urlGate *settings.URLGate, opener streamapi.ServiceOpener, logos streamapi.LogoFetcher,
	streams *streamapi.StreamCounter, streamLogger *slog.Logger,
) {
	h := epgstationapi.New(deps.DB, storeOf(deps.Config), deps.Clock, streamLogger)
	// 管理者が有効にしている間だけ提供する (#1769)。無効の間は、API があることを通知しないよう、トークンを確認する前に 404 を返す。
	protect := func(next http.Handler) echo.HandlerFunc {
		return echo.WrapHandler(epgstationapi.RequireEnabled(urlGate,
			epgstationapi.JSONErrors(tokens.BearerMiddleware(auth.RequirePermission(domain.PermissionWatch)(next)))))
	}
	prefix := epgstationPathPrefix + "api/"
	routes := map[string]http.Handler{
		"version":           httpserver.Compress(http.HandlerFunc(h.Version)),
		"config":            httpserver.Compress(http.HandlerFunc(h.Config)),
		"channels":          httpserver.Compress(http.HandlerFunc(h.Channels)),
		"channels/:id/logo": streamapi.NewLogoHandler(logos, servicelogo.NewStore(deps.DB), streamLogger),
		"schedules":         httpserver.Compress(http.HandlerFunc(h.Schedules)),
		// mode は、EPGStation のエンコードの設定の番号。Kotatsu は無変換の TS だけを返すので、読まない。
		// 開いたままのライブの TS も、管理者が無効にしたか、トークンを取り消したら止める (#1769)。
		"streams/live/:id/m2ts": streams.Count(streamapi.StreamKindLive, httpserver.StopOnShutdown(
			epgstationapi.StopWhenRevoked(urlGate, tokens, streamapi.NewLiveHandler(opener, streamLogger)))),
		"recorded":     httpserver.Compress(http.HandlerFunc(h.Recorded)),
		"recorded/:id": httpserver.Compress(http.HandlerFunc(h.RecordedItem)),
		// 動画とサムネイルは、録画の ID を読み替えて、録画の配信と代表画像の配信につなぐ。動画は、録画中でも Range に答える (#3348)。
		// 開いたままの動画も、ライブの TS と同じく、管理者が無効にしたか、トークンを取り消したら止める (#2375)。
		"videos/:id": streams.Count(streamapi.StreamKindRecording, httpserver.StopOnShutdown(epgstationapi.StopWhenRevoked(urlGate, tokens,
			h.WithRecording(epgstationapi.WithDownload(streamapi.NewRecordingHandler(deps.DB, storeOf(deps.Config), urlGate, streamLogger, 0).WithRangesInProgress()), "")))),
		"thumbnails/:id": h.WithRecording(thumbnail.NewImageHandler(deps.DB, storeOf(deps.Config), streamLogger), thumbnail.ThumbnailFileName),
	}
	for path, handler := range routes {
		// http.ServeMux の GET のパターンは HEAD にも答えたので、HEAD のルートも登録する。
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			router.Add(method, prefix+path, protect(handler), httpserver.Component("stream"))
		}
	}
	router.Any(prefix+"*", protect(http.NotFoundHandler()), httpserver.Component("stream"))
}

// errSecretKeyRequired は、tenban、nekonote、kyusu か、EDCB を使う nabe を、アプリの秘密キーなしで起動しようとしたことを表す。
var errSecretKeyRequired = errors.New("auth.secret_key (KOTATSU_AUTH_SECRET_KEY) is required to run tenban, nekonote, kyusu, and nabe with EDCB; " +
	"set a random string of at least 32 bytes, e.g. the output of `openssl rand -base64 48`")

// clientInfo は、リクエストの送信元を返す。リバースプロキシを経由したときは、信頼済みのプロキシが伝えた値にする。
func clientInfo(r *http.Request) *auth.ClientInfo {
	info := &auth.ClientInfo{UserAgent: clientinfo.UserAgent(r), SourceIP: netip.Addr{}, Host: r.Host, Secure: r.TLS != nil}
	if client := clientinfo.From(r.Context()); client != nil {
		info.SourceIP, info.Host, info.Secure = client.IP, client.Host, client.Secure
	}

	return info
}

// runRoles は roles を並行に動かす。どれかが失敗すると、残りも止める。
func runRoles(ctx context.Context, logger *slog.Logger, deps *Deps, roles []*Role) error {
	eg, ctx := errgroup.WithContext(ctx)
	for _, role := range roles {
		eg.Go(func() error {
			return role.Run(ctx, logger.With(slog.String("role", role.DisplayName())), deps)
		})
	}

	return eg.Wait()
}

// closePool は pool を閉じる。テストで差し替えた OpenDatabase は nil を返すことがある。
func closePool(pool *pgxpool.Pool) {
	if pool != nil {
		pool.Close()
	}
}

// animeDataClient は、連携先の情報を取得するクライアントを返す。作品 ID の対応は、設定した arm と同じ形の JSON から取り込む (設計書 3.8)。
func animeDataClient(cfg *config.Config, recorder *netactivity.Recorder) *animedata.Client {
	return animedata.NewClient(&animedata.Options{
		HTTPClient: netactivity.NewClient(recorder, netactivity.PurposeAnimeMappings, netactivity.ClientOptions{Transport: nil, Timeout: 0, CheckRedirect: nil}),
		ArmURL:     cfg.AnimeLinking.ArmURL.Value(),
	})
}

// storeOf は、設定のプールと、データディレクトリを使う kago.Store を返す。
func storeOf(cfg *config.Config) *kago.Store {
	return kago.NewOrdered(cfg.Storage.Pools, cfg.Storage.PoolOrder, nil).WithDataDir(cfg.Storage.DataDir).WithTimeshiftDir(cfg.Storage.TimeshiftDir)
}

// verificationLimit は、パスワードを同時に確認する数の上限を、CPU の数と DB の接続の上限から返す (#2377)。
// DB がなければ (テストなど)、0 を返し、Logins の既定 (CPU の数) に任せる。
func verificationLimit(db *pgxpool.Pool) int {
	if db == nil {
		return 0
	}

	return auth.DefaultVerificationLimit(runtime.NumCPU(), db.Config().MaxConns)
}
