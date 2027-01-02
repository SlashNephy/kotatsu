package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/edcb"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/infra/registry"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/lib/innertoken"
	"github.com/SlashNephy/kotatsu/internal/lib/logring"
	"github.com/SlashNephy/kotatsu/internal/lib/netactivity"
	"github.com/SlashNephy/kotatsu/internal/lib/publicnet"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
	"github.com/SlashNephy/kotatsu/internal/usecase/metrics"
	"github.com/SlashNephy/kotatsu/internal/usecase/nabe"
	"github.com/SlashNephy/kotatsu/internal/usecase/neko"
	"github.com/SlashNephy/kotatsu/internal/usecase/networktv"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/usecase/streamshare"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
	"github.com/SlashNephy/kotatsu/internal/web/httpserver"
)

// Deps は、ロールを起動する前に用意し、全ロールで共有するもの。
type Deps struct {
	Config *config.Config
	// DB は、スキーマのバージョンを確認した後の接続。
	DB *pgxpool.Pool
	// Metrics は、インスタンスごとの値のレジストリ。各ロールのメトリクスはここに登録する。
	Metrics *prometheus.Registry
	// ClusterMetrics は、DB から読む値のように、どのインスタンスでも同じになる、クラスター全体の値のレジストリ。
	// /metrics では Metrics と合わせて返す。OTLP では、neko のリースを持つインスタンスだけが送る (#962)。
	ClusterMetrics *prometheus.Registry
	Clock          clock.Clock
	// Network は、外部との通信の記録 (#1369)。
	Network *netactivity.Recorder
	// PublicNetwork は、外部が示した URL へ接続するときに、インターネットのアドレスかを確認する (設計書 7.4)。
	PublicNetwork *publicnet.Guard
	// InstanceID は、このプロセスのインスタンスの ID。リースの持ち主や、インスタンスの登録簿に使う。
	InstanceID uuid.UUID
	// Jobs は River のクライアント。ジョブはドメインの書き込みと同じトランザクションで InsertTx で投入する。
	Jobs *jobs.Client
	// JobWorkers は、Jobs で実行するジョブの Worker。nekonote を動かさないプロセスや、Worker がないときは nil。
	JobWorkers *river.Workers
	// Roles は、このプロセスで動かすロールの名前。ログの画面に、どのロールのログかを出すのに使う (#1521)。
	Roles []string
	// LookupEnv は、環境変数を取得する。ログからマスクする、OTLP のヘッダーの環境変数を読むのに使う (#1521)。
	LookupEnv config.LookupEnv
	// Logs は、このプロセスのログのバッファ (#1521)。nil なら、ログの画面は空になる。
	Logs *logring.Buffer
	// edcb は、このプロセスのロールで共有する EDCB のチューナーサーバー。同じサービスのストリームを、ロールをまたいで分け合う (#1535)。
	edcb *sharedEDCB
}

// sharedEDCB は、プロセスで 1 つだけ作る EDCB のチューナーサーバー。最初に使うロールが作る。
type sharedEDCB struct {
	once   sync.Once
	server *edcb.TunerServer
	err    error
	// stopped は、プロセスが止まり始めたら閉じる。止まるときは、開いている NetworkTV を、ほかのインスタンスが引き継げるよう少し残す (#1850)。
	stopped <-chan struct{}
}

// tenbanRoleName は、API を受け持つロールの名前。
const tenbanRoleName = "tenban"

// nekonoteRoleName は、ジョブを実行するロールの名前。
const nekonoteRoleName = "nekonote"

// kyusuRoleName は、サーバー側でのトランスコードを受け持つロールの名前。
const kyusuRoleName = "kyusu"

// Runner はロールの本体。ctx が終わるまで動き続ける。
type Runner func(ctx context.Context, logger *slog.Logger, deps *Deps) error

// Role は kotatsu のサブコマンドで起動できるロール。
type Role struct {
	// Name はコードネーム (neko など)。
	Name string
	// Alias は役割名 (scheduler など)。サブコマンドとしても受け付ける。
	Alias string
	// Short は --help に出す説明。
	Short string
	Run   Runner
}

