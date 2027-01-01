package recording

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/lib/asyncwrite"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
	"github.com/SlashNephy/kotatsu/internal/usecase/drama"
	"github.com/SlashNephy/kotatsu/internal/usecase/history"
	"github.com/SlashNephy/kotatsu/internal/usecase/lineup"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
	"github.com/SlashNephy/kotatsu/internal/usecase/scramble"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
	"github.com/SlashNephy/kotatsu/internal/usecase/servicelogo"
	"github.com/SlashNephy/kotatsu/internal/usecase/tunerstate"
	"github.com/SlashNephy/kotatsu/internal/usecase/videoformat"
)

const (
	// DefaultTuningTime は、チューニングにかかる時間の見込み (付録 A)。予定の開始よりこれだけ早くストリームを開く。
	DefaultTuningTime = 5 * time.Second
	// DefaultReleaseAfter は、チューナーサーバーにつながらないまま、担当を手放すまでの時間 (付録 A)。
	// チューナーサーバーの再起動は、すべての mikan に同時に起きるので、一度つながらないだけでは手放さない。
	DefaultReleaseAfter = 30 * time.Second
	// successorWait と successorPoll は、引き継いで止める古い mikan が、新しい mikan のセグメントができるのを待つ時間と、確認する間隔 (#525)。
	successorWait = 5 * time.Second
	successorPoll = 100 * time.Millisecond
	// LateStartTolerance は、録画を始めるのが予定の開始より遅れても、冒頭が欠けたとはみなさない時間 (付録 A)。
	// チューナーの確保やストリームを開くのにかかる時間の揺らぎを許す。
	LateStartTolerance = 30 * time.Second
	// DefaultTick は、予定の時刻が来たかを確認する間隔。予約の予定の時刻も、この間隔で読み直す。
	DefaultTick = 500 * time.Millisecond
	// DefaultRetryInterval は、ストリームを開けなかったときや、切れたときに、開き直すまで待つ時間。
	DefaultRetryInterval = 2 * time.Second
	// DefaultDatabaseTimeout は、録画中に 1 度に DB を待つ上限の既定値 (#1073)。
	DefaultDatabaseTimeout = 5 * time.Second
	// ExtensionStep と MaxExtension は、延長中で終了時刻が未定の番組の、録画の延長幅と上限 (付録 A)。
	ExtensionStep = 5 * time.Minute
	MaxExtension  = 3 * time.Hour
	// BroadcastStartGrace は、番組が始まるはずの時刻から、EIT[p/f] で予約した番組が次の番組のままでも、
	// 遅れたとはみなさない時間 (付録 A、#1046)。EIT[p/f] の切り替わりが番組の始まりより少し遅れて届いても、時間どおりの番組を待たない。
	BroadcastStartGrace = 30 * time.Second
	// MaxPreroll は、遅れた番組が放送中になるのを待った後、先に書く直近の分の長さの上限 (付録 A、#1046)。
	// 開始マージンが長くても、メモリにバッファするのはこの長さまでにする。
	MaxPreroll = 30 * time.Second
	// writeBufferSize は、録画ファイルへの書き込みをまとめる大きさ (設計書 5.2)。
	writeBufferSize = 4 << 20
	// writeBacklog は、録画ファイルにまだ書き込めていない分を、メモリにバッファしてよい量 (設計書 5.2)。地上波の HD で約 15 秒分。
	// ディスクが詰まっても、この量までは、チューナーサーバーから読み続けられる。
	writeBacklog = 32 << 20
	// estimatedBytesPerSecond は、保存先を選ぶときに見込む、録画の 1 秒あたりの大きさ。地上波の HD の TS (約 17 Mbps) に余裕を持たせる。
	estimatedBytesPerSecond = 3_000_000
	// minEstimatedDuration は、セグメントの推定サイズに見込む、録る残りの時間の下限 (#2195)。
	minEstimatedDuration = time.Minute
	// segmentExt は、録画ファイルの拡張子。
	segmentExt = ".m2ts"
	// fileKindSegment は、録画ファイルの種類 (recording_files.kind)。
	fileKindSegment = "segment"
)

// StreamOpener は、サービスのストリームを開く。tunerserver.Client が満たす。
type StreamOpener interface {
	OpenServiceStream(ctx context.Context, serviceID int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error)
}

var _ StreamOpener = tunerserver.Client(nil)

// TunerLister は、チューナーサーバーのチューナーの一覧を返す。StreamOpener が満たしていれば、
// ストリームを受信しているチューナーを見つけ、セグメントに記録する (#1467)。
type TunerLister interface {
	Tuners(ctx context.Context) ([]*tunerserver.Tuner, error)
}

var _ TunerLister = tunerserver.Client(nil)

// tunerLookupTimeout は、ストリームを受信しているチューナーを探すのを待つ上限。録画を遅らせないよう、短くする。
const tunerLookupTimeout = 2 * time.Second

// usedTuner は、ストリームを受信していたチューナーの、チューナーサーバーでの番号と名前 (#1467)。
type usedTuner struct {
	index int64
	name  string
}

// RecorderOptions は Recorder の設定。0 の項目は既定値にする。
type RecorderOptions struct {
	TuningTime    time.Duration
	Tick          time.Duration
	RetryInterval time.Duration
	// ReleaseAfter は、チューナーサーバーにつながらないまま、担当を手放すまでの時間 (#524)。0 なら DefaultReleaseAfter にする。
	ReleaseAfter time.Duration
	// Peers は、ほかに動いている mikan の数を返す。nil なら、ほかの mikan はいないとみなし、担当を手放さない。
	Peers PeersFunc
	// DatabaseTimeout は、録画中に DB を待つ上限。DB への接続が応答のないまま詰まっても、録画を止めない (#1073)。0 なら DefaultDatabaseTimeout にする。
	DatabaseTimeout time.Duration
	// PersistentErrorRetry は、DB に届いた後のエラーを、やり直し続ける時間の上限 (#2195)。0 なら DefaultPersistentErrorRetry にする。
	PersistentErrorRetry time.Duration
	// SyncFile は、閉じる録画ファイルとインデックスを、ディスクに書き終えるまで待つ (設計書 5.2)。nil なら os.File の Sync にする。
	// 混んだディスクでは数秒かかるので、テストでは待たないものに差し替える。
	SyncFile func(file *os.File) error
}

// PeersFunc は、ほかに動いている mikan の数を返す。
type PeersFunc func(ctx context.Context) (int, error)

// ErrRecorderUnavailable は、録画できない理由がこの mikan にある (プールがマウントされていない、チューナーサーバーにつながらない) ので、
// 担当を手放して、ほかの mikan に録画させること (#524)。
var ErrRecorderUnavailable = errors.New("this mikan is unable to record")

// Recorder は、担当の録画を行う Session を提供する (設計書 5.1、5.2、5.3)。
// 予定の開始からチューニングにかかる時間を差し引いた時刻にサービスストリームを開き、予定の開始までに届いたデータは読み飛ばし (#847)、
// その後に届いたデータをすべて最終的な保存先に書き込む。
// 書きながら TS を解析し、ドロップを数え、インデックスを作る。予定の終わりは、録画しながら予約を読み直して決める。
type Recorder struct {
	pool     *pgxpool.Pool
	clock    clock.Clock
	tuner    StreamOpener
	store    *kago.Store
	defaults assign.DefaultsFunc
	location *time.Location
	logger   *slog.Logger
	opts     RecorderOptions
	// broadcastSkew は、録画している TS の TOT で最後に計測した、放送の時刻と OS の時計の差 (#1309)。まだ計測していなければ nil。
	broadcastSkew atomic.Pointer[broadcastSkew]
	// savedBroadcastSkew は、broadcastSkew のうち、最後に DB に書いたもの。録画を並べても、計測し直した値を一度だけ書く。
	savedBroadcastSkew atomic.Pointer[broadcastSkew]
	// logos は、録画している TS の CDT から集めたロゴ (#1308)。書いているセグメントの様子と一緒に書く。
	logos *servicelogo.Collector
	// lineups は、録画している TS の NIT から集める、衛星のネットワークの構成 (#1519)。
	lineups *lineup.Collector
	// terrestrial は、録画している TS の SDT[actual] から集める、地上波のネットワークのサービス (#1519)。
	terrestrial *lineup.TerrestrialCollector
	// activities は、録画している TS の EIT[p/f] から集める、衛星のサービスの番組の有無 (#2034)。
	activities *lineup.ActivityCollector
}

// broadcastSkew は、TOT で計測した時計の差と、計測した時刻。
type broadcastSkew struct {
	skew time.Duration
	at   time.Time
}

// NewRecorder は Recorder を返す。defaults は録画設定の全体の既定値、location はファイル名に使う表示のタイムゾーン。opts は nil でもよい。
func NewRecorder(
	pool *pgxpool.Pool, clk clock.Clock, tuner StreamOpener, store *kago.Store, defaults assign.DefaultsFunc,
	location *time.Location, logger *slog.Logger, opts *RecorderOptions,
) *Recorder {
	if defaults == nil {
		defaults = assign.FixedDefaults(domain.DefaultRecordingSettings())
	}
	o := RecorderOptions{
		TuningTime: DefaultTuningTime, Tick: DefaultTick, RetryInterval: DefaultRetryInterval, ReleaseAfter: DefaultReleaseAfter, Peers: nil,
		DatabaseTimeout: DefaultDatabaseTimeout, PersistentErrorRetry: DefaultPersistentErrorRetry, SyncFile: (*os.File).Sync,
	}
	if opts != nil {
		o = RecorderOptions{
			TuningTime: orDefault(opts.TuningTime, o.TuningTime), Tick: orDefault(opts.Tick, o.Tick),
			RetryInterval: orDefault(opts.RetryInterval, o.RetryInterval), ReleaseAfter: orDefault(opts.ReleaseAfter, o.ReleaseAfter),
			Peers: opts.Peers, DatabaseTimeout: orDefault(opts.DatabaseTimeout, o.DatabaseTimeout),
			PersistentErrorRetry: orDefault(opts.PersistentErrorRetry, o.PersistentErrorRetry), SyncFile: o.SyncFile,
		}
		if opts.SyncFile != nil {
			o.SyncFile = opts.SyncFile
		}
	}

	return &Recorder{
		pool: pool, clock: clk, tuner: tuner, store: store, defaults: defaults, location: location, logger: logger, opts: o,
		broadcastSkew: atomic.Pointer[broadcastSkew]{}, savedBroadcastSkew: atomic.Pointer[broadcastSkew]{},
		logos: servicelogo.NewCollector(clk, logger), lineups: lineup.NewCollector(clk, logger),
		terrestrial: lineup.NewTerrestrialCollector(clk, logger), activities: lineup.NewActivityCollector(clk, logger),
	}
}

// Session は、Worker に渡す Session を返す。
func (r *Recorder) Session() Session {
	return r.record
}

// observeTOT は、録画している TS の TOT が示す放送の時刻 at と、届いた時点の OS の時計を比較して保存する (#1309)。
// TS を書く途中で呼ぶので、DB には書かず、書いているセグメントの様子と一緒に書く。TOT は秒単位なので、1 秒ほどの差は計測できない。
func (r *Recorder) observeTOT(at time.Time) {
	now := r.clock.Now()
	r.broadcastSkew.Store(&broadcastSkew{skew: now.Sub(at), at: now})
}

// record は、担当の予約を録画する。録画しなくてよくなったときと、録画を終えたときに nil を返す。
// 録画の失敗は、録画の状態と理由に記録し、担当は終わったことにする。
func (r *Recorder) record(ctx context.Context, assignment *Assignment) (err error) {
	// plannedEnd は、録画の予定の終わりを返す。その前に録画をやめたか、その後に録画を終えられなかったら、担当を手放させて、
	// 続きを録らせるか、録画を終えさせる (#2195)。録画中に予定の終わりが動けば、最後に読めた予約の終わりにする。
	plannedEnd := func() *time.Time { return nil }
	defer func() { err = r.resumable(ctx, err, plannedEnd()) }()
	reservation, cached, ok, err := r.waitUntilOpen(ctx, assignment)
	if err != nil {
		return err
	}
	plannedEnd = func() *time.Time { return overtimeEnd(reservation.PlannedEndAt, cached.overtime()) }
	if done, err := r.finishUnlessRecording(ctx, assignment, &reservation, cached, ok); done {
		return err
	}
	logger := r.logger.With(slog.String("reservation_id", reservation.ID.String()), slog.String("name", reservation.Name))

	startedAt := r.clock.Now()
	// 録り始めに EIT[p/f] で同じエピソードかを確認し直す録画では、録画の開始の通知を、確認し終えてから送る (#1500)。
	recheck := r.newEpisodeRecheck(ctx, logger, &reservation)
	// pendingStart は、DB に届かずに録画を記録できていないかどうか。届くようになったら記録する (#1073)。
	recording, inserted, pendingStart, err := r.startOrDefer(ctx, logger, &reservation, startedAt, recheck != nil)
	if err != nil {
		return err
	}
	logger = logger.With(slog.String("recording_id", recording.ID.String()))
	// created は、録画のセグメントの数。前の mikan が録った分も数える。録画の途中で保存先に書けなくなっても、
	// 録画を失敗にせず、やり直す (#519)。
	created, closeLater, err := r.prepare(ctx, logger, assignment, &recording, pendingStart, inserted)
	if err != nil {
		return err
	}

	settingsCtx, cancelSettings := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
	settings := r.cachedSettings(settingsCtx, logger, &reservation, cached)
	cancelSettings()
	startMargin := time.Duration(settings.StartMarginSeconds) * time.Second
	endMargin := time.Duration(settings.EndMarginSeconds) * time.Second
	tracker := newEndTracker(r, &recording, &reservation, startMargin, endMargin)
	tracker.resumeOvertime(&recording, cached.overtime())
	plannedEnd = tracker.plannedEnd
	tracker.useRecheck(recheck, inserted, pendingStart, created)
	// 録画を終えずにやめるとき (リースを失ったときなど) は、コピーするのもやめさせ、書きかけのセグメントを消させる。
	defer func() { tracker.backfill.stop() }()
	tracker.pending = &pendingSave{
		recording: &recording, start: pendingStart, closeStale: closeLater, startedAt: startedAt, handedOver: assignment.HandedOver,
		writes: []pendingWrite{}, cache: cached,
	}
	if !pendingStart {
		tracker.savedRecordingID.Store(new(recording.ID))
	}
	result := &sessionResult{lastFailure: "", lastError: "", stoppedAt: time.Time{}}
	// wrote は、この mikan が作ったセグメントの数。何も書かないまま消したものは数えない。
	// 録画を手放すかは、録画のセグメントの数 (created) ではなく、これで決める (#524、#2195)。
	// 引き継いだ録画には、止まる mikan のセグメントがあるが、この mikan に録れない理由があれば、ほかの mikan に任せたほうがよい。
	wrote := 0
	// 途中でやめるときも、切れたセグメントを閉じ終えて記録してから、担当を手放す。
	defer func() { r.settleClosing(ctx, logger, tracker, &recording, result) }()
	// unreachableSince は、チューナーサーバーにつながらなくなった時刻。つながればゼロ値に戻す。
	var unreachableSince time.Time
	for {
		opened := r.openForWriting(ctx, logger, assignment, &recording, &reservation, tracker, result, created, wrote, &unreachableSince)
		switch {
		case opened.done:
			return opened.err
		case opened.reopen:
			continue
		}
		stream := opened.stream

		segment, reason, err := r.createSegment(ctx, logger, tracker, &reservation, opened.startedAt, opened.tuner)
		if err != nil {
			_ = stream.Close()
			if done, err := r.retryCreate(ctx, logger, assignment, &recording, tracker, result, wrote, reason, err); done {
				return err
			}

			continue
		}
		// 録画が予定の開始より遅れて始まったら、予定の開始からの分を、タイムシフトのバッファからコピーする (#826、設計書 5.7)。
		r.maybeStartBackfill(ctx, logger, assignment, tracker, &recording, &reservation, created, pendingStart, segment.startedAt)
		created++
		wrote++
		logger.InfoContext(ctx, "started recording", slog.String("pool_id", segment.poolID), slog.String("path", segment.path))

		stats, end, copyErr := r.copyUntilEnd(ctx, tracker, stream, segment)
		_ = stream.Close()
		// stoppedAt は、セグメントに書くのをやめた時刻。DB に届かずに記録が遅れても、この時刻で記録する (#1073)。
		// 予定の終わりで止めたなら、そう判断した時刻にする。DB を待った分だけ遅れないようにする。
		stoppedAt := r.clock.Now()
		if end == endPlanned && !tracker.stoppedAt.IsZero() {
			stoppedAt = minTime(stoppedAt, tracker.stoppedAt)
		}
		if errors.Is(context.Cause(ctx), ErrHandedOver) {
			r.excludeOverlap(context.WithoutCancel(ctx), logger, &recording, segment, stats)
		}
		discarded, closeErr := r.closeStopped(ctx, logger, tracker, &recording, segment, stats, stoppedAt, end, copyErr)
		tracker.disconnected = discarded
		if discarded {
			created--
			wrote--
		} else {
			tracker.lastWrittenAt = stoppedAt
		}
		switch {
		case ctx.Err() != nil:
			// リースを失ったか、止めるときは、録画を録画中のまま残し、続きを録る mikan に任せる。
			return errors.Join(context.Cause(ctx), closeErr)
		case end == endDelayed:
			// 予約した番組が遅れて始まるので、前の番組しか入っていないセグメントを消し、開き直して放送中になるのを待つ (#1046)。
			// バッファからコピーしていれば、前の番組なので、コピーするのもやめさせる。
			tracker.backfill.stop()
			tracker.backfill = nil
			created = r.discardSegments(ctx, logger, &recording, tracker, created)

			continue
		case closeErr != nil || copyErr != nil:
			// ストリームが切れたら、開き直して、新しいセグメントに書く (設計書 5.2)。
			// 書き込みのエラー (ディスクが一杯、I/O エラー) でも、録画全体を失敗にせず、新しいセグメントに書き直す (#519)。
			result.failed(interruption(ctx, logger, closeErr, copyErr), errors.Join(copyErr, closeErr))
			// 開いてすぐに切れ続けると、セグメントを作り続けるので、開き直すのは RetryInterval に 1 回までにする。
			// 長く録れていたなら、待たずに開き直し、途切れる区間を短くする。
			wait := r.opts.RetryInterval - r.clock.Now().Sub(opened.openedAt)
			if done, err := r.waitToReopen(ctx, logger, assignment, &recording, tracker, result, wait); done {
				return err
			}

			continue
		}

		// 最後に開いたストリームから何も届かないまま止めたなら、前のセグメントの終わりから今までを、途切れた区間にする。
		return r.finish(ctx, logger, assignment, &recording, end, result, discarded, stoppedAt, tracker)
	}
}

