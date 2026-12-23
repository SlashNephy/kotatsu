// Package graph は、GraphQL のスキーマとリゾルバを持つ (設計書 9.1)。
package graph

import (
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/infra/jikkyoclient"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/infra/medialib"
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
)

// Resolver は、リゾルバが使う依存。
type Resolver struct {
	// searchSlots は、同時に照合する検索の数を、全体とユーザーごとの上限までに抑える。
	searchSlots *searchSlots
	// librarySearchSlots は、ヘッダーの検索で、同時にライブラリを探す数を抑える。上限は searchSlots と同じ。
	librarySearchSlots *searchSlots
	// db は、usecase に渡す DB。トランザクションは usecase が張る。River のジョブの操作だけは、監査ログと一緒に書くため、リゾルバが張る。
	db *pgxpool.Pool
	// queries は、トランザクションの外の読み取り。
	queries *query.Queries
	clock   clock.Clock
	// shareTunersByService は、競合の試算 (#2568) で、相乗りの単位をサービスにするかどうか (EDCB、#1536)。
	shareTunersByService bool
	// location は、番組の曜日と時間帯を判定する、表示のタイムゾーン。
	location *time.Location
	// heartbeatInterval は、heartbeat の subscription で時刻を送る間隔。
	heartbeatInterval time.Duration
	rules             *rule.Rules
	reservations      *reserve.Reservations
	factors           *auth.SecondFactors
	passkeys          *auth.Passkeys
	apiTokens         *auth.APITokens
	calendarFeeds     *auth.Feeds
	iptvFeeds         *auth.Feeds
	oauth             *oauth.Server
	players           *player.Service
	userAdmin         *auth.UserAdmin
	passwords         *auth.Passwords
	sessions          *auth.Sessions
	urlUsers          *auth.URLUsers
	// streamURLs は、発行した外部プレイヤー用の署名付き URL を記録し、管理者に一覧させ、取り消させる (#1757)。
	streamURLs *auth.StreamURLs
	// recorder は、ほかの部品を通さずにリゾルバが直接残す監査ログ (セッションの失効など)。
	recorder  audit.Recorder
	settings  *settings.Store
	timeshift *timeshift.Channels
	// animeChannels は、サービスとしょぼいカレンダー、Annict のチャンネルの対応の上書きを変える (設計書 3.8)。
	animeChannels *anime.Channels
	// animeRecords は、見たアニメを Annict と AniList に記録する (#927)。nil なら、記録を扱わない。
	animeRecords *animerecord.Service
	// dramaOverrides は、ドラマの番組の作品名ごとに、TMDB の作品の上書きを変える (#1651、設計書 3.9)。
	dramaOverrides *drama.Overrides
	// google は、Google の OAuth クライアントと Google Drive の接続を扱う (#1902)。nil なら、連携を扱わない。
	google *google.Service
	// dramaTokens は、管理者が入れる TMDB のトークン (#1651)。nil なら、トークンを扱わない。
	dramaTokens *drama.Tokens
	// dramaRecords は、見たドラマを Simkl に記録する連携を扱う (#1649)。nil なら、連携の操作は内部のエラーにする。
	dramaRecords *dramarecord.Service
	inbox        *notification.Inbox
	webhooks     *webhook.Store
	webPush      *webpush.Service
	streamSigner *stream.Signer
	// kyusuRates は、kyusu の経路のライブで、kyusu が数えた内訳を取得する (#2665)。
	kyusuRates *kyusu.RatesClient
	// timeshiftRates は、kyusu の経路でバッファを再生している間の、バッファの内訳を数える (#2665)。
	timeshiftRates *stream.TimeshiftRates
	// liveScramble は、ライブでスクランブルされたまま届くと決めたサービスを読む (#1517)。
	liveScramble *scramble.Reporter
	// channelInspector は、物理チャンネルの TS を調査する (#830)。
	channelInspector *stream.ChannelInspector
	jikkyoTable      *jikkyo.Table
	jikkyoClient     *jikkyoclient.Client
	logger           *slog.Logger
	// store は、録画ファイルと生成ファイルを読むための、このインスタンスにマウントしたプール。
	store   *kago.Store
	library *library.Library
	// captures は、ユーザーのキャプチャを消す (設計書 7.5)。
	captures  *capture.Captures
	changes   Changes
	pools     map[string]string
	freeSpace kago.FreeSpaceFunc
	// jobs は、ジョブを入れる River のクライアント。
	jobs thumbnail.Inserter
	// jobAdmin は、管理者向けに River のジョブを読み、再試行し、取り消す (#1279)。nil なら、ジョブの画面を使えない。
	jobAdmin JobAdmin
	// totalSpace は、保存先プールのファイルシステムの容量を取得する。
	totalSpace kago.TotalSpaceFunc
	// updates は、新しいリリースを確認した結果。確認しない設定なら nil。
	updates Updates
	drain   Drain
	// logs は、直近のログを集める (#1521)。nil なら、ログの画面を使えない。
	logs *logreport.Service
	// dataDir は、データディレクトリ。字幕の自動生成のモデルを置いたかを確認し、消すのに使う (#1682)。空ならマウントしていない。
	dataDir string
	// libraries は、ファイラーで見せるライブラリ。librarySource は、そのファイルを開き、インデックスを作り始める (設計書 5.8)。
	libraries     *medialib.Set
	librarySource *filelib.Source
	// libraryJobs は、ライブラリのファイルの画像を作るジョブと、CM の区間を見分けるジョブを入れる。nil なら入れない。
	libraryJobs filelib.JobInserter
	// captions は、字幕の自動生成の設定 (#1682)。nil なら、モデルの場所を書いていないとみなす。
	captions *config.Captions
}