// DisplayName は --help とログに出す名前。役割名を必ず併記する。
func (r *Role) DisplayName() string {
	return r.Name + " (" + r.Alias + ")"
}

// DefaultRoles は全ロールを返す。呼び出しのたびに新しい値を返すので、呼び出し側で書き換えてよい。
// tenban と kyusu の本体は serve が組み立てるので、ここの Run は、起動ログを出して終了を待つだけである。
func DefaultRoles() []*Role {
	return []*Role{
		{
			Name:  tenbanRoleName,
			Alias: "server",
			Short: "Serve the GraphQL API, the web UI, and media streams",
			Run:   waitUntilDone,
		},
		{
			Name:  "neko",
			Alias: "scheduler",
			Short: "Sync the EPG, match rules, and assign recordings (one active instance)",
			Run:   runNeko,
		},
		{
			Name:  "mikan",
			Alias: "recorder",
			Short: "Record broadcast streams to files",
			Run:   runMikan,
		},
		{
			Name:  nekonoteRoleName,
			Alias: "worker",
			Short: "Run background jobs such as thumbnails and notifications",
			Run:   runNekonote,
		},
		{
			Name:  kyusuRoleName,
			Alias: "transcoder",
			Short: "Transcode streams on demand",
			Run:   waitUntilDone,
		},
		{
			Name:  nabe.Role,
			Alias: "hub",
			Short: "Share each EDCB NetworkTV stream with the other roles (EDCB only)",
			Run:   runNabe,
		},
	}
}

func runNeko(ctx context.Context, logger *slog.Logger, deps *Deps) error {
	logger.InfoContext(ctx, "role started")
	defer logger.InfoContext(ctx, "role stopped")

	// 設定していなければ、interface のまま nil にする。neko は nil と比較して、EPG の同期を止める。
	var tuner tunerserver.Client
	if deps.Config.Tuner.UsesTunerServer() {
		var err error
		if tuner, err = newTunerClient(ctx, deps, logger); err != nil {
			return err
		}
	}
	// EDCB は、自分で EPG を取得するので、タイムシフトの担当の行を書くときは、そのためにチューナーを空けておく (#1856)。
	var epgCapture tunerserver.EPGCaptureReporter
	if reporter, ok := tuner.(tunerserver.EPGCaptureReporter); ok {
		epgCapture = reporter
	}
	// EDCB では、持ち主の止まった NetworkTV を、neko が閉じる (#1533)。
	var sweeper neko.Runner
	if deps.Config.Tuner.Kind == config.TunerKindEDCB {
		client, err := newEDCBClient(deps)
		if err != nil {
			return err
		}
		sweeper = networktv.NewSweeper(deps.DB, deps.Clock, client, logger.With(slog.String("component", "networktv")), 0)
	}

	// 表示のタイムゾーンは設定で決める (設計書 8.1)。
	location, err := deps.Config.Location()
	if err != nil {
		return err
	}

	// EPG の同期の遅れは、最後に全量を照合した時刻と、それから経った秒数で示す (設計書 11.3)。リーダーでなくなった後は最後の値を残す。
	fullSync := metrics.NewFullSyncCollector(deps.Clock)
	deps.ClusterMetrics.MustRegister(fullSync)

	return neko.Run(ctx, logger, &neko.Options{
		DB:               deps.DB,
		Clock:            deps.Clock,
		InstanceID:       deps.InstanceID,
		Tuner:            tuner,
		EPGSource:        nil,
		TunerSource:      nil,
		NetworkTVSweeper: sweeper,
		EPG: &epg.SyncerOptions{
			FullSyncInterval: 0, MinFullSyncInterval: 0, BatchWindow: 0, BackoffInitial: 0, BackoffMax: 0, StableAfter: 0, OnTunerEvent: nil,
			OnFullSync: fullSync.Observe,
		},
		Archive:  nil,
		Tuners:   nil,
		Location: location,
		Rules: &rule.RunnerOptions{
			Debounce:     0,
			Interval:     0,
			PollOnly:     deps.Config.Database.Pooler,
			PollInterval: 0,
		},
		RuleURL: graph.RuleURL,
		Assign: &assign.RunnerOptions{
			Debounce:     0,
			Interval:     0,
			PollOnly:     deps.Config.Database.Pooler,
			PollInterval: 0,
			// EDCB の TS はサービスで絞られるので、相乗りの単位はサービスになる (#1536)。
			ShareByService: deps.Config.Tuner.Kind == config.TunerKindEDCB,
		},
		Follow: &reserve.FollowerOptions{
			Debounce:      0,
			Interval:      0,
			FinishedGrace: 0,
			PollOnly:      deps.Config.Database.Pooler,
			PollInterval:  0,
		},
		Recording: &recording.SchedulerOptions{
			Lead:         0,
			Interval:     0,
			Debounce:     0,
			PollOnly:     deps.Config.Database.Pooler,
			PollInterval: 0,
			// EDCB は優先度を持たず、チューナーを奪えないので、競合した予約を録りに行かない (#1536)。
			SkipConflicts: deps.Config.Tuner.Kind == config.TunerKindEDCB,
		},
		Timeshift: &timeshift.SchedulerOptions{
			Interval:     0,
			Lead:         0,
			PollOnly:     deps.Config.Database.Pooler,
			PollInterval: 0,
			// EDCB では、同じチャンネルの別のサービスは別のチューナーになり、EPG の取得は空きチューナーを使う (#1856)。
			ShareByService: deps.Config.Tuner.Kind == config.TunerKindEDCB,
			// EDCB は優先度を持たないので、視聴している間だけ録るタイムシフトの優先度を変えない (#2664)。
			NoPriority: deps.Config.Tuner.Kind == config.TunerKindEDCB,
			EPGCapture: epgCapture,
		},
	})
}