// ResumeAfterEndLimit は、予定の終わりの後に録画を終えられなかったとき、担当を手放して、ほかの mikan に録画を終えさせる時間の上限 (#2195)。
// ローリング更新で、古いバイナリが新しいスキーマで録画を終えようとして失敗しても、新しいバイナリの mikan が終えられる。
// 上限を過ぎたら、ほかの mikan に任せず、録画の状態だけを記録して終える (finishBare、#2199)。それもできなければ、担当を
// 終わったことにし、neko が録画を失敗にする。手放し続けると、録画が録画中のまま残る。
const ResumeAfterEndLimit = time.Hour

// resumable は、録画のエラーで Session を終えるとき、予定の終わり plannedEnd の前か、予定の終わりから ResumeAfterEndLimit までなら、
// err を ErrResumeLater で包む (#2195)。Worker は、担当を終わったことにせず手放すので、ほかの mikan か、この mikan が続きを録るか、
// 録画を終える (finishLeftOver)。止めるとき (ctx が終わった) と、この mikan では録画できないとき (ErrRecorderUnavailable) は、包まない。
func (r *Recorder) resumable(ctx context.Context, err error, plannedEnd *time.Time) error {
	if err == nil || ctx.Err() != nil || errors.Is(err, ErrRecorderUnavailable) || plannedEnd == nil ||
		!r.clock.Now().Before(plannedEnd.Add(ResumeAfterEndLimit)) {
		return err
	}

	return fmt.Errorf("%w: %w", ErrResumeLater, err)
}

// leftOverGrace は、前の mikan が残した録画を終える前に待つ、RetryInterval の回数。前の mikan が、持っていた記録を書く間。
const leftOverGrace = 3

// errInterruptedBeforeStart は、予定の開始まで読み飛ばしている間に、ストリームが切れたこと。
var errInterruptedBeforeStart = errors.New("the stream was interrupted before the planned start")

// openStream は、サービスストリームを開き、予定の開始まで読み飛ばす。
// チューニングのために早く開いたストリームを読み飛ばし、開始前のマージンを設定どおりにする (#847)。
func (r *Recorder) openStream(
	ctx context.Context, logger *slog.Logger, assignment *Assignment, reservation *sqlc.GetReservationForRecordingRow, tracker *endTracker,
) (io.ReadCloser, *usedTuner, error) {
	assignment.MarkOpening()
	stream, err := r.tuner.OpenServiceStream(ctx, reservation.ServiceID, &tunerserver.StreamOptions{Decode: true, Priority: assignment.Priority})
	if err != nil {
		return nil, nil, err
	}
	// ストリームを開いている間に、受信しているチューナーを探す。予定の開始まで読み飛ばす前に探し、チューナーを手放した後にしない。
	tuner := r.findTuner(ctx, logger, stream)
	// 引き継ぎ待ちの古い mikan は、ストリームを開いたことを見て、自分のストリームを閉じる (設計書 5.4)。
	markCtx, cancel := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
	defer cancel()
	err = sqlc.New(r.pool).MarkRecordingStreamOpened(markCtx, sqlc.MarkRecordingStreamOpenedParams{
		Generation: assignment.Generation, Now: r.clock.Now(), ID: assignment.ID,
	})
	if err != nil {
		logger.WarnContext(ctx, "failed to record that the stream was opened", slog.Any("error", err))
	}
	// 同じエピソードかを確認し直す録画では、読み飛ばす分の EIT[p/f] も読む。書き始める前に、やめるかを決められる (#1500)。
	var tee io.Writer
	if tracker.recheck != nil {
		tee = tracker.recheck
	}
	if err := skipUntil(r.clock, stream, *reservation.PlannedStartAt, tee); err != nil {
		_ = stream.Close()

		return nil, nil, fmt.Errorf("%w: %w", errInterruptedBeforeStart, err)
	}

	return stream, tuner, nil
}

// findTuner は、ストリームを受信しているチューナーを返す (#1467)。チューナーサーバーが返した利用者の ID を、チューナーの一覧の
// 利用者と照合する。見つけられなければ nil を返す。録画には要らないので、見つけられなくても録画は続ける。
func (r *Recorder) findTuner(ctx context.Context, logger *slog.Logger, stream io.ReadCloser) *usedTuner {
	identified, ok := stream.(tunerserver.TunerUserIdentifier)
	if !ok || identified.TunerUserID() == "" {
		return nil
	}
	lister, ok := r.tuner.(TunerLister)
	if !ok {
		return nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, tunerLookupTimeout)
	defer cancel()
	tuners, err := lister.Tuners(lookupCtx)
	if err != nil {
		logger.WarnContext(ctx, "failed to list the tuners to find the one in use", slog.Any("error", err))

		return nil
	}
	tuner := tunerserver.TunerOf(tuners, identified.TunerUserID())
	if tuner == nil {
		logger.WarnContext(ctx, "could not find the tuner of the stream", slog.String("tuner_user_id", identified.TunerUserID()))

		return nil
	}

	return &usedTuner{index: int64(tuner.Index), name: tuner.Name}
}

// openForWriting は、ストリームを開き、書き始めるストリームと、その最初のデータを読んだ時刻を返す。
// 開けなければ、開き直すか、録画を終えるか、担当を手放す (retryOpen)。created は録画のセグメントの数、wrote はこの mikan が作った数。
// 遅れた番組を待つときは、放送中になるまで書かずに待ち、バッファした直近の分から書く (#1046)。
func (r *Recorder) openForWriting(
	ctx context.Context, logger *slog.Logger, assignment *Assignment, recording *sqlc.Recording, reservation *sqlc.GetReservationForRecordingRow,
	tracker *endTracker, result *sessionResult, created, wrote int, unreachableSince *time.Time,
) waitOutcome {
	stream, tuner, err := r.openStream(ctx, logger, assignment, reservation, tracker)
	if err != nil {
		retry := r.opts.RetryInterval
		if tracker.closing != nil {
			// 前のセグメントを閉じ終えるのを待つ間にチューナーが空くこともあるので、閉じ終えたら、間隔を空けずにもう一度開く。
			r.settleClosing(ctx, logger, tracker, recording, result)
			retry = 0
		}
		done, err := r.retryOpen(ctx, logger, assignment, recording, tracker, result, wrote, unreachableSince, err, retry)

		return waitOutcome{stream: nil, tuner: nil, openedAt: time.Time{}, startedAt: time.Time{}, reopen: !done, done: done, err: err}
	}
	*unreachableSince = time.Time{}
	openedAt := r.clock.Now()
	if done, err := r.awaitClosing(ctx, logger, assignment, recording, tracker, result, stream); done {
		return waitOutcome{stream: nil, tuner: nil, openedAt: openedAt, startedAt: time.Time{}, reopen: false, done: true, err: err}
	}
	// 読み飛ばさずに書き始めるときは、最初のデータを読んだときに、EIT[p/f] を待つ上限を数え始める (#1500)。
	// 開いただけでは数えない。データが遅れて届くと、同じエピソードかを確認する前に確認し終えてしまう (#2383)。
	stream = tracker.recheck.observe(stream)
	outcome := r.waitBeforeWriting(ctx, logger, assignment, recording, tracker, result, stream, openedAt, created)
	outcome.tuner = tuner

	return outcome
}

// retryOpen は、ストリームを開けなかったときに、開き直すか、録画を終えるか、担当を手放すかを決める。録画を終えたか手放したら true を返す。
// チューナーが空くか、チューナーサーバーにつながるまで、予定の終わりまで開き直す。この mikan がまだ何も書いていない (wrote が 0) のに、
// チューナーサーバーにつながらないまま ReleaseAfter が過ぎ、ほかに mikan がいれば、担当を手放す (#524)。
// wait は、開き直す前に待つ時間。
func (r *Recorder) retryOpen(
	ctx context.Context, logger *slog.Logger, assignment *Assignment, recording *sqlc.Recording, tracker *endTracker, result *sessionResult,
	wrote int, unreachableSince *time.Time, err error, wait time.Duration,
) (bool, error) {
	if ctx.Err() != nil {
		return true, context.Cause(ctx)
	}
	result.failed(streamFailure(err), err)
	if r.unreachableTooLong(ctx, result.lastFailure, wrote, unreachableSince) {
		logger.WarnContext(ctx, "the tuner server has been unreachable; releasing the assignment", slog.Any("error", err))

		return true, r.release(ctx, recording, result.lastFailure, result.lastError)
	}
	logger.WarnContext(ctx, "failed to open the service stream; retrying", slog.Any("error", err))

	return r.waitDisconnected(ctx, logger, assignment, recording, tracker, result, wait)
}

// retryCreate は、セグメントを作れなかったときに、担当を手放すか、やり直すかを決める。録画を終えたか手放したら true を返す。
// まだ何も作っていなくても、その場では失敗にせず、作れるようになるまで、予定の終わりまでやり直す (#519、#2195)。
// 引き継ぎの瞬間の一時的なエラーで、録画を失わないためである。予定の終わりまで何も録れなければ、finish が、最後に作れなかった理由で失敗にする。
func (r *Recorder) retryCreate(
	ctx context.Context, logger *slog.Logger, assignment *Assignment, recording *sqlc.Recording, tracker *endTracker, result *sessionResult,
	wrote int, reason domain.RecordingFailureReason, err error,
) (bool, error) {
	if ctx.Err() != nil {
		return true, context.Cause(ctx)
	}
	// この mikan がまだ何も書いていないのに、プールがこの mikan にマウントされていなければ、ほかの mikan に録画させる (#524)。
	// 引き継いだ録画でも、止まる mikan のセグメントは数えない。止まる mikan はもう止まるので、この mikan が録れなければ、録画が欠ける。
	if wrote == 0 && errors.Is(err, kago.ErrPoolNotMounted) && r.hasPeers(ctx) {
		logger.WarnContext(ctx, "the storage pool is not mounted on this mikan; releasing the assignment", slog.Any("error", err))

		// DB に届かずに録画を記録できていなければ、届くのを待って記録してから、理由を残す (#1073)。
		// 理由を残せなくても、担当は手放す。やり直すと、その間はどの mikan も録らない (#2195)。
		if saveErr := r.untilDatabase(ctx, logger, "save the recording before releasing it", func(ctx context.Context) error {
			return tracker.pending.save(ctx, r, tracker)
		}); saveErr != nil {
			return true, saveErr
		}

		return true, r.release(ctx, recording, reason, failureDetail(err))
	}
	logger.WarnContext(ctx, "failed to create a recording file; retrying", slog.Any("error", err))
	result.failed(reason, err)

	return r.waitToReopen(ctx, logger, assignment, recording, tracker, result, r.opts.RetryInterval)
}

// hasPeers は、ほかに動いている mikan がいるかを返す。数えられなければ、いないとみなす。
func (r *Recorder) hasPeers(ctx context.Context) bool {
	if r.opts.Peers == nil {
		return false
	}
	peersCtx, cancel := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
	defer cancel()
	n, err := r.opts.Peers(peersCtx)
	if err != nil {
		r.logger.WarnContext(ctx, "failed to count other mikan instances", slog.Any("error", err))

		return false
	}

	return n > 0
}

// unreachableTooLong は、この mikan がまだ何も書いていない (wrote が 0) のに、チューナーサーバーにつながらないまま ReleaseAfter が過ぎ、
// ほかに mikan がいるかを返す (#524)。チューナーサーバーの再起動はすべての mikan に同時に起きるので、一度つながらないだけでは手放さない。
func (r *Recorder) unreachableTooLong(ctx context.Context, reason domain.RecordingFailureReason, wrote int, since *time.Time) bool {
	if reason != domain.RecordingFailureReasonTunerServerUnreachable || wrote > 0 {
		*since = time.Time{}

		return false
	}
	now := r.clock.Now()
	if since.IsZero() {
		*since = now

		return false
	}

	return now.Sub(*since) >= r.opts.ReleaseAfter && r.hasPeers(ctx)
}

// release は、録画できなかった理由を録画の行に残し、担当を手放させるために ErrRecorderUnavailable を返す (#524)。
// ほかの mikan も録れなければ、neko がこの理由で録画を失敗にする。
func (r *Recorder) release(ctx context.Context, recording *sqlc.Recording, reason domain.RecordingFailureReason, detail string) error {
	hintCtx, cancel := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
	defer cancel()
	err := sqlc.New(r.pool).SetRecordingFailureHint(hintCtx, sqlc.SetRecordingFailureHintParams{
		FailureReason: new(reason), FailureDetail: nonEmpty(detail), Now: r.clock.Now(), ID: recording.ID,
	})
	if err != nil {
		return errors.Join(fmt.Errorf("%w: %s", ErrRecorderUnavailable, reason), fmt.Errorf("failed to record the failure reason: %w", err))
	}

	return fmt.Errorf("%w: %s", ErrRecorderUnavailable, reason)
}

// excludeOverlap は、引き継いで止める古い mikan が、新しい mikan のセグメントが始まった後に数えた品質の集計を、
// 自分のセグメントの集計から差し引くよう記録する (#525)。重なった区間は、新しい mikan のセグメントでも数えるので、
// 差し引かないと二重に数え、録画履歴の閾値を超えて、再放送をまた録ることがある。
func (r *Recorder) excludeOverlap(ctx context.Context, logger *slog.Logger, recording *sqlc.Recording, seg *segment, stats *ts.Stats) {
	end := r.clock.Now()
	// 新しい mikan は、ストリームを開いたと記録してから、セグメントを作る。その間に止められたときのために、少し待つ。
	deadline := time.NewTimer(successorWait)
	defer deadline.Stop()
	for {
		takenOver, err := r.successorStart(ctx, recording, seg)
		if err != nil {
			logger.WarnContext(ctx, "failed to find the segment that took over; counting the overlap twice", slog.Any("error", err))

			return
		}
		if takenOver != nil {
			seg.excluded = countsAfter(seg.samples.list(), *takenOver, end, countsOf(stats))

			return
		}
		select {
		case <-deadline.C:
			return
		case <-time.After(successorPoll):
		}
	}
}

// successorStart は、引き継いだ新しい mikan のセグメントが始まった時刻を返す。まだなければ nil を返す。
func (r *Recorder) successorStart(ctx context.Context, recording *sqlc.Recording, seg *segment) (*time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
	defer cancel()
	files, err := sqlc.New(r.pool).ListRecordingFiles(ctx, recording.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the recording files: %w", err)
	}
	var started *time.Time
	for i := range files {
		file := &files[i]
		if file.Kind != fileKindSegment || file.ID == seg.fileID || !file.StartedAt.After(seg.startedAt) {
			continue
		}
		if started == nil || file.StartedAt.Before(*started) {
			started = &file.StartedAt
		}
	}

	return started, nil
}

// countSegments は、録画の、書いたものがあるセグメントと、書いている途中のセグメントの数を返す。
// セグメントの大きさは閉じたときに書くので、止まる mikan が書いている途中のセグメントは、大きさが 0 のままである。
// 引き継いだ mikan は、それも数えないと、まだ何も録っていないとみなしてしまう (#2195)。
func (r *Recorder) countSegments(ctx context.Context, recordingID uuid.UUID) (int, error) {
	files, err := sqlc.New(r.pool).ListRecordingFiles(ctx, recordingID)
	if err != nil {
		return 0, fmt.Errorf("failed to list the recording files: %w", err)
	}
	n := 0
	for i := range files {
		if files[i].Kind == fileKindSegment && (files[i].Size > 0 || files[i].EndedAt == nil) {
			n++
		}
	}

	return n, nil
}

// interruption は、セグメントへの書き込みが途中で止まった理由をログに残し、録画が失敗したときに記録する理由を返す。
// 書き込めなかったか、閉じられなかったなら保存先、そうでなければストリームの中断とする。
func interruption(ctx context.Context, logger *slog.Logger, closeErr, copyErr error) domain.RecordingFailureReason {
	if closeErr != nil || errors.Is(copyErr, errWrite) {
		logger.WarnContext(ctx, "failed to write the recording file; starting a new one", slog.Any("error", errors.Join(copyErr, closeErr)))

		return domain.RecordingFailureReasonStorageUnavailable
	}
	// EDCB の予約にチューナーを取られた (#1534)。つなぎ直せなければ、この理由で失敗にする。
	if errors.Is(copyErr, tunerserver.ErrTunerPreempted) {
		logger.WarnContext(ctx, "the tuner server took the tuner for another user; reconnecting", slog.Any("error", copyErr))

		return domain.RecordingFailureReasonTunerPreempted
	}
	logger.WarnContext(ctx, "the stream was interrupted; reconnecting", slog.Any("error", copyErr))

	return domain.RecordingFailureReasonStreamInterrupted
}

// waitToReopen は、ストリームを開き直す前に d だけ待つ。d が 0 以下なら待たない。
// 待つ前か、待つ間に録画を止めるときが来たら、録画を終え、true と、録画を終えた結果を返す。
func (r *Recorder) waitToReopen(
	ctx context.Context, logger *slog.Logger, assignment *Assignment, recording *sqlc.Recording, tracker *endTracker, result *sessionResult, d time.Duration,
) (bool, error) {
	if d <= 0 {
		// 予定の終わりに、チューナーサーバーがストリームを閉じることもあるので、開き直す前に、止めるときかを確認する。
		// 切れてすぐなので、途切れた区間は足さない。ただし、切れるまでに何も届いていなければ、前のセグメントの終わりから途切れている。
		end := tracker.check(ctx)
		if end == endNone {
			return false, nil
		}

		return true, r.finish(ctx, logger, assignment, recording, end, result, tracker.disconnected, r.clock.Now(), tracker)
	}

	return r.waitDisconnected(ctx, logger, assignment, recording, tracker, result, d)
}

// waitDisconnected は、ストリームにつながらないまま、開き直す前に d だけ待つ。返す値は waitToReopen と同じ。
func (r *Recorder) waitDisconnected(
	ctx context.Context, logger *slog.Logger, assignment *Assignment, recording *sqlc.Recording, tracker *endTracker, result *sessionResult, d time.Duration,
) (bool, error) {
	end, err := tracker.sleep(ctx, d)
	if err != nil {
		return true, err
	}
	if end == endNone {
		return false, nil
	}

	// つながらないまま終えるので、最後のセグメントの終わりから今までも、途切れた区間にする。
	return true, r.finish(ctx, logger, assignment, recording, end, result, true, r.clock.Now(), tracker)
}

