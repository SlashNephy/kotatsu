package graph

import (
	"context"
	"encoding/json"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/extension"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/SlashNephy/kotatsu/internal/infra/jikkyoclient"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/infra/medialib"
	"github.com/SlashNephy/kotatsu/internal/infra/update"
	"github.com/SlashNephy/kotatsu/internal/lib/clientinfo"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
	"github.com/SlashNephy/kotatsu/internal/usecase/animerecord"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/capture"
	"github.com/SlashNephy/kotatsu/internal/usecase/drama"
	"github.com/SlashNephy/kotatsu/internal/usecase/dramarecord"
	"github.com/SlashNephy/kotatsu/internal/usecase/filelib"
	"github.com/SlashNephy/kotatsu/internal/usecase/google"
	"github.com/SlashNephy/kotatsu/internal/usecase/jikkyo"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
	"github.com/SlashNephy/kotatsu/internal/usecase/library"
	"github.com/SlashNephy/kotatsu/internal/usecase/logreport"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
	"github.com/SlashNephy/kotatsu/internal/usecase/oauth"
	"github.com/SlashNephy/kotatsu/internal/usecase/player"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
	"github.com/SlashNephy/kotatsu/internal/usecase/scramble"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
	"github.com/SlashNephy/kotatsu/internal/usecase/thumbnail"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
	"github.com/SlashNephy/kotatsu/internal/usecase/webhook"
	"github.com/SlashNephy/kotatsu/internal/usecase/webpush"
	"github.com/SlashNephy/kotatsu/internal/web/graph/generated"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

const (
	// DefaultMaxDepth と DefaultMaxComplexity は、クエリの深さと複雑度の上限 (設計書 9.1)。
	// 画面が使うクエリが収まり、入れ子の深い悪意あるクエリを拒める値にする (付録 A)。
	DefaultMaxDepth      = 12
	DefaultMaxComplexity = 1000
	// MaxQueryTokens は、クエリの字句 (名前や括弧など) の数の上限 (設計書 9.1)。画面が使うクエリは、最も大きいもので 300 ほど。
	MaxQueryTokens = 2000
	// DefaultHeartbeatInterval は、heartbeat の subscription で時刻を送る間隔。
	// リバースプロキシの無通信のタイムアウト (60 秒が多い) より短くする。
	DefaultHeartbeatInterval = 30 * time.Second
	// heavyFieldComplexity は、番組の検索や番組表のような重いフィールドの複雑度。DefaultMaxComplexity の中に 3 つまでしか並べられない。
	heavyFieldComplexity = 300
	// siteSearchListComplexity は、ヘッダーの検索 (siteSearch) で、ルールと予約を探すフィールドの複雑度。DefaultMaxComplexity の中に 13 個までしか並べられない。
	// 画面は番組、録画、ルール、予約を 1 回でまとめて探すので、heavyFieldComplexity で数えると、画面のクエリが上限を超える。
	siteSearchListComplexity = 75
	// maxBodyBytes は、リクエストの本文の大きさの上限。
	maxBodyBytes = 1 << 20
)

// Options は Handler の設定。0 の項目は既定値にする。
type Options struct {
	DB *pgxpool.Pool
	// Recorder は、ルールや予約の変更を残す監査ログ。nil なら DB に記録する。
	Recorder audit.Recorder
	// SecondFactors は、第二要素の登録と削除に使う。nil なら、第二要素の操作は内部のエラーにする。
	SecondFactors *auth.SecondFactors
	// Passkeys は、パスキーの一覧、名前の変更、削除に使う。nil なら、パスキーの操作は内部のエラーにする。
	Passkeys *auth.Passkeys
	// APITokens は、読み取り専用の API トークンを発行する (#431)。nil なら、API トークンを扱わない。
	APITokens *auth.APITokens
	// CalendarFeeds は、予約を iCalendar で購読する URL を発行する (#1255)。nil なら、購読用の URL を扱わない。
	CalendarFeeds *auth.Feeds
	// IPTVFeeds は、ライブ視聴の M3U と番組表の XMLTV を配信する URL を発行する (#1324)。nil なら、その URL を扱わない。
	IPTVFeeds *auth.Feeds
	// OAuth は、MCP のクライアントにトークンを発行する認可サーバー (#963)。nil なら、同意の操作を扱わない。
	OAuth *oauth.Server
	// Players は、再生中のプレイヤーを扱う (#459)。nil なら、プレイヤーを扱わない。
	Players *player.Service
	// UserAdmin は、管理者によるユーザーの管理に使う。nil なら、ユーザーの管理は内部のエラーにする。
	UserAdmin *auth.UserAdmin
	// Passwords は、ログイン中のユーザーがパスワードを変えるのに使う。nil なら、内部のエラーにする。
	Passwords *auth.Passwords
	// Sessions は、ログイン中のユーザーのセッションの一覧と失効に使う。nil なら、内部のエラーにする。
	Sessions *auth.Sessions
	// URLUsers は、署名付き URL を発行したユーザーの、キャッシュした認可の結果を忘れるのに使う (#1084)。nil なら、何もしない。
	URLUsers *auth.URLUsers
	// Settings は、全体の設定を変えるのに使う。nil なら、Recorder と Clock で作る。
	Settings *settings.Store
	// Webhooks は、Webhook の管理に使う。nil なら、Webhook の操作は内部のエラーにする。
	Webhooks *webhook.Store
	// WebPush は、Web Push の購読に使う。nil なら、Web Push の操作は内部のエラーにする。
	WebPush *webpush.Service
	// StreamSigner は、外部プレイヤー用の映像の URL に署名する。nil なら、URL の発行は内部のエラーにする。
	StreamSigner *stream.Signer
	// KyusuRates は、kyusu がライブ視聴のセッションの上流の TS を数えた内訳を取得する (#2665)。nil なら、session を渡した liveStreamRates は失敗する。
	KyusuRates *kyusu.RatesClient
	// ChannelInspector は、物理チャンネルの TS を調査する (#830)。nil なら、inspectChannel は失敗する。
	ChannelInspector *stream.ChannelInspector
	// JikkyoTable と JikkyoClient は、サービスの実況のチャンネルを検索するのに使う。どちらかが nil なら、実況のチャンネルは null にする。
	JikkyoTable  *jikkyo.Table
	JikkyoClient *jikkyoclient.Client
	// Changes は、ロール間の変更の通知を、subscription で通知するのに使う。nil なら、変更の subscription は内部のエラーにする。
	Changes Changes
	// Pools は、保存先プールの ID からマウント先への対応。システムの状態で示す。
	Pools map[string]string
	// DataDir は、データディレクトリ。
	DataDir string
	// Libraries は、ファイラーで見せるライブラリ (設計書 5.8)。nil なら、ライブラリはない。
	Libraries *medialib.Set
	// LibrarySource は、ライブラリのファイルを開き、インデックスを作り始める。nil なら、ライブラリのファイルは開けない。
	LibrarySource *filelib.Source
	// LibraryJobs は、ライブラリのファイルの画像を作るジョブと、CM の区間を見分けるジョブを入れる。nil なら、入れない。
	LibraryJobs filelib.JobInserter
	// TimeshiftDir は、タイムシフトのバッファを置くディレクトリ。空なら、タイムシフトのチャンネルを設定できない。
	TimeshiftDir string
	// Captions は、字幕の自動生成の設定 (#1682)。モデルの場所を書いているかを、モデルの画面に出す。nil なら書いていないとみなす。
	Captions *config.Captions
	// FreeSpace は、保存先プールの空き容量を取得する。nil なら、ファイルシステムに問い合わせる。
	FreeSpace kago.FreeSpaceFunc
	// AnimeRecords は、見たアニメを Annict と AniList に記録する (#927)。nil なら、記録の操作は内部のエラーにし、プレイヤーの報告は破棄する。
	AnimeRecords *animerecord.Service
	// Google は、Google の OAuth クライアントと Google Drive の接続を扱う (#1902)。nil なら、連携の操作は内部のエラーにする。
	Google *google.Service
	// DramaTokens は、管理者が連携の画面で入れる TMDB のトークン (#1651)。tenban は保存するだけで、TMDB に問い合わせない。
	// nil なら、トークンの操作は内部のエラーにする。
	DramaTokens *drama.Tokens
	// DramaRecords は、見たドラマを Simkl に記録する連携を扱う (#1649)。tenban は、連携と連携を外すときだけ Simkl に問い合わせる。
	// nil なら、連携の操作は内部のエラーにする。
	DramaRecords *dramarecord.Service
	// Jobs は、ジョブを入れる River のクライアント。録画の画像を作り直すのに使う。nil なら、作り直せない。
	Jobs thumbnail.Inserter
	// JobAdmin は、管理者向けにジョブを読み、再試行し、取り消す River のクライアント (#1279)。nil なら、ジョブの画面を使えない。
	JobAdmin JobAdmin
	// TotalSpace は、保存先プールのファイルシステムの容量を取得する。nil なら、ファイルシステムに問い合わせる。
	TotalSpace kago.TotalSpaceFunc
	Clock      clock.Clock
	Logger     *slog.Logger
	// Location は、番組の曜日と時間帯を判定する、表示のタイムゾーン。nil なら UTC。
	Location          *time.Location
	MaxDepth          int
	MaxComplexity     int
	HeartbeatInterval time.Duration
	// Updates は、新しいリリースを確認した結果 (#506)。確認しない設定なら nil。
	Updates Updates
	// Drain は、tenban を止める前に、視聴者につなぎ直してもらう通知 (#1085)。nil なら、通知しない。
	Drain Drain
	// Logs は、直近のログを集める (#1521)。nil なら、logReport は失敗する。
	Logs *logreport.Service
}

// Drain は、tenban を止める前の通知を始めたら閉じるチャネルを返す。*streamapi.Drainer が満たす。
type Drain interface {
	Draining() <-chan struct{}
}

// Schema は、GraphQL のスキーマを返す。MCP のツールの入力の型を作るのに使う (#964)。
func Schema() *ast.Schema {
	var config generated.Config

	return generated.NewExecutableSchema(config).Schema()
}

// Updates は、動いているバージョンより新しいリリースを返す。
type Updates interface {
	Latest() *update.Release
}

// NewHandler は、POST /internal/graphql のハンドラーを返す (設計書 9.1)。
//
// ログイン中のユーザーは、手前のミドルウェア (auth.Sessions.Middleware) が context に入れておく。
// 次のリクエストは、GraphQL の処理に入る前に拒否する。
//
//   - ログインしていないリクエスト (401)
//   - POST 以外のリクエスト (405)。GET でのクエリは、CSRF を防ぐため受け付けない (設計書 9.5)。
//   - Content-Type が application/json でないリクエスト (415)。フォームの送信による CSRF を防ぐ (設計書 9.5)。
//
// subscription は、同じエンドポイントで、Accept: text/event-stream のリクエストに SSE で配信する。
func NewHandler(opts *Options) http.Handler {
	var o Options
	if opts != nil {
		o = *opts
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	if o.Clock == nil {
		o.Clock = new(clock.Real)
	}
	if o.Recorder == nil {
		o.Recorder = audit.NewRecorder(o.Clock)
	}
	if o.Location == nil {
		o.Location = time.UTC
	}
	if o.MaxDepth <= 0 {
		o.MaxDepth = DefaultMaxDepth
	}
	if o.MaxComplexity <= 0 {
		o.MaxComplexity = DefaultMaxComplexity
	}
	if o.HeartbeatInterval <= 0 {
		o.HeartbeatInterval = DefaultHeartbeatInterval
	}

	var config generated.Config
	resolver := &Resolver{
		searchSlots: newSearchSlots(), librarySearchSlots: newSearchSlots(),
		queries: query.New(o.DB),
		db:      o.DB, clock: o.Clock, location: o.Location, heartbeatInterval: o.HeartbeatInterval,
		rules:            rule.NewRules(o.Clock, o.Recorder),
		reservations:     reserve.NewReservations(o.Clock, o.Recorder),
		factors:          o.SecondFactors,
		passkeys:         o.Passkeys,
		apiTokens:        o.APITokens,
		calendarFeeds:    o.CalendarFeeds,
		iptvFeeds:        o.IPTVFeeds,
		oauth:            o.OAuth,
		players:          o.Players,
		userAdmin:        o.UserAdmin,
		passwords:        o.Passwords,
		sessions:         o.Sessions,
		urlUsers:         o.URLUsers,
		streamURLs:       auth.NewStreamURLs(o.DB, o.Clock, o.Recorder, o.URLUsers),
		recorder:         o.Recorder,
		settings:         o.Settings,
		timeshift:        timeshift.NewChannels(o.Clock, o.Recorder),
		animeChannels:    anime.NewChannels(o.Clock, o.Recorder, o.Jobs),
		animeRecords:     o.AnimeRecords,
		dramaOverrides:   drama.NewOverrides(o.Clock, o.Recorder, o.Jobs),
		dramaTokens:      o.DramaTokens,
		dramaRecords:     o.DramaRecords,
		google:           o.Google,
		inbox:            notification.NewInbox(o.Clock),
		webhooks:         o.Webhooks,
		webPush:          o.WebPush,
		streamSigner:     o.StreamSigner,
		kyusuRates:       o.KyusuRates,
		timeshiftRates:   stream.NewTimeshiftRates(stream.NewTimeshiftSource(o.DB, kago.New(o.Pools, o.FreeSpace).WithDataDir(o.DataDir).WithTimeshiftDir(o.TimeshiftDir), 0)),
		liveScramble:     scramble.NewReporter(o.DB, o.Clock, o.Logger),
		channelInspector: o.ChannelInspector,
		jikkyoTable:      o.JikkyoTable,
		jikkyoClient:     o.JikkyoClient,
		logger:           o.Logger,
		changes:          o.Changes,
		pools:            o.Pools,
		freeSpace:        o.FreeSpace,
		jobs:             o.Jobs,
		jobAdmin:         o.JobAdmin,
		totalSpace:       o.TotalSpace,
		store:            kago.New(o.Pools, o.FreeSpace).WithDataDir(o.DataDir).WithTimeshiftDir(o.TimeshiftDir),
		library:          library.New(o.Clock, o.Recorder, kago.New(o.Pools, o.FreeSpace).WithDataDir(o.DataDir), o.Logger),
		captures:         capture.New(kago.New(o.Pools, o.FreeSpace).WithDataDir(o.DataDir), o.Clock, o.Logger, 0),
		updates:          o.Updates,
		drain:            o.Drain,
		logs:             o.Logs,
		dataDir:          o.DataDir,
		libraries:        o.Libraries,
		librarySource:    o.LibrarySource,
		libraryJobs:      o.LibraryJobs,
		captions:         o.Captions,
	}
	if resolver.libraries == nil {
		resolver.libraries = medialib.NewSet(map[string]string{}, []string{}, map[string]string{})
	}
	if resolver.librarySource == nil {
		// ライブラリがないので、インデックスを作ることも読むこともない。
		resolver.librarySource = filelib.NewSource(resolver.libraries, filelib.NewIndexer("", resolver.libraries, o.Clock, o.Logger, false))
	}
	if resolver.freeSpace == nil {
		resolver.freeSpace = kago.FreeSpace
	}
	if resolver.totalSpace == nil {
		resolver.totalSpace = kago.TotalSpace
	}
	if resolver.settings == nil {
		resolver.settings = settings.NewStore(o.Clock, o.Recorder)
	}
	config.Resolvers = resolver
	setComplexity(&config.Complexity)
	server := handler.New(generated.NewExecutableSchema(config))
	// SSE は Accept で POST と見分けるので、POST より先に置く。
	server.AddTransport(transport.SSE{})
	server.AddTransport(transport.POST{})
	server.Use(extension.Introspection{})
	server.Use(introspectionForViewer{})
	server.Use(queryLimits{maxDepth: o.MaxDepth, maxComplexity: o.MaxComplexity})
	server.Use(extension.FixedComplexityLimit(o.MaxComplexity))
	// gqlgen は、深さと複雑度を確認する前にクエリを検証する。検証には、並べたフィールドの数の 2 乗に比例する時間がかかるので、
	// 構文解析のときに字句の数で拒む。
	server.SetParserTokenLimit(MaxQueryTokens)
	server.SetErrorPresenter(errorPresenter(o.Logger))
	server.SetRecoverFunc(recoverFunc(o.Logger))

	handler := withLoaders(o.DB, resolver.queries, resolver.clock, resolver.rules, resolver.recordingModels)(server)
	if o.Sessions != nil {
		handler = revalidateSubscriptions(handler, o.Sessions, o.DB, o.HeartbeatInterval, o.Logger)
	}

	return guard(handler)
}

// setComplexity は、重いフィールドの複雑度を決める (設計書 9.1)。
// どのフィールドも 1 と数えると、エイリアスで並べて、1 回のリクエストで多数実行させられる (#541)。
func setComplexity(c *generated.ComplexityRoot) {
	// 番組の検索とルールのプレビューは、候補を照合し終えるまで最長 15 秒動くので、重く数える。
	c.Query.SearchPrograms = func(childComplexity int, _ model.ProgramConditionsInput, _ *model.ArchiveRangeInput, _ int, _ *string) int {
		return heavyFieldComplexity + childComplexity
	}
	c.Query.PreviewRule = func(childComplexity int, _ model.RuleInput, _ int, _ *string) int {
		return heavyFieldComplexity + childComplexity
	}
	// 録画をキーワードや字幕の文で探すときは、番組の検索と同じ枠で、候補を照合し終えるまで動く (#2368)。
	c.Query.Recordings = func(childComplexity int, _ int, _ *string, filter *model.RecordingFilter, _ model.RecordingOrder) int {
		if searchesRecordingText(filter) {
			return heavyFieldComplexity + childComplexity
		}

		return 1 + childComplexity
	}
	// 重複で見送った番組は、照合と同じ計算を、これから放送する番組の全体に走らせる (#2368)。
	c.Query.SkippedDuplicates = func(childComplexity int) int {
		return heavyFieldComplexity + childComplexity
	}
	// ライブラリの名前の検索は、ライブラリを最大 5 万件たどるか、Google Drive の API を呼ぶ (#2368)。
	c.Query.LibrarySearch = func(childComplexity int, _, _, _ string) int {
		return heavyFieldComplexity + childComplexity
	}
	// 番組表は、最長 8 日分の番組を読み、番組ごとに子のフィールドを解決する (#2368)。
	c.Query.Guide = func(childComplexity int, _, _ time.Time, _ []string, _ *string) int {
		return heavyFieldComplexity + childComplexity
	}
	// ヘッダーの検索の番組と録画は、searchPrograms とキーワードで探す recordings と同じ検索を走らせる。
	searchField := func(childComplexity int, _ int) int {
		return heavyFieldComplexity + childComplexity
	}
	c.SiteSearch.Programs = searchField
	c.SiteSearch.Recordings = searchField
	// ヘッダーの検索のライブラリは、保存先プールを除くライブラリのすべてで、librarySearch と同じ検索を走らせる (#2802)。
	c.SiteSearch.LibraryFiles = searchField
	// ヘッダーの検索のルールと予約は、first の件数によらず、一覧をまとめて読んでから語で絞り込む。
	listField := func(childComplexity int, _ int) int {
		return siteSearchListComplexity + childComplexity
	}
	c.SiteSearch.Rules = listField
	c.SiteSearch.WatchRules = listField
	c.SiteSearch.Reservations = listField
	c.SiteSearch.WatchReservations = listField
}

// revalidateSubscriptions は、接続中の subscription (SSE) のセッションを、interval ごとに確認し直し、
// 使えなくなっていたら (失効させた、ユーザーを無効にした、など) 切る。
// 接続を始めたときに一度確かめるだけだと、失効させた後も、接続が続く間は届き続けるからである。
func revalidateSubscriptions(next http.Handler, sessions *auth.Sessions, db *pgxpool.Pool, interval time.Duration, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal := auth.PrincipalFrom(r.Context())
		if principal == nil || !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			next.ServeHTTP(w, r)

			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
				usable, err := sessions.UsableAs(ctx, db, principal.SessionID, principal.Role)
				if err != nil {
					// 一時的に確認できなくても、切らない。
					if ctx.Err() == nil {
						logger.WarnContext(ctx, "failed to revalidate the session of a subscription", slog.Any("error", err))
					}

					continue
				}
				if !usable {
					cancel()

					return
				}
			}
		}()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// guard は、GraphQL の処理に入る前に、ログインしていないリクエストと、POST の JSON でないリクエストを拒否する。
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth.PrincipalFrom(r.Context()) == nil {
			writeError(w, http.StatusUnauthorized, CodeUnauthenticated, "login required")

			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, CodeBadUserInput, "only POST is allowed")

			return
		}
		if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
			writeError(w, http.StatusUnsupportedMediaType, CodeBadUserInput, "Content-Type must be application/json")

			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		// 監査ログに残すため、送信元の User-Agent を context に入れておく。
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userAgentKey{}, clientinfo.UserAgent(r))))
	})
}

type errorResponse struct {
	Errors []errorBody `json:"errors"`
}

type errorBody struct {
	Message    string         `json:"message"`
	Extensions errorExtension `json:"extensions"`
}

type errorExtension struct {
	Code Code `json:"code"`
}

// writeError は、GraphQL のエラーの形で、エラーを書く。
func writeError(w http.ResponseWriter, status int, code Code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	body := errorResponse{Errors: []errorBody{{Message: message, Extensions: errorExtension{Code: code}}}}
	if err := json.NewEncoder(w).Encode(body); err != nil {
		// ヘッダーは送ってしまったので、これ以上は伝えられない。
		return
	}
}