// jobCancelTimeout は、実行中のジョブを待ちきれずに取りやめを伝えた後、ジョブが抜けるのを待つ時間の上限。
const jobCancelTimeout = 5 * time.Second

// runNekonote は、ctx が終わるまで River のジョブを実行する。止まるときは、実行中のジョブが終わるのを待つ。
func runNekonote(ctx context.Context, logger *slog.Logger, deps *Deps) error {
	logger.InfoContext(ctx, "role started")
	defer logger.InfoContext(ctx, "role stopped")

	if deps.JobWorkers == nil {
		logger.InfoContext(ctx, "no job workers are registered yet")
		<-ctx.Done()

		return nil
	}

	// River は、Start に渡した context が終わると、実行中のジョブもすぐに取りやめる。終わるのを待てるよう、終了のシグナルを伝えない。
	if err := deps.Jobs.Start(context.WithoutCancel(ctx)); err != nil {
		return fmt.Errorf("failed to start the River client: %w", err)
	}
	<-ctx.Done()

	// 終了のシグナルで ctx は終わっているので、実行中のジョブを待つための context を別に作る。
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), httpserver.ShutdownTimeout)
	defer cancel()
	err := deps.Jobs.Stop(stopCtx)
	if err == nil {
		return nil
	}
	// 待ちきれなければ、実行中のジョブに取りやめを伝え、終わったことを記録させてから止まる。
	// 伝えずに止まると、ジョブは DB に実行中のまま残り、River が救い出すまで実行し直されない。
	logger.WarnContext(ctx, "jobs did not finish in time; cancelling them", slog.Any("error", err))
	cancelCtx, cancelJobs := context.WithTimeout(context.WithoutCancel(ctx), jobCancelTimeout)
	defer cancelJobs()
	if err := deps.Jobs.StopAndCancel(cancelCtx); err != nil {
		return fmt.Errorf("failed to stop the River client: %w", err)
	}

	return nil
}

func waitUntilDone(ctx context.Context, logger *slog.Logger, _ *Deps) error {
	logger.InfoContext(ctx, "role started")
	<-ctx.Done()
	logger.InfoContext(ctx, "role stopped")

	return nil
}