// sessionResult は、この mikan が録画を担当した間の結果。
type sessionResult struct {
	// lastFailure は、最後にストリームを開けなかったか、切れた理由。
	lastFailure domain.RecordingFailureReason
	// lastError は、lastFailure に至ったエラーの本文 (#1467)。録画を失敗にするときに、理由と一緒に残す。
	lastError string
	// stoppedAt は、録画を止めた時刻。ストリームが届くのを待っていた時間も含む。上限で止めた録画かどうかを、これで決める (#3317)。
	stoppedAt time.Time
}

// failed は、録画できなかった理由と、そのエラーを保存する。err が nil なら、本文は空にする。
// EDCB の予約にチューナーを取られたなら (#1534)、どこで気づいても、取られたことを理由にする。
// 取られた後に、チューナーを確保できずにつなぎ直せないときも、取られたことを理由に残す。
// 取られたチューナーが空かないことが、つなぎ直せない元だからである。このときは、エラーの本文も、取られたときのものを残す。後のチューナーを確保できなかった本文では、元が分からないからである。
func (s *sessionResult) failed(reason domain.RecordingFailureReason, err error) {
	if s.lastFailure == domain.RecordingFailureReasonTunerPreempted && reason == domain.RecordingFailureReasonTunerUnavailable &&
		!errors.Is(err, tunerserver.ErrTunerPreempted) {
		return
	}
	if errors.Is(err, tunerserver.ErrTunerPreempted) {
		reason = domain.RecordingFailureReasonTunerPreempted
	}
	s.lastFailure = reason
	s.lastError = failureDetail(err)
}

// MaxFailureDetail は、録画に残すエラーの本文の、最大の文字数。チューナーサーバーが返す本文は長いことがあるので、切り詰める。
// 切り詰めたことを示す省略記号も、この文字数に含める。
const MaxFailureDetail = 1000

// failureDetail は、録画に残すエラーの本文を返す (#1467)。err が nil なら空にする。
func failureDetail(err error) string {
	if err == nil {
		return ""
	}
	detail := []rune(err.Error())
	if len(detail) > MaxFailureDetail {
		return string(detail[:MaxFailureDetail-1]) + "…"
	}

	return string(detail)
}

// closeStaleFiles は、録画の書きかけのファイルのうち、staleBefore より前から書き込みのないものを、落ちた mikan が残したものとして、
// ファイルの大きさと、最後に書き込んだ時刻で閉じる。
func (r *Recorder) closeStaleFiles(ctx context.Context, recordingID uuid.UUID, staleBefore time.Time) error {
	q := sqlc.New(r.pool)
	files, err := q.ListOpenRecordingFiles(ctx, recordingID)
	if err != nil {
		return fmt.Errorf("failed to list the open recording files: %w", err)
	}
	for i := range files {
		// ファイルを読めなければ、書き込んだ時刻も分からないので、記録している大きさのまま、書き始めた時刻で閉じる。
		size, writtenAt := files[i].Size, files[i].StartedAt
		if path, err := r.store.Path(files[i].PoolID, files[i].Path); err == nil {
			if info, err := os.Stat(path); err == nil {
				size, writtenAt = info.Size(), maxTime(info.ModTime(), files[i].StartedAt)
			}
		}
		if !writtenAt.Before(staleBefore) {
			continue
		}
		if err := q.CloseRecordingFile(ctx, sqlc.CloseRecordingFileParams{Size: size, EndedAt: &writtenAt, ID: files[i].ID}); err != nil {
			return fmt.Errorf("failed to close an abandoned recording file: %w", err)
		}
	}

	return nil
}

// finish は、録画を止めた理由と、セグメントの時間の範囲から、途切れた区間と録画の最後の状態を決めて記録する (設計書 5.2、5.5)。
// 途切れた区間は、書けたセグメントの時間の範囲のすき間とする。引き継ぎで重なった範囲は、途切れていない。
// ストリームにつながらないまま終えるなら (disconnected)、最後のセグメントの終わりから今 (now) までも、途切れた区間とする。
// now は、録画を止めた時刻。DB に届かない間は、届くまでやり直し、止めた時刻で記録する (#1073)。
// 番組が延長したか分からないまま、届かないストリームを待っていたなら、待った分は録画に含めない (endTracker.stalledEnd)。
func (r *Recorder) finish(
	ctx context.Context, logger *slog.Logger, assignment *Assignment, recording *sqlc.Recording, end endReason, result *sessionResult, disconnected bool,
	now time.Time, tracker *endTracker,
) error {
	// 書いたファイルをすべて fsync し終えて記録するまで、名前を確定させず、消しもしない (設計書 5.2)。
	r.settleClosing(ctx, logger, tracker, recording, result)
	if end == endSameEpisode {
		return r.abandon(ctx, logger, assignment, recording, tracker)
	}
	// バッファからコピーしたセグメントも、録画の途切れた区間と、セグメントをつなぐ処理に入れるため、コピーし終えてから終える。
	tracker.backfill.wait()
	// 落ちた mikan が残した書きかけのファイルを閉じる。止まる mikan は、ストリームを開いたのを見てから、RenewInterval ごとに確認して止まるので、
	// それより長く書き込みのないファイルは、落ちた mikan のものとする。予定の終わりの後に引き継いだ録画なら、前の mikan はもう書かないので、
	// 予定の終わりの間際まで書いて落ちた mikan のファイルも閉じる (#2719)。
	staleBefore := now.Add(-2 * DefaultRenewInterval)
	if tracker.leftOver {
		staleBefore = r.clock.Now()
	}
	result.stoppedAt = now
	if disconnected {
		now = tracker.stalledEnd(now)
	}

	err := r.untilDatabase(ctx, logger, "finish the recording", func(ctx context.Context) error {
		if err := tracker.pending.save(ctx, r, tracker); err != nil {
			return err
		}
		if err := tracker.persist(ctx); err != nil {
			return err
		}
		// 確認し直している間に録画を終えるときも、完了か失敗の通知より先に、録画の開始を通知する (#1500)。
		if err := tracker.recheck.notifyStarted(ctx); err != nil {
			return err
		}

		return r.finishOnce(ctx, logger, assignment, recording, end, result, disconnected, now, staleBefore)
	})
	// 予定の終わりから ResumeAfterEndLimit を過ぎても、DB のエラーで録画を終えられなければ、ほかの mikan に任せられないので、
	// 録画の状態だけを記録して終える (#2199)。通知、録画履歴、スクランブルの判定は諦める。終えずにいると、neko が録画を失敗にする。
	if err == nil || ctx.Err() != nil || tracker.pending.waiting() || !r.pastResumeLimit(tracker) || (!database.IsUnavailable(err) && !isDatabaseError(err)) {
		return err
	}
	logger.ErrorContext(ctx, "failed to finish the recording with its records; recording its state only", slog.Any("error", err))

	return r.finishBare(ctx, logger, assignment, recording, end, result, disconnected, now, staleBefore)
}

// pastResumeLimit は、ほかの mikan に録画を終えさせられないかどうかを返す (#2199)。最後に読めた予約の予定の終わり (延長したなら延長した終わり) から
// ResumeAfterEndLimit が過ぎたか、予定の終わりがない (割り当てを消された) ときである。どちらも、resumable が手放させない。
func (r *Recorder) pastResumeLimit(tracker *endTracker) bool {
	end := tracker.plannedEnd()

	return end == nil || !r.clock.Now().Before(end.Add(ResumeAfterEndLimit))
}

// finishBare は、録画の状態だけを記録して録画を終える (#2199)。状態は、録画のセグメントと、判定対象のドロップから、finishOnce と同じ決まりで決める。
// 途切れた区間の記録、通知、録画履歴、スクランブルの判定はしない。録画を終える記録がそのどれかで失敗し続けたときに使う。
// staleBefore より前から書き込みのない書きかけのファイルは、落ちた mikan のものとして閉じる。
func (r *Recorder) finishBare(
	ctx context.Context, logger *slog.Logger, assignment *Assignment, recording *sqlc.Recording, end endReason, result *sessionResult, disconnected bool,
	now, staleBefore time.Time,
) error {
	return r.untilDatabase(ctx, logger, "finish the recording with its state only", func(ctx context.Context) error {
		// 落ちた mikan が残した書きかけのセグメントを閉じる。閉じられなくても、状態の記録は止めない。
		if err := r.closeStaleFiles(ctx, recording.ID, staleBefore); err != nil {
			logger.WarnContext(ctx, "failed to close the abandoned recording files", slog.Any("error", err))
		}
		stopped, err := r.stopRequested(ctx, assignment, end)
		if err != nil {
			return err
		}
		state, reason, detail := domain.RecordingStateStopped, domain.RecordingFailureReason(""), ""
		if !stopped {
			state, reason, detail, err = r.bareState(ctx, recording.ID, result, disconnected, now)
			if err != nil {
				return err
			}
		}
		err = r.finishBareOnce(ctx, assignment, recording.ID, state, reason, detail, now)
		if errors.Is(err, errSuperseded) {
			logger.InfoContext(ctx, "did not finish the recording with its state only; it was taken over", domain.InvariantStaleGenerationRejected.Attr())

			return nil
		}
		if err == nil {
			logger.WarnContext(ctx, "finished the recording with its state only", slog.String("state", string(state)))
		}

		return err
	})
}

// bareState は、finishBare で終える録画の状態と、失敗にするときの理由とエラーの本文を返す。
func (r *Recorder) bareState(
	ctx context.Context, recordingID uuid.UUID, result *sessionResult, disconnected bool, now time.Time,
) (domain.RecordingState, domain.RecordingFailureReason, string, error) {
	q := sqlc.New(r.pool)
	files, err := q.ListRecordingFiles(ctx, recordingID)
	if err != nil {
		return "", "", "", fmt.Errorf("failed to list the recording files: %w", err)
	}
	gaps, recorded := gapsOf(files, nil, now, disconnected)
	cutOff, neverAired, err := r.cutOff(ctx, recordingID, result.stoppedAt)
	if err != nil {
		return "", "", "", err
	}
	if cutOff && neverAired {
		return domain.RecordingStateFailed, domain.RecordingFailureReasonProgramNotFound, "", nil
	}
	if !recorded {
		if result.lastFailure == "" {
			return domain.RecordingStateFailed, domain.RecordingFailureReasonStreamInterrupted, "", nil
		}

		return domain.RecordingStateFailed, result.lastFailure, result.lastError, nil
	}
	drops, err := q.GetRecordingJudgedDrops(ctx, recordingID)
	if err != nil {
		return "", "", "", fmt.Errorf("failed to get the drops of the recording: %w", err)
	}

	return domain.FinishedRecordingState(cutOff || len(gaps) > 0, drops), "", "", nil
}

// stopRequested は、ユーザーが録画を中止したかどうかを返す。止めた理由 end が中止でなくても、予約を読み直して確認する。
// DB に届かない間に中止されると、予定の終わりまで録ってから、中止されたと分かるからである (#2968)。
func (r *Recorder) stopRequested(ctx context.Context, assignment *Assignment, end endReason) (bool, error) {
	if end == endStopped {
		return true, nil
	}
	stopped, err := sqlc.New(r.pool).IsRecordingStopRequested(ctx, assignment.ReservationID)
	if err != nil {
		return false, fmt.Errorf("failed to check whether the recording was stopped: %w", err)
	}

	return stopped, nil
}

// finishBareOnce は、今の世代の mikan なら、録画のセグメントの名前を確定させ (#2449)、録画を state で終える。
// 今の世代でなければ errSuperseded を返す。終えられなければ、確定させて移したファイルを元に戻す。
func (r *Recorder) finishBareOnce(
	ctx context.Context, assignment *Assignment, recordingID uuid.UUID, state domain.RecordingState, reason domain.RecordingFailureReason,
	detail string, now time.Time,
) error {
	var settlement *segjoin.Settlement
	err := database.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		finished, err := lockToFinish(ctx, q, assignment, recordingID, now)
		if err != nil || finished {
			return err
		}
		// 通知しないので、つなぐジョブも、名前を確定させるジョブも投入されない。ここで確定させる。確定できなければ、
		// 名前が確定しないまま残った録画を探す定期ジョブ (segjoin.SweepArgs) が確定させる。
		settlement, err = r.settleFiles(ctx, tx, recordingID, false)
		if err != nil {
			return err
		}
		var failure *domain.RecordingFailureReason
		if reason != "" {
			failure = new(reason)
		}
		if err := q.FinishRecording(ctx, sqlc.FinishRecordingParams{
			State: state, FailureReason: failure, FailureDetail: nonEmpty(detail), Now: &now, ID: recordingID,
		}); err != nil {
			return fmt.Errorf("failed to finish the recording: %w", err)
		}
		_, err = notify.Publish(ctx, tx, r.clock, notify.RecordingsChannel)

		return err
	})

	return r.resolveFinish(ctx, settlement, recordingID, now, err)
}

// finishOnce は、finish を 1 度だけ試す。staleBefore より前から書き込みのない書きかけのファイルは、落ちた mikan のものとして閉じる。
func (r *Recorder) finishOnce(
	ctx context.Context, logger *slog.Logger, assignment *Assignment, recording *sqlc.Recording, end endReason, result *sessionResult, disconnected bool,
	now, staleBefore time.Time,
) error {
	stopped, err := r.stopRequested(ctx, assignment, end)
	if err != nil {
		return err
	}
	if stopped {
		logger.InfoContext(ctx, "the reservation was disabled or deleted while recording; stopping the recording")
	}
	if err := r.closeStaleFiles(ctx, recording.ID, staleBefore); err != nil {
		return err
	}
	files, err := sqlc.New(r.pool).ListRecordingFiles(ctx, recording.ID)
	if err != nil {
		return fmt.Errorf("failed to list the recording files: %w", err)
	}
	plannedStart, found, err := r.plannedStart(ctx, assignment, recording.ID)
	if err != nil {
		return err
	}
	var expectedStart *time.Time
	if found {
		expectedStart = &plannedStart
	}
	gaps, recorded := gapsOf(files, expectedStart, now, disconnected)
	cutOff, neverAired, err := r.cutOff(ctx, recording.ID, result.stoppedAt)
	if err != nil {
		return err
	}
	// 番組が上限より後ろへ動き、一度も放送中にならなかった。録った TS は残すが、予約した番組は入っていないので失敗にする (#3317)。
	if cutOff && neverAired && !stopped {
		logger.WarnContext(ctx, "the program moved past the extension limit without going on the air")

		return r.fail(ctx, assignment, recording, domain.RecordingFailureReasonProgramNotFound, "", now)
	}
	if !recorded && !stopped {
		reason, detail := result.lastFailure, result.lastError
		if reason == "" {
			reason, detail = domain.RecordingFailureReasonStreamInterrupted, ""
		}
		logger.WarnContext(ctx, "nothing was recorded", slog.String("reason", string(reason)))

		return r.fail(ctx, assignment, recording, reason, detail, now)
	}
	encoded, err := json.Marshal(gaps)
	if err != nil {
		return fmt.Errorf("failed to encode the recording gaps: %w", err)
	}
	if err := sqlc.New(r.pool).SetRecordingGaps(ctx, sqlc.SetRecordingGapsParams{Gaps: encoded, Now: now, ID: recording.ID}); err != nil {
		return fmt.Errorf("failed to record the gaps: %w", err)
	}

	// 引き継ぎや再開で、前のセグメントにドロップがあることもあるので、録画全体の集計で決める。
	// 映像と音声の PID にドロップがなければ、「ドロップあり」にしない (設計書 5.5)。
	finished, err := sqlc.New(r.pool).GetRecording(ctx, recording.ID)
	if err != nil {
		return fmt.Errorf("failed to get the recording: %w", err)
	}
	finalState := domain.FinishedRecordingState(cutOff || len(gaps) > 0, finished.JudgedDrops)
	if stopped {
		finalState = domain.RecordingStateStopped
	}
	if err := r.complete(ctx, assignment, recording.ID, finalState, "", "", now); err != nil {
		return err
	}
	logger.InfoContext(ctx, "finished recording", slog.String("state", string(finalState)))

	return nil
}

// gap は、途切れた区間。
type gap struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// plannedStart は、予約の予定の開始を返す。割り当てが消えていれば、番組の開始を返す。
// 予約が消えていれば、冒頭の欠けは確認しないので、found を false にする。
// 遅れた番組を待った録画では、放送の開始から、先に書く分の長さを引いた時刻にする。遅れた分は、欠けたのではない (#1046)。
func (r *Recorder) plannedStart(ctx context.Context, assignment *Assignment, recordingID uuid.UUID) (time.Time, bool, error) {
	q := sqlc.New(r.pool)
	reservation, err := q.GetReservationForRecording(ctx, assignment.ReservationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("failed to get the reservation: %w", err)
	}
	planned := reservation.StartAt
	if reservation.PlannedStartAt != nil {
		planned = *reservation.PlannedStartAt
	}
	recording, err := q.GetRecording(ctx, recordingID)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("failed to get the recording: %w", err)
	}
	if recording.WaitedForBroadcast && recording.BroadcastStartedAt != nil {
		startMargin := time.Duration(domain.DefaultMarginSeconds) * time.Second
		if settings, err := r.settings(ctx, &reservation); err == nil {
			startMargin = time.Duration(settings.StartMarginSeconds) * time.Second
		}
		planned = maxTime(planned, recording.BroadcastStartedAt.Add(-min(startMargin, MaxPreroll)))
	}

	return planned, true, nil
}