// newTunerClient は、設定したチューナーサーバーのクライアントを返す。チューナーサーバーの実装は、ここで設定から選ぶ (設計書 3.1)。
// Mirakurun 互換のサーバー (Mirakurun、mirakc、Mahiron) と、EDCB (#1258) に対応する。
//
// EDCB では、このプロセスで nabe を動かしていなければ、ストリームを nabe から受け取る (#1535)。nabe を動かしていれば、
// HTTP を挟まずに、同じプロセスの中で分け合う。アプリの秘密キーがなければ、nabe に送るトークンを作れないので、自分で開く。
func newTunerClient(ctx context.Context, deps *Deps, logger *slog.Logger) (tunerserver.Client, error) {
	if deps.Config.Tuner.Kind == config.TunerKindEDCB {
		server, err := sharedEDCBServer(deps)
		if err != nil {
			return nil, err
		}
		if slices.Contains(deps.Roles, nabe.Role) {
			return server, nil
		}
		token, err := nabe.NewToken(deps.Config.Auth.SecretKey.Value())
		if errors.Is(err, innertoken.ErrNoKey) {
			logger.WarnContext(ctx, "auth.secret_key is not set; opening EDCB NetworkTVs without nabe")

			return server, nil
		}
		if err != nil {
			return nil, err
		}

		return &nabeTuner{
			TunerServer: server,
			streams: nabe.NewStreams(registry.New(deps.DB, deps.Clock, deps.InstanceID), token, server, deps.Clock,
				logger.With(slog.String("component", "nabe"))),
		}, nil
	}
	client, err := mirakurun.New(&mirakurun.Options{
		URL:               deps.Config.Tuner.URL.Value(),
		Username:          "",
		Password:          "",
		UserAgent:         "",
		HTTPClient:        nil,
		RequestTimeout:    0,
		DetectInterval:    0,
		StreamIdleTimeout: 0,
		StreamOpenTimeout: 0,
		Clock:             deps.Clock,
		Authorize:         nil,
	})
	if err != nil {
		// nil の *mirakurun.Client を interface に入れると nil と比較できなくなるので、interface のまま nil を返す。
		return nil, err
	}

	return client, nil
}

// sharedEDCBServer は、このプロセスで共有する EDCB のチューナーサーバーを返す。初めて呼ばれたときに作る (#1535)。
// ロールごとに作ると、kotatsu all でライブと録画が同じサービスを開いたときに、NetworkTV を 2 つ開いてチューナーを 2 本使う。
func sharedEDCBServer(deps *Deps) (*edcb.TunerServer, error) {
	deps.edcb.once.Do(func() {
		client, err := newEDCBClient(deps)
		if err != nil {
			deps.edcb.err = err

			return
		}
		edcbConfig := deps.Config.Tuner.EDCB
		ids, err := networktv.NewIDs(deps.DB, deps.Clock, deps.InstanceID, edcbConfig.NetworkTVIDStart, edcbConfig.NetworkTVIDCount)
		if err != nil {
			deps.edcb.err = err

			return
		}
		deps.edcb.server = edcb.NewTunerServer(client, &edcb.TunerServerOptions{
			BonDrivers: edcbConfig.BonDrivers, NetworkTVIDs: ids, PreemptionCheckInterval: 0, SubscriberBufferSize: 0, Clock: deps.Clock,
			Stopped: deps.edcb.stopped, HandoverGrace: 0, ReleaseRetryInterval: 0,
		})
	})

	return deps.edcb.server, deps.edcb.err
}

// edcbCloseWait は、止まるときに、EDCB の NetworkTV のストリームを閉じ終えるのを待つ時間の上限 (#1850)。
// 最後の持ち主だった NetworkTV を、ほかのインスタンスが引き継ぐのを待つ時間と、閉じるのに掛ける時間を足した長さにする。
const edcbCloseWait = edcb.DefaultHandoverGrace + 10*time.Second