// gapsOf は、書けたセグメントの時間の範囲のすき間を、途切れた区間として返す。書けたセグメントがなければ false を返す。
// 書いている途中のセグメントは、now まで書いているものとする。trailing なら、最後のセグメントの終わりから now までも途切れた区間にする。
// 最初のセグメントが、予定の開始 plannedStart より LateStartTolerance を超えて遅れて始まったら、その間も途切れた区間にする (#517)。
func gapsOf(files []sqlc.RecordingFile, plannedStart *time.Time, now time.Time, trailing bool) ([]gap, bool) {
	type span struct{ from, to time.Time }
	spans := []span{}
	writing := false
	for i := range files {
		file := &files[i]
		switch {
		case file.Kind != fileKindSegment:
		case file.EndedAt == nil:
			writing = true
			spans = append(spans, span{from: file.StartedAt, to: now})
		case file.Size > 0:
			spans = append(spans, span{from: file.StartedAt, to: *file.EndedAt})
		}
	}
	if len(spans) == 0 {
		return []gap{}, false
	}
	slices.SortFunc(spans, func(a, b span) int { return a.from.Compare(b.from) })
	gaps := []gap{}
	if plannedStart != nil && spans[0].from.After(plannedStart.Add(LateStartTolerance)) {
		gaps = append(gaps, gap{From: *plannedStart, To: spans[0].from})
	}
	covered := spans[0].to
	for _, s := range spans[1:] {
		if s.from.After(covered) {
			gaps = append(gaps, gap{From: covered, To: s.from})
		}
		covered = maxTime(covered, s.to)
	}
	if trailing && !writing && covered.Before(now) {
		gaps = append(gaps, gap{From: covered, To: now})
	}

	return gaps, true
}

// waitUntilOpen は、予定の開始からチューニングにかかる時間を差し引いた時刻まで待ち、そのときの予約を返す。
// 待つ間に予約を無効にしたか、予定の終わりが過ぎたら、録画しないので false を返す。ただし、延長で予定の終わりを過ぎて録っている録画なら、
// 続きを録るので true を返す (overtime)。予約を読めなければ、読めるまでやり直す。
func (r *Recorder) waitUntilOpen(ctx context.Context, assignment *Assignment) (sqlc.GetReservationForRecordingRow, *sessionCache, bool, error) {
	ticker := time.NewTicker(r.opts.Tick)
	defer ticker.Stop()
	// cache は、最後に読めた予約と録画設定。開始の前後に DB に届かなくても、これで録画を始める (#1073)。
	var cache *sessionCache
	for {
		reservation, err := r.reservationToRecord(ctx, assignment.ReservationID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			// 録画を始める前に予約が消された。無効にしたときと同じく、録画せずに終える。
			return reservation, cache, false, nil
		case err != nil && cache != nil && ctx.Err() == nil:
			// 前に読めていれば、それで始める。DB に届いた後のエラーでも、読めるまで待つと、引き継ぎの間が空く (#2195)。
			// 待つ間は Tick ごとに読み直すので、ログには出さない。
			reservation = cache.reservation
		case err != nil:
			// 一時的に読めなくても諦めない。諦めると担当が終わったことになり、録画されない (#516)。
			if ctx.Err() == nil {
				r.logger.WarnContext(ctx, "failed to get the reservation; retrying", slog.Any("error", err))
			}
			select {
			case <-ctx.Done():
				return reservation, cache, false, context.Cause(ctx)
			case <-ticker.C:
			}

			continue
		case cache == nil:
			cache = r.loadSessionCache(ctx, &reservation)
		default:
			cache.reservation = reservation
		}
		if !reservation.Enabled || reservation.PlannedStartAt == nil || reservation.PlannedEndAt == nil {
			return reservation, cache, false, nil
		}
		// 読めなくて前に読めた予約を使っているなら、録画設定も読み直さない。
		if record, decided := r.decideOpening(ctx, cache, err == nil); decided {
			return reservation, cache, record, nil
		}
		select {
		case <-ctx.Done():
			return reservation, cache, false, context.Cause(ctx)
		case <-ticker.C:
		}
	}
}

// decideOpening は、待っている録画を今始めるかを、cache の予約の予定から決める。1 つ目の戻り値は録画するかどうか、
// 2 つ目の戻り値は決まったかどうかで、false ならまだ待つ。refresh なら、始める直前に録画設定を読み直す。
func (r *Recorder) decideOpening(ctx context.Context, cache *sessionCache, refresh bool) (bool, bool) {
	now := r.clock.Now()
	reservation := &cache.reservation
	if !now.Before(*reservation.PlannedEndAt) {
		return r.loadOvertime(ctx, cache, now)
	}
	if now.Before(reservation.PlannedStartAt.Add(-r.opts.TuningTime)) {
		return false, false
	}
	// 録画設定は、始める直前に読み直す。読めなければ、前に読めたものを使う。
	if refresh {
		cache.refresh(ctx, r, reservation)
	}

	return true, true
}

// reservationToRecord は開始を待つ間に予約を読む。DB への接続が応答のないまま詰まっても、前に読めた予約で録画を始められるよう、
// DB を待つのは DatabaseTimeout までにする。
func (r *Recorder) reservationToRecord(ctx context.Context, reservationID uuid.UUID) (sqlc.GetReservationForRecordingRow, error) {
	ctx, cancel := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
	defer cancel()

	return r.loadReservation(ctx, reservationID)
}

// segment は、書いている録画ファイルと、そのインデックス。
type segment struct {
	poolID string
	path   string
	fileID uuid.UUID
	// tuner は、セグメントを書くストリームを受信していたチューナー (#1467)。見つけられなければ nil。
	tuner     *usedTuner
	file      *os.File
	indexFile *os.File
	buffer    *asyncwrite.Writer
	analyzer  *ts.Analyzer
	startedAt time.Time
	// samples は、書いている間に控えた品質の集計。excluded は、集計から差し引く、引き継がれた後の区間の分 (#525)。
	samples  qualitySamples
	excluded qualityCounts
	// structure は、セグメントで読んだ NIT、SDT、BIT (#2790)。閉じるときに、PAT と PMT と合わせて、録画のストリームの構成にする。
	// 集めていなければ nil。
	structure *ts.StructureCollector
}

// createSegment は、保存先を選んで録画ファイルとインデックスを作り、DB に記録する。失敗したら、録画の失敗の理由も返す。
// startedAt は、セグメントの最初のデータを読んだ時刻。遅れた番組を待った後は、バッファした分を読み始めた時刻になる (#1046)。
func (r *Recorder) createSegment(
	ctx context.Context, logger *slog.Logger, tracker *endTracker, reservation *sqlc.GetReservationForRecordingRow, startedAt time.Time, tuner *usedTuner,
) (*segment, domain.RecordingFailureReason, error) {
	dbCtx, cancel := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
	defer cancel()
	settings := r.cachedSettings(dbCtx, logger, reservation, tracker.pending.cache)
	mounted := r.store.PoolIDs()
	if (settings.PoolID != "" && !slices.Contains(mounted, settings.PoolID)) || len(mounted) == 0 {
		return nil, domain.RecordingFailureReasonStorageUnavailable, fmt.Errorf("%w: %q", kago.ErrPoolNotMounted, settings.PoolID)
	}
	pools := r.cachedPools(dbCtx, logger, mounted, settings.PoolID, tracker.pending.cache)
	// 推定サイズは、これから録る残りの時間から求める。途中で開き直すときに、全長で選ぶと終盤ほど選べなくなる (#519)。
	// 予定の終わりの間際に作り直すときも、minEstimatedDuration の分は見込む。0 に近づくと、空きのないプールにも入るとみなしてしまう (#2195)。
	from := maxTime(r.clock.Now(), *reservation.PlannedStartAt)
	estimated := uint64(max(reservation.PlannedEndAt.Sub(from), minEstimatedDuration)/time.Second) * estimatedBytesPerSecond
	seg, reason, err := r.newSegment(ctx, settings, pools, reservation, startedAt, estimated)
	if err != nil {
		return nil, reason, err
	}
	seg.tuner = tuner

	// DB に届かなければ、ファイルは残して書き続け、記録は DB に届くようになってからにする (#1073)。
	// 先に記録できていないものがあれば、順を守るため、これも後にする。
	err = tracker.pending.writeOrDefer(ctx, r, insertSegment(seg))
	if err != nil {
		// 記録できなかったセグメントは録画に含まれないので、ファイルとインデックスも消す。作り直すたびに残さないようにする (#2195)。
		seg.closeFiles()
		if removeErr := r.store.Remove(seg.poolID, seg.path, seg.fileID); removeErr != nil {
			logger.WarnContext(ctx, "failed to remove the unsaved recording file", slog.String("path", seg.path), slog.Any("error", removeErr))
		}

		return nil, domain.RecordingFailureReasonStorageUnavailable, fmt.Errorf("failed to save the recording file: %w", err)
	}

	return seg, "", nil
}

// newSegment は、推定サイズ estimated の入るプールを選んで、録画ファイルとインデックスを作る。DB には記録しない。
// 失敗したら、録画の失敗の理由も返す。
func (r *Recorder) newSegment(
	ctx context.Context, settings *domain.RecordingSettings, pools []*kago.Pool, reservation *sqlc.GetReservationForRecordingRow,
	startedAt time.Time, estimated uint64,
) (*segment, domain.RecordingFailureReason, error) {
	tmpl, err := reserve.ParseFileNameTemplate(settings.FileNameTemplate)
	if err != nil {
		return nil, domain.RecordingFailureReasonStorageUnavailable, err
	}
	name, err := reserve.RenderFileName(tmpl, &reserve.FileNameData{
		StartAt: reservation.StartAt.In(r.location), EndAt: reservation.EndAt.In(r.location), ServiceName: reservation.ServiceName,
		ChannelType: reservation.ChannelType, Channel: reservation.Channel, Name: reservation.Name, EventID: valueOr(reservation.EventID),
	}, segmentExt)
	if err != nil {
		return nil, domain.RecordingFailureReasonStorageUnavailable, err
	}
	// ファイル名のテンプレートは、/ でディレクトリに分けられる。
	dir, base := path.Split(name)
	poolID, file, rel, reason, err := r.createFile(ctx, pools, estimated, strings.TrimSuffix(dir, "/"), base)
	if err != nil {
		return nil, reason, err
	}
	// インデックスは、データディレクトリの、セグメントのファイルの ID のディレクトリに置く。作れなくても、録画は続ける。
	fileID := id.New()
	structure := ts.NewStructureCollector()
	analyzer, indexFile, indexErr := createIndex(
		r.store, fileID, r.observeTOT, r.logos.Observe,
		func(nit *ts.NIT) {
			r.lineups.Observe(nit)
			structure.OnNIT(nit)
		},
		func(sdt *ts.SDT) {
			r.terrestrial.Observe(sdt)
			structure.OnSDT(sdt)
		},
		structure.OnBIT, r.activities.Observe,
	)
	if indexErr != nil {
		r.logger.WarnContext(ctx, "failed to create the index; recording without it", slog.String("path", rel), slog.Any("error", indexErr))
	}
	seg := &segment{
		poolID: poolID, path: rel, fileID: fileID, tuner: nil, file: file, indexFile: indexFile,
		buffer: asyncwrite.New(file, writeBufferSize, writeBacklog), analyzer: analyzer, startedAt: startedAt,
		samples: qualitySamples{mu: sync.Mutex{}, samples: []qualitySample{}}, excluded: qualityCounts{Drops: 0, JudgedDrops: 0, Errors: 0, Scrambled: 0},
		structure: structure,
	}

	return seg, "", nil
}

// createFile は、推定サイズ estimated の入るプールを選んで、ディレクトリ dir に録画ファイル base を作り、プールの ID と、
// 作ったファイルと、プール内のパスを返す。選んだプールに作れなければ、そのプールを外して選び直す (#2380)。空き容量を取得できても
// 権限がないなどで書けないプールを選び続けると、録画を失うためである。外すのはこの 1 回の作成の間だけである。
// 次のセグメントを作るときは、また優先順位の順に選ぶので、書けるようになったプールをそのまま使い始める。
// 失敗したら、録画の失敗の理由も返す。作れなかったプールがあれば、ほかのプールに入らなくても、容量が足りないのではなく、
// 書けないことを理由にする。
func (r *Recorder) createFile(
	ctx context.Context, pools []*kago.Pool, estimated uint64, dir, base string,
) (string, *os.File, string, domain.RecordingFailureReason, error) {
	candidates := slices.Clone(pools)
	createErrs := []error{}
	for {
		pool, err := r.store.Select(candidates, estimated)
		switch {
		case err != nil && len(createErrs) > 0:
			return "", nil, "", domain.RecordingFailureReasonStorageUnavailable, errors.Join(append(createErrs, err)...)
		case errors.Is(err, kago.ErrNoPoolFits):
			return "", nil, "", domain.RecordingFailureReasonStorageFull, err
		case err != nil:
			return "", nil, "", domain.RecordingFailureReasonStorageUnavailable, err
		}
		// 名前は、録画を終えるか、つないだときに確定させる (設計書 5.2、#2449)。
		file, rel, err := r.store.CreatePart(pool.ID, dir, base)
		if err == nil {
			return pool.ID, file, rel, "", nil
		}
		createErrs = append(createErrs, err)
		// ファイル名が正しくなければ、どのプールでも作れない。
		if errors.Is(err, kago.ErrInvalidPath) {
			return "", nil, "", domain.RecordingFailureReasonStorageUnavailable, errors.Join(createErrs...)
		}
		candidates = slices.DeleteFunc(candidates, func(p *kago.Pool) bool { return p.ID == pool.ID })
		if len(candidates) == 0 {
			return "", nil, "", domain.RecordingFailureReasonStorageUnavailable, errors.Join(createErrs...)
		}
		r.logger.WarnContext(ctx, "failed to create a recording file in the pool; selecting another pool",
			slog.String("pool_id", pool.ID), slog.Any("error", err))
	}
}

// closeFiles は、録画ファイルとインデックスを、書き込まずに閉じる。記録できなかったセグメントを破棄するときに使う。
func (seg *segment) closeFiles() {
	seg.buffer.Abort()
	_ = seg.file.Close()
	if seg.indexFile != nil {
		_ = seg.indexFile.Close()
	}
}

// pools は、録画を書く候補のプールを、優先順位と容量の閾値の設定と一緒に返す (設計書 5.6)。
// 録画設定でプールを指定していれば、そのプールだけを返す。設定のないプールは、優先順位 0、容量の閾値 0 とする。
func poolsFrom(rows []sqlc.StoragePool, mounted []string, poolID string) []*kago.Pool {
	settings := make(map[string]*kago.Pool, len(rows))
	for i := range rows {
		settings[rows[i].ID] = &kago.Pool{ID: rows[i].ID, Priority: int(rows[i].Priority), MinFreeBytes: uint64(max(rows[i].MinFreeBytes, 0))}
	}
	candidates := mounted
	if poolID != "" {
		candidates = []string{poolID}
	}
	pools := make([]*kago.Pool, 0, len(candidates))
	for _, id := range candidates {
		pool, ok := settings[id]
		if !ok {
			pool = &kago.Pool{ID: id, Priority: 0, MinFreeBytes: 0}
		}
		pools = append(pools, pool)
	}

	return pools
}

// CreateIndex は、store のデータディレクトリの、ファイル fileID のディレクトリにインデックスを作り、インデックスを書くパーサーを返す。
// インデックスを作れなければ、インデックスを書かないパーサーと、そのエラーを返す。タイムシフトのチャンクも、同じ作りのインデックスを書く。
// onLogo は、CDT でロゴを読んだときに呼ぶ (#1308)。onNIT と onSDT は、NIT と SDT を読んだときに呼ぶ (#1519)。
// onPresentFollowing は、EIT[p/f] のセクションを読んだときに呼ぶ (#2034)。nil なら呼ばない。
func CreateIndex(
	store *kago.Store, fileID uuid.UUID, onLogo func(*ts.Logo), onNIT func(*ts.NIT), onSDT func(*ts.SDT),
	onPresentFollowing func(*ts.PresentFollowingSection),
) (*ts.Analyzer, *os.File, error) {
	return createIndex(store, fileID, nil, onLogo, onNIT, onSDT, nil, onPresentFollowing)
}

// createIndex は、CreateIndex と同じくインデックスを書くパーサーを返す。onTOT は、TOT を読んだときに呼ぶ (#1309)。nil なら呼ばない。
// onBIT は、BIT を読んだときに呼ぶ (#2790)。nil なら呼ばない。
func createIndex(
	store *kago.Store, fileID uuid.UUID, onTOT func(time.Time), onLogo func(*ts.Logo), onNIT func(*ts.NIT), onSDT func(*ts.SDT),
	onBIT func(*ts.BIT), onPresentFollowing func(*ts.PresentFollowingSection),
) (*ts.Analyzer, *os.File, error) {
	// インデックスを作れなくても、TOT とロゴは読む。
	noIndex := ts.NewAnalyzer(&ts.AnalyzerOptions{
		Index: nil, CutoffPTS: nil, OnTOT: onTOT, OnLogo: onLogo, OnNIT: onNIT, OnSDT: onSDT, OnBIT: onBIT, OnPresentFollowing: onPresentFollowing,
	})
	if _, err := store.CreateSegmentDir(fileID); err != nil {
		return noIndex, nil, err
	}
	index := kago.IndexLocation(fileID)
	path, err := store.Path(index.PoolID, index.Path)
	if err != nil {
		return noIndex, nil, err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return noIndex, nil, fmt.Errorf("failed to create the index file: %w", err)
	}
	writer, err := ts.NewIndexWriter(file)
	if err != nil {
		_ = file.Close()

		return noIndex, nil, err
	}

	return ts.NewAnalyzer(&ts.AnalyzerOptions{
		Index: writer, CutoffPTS: nil, OnTOT: onTOT, OnLogo: onLogo, OnNIT: onNIT, OnSDT: onSDT, OnBIT: onBIT, OnPresentFollowing: onPresentFollowing,
	}), file, nil
}

// endReason は、録画を止めた理由。
type endReason int

const (
	// endNone は、まだ止めていないことを表す。
	endNone endReason = iota
	// endPlanned は、予定の終わりが来たことを表す。
	endPlanned
	// endStopped は、録画中にユーザーが録画を中止した (予約を消したか、無効にした) ことを表す。
	endStopped
	// endDelayed は、予約した番組が遅れて始まるので、書いているセグメントを消して待つことを表す (#1046)。
	endDelayed
	// endSameEpisode は、録り始めに EIT[p/f] で同じエピソードを録画済みと分かったので、録画をやめることを表す (#1500)。
	endSameEpisode
)

// copyUntilEnd は、予定の終わりが来るか、予約を無効にするまで、ストリームを録画ファイルとパーサーに書き、止めた理由を返す。
// 予定の終わりは、予約を読み直して決める。その前にストリームが切れたら、エラーを返す。
// errWrite は、録画ファイルへの書き込みに失敗したこと。ストリームの中断と分けて、失敗の理由を保存先にする (#519)。
var errWrite = errors.New("failed to write the recording file")

// writeErrorWriter は、書き込みのエラーに errWrite を付ける。
type writeErrorWriter struct{ w io.Writer }

func (w writeErrorWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	if err != nil {
		return n, fmt.Errorf("%w: %w", errWrite, err)
	}

	return n, nil
}

// skipUntil は、clk の until まで stream を読み飛ばす。until が過ぎていれば何もしない。
// 読み飛ばす長さは最初に決め、経過時間で計測する。読み飛ばしている間に壁時計が戻っても、読み飛ばし続けて冒頭を失わないようにする。
// 読み飛ばした後に書くデータが TS パケットの途中から始まらないよう、パケットの区切りまで読み飛ばす。
// tee が nil でなければ、読み飛ばす分を tee にも書く。
func skipUntil(clk clock.Clock, stream io.Reader, until time.Time, tee io.Writer) error {
	stopwatch := clk.StartStopwatch()
	length := until.Sub(clk.Now())
	buf := make([]byte, 64*ts.PacketSize)
	skipped := 0
	for stopwatch.Elapsed() < length {
		n, err := stream.Read(buf)
		skipped += n
		if tee != nil && n > 0 {
			_, _ = tee.Write(buf[:n])
		}
		if err != nil {
			return err
		}
	}
	if rest := skipped % ts.PacketSize; rest != 0 {
		if _, err := io.CopyN(io.Discard, stream, int64(ts.PacketSize-rest)); err != nil {
			return err
		}
	}

	return nil
}

func (r *Recorder) copyUntilEnd(ctx context.Context, tracker *endTracker, stream io.ReadCloser, seg *segment) (*ts.Stats, endReason, error) {
	tracker.watch(seg.analyzer)
	ended := make(chan endReason, 1)
	watchCtx, stopWatch := context.WithCancel(ctx)
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		if reason := tracker.wait(watchCtx); reason != endNone {
			ended <- reason
			// 読み込み中のストリームを閉じて、書き込みを止める。
			_ = stream.Close()
		}
	}()

	writer := &flushingWriter{mu: sync.Mutex{}, buffer: seg.buffer, clock: r.clock, sinceFlush: r.clock.StartStopwatch()}
	sampleDone := make(chan struct{})
	go func() {
		defer close(sampleDone)
		ticker := time.NewTicker(r.opts.Tick)
		defer ticker.Stop()
		live := newLiveStatsWriter(r, &tracker.savedRecordingID)
		for {
			stats := seg.analyzer.Stats()
			seg.samples.add(r.clock.Now(), countsOf(stats))
			live.maybeWrite(watchCtx, stats)
			// 書き込みが途絶えても、書いた分をファイルに出す。書き込みのエラーは、閉じるときにも返る。
			_ = writer.flushIfStale()
			select {
			case <-watchCtx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	_, err := io.Copy(io.MultiWriter(writeErrorWriter{w: writer}, seg.analyzer), stream)
	stopWatch()
	<-watchDone
	// セグメントを閉じるときにバッファを書き込むので、その前に、書き込むゴルーチンを止める。
	<-sampleDone
	stats := seg.analyzer.Stats()
	select {
	case reason := <-ended:
		return stats, reason, nil
	default:
	}
	if err == nil {
		err = io.ErrUnexpectedEOF
	}

	return stats, endNone, err
}

// endTracker は、録画中の予約と番組を読み直して、録画を止める時刻を決める (設計書 5.1)。
//   - 予定の終わりは、neko が EPG に合わせて計算し直す予約の予定の終わりにする。
//   - 番組の終了時刻が未定 (延長中) なら、予定の終わりが来るたびに ExtensionStep ずつ延ばす。延ばすのは、録画を始めたときの予定の終わりから MaxExtension まで。
//   - 番組が EPG から消えたら、予定の終わりまで録り続け、録画に番組を見失ったと記録する。
type endTracker struct {
	recorder      *Recorder
	recordingID   uuid.UUID
	reservationID uuid.UUID
	serviceID     int64
	eventID       *int64
	// extendedUntil は、延長中に延ばした終わり。延ばしていなければゼロ値。
	extendedUntil time.Time
	// yields は、同じチューナーの後ろの予約に本編の終わりを削られ、予定の終わりでチューナーを譲るかどうか (recording-first)。
	// 予定の終わりを過ぎると割り当ては計算し直されないので、過ぎる前に最後に読めた値を使う。
	yields bool
	// limit は、延ばせる終わりの上限。
	limit time.Time
	lost  bool
	// broadcast は、録画中の TS の EIT[p/f] から、予約した番組が実際に放送されているかを追う。番組予約とルール予約だけ (#389)。
	broadcast *broadcastTracker
	// analyzer は、今書いているセグメントのパーサー。EIT[p/f] を読む。セグメントを作り直すたびに替わる。
	analyzer atomic.Pointer[ts.Analyzer]
	// serviceID16 は、EIT[p/f] の service_id (サービスの ID の下 5 桁)。
	serviceID16 uint16
	// endMargin は、番組の後ろのマージン。放送が終わってから、これだけ録って止める。
	endMargin time.Duration
	// notBroadcast は、放送されなかったことを記録したかどうか。
	notBroadcast bool
	// leftOver は、予定の終わりの後に担当を取り、前の mikan が録画中のまま残した録画を終えるかどうか (#2719)。
	leftOver bool
	// expectedOnAir は、予約した番組が放送中になるはずの時刻 (#1046)。実際に録画を始めた時刻と予定の開始の早いほうに、開始マージンを足す。
	// 録り始めた後に EPG で予約の開始が後ろに動いても、録画を始めた時刻で決めるので、変えない。録画を始めるのが遅れても、予定の開始で決める。
	expectedOnAir time.Time
	// startMargin は、番組の前のマージン。遅れた番組を待った後に先に書く長さは、これと MaxPreroll の短いほう。
	startMargin time.Duration
	// startedBefore は、この mikan が録り始める前に、予約した番組がすでに放送中になっていたかどうか (引き継ぎや再開)。
	startedBefore bool
	// waited は、遅れた番組を待ったことを、録画に記録したかどうか。
	waited bool
	// last は、最後に読めた予約。DB に届かない間は、これで止めるときを決める (#1073)。
	last sqlc.GetReservationForRecordingRow
	// unreachable は、予約を読もうとして DB に届かなかったかどうか。ログを、届かなくなったときと戻ったときに 1 度ずつ出す。
	unreachable bool
	// pendingBroadcast は、放送の開始と終了を、DB に届かずに記録できなかったかどうか。録画を終えるときに記録し直す (#1073)。
	pendingBroadcast bool
	// pendingNotBroadcast は、放送されなかったことを、DB に届かずに記録できなかったかどうか。録画を終えるときに記録し直す。
	pendingNotBroadcast bool
	// pending は、DB に届かずに記録できていない録画とセグメント (#1073)。
	pending *pendingSave
	// lastProgram は、最後に読めた番組の終わり。DB に届かない間は、これで延長を続ける (#1073)。
	lastProgram *sqlc.GetProgramEndRow
	// stoppedAt は、予定の終わりだと判断した時刻。録画を止めた時刻は、これにそろえる。まだ判断していなければゼロ値。
	stoppedAt time.Time
	// savedRecordingID は、DB に記録した録画の ID。DB に届かずに仮の録画で始めた間は nil (#1073)。
	// 書いているセグメントの様子 (#829) を書くゴルーチンが読むので、atomic で持つ。
	savedRecordingID atomic.Pointer[uuid.UUID]
	// backfill は、遅れて始めた録画に、予定の開始からの分をタイムシフトのバッファからコピーする処理 (#826)。コピーしていなければ nil。
	// 録画を終える前に、コピーし終えるのを待つ。
	backfill *backfill
	// recheck は、録り始めに EIT[p/f] で同じエピソードかを確認し直す状態 (#1500)。確認し直さない録画では nil。
	recheck *episodeRecheck
	// disconnected は、最後に閉じたセグメントに、何も書けなかったかどうか。
	disconnected bool
	// lastWrittenAt は、最後に書いたもののあるセグメントに、書くのをやめた時刻。まだなければゼロ値。
	lastWrittenAt time.Time
	// overtime は、延長や繰り下げで、予定の終わりを過ぎて録っている状態。
	overtime overtimeState
	// closing は、ストリームが切れて、別のゴルーチンで閉じているセグメント。なければ nil。次のセグメントを作る前に記録するので、同時に 1 つだけである。
	closing *closingSegment
}

func newEndTracker(
	r *Recorder, recording *sqlc.Recording, reservation *sqlc.GetReservationForRecordingRow, startMargin, endMargin time.Duration,
) *endTracker {
	t := &endTracker{
		recorder: r, recordingID: recording.ID, reservationID: reservation.ID, serviceID: reservation.ServiceID, eventID: reservation.EventID,
		extendedUntil: time.Time{}, yields: reservation.YieldsTuner, limit: extensionLimit(recording.ExtensionLimitAt, *reservation.PlannedEndAt), lost: false,
		broadcast: nil, analyzer: atomic.Pointer[ts.Analyzer]{}, serviceID16: 0,
		endMargin: endMargin, notBroadcast: false, leftOver: false,
		expectedOnAir: minTime(recording.RecordedFrom, *reservation.PlannedStartAt).Add(startMargin), startMargin: startMargin, startedBefore: recording.BroadcastStartedAt != nil,
		waited: recording.WaitedForBroadcast, last: *reservation, unreachable: false, pendingBroadcast: false, pendingNotBroadcast: false, lastProgram: nil, stoppedAt: time.Time{},
		pending: &pendingSave{
			recording: recording, start: false, closeStale: false, startedAt: time.Time{}, handedOver: false, writes: []pendingWrite{}, cache: nil,
		},
		savedRecordingID: atomic.Pointer[uuid.UUID]{}, backfill: nil, recheck: nil,
		disconnected: false, lastWrittenAt: time.Time{}, overtime: overtimeState{resumedUntil: time.Time{}, until: time.Time{}, saved: time.Time{}},
		closing: nil,
	}
	// 時刻予約や、ID が EIT の範囲に収まらない予約では、EIT[p/f] で追わない。
	sid, ok := ts.BroadcastServiceID(reservation.ServiceID)
	if reservation.EventID != nil && ok && *reservation.EventID >= 0 && *reservation.EventID <= 0xFFFF {
		t.serviceID16 = sid
		t.broadcast = newBroadcastTracker(uint16(*reservation.EventID))
		// 続きを録るなら、前の mikan が見た放送の状態から始める。取るまでの間に番組が終わっていても、放送されなかったとはしない。
		t.broadcast.startedAt, t.broadcast.endedAt = recording.BroadcastStartedAt, recording.BroadcastEndedAt
	}

	return t
}

// watch は、EIT[p/f] を読むパーサーを、今書いているセグメントのものにする。
func (t *endTracker) watch(analyzer *ts.Analyzer) {
	t.analyzer.Store(analyzer)
}

// wait は、録画を止めるときまで待ち、その理由を返す。ctx が終わったら endNone を返す。
// 番組が遅れて始まると分かったら、書いているセグメントを止めて待つよう、endDelayed を返す (#1046)。
func (t *endTracker) wait(ctx context.Context) endReason {
	ticker := time.NewTicker(t.recorder.opts.Tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return endNone
		case <-ticker.C:
		}
		if reason := t.check(ctx); reason != endNone {
			return reason
		}
		// DB に届かない間は、前の番組のセグメントを消せないので、遅れた番組を待ち始めない。届くようになってから待つ (#1073)。
		if !t.unreachable && t.delayed(t.recorder.clock.Now()) {
			return endDelayed
		}
	}
}

// delayed は、番組が始まるはずの時刻から BroadcastStartGrace が過ぎても、予約した番組が一度も放送中にならず、
// EIT[p/f] の次の番組にいるかどうか (#1046)。前の番組 (スポーツ中継など) が延び、予約した番組が遅れて始まるときに当たる。
func (t *endTracker) delayed(now time.Time) bool {
	return !t.startedBefore && t.broadcast.pending() && !now.Before(t.expectedOnAir.Add(BroadcastStartGrace))
}

// mustWait は、ストリームを開いた後、書き始める前に、予約した番組が放送中になるのを待つかどうか (#1046)。
// まだ何も書いていない録画で、番組が始まるはずの時刻から BroadcastStartGrace が過ぎていれば、EIT[p/f] を読んでから決める。
// 遅れた番組を待っている間に、ストリームが切れたときや、ほかの mikan に引き継いだときに当たる。
func (t *endTracker) mustWait(created int, now time.Time) bool {
	return t.broadcast != nil && !t.startedBefore && t.broadcast.startedAt == nil && created == 0 &&
		!now.Before(t.expectedOnAir.Add(BroadcastStartGrace))
}

// sleep は、d の間待つ。その間に録画を止めるときが来たら、その理由を返す。
func (t *endTracker) sleep(ctx context.Context, d time.Duration) (endReason, error) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	ticker := time.NewTicker(t.recorder.opts.Tick)
	defer ticker.Stop()
	for {
		if reason := t.check(ctx); reason != endNone {
			return reason, nil
		}
		select {
		case <-ctx.Done():
			return endNone, context.Cause(ctx)
		case <-timer.C:
			return endNone, nil
		case <-ticker.C:
		}
	}
}

// reload は、予約を読み直す。録画中に予約が消されたら endStopped を返す。読めなければ、false を返す。
// DB に届かない間は、最後に読めた予約を返し、予定の終わりに止められるようにする (#1073)。
func (t *endTracker) reload(ctx context.Context) (sqlc.GetReservationForRecordingRow, endReason, bool) {
	r := t.recorder
	reservation, err := r.loadReservation(ctx, t.reservationID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// 録画中に予約が消された。無効にしたときと同じく、中止として終える。
		return reservation, endStopped, false
	case err != nil && errors.Is(ctx.Err(), context.Canceled):
		return reservation, endNone, false
	case err != nil:
		// DB に届いた後のエラーでも、最後に読めた予約で終わりを決める。読めない間に予定の終わりを過ぎても録り続けないようにする (#2195)。
		if !t.unreachable {
			r.logger.WarnContext(ctx, "failed to reload the reservation; using the last one until it can be read", slog.Any("error", err))
			t.unreachable = true
		}

		return t.last, endNone, true
	}
	if t.unreachable {
		r.logger.InfoContext(ctx, "reloaded the reservation again")
		t.unreachable = false
	}
	// 録画をまだ記録できていないか、上限を記録する前に始めた録画でも、上限で止める。
	if reservation.EventID != nil {
		limitPlanned(&reservation, &t.limit)
	}
	t.last = reservation
	// DB に届くようになったら、録画が終わるのを待たずに、記録できていない録画とセグメントを記録する。
	if t.pending.waiting() {
		if err := t.pending.save(ctx, r, t); err != nil && ctx.Err() == nil {
			r.logger.WarnContext(ctx, "failed to save the recording", slog.Any("error", err))
		}
	}

	return reservation, endNone, true
}

// check は、今が録画を止めるときかを確認する。読めなければ、録画を続ける。
func (t *endTracker) check(ctx context.Context) endReason {
	r := t.recorder
	// checkedAt は、DB を待つ前の時刻。DB に届かずに待たされたら、録画を止めた時刻は、これにする (#1073)。
	checkedAt := r.clock.Now()
	// DB への接続が詰まっても、予定の終わりに気づけるよう、DB を待つのは DatabaseTimeout までにする。
	ctx, cancel := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
	defer cancel()
	q := sqlc.New(r.pool)
	reservation, reason, ok := t.reload(ctx)
	if !ok {
		return reason
	}
	// 割り当てを消されても (予定の時刻が NULL)、無効にしたのでなければ、中止とは扱わない。
	if !reservation.Enabled {
		return endStopped
	}
	now := r.clock.Now()
	// 録り始めに同じエピソードを録画済みと分かったら、録画をやめる (#1500)。DB に届かない間は確認しない。
	if !t.unreachable && t.recheck.check(ctx, now) {
		return endSameEpisode
	}
	// waitedFrom は、DB に届かずに待たされたなら、待ち始めた時刻。待たされていなければ今。
	waitedFrom := now
	if t.unreachable {
		waitedFrom = checkedAt
	}
	if reservation.PlannedEndAt == nil {
		t.stoppedAt = waitedFrom

		return endPlanned
	}
	end := *reservation.PlannedEndAt
	if now.Before(end) {
		t.yields = reservation.YieldsTuner
	}
	t.observeBroadcast(ctx)
	end = t.extend(ctx, q, end, now)
	end, notBroadcast := t.broadcastEnd(end, now)
	if t.yields && !now.Before(*reservation.PlannedEndAt) && end.After(*reservation.PlannedEndAt) {
		// 番組が放送中でも、後ろの予約を始まりから録れるように止める。引き継ぐ前も含めて、まだ放送中になっていなければ、放送されなかったとする。
		r.logger.InfoContext(ctx, "yielding the tuner to another reservation at the planned end",
			domain.InvariantRecordingFirst.Attr(), slog.String("recording_id", t.recordingID.String()))
		end = *reservation.PlannedEndAt
		notBroadcast = notBroadcast || !t.startedBefore && t.broadcast.pending()
	}
	end = t.keepOvertime(ctx, *reservation.PlannedEndAt, end, now)
	if !now.Before(end) {
		if notBroadcast {
			t.markNotBroadcast(ctx)
		}
		t.stoppedAt = stoppedTime(waitedFrom, end, now)
		t.overtime.stop(t.stoppedAt)

		return endPlanned
	}

	return endNone
}

// extend は、番組表の番組の終わりで録画の終わり end を延ばし、延ばした後の終わりを返す。番組が番組表から消えていれば、それを記録する。
func (t *endTracker) extend(ctx context.Context, q *sqlc.Queries, end, now time.Time) time.Time {
	if t.eventID == nil {
		return end
	}
	r := t.recorder
	program, err := t.program(ctx, q)
	switch {
	case errors.Is(err, errNoProgramYet):
	case errors.Is(err, pgx.ErrNoRows):
		t.markLost(ctx)
	case err != nil:
		if ctx.Err() == nil {
			r.logger.WarnContext(ctx, "failed to reload the program", slog.Any("error", err))
		}
	case t.broadcast.leftAir():
		// EIT[p/f] で放送の終わりを検知したら、終わりは broadcastEnd で決める。EPG で終了時刻が未定のままでも延ばさない (#643)。
	case t.yields:
		// 番組の途中で後ろの予約に譲るので、番組の終わりが未定でも、延びても、録画を延ばさない。
	default:
		extended, until := extendEnd(program, end, t.extendedUntil, t.limit, now, t.endMargin)
		if !until.Equal(t.extendedUntil) {
			r.logger.InfoContext(ctx, "the program end is undecided; extending the recording",
				slog.String("recording_id", t.recordingID.String()), slog.Time("until", until))
		}
		end, t.extendedUntil = extended, until
	}

	return end
}