// waitEDCBStreams は、このプロセスが開いた EDCB の NetworkTV のストリームを、閉じ終えるまで待つ (#1850)。
// 閉じ終える前に終わると、NetworkTV を開いたまま残す。neko が閉じるが、neko も止めたときは、次に動かすまで残る。
func waitEDCBStreams(ctx context.Context, logger *slog.Logger, deps *Deps) {
	if deps.edcb == nil || deps.edcb.server == nil {
		return
	}
	waitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), edcbCloseWait)
	defer cancel()
	if err := deps.edcb.server.WaitClosed(waitCtx); err != nil {
		logger.WarnContext(waitCtx, "stopped before closing EDCB NetworkTVs", slog.Any("error", err))
	}
}

// newEDCBClient は、EpgTimerSrv の CtrlCmd のクライアントを返す。
func newEDCBClient(deps *Deps) (*edcb.Client, error) {
	client, err := edcb.New(&edcb.Options{Address: deps.Config.Tuner.EDCB.Address, DialTimeout: 0, RequestTimeout: 0, Dial: nil, StreamIdleTimeout: 0, Clock: deps.Clock})
	if err != nil {
		return nil, fmt.Errorf("failed to create the EDCB client: %w", err)
	}

	return client, nil
}

// runMikan は、ctx が終わるまで、担当を取って録画する (設計書 1.5、5 章)。
// 止めるときは、録画中の担当を残し、ほかの mikan か、再起動した mikan に続きを任せる。
func runMikan(ctx context.Context, logger *slog.Logger, deps *Deps) error {
	logger.InfoContext(ctx, "role started")
	defer logger.InfoContext(ctx, "role stopped")

	if !deps.Config.Tuner.UsesTunerServer() {
		// neko と同じく、チューナーサーバーを設定するまでは、何もせずに待つ。
		logger.WarnContext(ctx, "tuner server is not configured; recording is disabled")
		<-ctx.Done()

		return nil
	}
	tuner, err := newTunerClient(ctx, deps, logger)
	if err != nil {
		return err
	}
	// 同じサービスの録画とタイムシフトは、1 本のストリームを分け合う (設計書 5.7、#2664)。
	// EDCB は、チューナーサーバーの中で同じサービスの NetworkTV を分け合うので (#1535)、包まない。
	if deps.Config.Tuner.Kind != config.TunerKindEDCB {
		tuner = streamshare.New(tuner, deps.Clock, logger.With(slog.String("component", "streamshare")), nil)
	}
	// 表示のタイムゾーンは設定で決める (設計書 8.1)。
	location, err := deps.Config.Location()
	if err != nil {
		return err
	}
	store := storeOf(deps.Config)
	// 録画できない理由がこの mikan にあれば、ほかの mikan に回すため、ほかに動いている mikan を数える (#524)。
	recorder := recording.NewRecorder(deps.DB, deps.Clock, tuner, store, settings.RecordingDefaults, location,
		logger.With(slog.String("component", "recorder")), &recording.RecorderOptions{
			TuningTime: 0, Tick: 0, RetryInterval: 0, ReleaseAfter: 0,
			Peers: recording.AlivePeers(deps.DB, deps.Clock, deps.InstanceID), DatabaseTimeout: 0, PersistentErrorRetry: 0, SyncFile: nil,
		})
	recordingOptions := mikanWorkerOptions(deps)
	// 録画できずに手放したら、取らずにいる期限を登録簿に書き、古いバイナリの mikan が担当を任せずに取るようにする (#2200)。
	// タイムシフトは録画とは別に手放すので、書かない。
	recordingOptions.OnCooldown = recording.PauseAcquiring(deps.DB, deps.InstanceID)
	worker := recording.NewWorker(deps.DB, deps.Clock, deps.InstanceID, logger, recorder.Session(), recording.NewRecordingLeases(deps.DB), recordingOptions)
	registerUnreachable(deps, "recording", worker)
	if !store.HasTimeshiftDir() {
		return worker.Run(ctx)
	}

	// タイムシフトのディレクトリを設定していれば、タイムシフトの担当も、同じインスタンスの ID で取って録る (設計書 5.7)。
	timeshiftLogger := logger.With(slog.String("component", "timeshift"))
	timeshiftRecorder := timeshift.NewRecorder(deps.DB, deps.Clock, tuner, store, timeshiftLogger, &timeshift.RecorderOptions{
		ChunkDuration: 0, Backoff: nil, Tick: 0, Peers: recording.AlivePeers(deps.DB, deps.Clock, deps.InstanceID), SpliceTimeout: 0,
	})
	timeshiftWorker := recording.NewWorker(deps.DB, deps.Clock, deps.InstanceID, timeshiftLogger, timeshiftRecorder.Session(), timeshift.NewLeases(deps.DB),
		mikanWorkerOptions(deps))
	registerUnreachable(deps, "timeshift", timeshiftWorker)
	// タイムシフトの Worker がエラーで止まるか panic しても、予約の録画は止めない。
	return runAlongside(ctx, timeshiftLogger, worker.Run, timeshiftWorker.Run)
}