// extendEnd は、番組表の番組 program の終わりで、録画の終わり end を延ばし、延ばした後の終わりと、延長中に延ばした終わりを返す。
// extendedUntil は、これまでの延長中に延ばした終わりで、延ばしていなければゼロ値。limit は、延ばせる終わりの上限。
//   - 終了時刻が未定なら、終わりが来るたびに ExtensionStep ずつ延ばす。
//   - 延長の後に終了時刻が決まったら、決まった終わりと後ろのマージン margin まで録る (#512)。
//     予定の終わりは、過ぎると割り当ての対象から外れて更新されないので、番組の終わりから求める。
func extendEnd(program sqlc.GetProgramEndRow, end, extendedUntil, limit, now time.Time, margin time.Duration) (time.Time, time.Time) {
	switch {
	case program.EndUndecided:
		if !now.Before(end) && !now.Before(extendedUntil) {
			extendedUntil = minTime(now.Add(ExtensionStep), limit)
		}

		return maxTime(end, extendedUntil), extendedUntil
	case !extendedUntil.IsZero():
		return maxTime(end, minTime(program.EndAt.Add(margin), limit)), extendedUntil
	default:
		return end, extendedUntil
	}
}

// stoppedTime は、終わり end を過ぎて now に止めると決めた録画の、止めた時刻を返す。waitedFrom は、DB を待ち始めた時刻で、待っていなければ now。
// 終わりより前に DB を待ち始め、待つ間に終わりを過ぎたなら、止めたのは終わりとする (#1549)。
// 待ち始めた時刻のままにすると、終わりより前に止めたことになり、録った時間が短く記録される。
func stoppedTime(waitedFrom, end, now time.Time) time.Time {
	return minTime(now, maxTime(waitedFrom, end))
}

// errNoProgramYet は、DB に届かず、番組の終わりをまだ一度も読めていないこと。
var errNoProgramYet = errors.New("the program end has not been read yet")

// program は、番組の終わりを読む。DB に届かない間は、最後に読めたものを返す。延長中なら、延長を続けられる (#1073)。
func (t *endTracker) program(ctx context.Context, q *sqlc.Queries) (sqlc.GetProgramEndRow, error) {
	if t.unreachable {
		if t.lastProgram == nil {
			return sqlc.GetProgramEndRow{}, errNoProgramYet
		}

		return *t.lastProgram, nil
	}
	program, err := q.GetProgramEnd(ctx, sqlc.GetProgramEndParams{ServiceID: t.serviceID, EventID: *t.eventID})
	switch {
	case err == nil:
		t.lastProgram = &program
	case err != nil && !errors.Is(err, pgx.ErrNoRows) && t.lastProgram != nil:
		// 予約を読み直した直後に DB に届かなくなるか、DB のエラーで読めなくなっても、最後に読めた番組の終わりで延長を続ける (#2195)。
		return *t.lastProgram, nil
	}

	return program, err
}

// observeBroadcast は、録画中の TS の EIT[p/f] を読み、放送の開始と終了を記録する (#389)。
func (t *endTracker) observeBroadcast(ctx context.Context) {
	analyzer := t.analyzer.Load()
	if t.broadcast == nil || analyzer == nil {
		return
	}
	r := t.recorder
	q := sqlc.New(r.pool)
	// 時刻は EIT[p/f] を読んだ後に取る。先に取ると、その間に届いた EIT[p/f] を、届く前の時刻で記録する。
	pf := analyzer.PresentFollowing(t.serviceID16)
	now := r.clock.Now()
	change := t.broadcast.update(pf, now)
	if change.started {
		if err := q.SetRecordingBroadcastStarted(ctx, sqlc.SetRecordingBroadcastStartedParams{At: &now, ID: t.recordingID}); err != nil {
			t.pendingBroadcast = true
			r.logger.WarnContext(ctx, "failed to record the broadcast start", slog.Any("error", err))
		}
	}
	if change.ended {
		// 放送中が空のまま続いて終わったとみなしたときは、空になった時刻を記録する (#637)。
		if err := q.SetRecordingBroadcastEnded(ctx, sqlc.SetRecordingBroadcastEndedParams{At: t.broadcast.endedAt, ID: t.recordingID}); err != nil {
			t.pendingBroadcast = true
			r.logger.WarnContext(ctx, "failed to record the broadcast end", slog.Any("error", err))
		}
		r.logger.InfoContext(ctx, "the program left the air; recording the end margin",
			slog.String("recording_id", t.recordingID.String()), slog.Duration("margin", t.endMargin))
	}
	if change.delayed {
		// 予定の終わりを過ぎても、放送中になるか延長の上限が来るまで録り続ける。
		r.logger.InfoContext(ctx, "the program is following on EIT[p/f]; waiting for it to start",
			slog.String("recording_id", t.recordingID.String()))
	}
	if change.resumed {
		if err := q.ClearRecordingBroadcastEnded(ctx, sqlc.ClearRecordingBroadcastEndedParams{Now: now, ID: t.recordingID}); err != nil {
			t.pendingBroadcast = true
			r.logger.WarnContext(ctx, "failed to clear the broadcast end", slog.Any("error", err))
		}
		r.logger.InfoContext(ctx, "the program is back on the air; continuing the recording", slog.String("recording_id", t.recordingID.String()))
	}
}

// broadcastEnd は、observeBroadcast で読んだ放送の状態で、EPG から決めた終わり end を決め直す (#389)。
// 放送されなかったなら、notBroadcast を true にする。
func (t *endTracker) broadcastEnd(end, now time.Time) (time.Time, bool) {
	if t.broadcast == nil {
		return end, false
	}

	return t.broadcast.end(end, now, t.endMargin, ExtensionStep, t.limit)
}

// stalledEnd は、ストリームが届かないまま now に止めた録画の、終わりとする時刻を返す。
// 予定の終わりまでに EIT[p/f] が届かなくなると、番組が延長したかは分からない。延長に備えて待った分を途切れた区間にすると、
// 番組を最後まで録れていても途切れありになるので、番組の終わりか、最後に書いた時刻の遅いほうで終わったことにする。
// 番組の終わりの前に切れていれば、番組の終わりまでが途切れた区間になる。延長していたと分かるときは、now をそのまま返す。
func (t *endTracker) stalledEnd(now time.Time) time.Time {
	planned := t.last.PlannedEndAt
	// EPG で終了時刻が未定になった番組は、延長している。
	if planned == nil || !now.After(*planned) || !t.extendedUntil.IsZero() || !t.broadcast.stalledBy(*planned) {
		return now
	}
	end := minTime(*planned, planned.Add(-t.endMargin))
	// 予定の終わりは、過ぎると更新されないので、その後に EPG で延びた終わりは、番組から読む。
	if t.lastProgram != nil {
		end = maxTime(end, t.lastProgram.EndAt)
	}

	return minTime(now, maxTime(end, t.lastWrittenAt))
}

// markNotBroadcast は、予約した番組が放送されなかったことと、その時間に放送されていた番組を、録画に一度だけ記録する。
func (t *endTracker) markNotBroadcast(ctx context.Context) {
	if t.notBroadcast {
		return
	}
	r := t.recorder
	if err := t.saveNotBroadcast(ctx); err != nil {
		// DB に届かないか、DB のエラーなら、録画を終えるときに記録し直す (#2195)。
		t.pendingNotBroadcast = database.IsUnavailable(err) || isDatabaseError(err)
		r.logger.WarnContext(ctx, "failed to record that the program was not broadcast", slog.Any("error", err))

		return
	}
	t.notBroadcast = true
	if _, err := notify.Publish(ctx, r.pool, r.clock, notify.RecordingsChannel); err != nil {
		r.logger.WarnContext(ctx, "failed to notify the recording change", slog.Any("error", err))
	}
	r.logger.WarnContext(ctx, "the program was not broadcast during the planned time", slog.String("recording_id", t.recordingID.String()))
}

// saveNotBroadcast は、放送されなかったことと、その時間に放送されていた番組を記録する。
func (t *endTracker) saveNotBroadcast(ctx context.Context) error {
	r := t.recorder
	var aired *int64
	if present := t.broadcast.present; present != nil {
		aired = new(int64(*present))
	}

	return sqlc.New(r.pool).MarkRecordingNotBroadcast(ctx, sqlc.MarkRecordingNotBroadcastParams{AiredEventID: aired, Now: r.clock.Now(), ID: t.recordingID})
}

// persist は、DB に届かずに記録できなかった放送の状態を、記録し直す (#1073)。録画を終える前に呼ぶ。
// 放送の開始と終了は、一度きりの変化を記録しそこねても、最後の状態を書けば足りる。
func (t *endTracker) persist(ctx context.Context) error {
	r := t.recorder
	q := sqlc.New(r.pool)
	if t.pendingBroadcast && t.broadcast != nil {
		if err := t.persistBroadcast(ctx, q); err != nil {
			return err
		}
		t.pendingBroadcast = false
	}
	if t.pendingNotBroadcast {
		if err := t.saveNotBroadcast(ctx); err != nil {
			return fmt.Errorf("failed to record that the program was not broadcast: %w", err)
		}
		t.pendingNotBroadcast = false
		t.notBroadcast = true
	}

	return t.saveOvertime(ctx)
}

// persistBroadcast は、放送の開始と終了の最後の状態を記録する。
func (t *endTracker) persistBroadcast(ctx context.Context, q *sqlc.Queries) error {
	if started := t.broadcast.startedAt; started != nil {
		if err := q.SetRecordingBroadcastStarted(ctx, sqlc.SetRecordingBroadcastStartedParams{At: started, ID: t.recordingID}); err != nil {
			return fmt.Errorf("failed to record the broadcast start: %w", err)
		}
	}
	if t.broadcast.endedAt != nil {
		if err := q.SetRecordingBroadcastEnded(ctx, sqlc.SetRecordingBroadcastEndedParams{At: t.broadcast.endedAt, ID: t.recordingID}); err != nil {
			return fmt.Errorf("failed to record the broadcast end: %w", err)
		}

		return nil
	}
	if err := q.ClearRecordingBroadcastEnded(ctx, sqlc.ClearRecordingBroadcastEndedParams{Now: t.recorder.clock.Now(), ID: t.recordingID}); err != nil {
		return fmt.Errorf("failed to clear the broadcast end: %w", err)
	}

	return nil
}

// markLost は、番組を見失ったことを、録画に一度だけ記録する。
func (t *endTracker) markLost(ctx context.Context) {
	if t.lost {
		return
	}
	r := t.recorder
	if err := sqlc.New(r.pool).MarkRecordingProgramLost(ctx, sqlc.MarkRecordingProgramLostParams{Now: r.clock.Now(), ID: t.recordingID}); err != nil {
		r.logger.WarnContext(ctx, "failed to record that the program was lost", slog.Any("error", err))

		return
	}
	t.lost = true
	if _, err := notify.Publish(ctx, r.pool, r.clock, notify.RecordingsChannel); err != nil {
		r.logger.WarnContext(ctx, "failed to notify the recording change", slog.Any("error", err))
	}
	r.logger.WarnContext(ctx, "the program disappeared from the EPG; recording until the planned end", slog.String("recording_id", t.recordingID.String()))
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}

	return b
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}

	return b
}

// closeSegment は、録画ファイルとインデックスを書き終え、DB に大きさと時間の範囲を記録し、ドロップを録画の集計に足す。
// ctx は Session の context。リースを失った後や止めるときも、1 度は記録を試す。now は、セグメントに書くのをやめた時刻。
// 何も書かないまま閉じたセグメントは、録画から外して消し、discarded を true にする (discardSegmentFile)。
func (r *Recorder) closeSegment(
	ctx context.Context, logger *slog.Logger, tracker *endTracker, recording *sqlc.Recording, seg *segment, stats *ts.Stats, now time.Time,
) (bool, error) {
	return r.saveClosedSegment(ctx, logger, tracker, recording, seg, stats, now, r.syncAndClose(context.WithoutCancel(ctx), logger, seg))
}

// saveClosedSegment は、閉じ終えたセグメント seg を DB に記録する。errs は、閉じるときのエラーで、返すエラーに含める。
// 引数と返す値の残りは closeSegment と同じ。
func (r *Recorder) saveClosedSegment(
	ctx context.Context, logger *slog.Logger, tracker *endTracker, recording *sqlc.Recording, seg *segment, stats *ts.Stats, now time.Time, errs []error,
) (bool, error) {
	stop := ctx
	ctx = context.WithoutCancel(ctx)
	closeFile := r.closeSegmentFile(logger, recording, seg, stats, now)
	// リースを失った後や止めるときは、続きを録る mikan が、書いている途中のセグメントとして数えているので、消さない (#2195)。
	discarded := stats.Bytes == 0 && stop.Err() == nil
	if discarded {
		closeFile = r.discardSegmentFile(logger, seg)
	}
	writes := []pendingWrite{closeFile, r.saveSegmentStats(seg, stats, now), r.saveLogos}
	if stop.Err() != nil {
		// リースを失ったか、止めるときは、DB に届くのを待たずに、1 度だけ書いてみる。
		return false, errors.Join(append(errs, r.saveOnce(ctx, tracker, recording, writes))...)
	}
	// DB に届かなければ、記録は DB に届くようになってからにし、待たずに次のセグメントに進む (#1073)。
	for _, write := range writes {
		if err := tracker.pending.writeOrDefer(ctx, r, write); err != nil {
			errs = append(errs, err)
		}
	}

	return discarded, errors.Join(errs...)
}

// saveOnce は記録できていないものと writes を、やり直さずに 1 度だけ書く。DB に届かなければ残りも書けないので、書かずに返る。
// DB への接続が応答のないまま詰まっても、mikan が止まれるよう、1 つを書くのに待つのは DatabaseTimeout までにする。
func (r *Recorder) saveOnce(ctx context.Context, tracker *endTracker, recording *sqlc.Recording, writes []pendingWrite) error {
	savePending := func(ctx context.Context, _ *sqlc.Queries, _ uuid.UUID) error {
		return tracker.pending.save(ctx, r, tracker)
	}
	// 延長の終わりを記録できていないまま手放すと、担当を取った mikan は、延長していないものとして録画を終える。
	saveOvertime := func(ctx context.Context, _ *sqlc.Queries, _ uuid.UUID) error {
		if tracker.savedRecordingID.Load() == nil {
			return nil
		}

		return tracker.saveOvertime(ctx)
	}
	errs := make([]error, 0, len(writes)+2)
	for _, write := range append([]pendingWrite{savePending, saveOvertime}, writes...) {
		writeCtx, cancel := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
		err := write(writeCtx, sqlc.New(r.pool), recording.ID)
		cancel()
		errs = append(errs, err)
		if database.IsUnavailable(err) {
			break
		}
	}

	return errors.Join(errs...)
}

// discardSegmentFile は、何も書かないまま閉じたセグメント seg の記録を消し、録画ファイルとインデックスも消す書き込みを返す。
// チューナーサーバーが、ストリームを開いても何も送らずに閉じ続けると、つなぎ直すたびに空のファイルが残り、名前の連番も増え続けるからである。
// 大きさが 0 のセグメントは、書いたもののあるセグメントに数えないので、消しても録画の状態は変わらない。
// 追っかけ再生が開いていることがあるので、配信は、行が消えても次のセグメントへ進む (stream の following)。
// 記録を消してからファイルを消す。DB に届かず消すのが後になっても、記録の残ったファイルを消してしまわないためである。
func (r *Recorder) discardSegmentFile(logger *slog.Logger, seg *segment) pendingWrite {
	return func(ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID) error {
		if err := q.DeleteRecordingFiles(ctx, sqlc.DeleteRecordingFilesParams{RecordingID: recordingID, Ids: []uuid.UUID{seg.fileID}}); err != nil {
			return fmt.Errorf("failed to delete the empty recording file: %w", err)
		}
		if err := r.store.Remove(seg.poolID, seg.path, seg.fileID); err != nil {
			logger.WarnContext(ctx, "failed to remove the empty recording file", slog.String("path", seg.path), slog.Any("error", err))

			return nil
		}
		logger.InfoContext(ctx, "removed the empty recording file", slog.String("path", seg.path))

		return nil
	}
}

// syncAndClose は、セグメント seg の録画ファイルとインデックスを書き込み、fsync してから閉じる (設計書 5.2)。録画ファイルを残せなかったエラーを返す。
// インデックスは、なくても再生できるので、書けなくてもエラーにしない。
func (r *Recorder) syncAndClose(ctx context.Context, logger *slog.Logger, seg *segment) []error {
	errs := []error{}
	if err := seg.buffer.Close(); err != nil {
		errs = append(errs, fmt.Errorf("failed to flush the recording file: %w", err))
	}
	if err := r.opts.SyncFile(seg.file); err != nil {
		errs = append(errs, fmt.Errorf("failed to sync the recording file: %w", err))
	}
	if err := seg.file.Close(); err != nil {
		errs = append(errs, fmt.Errorf("failed to close the recording file: %w", err))
	}
	if seg.indexFile != nil {
		if err := r.opts.SyncFile(seg.indexFile); err != nil {
			logger.WarnContext(ctx, "failed to sync the index file", slog.Any("error", err))
		}
		if err := seg.indexFile.Close(); err != nil {
			logger.WarnContext(ctx, "failed to close the index file", slog.Any("error", err))
		}
	}

	return errs
}

// saveLogos は、セグメントの TS の CDT から集めたロゴを書く (#1308)。録画の様子を書く間隔より短い録画でも、閉じるときに書く。
// 見るためだけなので、書けなくても録画の失敗にしない。書けなかったロゴは、次に書くときに書き直す。
func (r *Recorder) saveLogos(ctx context.Context, q *sqlc.Queries, _ uuid.UUID) error {
	r.logos.Flush(ctx, q)
	r.lineups.Flush(ctx, q)
	r.terrestrial.Flush(ctx, q)
	r.activities.Flush(ctx, q)

	return nil
}

// closeSegmentFile は、セグメント seg の大きさと、表す時間の終わり now を記録する書き込みを返す。
// 音声の構成は、見るためだけなので、書けなくても録画の失敗にしない。
func (r *Recorder) closeSegmentFile(logger *slog.Logger, recording *sqlc.Recording, seg *segment, stats *ts.Stats, now time.Time) pendingWrite {
	// ストリームの構成は、DB に届くのを待つ間に変わらないよう、閉じた時点で作っておく。
	structure := encodeStreamStructure(logger, seg, stats)

	return func(ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID) error {
		if err := q.CloseRecordingFile(ctx, sqlc.CloseRecordingFileParams{Size: stats.Bytes, EndedAt: &now, ID: seg.fileID}); err != nil {
			return fmt.Errorf("failed to save the recording file size: %w", err)
		}
		// EPG から音声の構成をコピーできなかった録画 (時刻予約など) は、TS の EIT[p/f] から読んだもので埋める (設計書 5.3)。
		if audios, ok, err := ts.RecordingAudios(stats.Events, recording.ServiceID, recording.EventID); err != nil {
			logger.WarnContext(ctx, "failed to encode the audio components", slog.Any("error", err))
		} else if ok {
			if err := q.SetRecordingAudiosIfUnknown(ctx, sqlc.SetRecordingAudiosIfUnknownParams{Audios: audios, Now: now, ID: recordingID}); err != nil {
				logger.WarnContext(ctx, "failed to save the audio components", slog.Any("error", err))
			}
		}
		// 映像の形式は、EPG の解像度より確かなので、録画の解像度にも使う (#1310)。書けなくても録画の失敗にしない。
		if err := videoformat.Save(ctx, q, recordingID, seg.fileID, seg.startedAt, stats.Video); err != nil {
			logger.WarnContext(ctx, "failed to save the video format", slog.Any("error", err))
		}
		// ストリームの構成は、セグメントを閉じるたびに書き直すので、録画の構成は、最後に閉じたセグメントのものになる。
		// 録画の解析と同じ決め方である (#2790)。見るためだけなので、書けなくても録画の失敗にしない。
		if structure != nil {
			err := q.SetRecordingStreamStructure(ctx, sqlc.SetRecordingStreamStructureParams{StreamStructure: structure, Now: now, ID: recordingID})
			if err != nil {
				logger.WarnContext(ctx, "failed to save the stream structure", slog.Any("error", err))
			}
		}

		return nil
	}
}

// encodeStreamStructure は、セグメント seg を閉じたときのストリームの構成の JSON を返す (#2790)。集めていないか、読めなければ nil を返す。
func encodeStreamStructure(logger *slog.Logger, seg *segment, stats *ts.Stats) []byte {
	if seg.structure == nil {
		return nil
	}
	structure := seg.structure.Build(stats)
	if structure == nil {
		return nil
	}
	encoded, err := json.Marshal(structure)
	if err != nil {
		logger.Warn("failed to encode the stream structure", slog.Any("error", err))

		return nil
	}

	return encoded
}

// saveSegmentStats は、セグメント seg のドロップ、エラー、スクランブルの数を、録画に足す書き込みを返す。
func (r *Recorder) saveSegmentStats(seg *segment, stats *ts.Stats, now time.Time) pendingWrite {
	return func(ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID) error {
		if err := addSegmentStats(ctx, q, seg, stats, now); err != nil {
			return err
		}
		// 閉じたセグメントの数は、録画に足したので、書いているセグメントの様子を 0 に戻す (#829)。見るためだけなので、書けなくても止めない。
		_ = q.ResetRecordingLiveStats(ctx, sqlc.ResetRecordingLiveStatsParams{Now: now, RecordingID: recordingID})

		return nil
	}
}

// addSegmentStats は、セグメント seg のドロップ、エラー、スクランブルの数を録画に足し、PID ごとの内訳 (#473) を記録する。
// 同じセグメントで 2 回呼んでも、録画に足すのは 1 回だけである。
func addSegmentStats(ctx context.Context, q *sqlc.Queries, seg *segment, stats *ts.Stats, now time.Time) error {
	pidStats, err := json.Marshal(ts.PIDQualities(stats, stats.PIDs))
	if err != nil {
		return fmt.Errorf("failed to encode the PID stats: %w", err)
	}
	var errorsCount, scrambled int64
	for _, pid := range stats.PIDs {
		errorsCount += pid.Errors
		scrambled += pid.Scrambled
	}
	// 引き継がれた後の区間は、新しい mikan のセグメントで数えるので、差し引く (#525)。
	counted := qualityCounts{
		Drops: drops(stats), JudgedDrops: ts.JudgedDrops(stats, stats.PIDs), Errors: errorsCount, Scrambled: scrambled,
	}.minus(seg.excluded)
	err = q.AddRecordingStats(ctx, sqlc.AddRecordingStatsParams{
		Drops: max(counted.Drops, 0), JudgedDrops: max(counted.JudgedDrops, 0), Errors: max(counted.Errors, 0), Scrambled: max(counted.Scrambled, 0), Now: now,
		PIDStats: pidStats, FileID: seg.fileID,
	})
	if err != nil {
		return fmt.Errorf("failed to save the recording stats: %w", err)
	}

	return nil
}

// fail は、録画を失敗にし、理由とエラーの本文 (#1467) を記録する。担当は終わったことにするので、nil を返す。at は、録画を止めた時刻。
func (r *Recorder) fail(ctx context.Context, assignment *Assignment, recording *sqlc.Recording, reason domain.RecordingFailureReason, detail string, at time.Time) error {
	return r.complete(ctx, assignment, recording.ID, domain.RecordingStateFailed, reason, detail, at)
}

// nonEmpty は、空でない文字列へのポインタを返す。空なら nil にして、DB に NULL を書く。
func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}

	return &s
}

// start は、予約の録画を始め、新しく始めたときは、録画の開始を通知する (設計書 6.2)。引き継ぎや再開で続きを録るときは通知しない。
// at は、録画を始めた時刻。DB に届かずに記録が遅れても、この時刻で記録する (#1073)。
// deferStarted なら、録画の開始は通知しない。録り始めに同じエピソードかを確認し直してから通知する (#1500)。新しく始めたかどうかも返す。
func (r *Recorder) start(
	ctx context.Context, reservation *sqlc.GetReservationForRecordingRow, at time.Time, deferStarted bool,
) (sqlc.Recording, bool, error) {
	var recording sqlc.Recording
	inserted := false
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		started, err := sqlc.New(tx).StartRecording(ctx, sqlc.StartRecordingParams{
			ID: id.New(), ReservationID: reservation.ID, ServiceID: reservation.ServiceID, EventID: reservation.EventID,
			Name: reservation.Name, Description: reservation.Description,
			NameNormalized: new(domain.Normalize(reservation.Name)), DescriptionNormalized: new(domain.Normalize(reservation.Description)),
			StartAt: reservation.StartAt, EndAt: reservation.EndAt,
			RecordedFrom: maxTime(at, *reservation.PlannedStartAt), Now: at, ExtensionLimitAt: extensionLimitOf(reservation),
		})
		if err != nil {
			return fmt.Errorf("failed to start the recording: %w", err)
		}
		recording = started.Recording
		if !started.Inserted {
			return nil
		}
		inserted = true
		// 予約は録画の後に消えるので、予約した人を録画に残す。容量の管理が、予約した人が見終えた録画を見分けるのに使う (#3274)。
		err = sqlc.New(tx).InsertRecordingRequesters(ctx, sqlc.InsertRecordingRequestersParams{RecordingID: recording.ID, ReservationID: reservation.ID})
		if err != nil {
			return fmt.Errorf("failed to record the users who requested the recording: %w", err)
		}
		// 時刻予約の録画は番組と対応しないので、番組と同じ時刻に始まっても、番組の結びつきをコピーしない。
		if recording.EventID != nil {
			// 解像度と同じく、録画を始めたときの番組とアニメの作品の結びつきをコピーする (設計書 3.8)。
			if err := anime.CopyToRecording(ctx, tx, recording.ID, recording.ServiceID, recording.StartAt, at); err != nil {
				return err
			}
			// ドラマの番組と TMDB の作品とエピソードの結びつきも、同じくコピーする (#1651、設計書 3.9)。
			if err := drama.CopyToRecording(ctx, tx, recording.ID, recording.ServiceID, recording.StartAt, at); err != nil {
				return err
			}
		}
		if _, err := notify.Publish(ctx, tx, r.clock, notify.RecordingsChannel); err != nil {
			return err
		}
		// 記録するまでに予約を消されていれば、届ける相手が分からず、中止した録画なので、開始を通知しない。
		if deferStarted || recording.ReservationID == nil {
			return nil
		}

		return r.emitStarted(ctx, tx, &recording, reservation.ID, reservation.ServiceName)
	})

	return recording, inserted, err
}

// emitStarted は、録画 recording の開始を通知する (設計書 6.2)。
func (r *Recorder) emitStarted(ctx context.Context, tx pgx.Tx, recording *sqlc.Recording, reservationID uuid.UUID, serviceName string) error {
	target, err := notification.LoadReservationContext(ctx, tx, reservationID)
	if err != nil {
		return err
	}
	payload := recordingPayload(recording.ID, recording.Name, serviceName, recording.StartAt, recording.EndAt)
	target.AddTo(payload)

	return notification.EmitTo(ctx, tx, r.clock, domain.NotificationKindRecordingStarted, payload, target.Audience)
}

// prepare は、録画を始める前に、落ちた mikan が残した書きかけのセグメントを閉じ、録画のセグメントの数を返す。
// 落ちた mikan の代わりに取ったなら、書きかけのセグメントを、最後に書き込んだ時刻で閉じる (設計書 5.4)。
// 止まる mikan から引き継いだなら、古い mikan がまだ書いているので、閉じない。
// 録画を記録できていなければ (pendingStart)、DB に届くようになってから閉じ、セグメントはまだないものとする (#1073)。
// DB を読めなければ、待たずに録り始める (#2195)。引き継ぎでは、止まる mikan が待つのは 20 秒までなので、待つと録画が欠ける。
// 新しく始めた録画 (inserted) なら 0 つ、そうでなければ前の mikan のセグメントがあるとみて 1 つと数え、書きかけのセグメントは後で閉じる
// (closeLater)。
func (r *Recorder) prepare(
	ctx context.Context, logger *slog.Logger, assignment *Assignment, recording *sqlc.Recording, pendingStart, inserted bool,
) (int, bool, error) {
	if pendingStart {
		return 0, false, nil
	}
	dbCtx, cancel := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
	defer cancel()
	created, err := r.closeAndCount(dbCtx, assignment, recording.ID)
	switch {
	case ctx.Err() != nil:
		return 0, false, context.Cause(ctx)
	case err != nil:
		created = 1
		if inserted {
			created = 0
		}
		logger.WarnContext(ctx, "failed to count the recording segments; recording anyway", slog.Int("segments", created), slog.Any("error", err))

		return created, !assignment.HandedOver, nil
	}

	return created, false, nil
}

// closeAndCount は、落ちた mikan の代わりなら書きかけのセグメントを閉じ、録画のセグメントの数を返す。
func (r *Recorder) closeAndCount(ctx context.Context, assignment *Assignment, recordingID uuid.UUID) (int, error) {
	if !assignment.HandedOver {
		if err := r.closeStaleFiles(ctx, recordingID, r.clock.Now()); err != nil {
			return 0, err
		}
	}

	return r.countSegments(ctx, recordingID)
}

// finishUnlessRecording は、待った結果、録画しないと決めていたら (record が false)、残された録画を終え、担当を終えてよいかどうかを返す。
// 残された録画の続きを録ることにしたときは、false を返す。
func (r *Recorder) finishUnlessRecording(
	ctx context.Context, assignment *Assignment, reservation *sqlc.GetReservationForRecordingRow, cache *sessionCache, record bool,
) (bool, error) {
	if record {
		return false, nil
	}
	resume, err := r.finishLeftOver(ctx, assignment, reservation, cache)

	return err != nil || !resume, err
}

// finishLeftOver は、予定の終わりの後に担当を取ったとき、前の mikan が録画中のまま残した録画を、予定の終わりで終える (#1073)。
// DB が予定の終わりをまたいで止まり、戻った直後にこの mikan が担当を取ると、録り終えた前の mikan は録画を完了にできない
// (世代番号が進んでいるので)。前の mikan が、DB に届かずに持っていた記録を書く間、少し待ってから終える。
// 落ちた mikan の代わりなら、録れなかった終わりの部分は、途切れた区間になる。
// 前の mikan が録っている間に予約を無効にされていれば、予定の終わりを待たずに、中止として終える (設計書 5.5)。
// 延長していたなら、予定の終わりでなく、延長した終わりで終える。録れなかった延長の分を、途切れた区間にするためである。
// 待つ間に、前の mikan が、まだ来ていない延長の終わりを書いたら、録画を終えずに、cache に残して true を返す。続きを録るためである。
func (r *Recorder) finishLeftOver(
	ctx context.Context, assignment *Assignment, reservation *sqlc.GetReservationForRecordingRow, cache *sessionCache,
) (bool, error) {
	if reservation.Enabled && (reservation.PlannedStartAt == nil || reservation.PlannedEndAt == nil || r.clock.Now().Before(*reservation.PlannedEndAt)) {
		return false, nil
	}
	dbCtx, cancel := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
	recording, err := sqlc.New(r.pool).GetRecordingInProgressByReservation(dbCtx, &reservation.ID)
	cancel()
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to get the recording in progress: %w", err)
	}
	logger := r.logger.With(slog.String("reservation_id", reservation.ID.String()), slog.String("recording_id", recording.ID.String()))
	logger.InfoContext(ctx, "finishing the recording left in progress", slog.Bool("stopped", !reservation.Enabled))
	timer := time.NewTimer(leftOverGrace * r.opts.RetryInterval)
	select {
	case <-ctx.Done():
		timer.Stop()

		return false, context.Cause(ctx)
	case <-timer.C:
	}
	var overtime *time.Time
	if reservation.Enabled {
		var resume bool
		if overtime, resume = r.overtimeAfterGrace(ctx, reservation, cache.overtime()); resume {
			cache.overtimeUntil = overtime

			return true, nil
		}
	}
	end, finishedAt := endPlanned, overtimeEnd(reservation.PlannedEndAt, overtime)
	if !reservation.Enabled {
		overtime = r.latestOvertime(ctx, reservation, recording.OvertimeUntil)
		// 無効にした予約は、割り当てを消されて、予定の時刻がないことがある。中止した時刻は分からないので、今と番組の終わりの早いほうにする。
		end, finishedAt = endStopped, new(minTime(r.clock.Now(), *overtimeEnd(&recording.EndAt, overtime)))
		reservation.PlannedStartAt, reservation.PlannedEndAt = &recording.StartAt, &recording.EndAt
	}
	tracker := newEndTracker(r, &recording, reservation, 0, 0)
	tracker.pending.recording = &recording
	tracker.resumeOvertime(&recording, overtime)
	tracker.leftOver = true

	return false, r.finish(ctx, logger, assignment, &recording, end, &sessionResult{lastFailure: "", lastError: "", stoppedAt: time.Time{}}, end == endPlanned, *finishedAt, tracker)
}

// startOrDefer は、録画を始めたことを記録し、新しく始めたかどうか (inserted) も返す。DB に届かなければ、仮の録画を返し、
// 記録できていないことを pending で通知する (#1073)。記録し直すときに、録画の開始を通知する。
// deferStarted なら、録画の開始は通知しない (#1500)。
func (r *Recorder) startOrDefer(
	ctx context.Context, logger *slog.Logger, reservation *sqlc.GetReservationForRecordingRow, startedAt time.Time, deferStarted bool,
) (sqlc.Recording, bool, bool, error) {
	startCtx, cancel := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
	defer cancel()
	recording, inserted, err := r.start(startCtx, reservation, startedAt, deferStarted)
	switch {
	case err == nil:
		return recording, inserted, false, nil
	case ctx.Err() != nil:
		return recording, false, false, context.Cause(ctx)
	}
	// DB に届いた後のエラーでも、録画を始めずにやめると、番組を録り逃す。DB に届かないときと同じく、録り始めてから記録し直す (#2195)。
	logger.WarnContext(ctx, "failed to start the recording; keep recording and save it later", slog.Any("error", err))

	return provisionalRecording(reservation, startedAt), false, true, nil
}

// recordingPayload は、録画の開始、完了、失敗の通知に載せる、録画の項目を返す。
func recordingPayload(recordingID uuid.UUID, name, serviceName string, startAt, endAt time.Time) map[string]any {
	return map[string]any{
		"recordingId": recordingID.String(), "name": name, "serviceName": serviceName, "startAt": startAt, "endAt": endAt,
	}
}

// recordingFiles は、録画の完了と中止の通知に載せる、セグメントのプールとプール内のパスを返す。
func recordingFiles(ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID) ([]map[string]string, error) {
	segments, err := q.ListRecordingSegments(ctx, recordingID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the recording files: %w", err)
	}
	files := make([]map[string]string, 0, len(segments))
	for _, segment := range segments {
		files = append(files, map[string]string{"poolId": segment.PoolID, "path": segment.Path})
	}

	return files, nil
}