// kindLabel は、種類ごとに分けて出すメトリクスの、種類のラベルの名前。
const kindLabel = "kind"

// registerUnreachable は、mikan の Worker が録っている担当のリースを、DB に届かないか、DB のエラーで延長できていない時間を、
// /metrics に出す (設計書 11.3)。
// DB が止まっていても録り続けるので (#1073)、止まっている長さは、ここで見る。
func registerUnreachable(deps *Deps, kind string, worker *recording.Worker) {
	deps.Metrics.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Namespace: metrics.Namespace, Name: "mikan_database_unreachable_seconds",
		Help:        "Seconds since mikan could not renew the lease of an assignment it is recording, because the database was unreachable or returned an error; 0 while renewed.",
		ConstLabels: prometheus.Labels{kindLabel: kind},
	}, func() float64 { return worker.DatabaseUnreachableFor().Seconds() }))
}

// runAlongside は、main を ctx で動かし、その横で side を動かす。side がエラーで返るか panic しても、ログに残すだけで、main を止めない。
// main が返ったら、side を止め、side が返るのを待ってから、main の結果を返す。ctx が終われば、両方とも止まる。
func runAlongside(ctx context.Context, logger *slog.Logger, main, side func(context.Context) error) error {
	sideCtx, stopSide := context.WithCancel(ctx)
	defer stopSide()
	sideDone := make(chan struct{})
	go func() {
		defer close(sideDone)
		// side の panic で、main ごとプロセスを落とさない。拾ったら、スタックをログに残して、side だけ止める。
		defer func() {
			if v := recover(); v != nil {
				logger.ErrorContext(ctx, "the worker panicked; the others keep running", slog.Any("panic", v), slog.String("stack", string(debug.Stack())))
			}
		}()
		if err := side(sideCtx); err != nil && sideCtx.Err() == nil {
			logger.ErrorContext(ctx, "the worker stopped with an error; the others keep running", slog.Any("error", err))
		}
	}()
	err := main(ctx)
	stopSide()
	<-sideDone

	return err
}

// mikanWorkerOptions は、mikan が担当を取る Worker の設定を返す。録画とタイムシフトで同じものを使う。
func mikanWorkerOptions(deps *Deps) *recording.WorkerOptions {
	return &recording.WorkerOptions{
		LeaseTTL: 0, RenewInterval: 0, AcquireInterval: 0, HandoverTimeout: 0, ReleaseCooldown: 0, DatabaseTimeout: 0,
		// mikan を複数のマシンで動かしても、時計のずれでリースを取り違えないよう、DB の時刻で決める (#526)。
		DatabaseClock: true,
		PollOnly:      deps.Config.Database.Pooler, PollInterval: 0,
		// ローリング更新で、DB のスキーマがこのバイナリより新しくなったら、新しい mikan に担当を任せる (#2195)。
		DeferAcquire: recording.DeferToCompatiblePeers(deps.DB, deps.Clock, deps.InstanceID, database.LatestVersion()),
		OnCooldown:   nil,
	}
}