// complete は、録画を state で終え、正常に終わってドロップが閾値以下なら録画履歴に記録し (設計書 4.4)、
// 録画の完了、中止、失敗のどれかを通知する (設計書 6.2)。完了と中止の通知には、Webhook のためにセグメントのプール内のパスを載せる。
// at は、録画を止めた時刻。DB に届かずに記録が遅れても、録画の終わりはこの時刻にする。
func (r *Recorder) complete(
	ctx context.Context, assignment *Assignment, recordingID uuid.UUID, state domain.RecordingState, reason domain.RecordingFailureReason, detail string, at time.Time,
) error {
	// 録画設定は、トランザクションの外で先に読む。トランザクションの中でプールから別の接続を借りると、接続が足りないときに詰まる。
	settings := r.completionSettings(ctx, assignment)
	var settlement *segjoin.Settlement
	err := database.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		// 引き継ぎの最中に予定の終わりが来ると、古い mikan と新しい mikan の両方が録画を終えようとする。
		// 録画を終えるのは、今の世代の mikan だけにする。
		finished, err := lockToFinish(ctx, q, assignment, recordingID, at)
		if err != nil || finished {
			return err
		}
		// 名前は、今の世代と確認してから確定させる。引き継いだ mikan が書いている途中のセグメントの名前を、確定させないためである。
		// 完了の通知に、確定させた名前を載せるため、通知より先に確定させる。
		settlement, err = r.settleFiles(ctx, tx, recordingID, state != domain.RecordingStateFailed && settings.JoinSegments)
		if err != nil {
			return err
		}
		now := at
		var failure *domain.RecordingFailureReason
		if reason != "" {
			failure = new(reason)
		}
		params := sqlc.FinishRecordingParams{State: state, FailureReason: failure, FailureDetail: nonEmpty(detail), Now: &now, ID: recordingID}
		if err := q.FinishRecording(ctx, params); err != nil {
			return fmt.Errorf("failed to finish the recording: %w", err)
		}
		if _, err := notify.Publish(ctx, tx, r.clock, notify.RecordingsChannel); err != nil {
			return err
		}
		row, err := q.GetRecordingWithService(ctx, recordingID)
		if err != nil {
			return fmt.Errorf("failed to get the recording: %w", err)
		}
		recording := row.Recording
		payload := recordingPayload(recording.ID, recording.Name, row.ServiceName, recording.StartAt, recording.EndAt)
		payload["state"] = string(state)
		target, err := notification.LoadReservationContext(ctx, tx, assignment.ReservationID)
		if err != nil {
			return err
		}
		target.AddTo(payload)
		if state == domain.RecordingStateFailed {
			payload["reason"] = string(reason)

			return notification.EmitTo(ctx, tx, r.clock, domain.NotificationKindRecordingFailed, payload, target.Audience)
		}
		if err := r.judgeScramble(ctx, tx, &recording, row.ServiceName, payload, now); err != nil {
			return err
		}

		// スクランブルされたまま録れた録画は、ドロップの多い録画と同じく、録画済みとみなさない (設計書 4.4、#1517)。
		if err := history.Record(ctx, q, &recording, now); err != nil {
			return err
		}
		if payload["files"], err = recordingFiles(ctx, q, recordingID); err != nil {
			return err
		}
		payload["joinSegments"] = settings.JoinSegments
		payload["detectCm"] = settings.DetectCM
		payload["generateCaptions"] = settings.GenerateCaptions
		payload["transcodePreset"] = settings.TranscodePreset
		payload["transcodeFrameRate"] = settings.TranscodeFrameRate
		// 空なら、見分けるときの全体の設定に従う (#1505)。
		payload["cmDetector"] = settings.CMDetector
		addNotBroadcast(ctx, q, &recording, payload)
		// 予約した番組が別の番組に差し替わっていたら、本来の番組が録画されなかったことを、完了の通知でも伝える (#2908)。
		if replaced := rule.ReplacedProgramName(recording.ReservedName, recording.Name, recording.NotBroadcast); replaced != nil {
			payload["replacedProgramName"] = *replaced
		}

		kind := domain.NotificationKindRecordingCompleted
		if state == domain.RecordingStateStopped {
			kind = domain.NotificationKindRecordingStopped
		}

		return notification.EmitTo(ctx, tx, r.clock, kind, payload, target.Audience)
	})
	err = r.resolveFinish(ctx, settlement, recordingID, at, err)
	if errors.Is(err, errSuperseded) {
		r.logger.InfoContext(ctx, "another mikan took over the recording; leaving it to finish",
			domain.InvariantStaleGenerationRejected.Attr(), slog.String("recording_id", recordingID.String()))

		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to complete the recording: %w", err)
	}

	return nil
}

// commitTimeout は、コミットの結果が分からないときに、確定したかどうかを確認する時間の上限。untilDatabase の 1 回の試みと同じにする。
func (r *Recorder) commitTimeout() time.Duration {
	return attemptTimeouts * r.opts.DatabaseTimeout
}

// lockToFinish は、録画を終える前に、担当の行をロックして、今の世代の mikan かを確認する。今の世代でなければ errSuperseded を返す。
// 時刻 at で終えたことがすでに記録されていれば、true を返す。
func lockToFinish(ctx context.Context, q *sqlc.Queries, assignment *Assignment, recordingID uuid.UUID, at time.Time) (bool, error) {
	generation, err := q.LockRecordingAssignmentGeneration(ctx, assignment.ID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return false, fmt.Errorf("failed to lock the recording assignment: %w", err)
	case generation != assignment.Generation:
		return false, errSuperseded
	}

	return alreadyFinished(ctx, q, recordingID, at)
}

// alreadyFinished は、録画 recordingID を時刻 at で終えたことが、すでに記録されているかどうかを返す (#2968)。
// 録画を終えるコミットの応答だけが失われ、確定したかどうかを確認できないままやり直すと、終えた録画をもう一度終え、
// 完了を二重に通知する。neko が先に失敗にした録画は、終えた時刻が違うので、終えたとみなさない。
func alreadyFinished(ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID, at time.Time) (bool, error) {
	row, err := q.LockRecordingFinish(ctx, recordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		// 終えている間に録画を消された。
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to check whether the recording is already finished: %w", err)
	}

	// DB の時刻はマイクロ秒までなので、そろえて比較する。
	return row.State != domain.RecordingStateRecording && row.RecordedUntil != nil && row.RecordedUntil.Equal(at.Truncate(time.Microsecond)), nil
}

// resolveFinish は、録画 recordingID を時刻 at で終えたトランザクションが返したエラー err (database.BeginFunc のもの) を受け取り、
// 確定していなければ、確定させた名前を元に戻す。返すのは、確定していれば nil、していなければその原因。
func (r *Recorder) resolveFinish(ctx context.Context, settlement *segjoin.Settlement, recordingID uuid.UUID, at time.Time, err error) error {
	resolved := database.ResolveCommit(ctx, r.commitTimeout(), err, func(ctx context.Context) (bool, error) {
		finished := false
		err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
			var err error
			finished, err = alreadyFinished(ctx, sqlc.New(tx), recordingID, at)

			return err
		})

		return finished, err
	})
	if err != nil && resolved == nil {
		r.logger.WarnContext(ctx, "the recording was finished although the commit returned an error",
			slog.String("recording_id", recordingID.String()), slog.Any("error", err))
	}
	settlement.Conclude(ctx, r.logger, resolved)

	return resolved
}

// settleFiles は、録画を終えるトランザクション tx の中で、録画のセグメントの名前を確定させる (設計書 5.2、#2449)。
// join (完了した録画で、録画設定がつなぐ) で、書いたもののあるセグメントが 2 つ以上あれば、つないだファイルへの置き換えのジョブが
// 確定させるので、何もしない。ほかのジョブがファイルを読んでいるなどで確定できなくても、録画は終える。録画の完了と失敗のイベントで
// 投入する、名前を確定させるジョブ (segjoin.SettleArgs) が確定させる。DB のエラーで tx を続けられなければ、エラーを返す。
// 返した Settlement の Conclude に tx の結果を渡すと、終えられなかったときに、移したファイルを元に戻す。
func (r *Recorder) settleFiles(ctx context.Context, tx pgx.Tx, recordingID uuid.UUID, join bool) (*segjoin.Settlement, error) {
	if join {
		segments, err := sqlc.New(tx).ListRecordingSegments(ctx, recordingID)
		if err != nil {
			return nil, fmt.Errorf("failed to list the recording files: %w", err)
		}
		if len(segments) > 1 {
			return new(segjoin.Settlement), nil
		}
	}
	logger := r.logger.With(slog.String("recording_id", recordingID.String()))
	settlement, err := segjoin.SettleInTx(ctx, tx, r.store, logger, recordingID)
	if err != nil && (isDatabaseError(err) || database.IsUnavailable(err)) {
		return settlement, err
	}
	if err != nil {
		logger.WarnContext(ctx, "failed to settle the recording file names; leaving them to a job", slog.Any("error", err))
	}

	return settlement, nil
}

// judgeScramble は、スクランブルされたまま録れたかを判定して録画 (recording の警告のフラグも) に記録し、警告なら完了の通知の payload に添え、
// 続けて起きたら管理者に通知する (設計書 5.5、6.2、#1517)。スクランブルされたまま録れても、失敗にはしない。
func (r *Recorder) judgeScramble(
	ctx context.Context, tx pgx.Tx, recording *sqlc.Recording, serviceName string, payload map[string]any, now time.Time,
) error {
	scrambled, err := scramble.Judge(ctx, sqlc.New(tx), recording.ID, now)
	if err != nil {
		return err
	}
	recording.ScrambleWarning = scrambled.Warning
	scramble.AddToPayload(payload, scrambled)
	alert := recordingPayload(recording.ID, recording.Name, serviceName, recording.StartAt, recording.EndAt)

	return scramble.Alert(ctx, tx, r.clock, scrambled, alert)
}

// completionSettings は、録画を終えた後の処理 (分かれたセグメントをつなぐか (設計書 5.4)、CM の区間を見分けるか (設計書 6.1)) に使う録画設定を、
// 録画を終えるときの全体の既定値に、ルールと予約の上書きを重ねて求める。録画を終えるときに求めるので、予約の後で全体の既定値を変えても効く。
// 予約が消えていれば、全体の既定値に従う。録画設定を読めなくても、録画の完了は止めず、Go の既定値 (つなぎ、CM は見分けない) に、
// 予約を読めていれば予約自体の上書きを重ねる (#2195)。
func (r *Recorder) completionSettings(ctx context.Context, assignment *Assignment) *domain.RecordingSettings {
	reservation, err := sqlc.New(r.pool).GetReservationForRecording(ctx, assignment.ReservationID)
	found := err == nil
	if found {
		settings, err := r.settings(ctx, &reservation)
		if err == nil {
			return settings
		}
	}
	settings, err := r.defaults(ctx, r.pool)
	if err != nil {
		r.logger.WarnContext(ctx, "failed to read the recording settings; using the built-in defaults after the recording", slog.Any("error", err))
		settings = domain.DefaultRecordingSettings()
	}
	// 予約を読めたなら、録り始めるときと同じく、予約自体の上書きを重ねる (#2195)。予約の上書きは予約の行にあるので、DB を読まずに重ねられる。
	if !found {
		return settings
	}
	overrides, err := domain.DecodeOverrides(reservation.Settings)
	if err != nil {
		return settings
	}

	return settings.Resolve(overrides)
}

// addNotBroadcast は、予約した番組が放送されなかったら、通知に、そのことと、その時間に放送されていた番組の名前を載せる (#389)。
func addNotBroadcast(ctx context.Context, q *sqlc.Queries, recording *sqlc.Recording, payload map[string]any) {
	if !recording.NotBroadcast {
		return
	}
	payload["notBroadcast"] = true
	if recording.AiredEventID == nil {
		return
	}
	aired, err := q.GetAiredProgramName(ctx, sqlc.GetAiredProgramNameParams{
		ServiceID: recording.ServiceID, EventID: *recording.AiredEventID, WindowStart: recording.StartAt, WindowEnd: recording.EndAt,
	})
	if err == nil {
		payload["airedName"] = aired
	}
}

// errSuperseded は、ほかの mikan が担当を取ったので、録画を終えないことを表す。
var errSuperseded = errors.New("the recording assignment was taken over")

// settings は、予約の録画設定を、全体の既定値に、ルール予約ならルールの上書き、さらに予約自体の上書きを重ねて求める。
func (r *Recorder) settings(ctx context.Context, reservation *sqlc.GetReservationForRecordingRow) (*domain.RecordingSettings, error) {
	q := sqlc.New(r.pool)
	settings, err := r.defaults(ctx, r.pool)
	if err != nil {
		return nil, err
	}
	if reservation.Kind == domain.ReservationKindRule {
		rows, err := q.ListFirstRuleSettings(ctx, []uuid.UUID{reservation.ID})
		if err != nil {
			return nil, fmt.Errorf("failed to list rule settings: %w", err)
		}
		for _, row := range rows {
			overrides, err := domain.DecodeOverrides(row.Settings)
			if err != nil {
				return nil, err
			}
			settings = settings.Resolve(overrides)
		}
	}
	overrides, err := domain.DecodeOverrides(reservation.Settings)
	if err != nil {
		return nil, err
	}

	return settings.Resolve(overrides), nil
}

// streamFailure は、ストリームを開けなかったエラーを、録画の失敗の理由にする。
func streamFailure(err error) domain.RecordingFailureReason {
	// 開いた後に切れたので、チューナーサーバーにはつながっている。
	if errors.Is(err, errInterruptedBeforeStart) {
		return domain.RecordingFailureReasonStreamInterrupted
	}
	// チューナーサーバーは、チューナーの空きを待つ間、応答を返さないことがある。つながってはいるので、チューナーが空いていないとみなす。
	if errors.Is(err, tunerserver.ErrStreamOpenTimeout) {
		return domain.RecordingFailureReasonTunerUnavailable
	}
	// チューナーサーバーが選局を拒否した (サービスかチャンネルがないか、選局に失敗した)。チューナーの空きがないときと分けて、
	// 続けて選局できないチャンネルの判定に数える (#1519)。
	if errors.Is(err, tunerserver.ErrNotFound) || errors.Is(err, tunerserver.ErrTuningFailed) {
		return domain.RecordingFailureReasonTuningRefused
	}
	// チューナーサーバーが応答したが、ストリームを渡さなかった。チューナーが足りない (503) ほか、リバースプロキシが返した 502 などもある。
	// まだ一度も開いていないので、中断とはせず、チューナーを確保できなかったとみなす。
	if errors.Is(err, tunerserver.ErrRefused) {
		return domain.RecordingFailureReasonTunerUnavailable
	}

	return domain.RecordingFailureReasonTunerServerUnreachable
}

// drops は、全 PID のドロップの合計を返す。
func drops(stats *ts.Stats) int64 {
	var total int64
	for _, pid := range stats.PIDs {
		total += pid.Drops
	}

	return total
}

func valueOr(v *int64) int64 {
	if v == nil {
		return 0
	}

	return *v
}

// liveStatsInterval は、録画中の録画の、書いているセグメントの様子を DB に書く間隔 (#829)。
const liveStatsInterval = 10 * time.Second

// liveStatsWriter は、書いているセグメントの様子 (バイト数、ドロップなど、直近のビットレート) を、liveStatsInterval ごとに
// DB に書く (#829)。システムの状態の画面と /metrics が読む。見るためだけなので、書けなくても録画を止めない。
type liveStatsWriter struct {
	recorder *Recorder
	// recordingID は、DB に記録した録画の ID。仮の録画の間は nil なので、書かない (#1073)。
	recordingID *atomic.Pointer[uuid.UUID]
	stopwatch   clock.Stopwatch
	// lastAt と lastBytes は、前に書いたときの経過時間とバイト数。まだ書いていなければ、lastAt は負。
	lastAt    time.Duration
	lastBytes int64
}

func newLiveStatsWriter(r *Recorder, recordingID *atomic.Pointer[uuid.UUID]) *liveStatsWriter {
	return &liveStatsWriter{
		recorder: r, recordingID: recordingID, stopwatch: r.clock.StartStopwatch(), lastAt: -1, lastBytes: 0,
	}
}

// maybeWrite は、前に書いてから liveStatsInterval が過ぎていれば、stats を書く。最初は、ビットレートを計測するための区切りにする。
func (w *liveStatsWriter) maybeWrite(ctx context.Context, stats *ts.Stats) {
	now := w.stopwatch.Elapsed()
	if w.lastAt < 0 {
		w.lastAt, w.lastBytes = now, stats.Bytes

		return
	}
	elapsed := now - w.lastAt
	if elapsed < liveStatsInterval {
		return
	}
	bitrate := (stats.Bytes - w.lastBytes) * 8 * int64(time.Second) / int64(elapsed)
	w.lastAt, w.lastBytes = now, stats.Bytes
	recordingID := w.recordingID.Load()
	if recordingID == nil {
		return
	}
	counts := countsOf(stats)
	dbCtx, cancel := context.WithTimeout(ctx, w.recorder.opts.DatabaseTimeout)
	defer cancel()
	err := sqlc.New(w.recorder.pool).UpsertRecordingLiveStats(dbCtx, sqlc.UpsertRecordingLiveStatsParams{
		RecordingID: *recordingID, Bytes: stats.Bytes, Drops: counts.Drops, Errors: counts.Errors, Scrambled: counts.Scrambled,
		Bitrate: max(bitrate, 0), Now: w.recorder.clock.Now(),
	})
	if err != nil && ctx.Err() == nil {
		w.recorder.logger.WarnContext(ctx, "failed to save the live recording stats", slog.Any("error", err))
	}
	w.writeBroadcastSkew(dbCtx)
	w.recorder.logos.Flush(dbCtx, sqlc.New(w.recorder.pool))
	w.recorder.lineups.Flush(dbCtx, sqlc.New(w.recorder.pool))
	w.recorder.terrestrial.Flush(dbCtx, sqlc.New(w.recorder.pool))
	w.recorder.activities.Flush(dbCtx, sqlc.New(w.recorder.pool))
}

// writeBroadcastSkew は、前に書いてから TOT で計測し直していれば、放送の時刻と OS の時計の差を書く (#1309)。
// 録画を並べていても、計測し直した値は、最初に気づいたセグメントだけが書く。書けなければ、次の機会に書き直す。
// 差が閾値を超えていれば、ログにも残す。見るためだけなので、書けなくても録画を止めない。
func (w *liveStatsWriter) writeBroadcastSkew(ctx context.Context) {
	r := w.recorder
	measured := r.broadcastSkew.Load()
	saved := r.savedBroadcastSkew.Load()
	if measured == nil || measured == saved || !r.savedBroadcastSkew.CompareAndSwap(saved, measured) {
		return
	}
	skewMs := measured.skew.Milliseconds()
	if err := sqlc.New(r.pool).SetBroadcastClockSkew(ctx, sqlc.SetBroadcastClockSkewParams{Now: measured.at, SkewMs: &skewMs}); err != nil {
		r.savedBroadcastSkew.CompareAndSwap(measured, saved)
		if ctx.Err() == nil {
			r.logger.WarnContext(ctx, "failed to save the broadcast clock skew", slog.Any("error", err))
		}

		return
	}
	if measured.skew.Abs() > tunerstate.DefaultSkewThreshold {
		r.logger.WarnContext(ctx, "the system clock differs from the broadcast time (TOT)", slog.Int64("skew_ms", skewMs))
	}
}

// useRecheck は、録り始めに同じエピソードかを確認し直す状態 recheck を使う (#1500)。recheck が nil なら何もしない。
// 確認し直すのは、まだ何も書いていない録画 (created が 0) を、新しく始める (inserted) ときだけ。引き継ぎや再開で続きを録るときは、
// もう読んであるので読まない。DB に届かずに録画を記録できていなければ (pendingStart)、確認できないので、確認せずに録る。
func (t *endTracker) useRecheck(recheck *episodeRecheck, inserted, pendingStart bool, created int) {
	if recheck == nil || !inserted || pendingStart || created != 0 {
		return
	}
	recheck.tracker = t
	t.recheck = recheck
}
