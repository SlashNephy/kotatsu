package cmdetect

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/ffprogress"
	"github.com/SlashNephy/kotatsu/internal/lib/procprio"
	"github.com/SlashNephy/kotatsu/internal/usecase/jobprogress"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
)

const (
	// kindSegment は、recording_files の、TS のセグメントの種類。
	kindSegment = "segment"
	// stateRecording は、録画中の録画の状態。
	stateRecording = "recording"
	// detectMaxAttempts は、CM の区間を見分けるジョブを試す回数の上限。
	detectMaxAttempts = 3
	// minTimeLimit は、CM の区間を見分けるジョブの時間の上限の下限。30 分の地上波の録画で数分で済むが、遅いディスクのために長めにとる。
	minTimeLimit = 30 * time.Minute
	// timeLimitPerRecording は、録画の長さ 1 秒あたりに許す、見分ける時間 (#1505)。4K の録画を局ロゴで見分けると、
	// 全フレームをデコードするので、手元の機械でも録画の長さの 0.4 倍ほどかかり、ロゴを使えずに見分け直すと、さらに今の見分け方の分が足される。
	// 遅い機械でも打ち切られないよう、録画の長さと同じだけ許す。
	timeLimitPerRecording = 1.0
	// MaxTimeLimit は、CM の区間を見分けるジョブの時間の上限の上限。River が実行中のまま止まったとみなす時間 (3 時間) より短くし、
	// nekonote が落ちて止まったジョブを、3 時間で救出させる (#515、#3028)。
	MaxTimeLimit = 150 * time.Minute
	// lockedSnooze は、同じ録画の録画ファイルをほかでつないでいるときに、やり直すまで待つ時間。
	lockedSnooze = 10 * time.Minute
	// finalizingSnooze は、つないだファイルへの置き換えが終わっていないときに、やり直すまで待つ時間。置き換えはすぐ終わるので、短くする (#1719)。
	finalizingSnooze = time.Minute
	// foreignKeyViolation は、PostgreSQL の外部キーの違反のエラーコード。見分けている間に録画が消されたときに返る。
	foreignKeyViolation = "23503"
	// detectKey は、録画の完了のイベントの、CM の区間を見分けるかどうかのキー。
	detectKey = "detectCm"
	// detectorKey は、録画の完了のイベントの材料のうち、予約とルールで選んだ見分け方 (#1505)。
	detectorKey = "cmDetector"
	// delayedBroadcast は、番組が遅れて始まったとみなす、実際に放送中になった日時の遅れ (#1506、programStart)。
	// 放送中になったのを見つけるまでの遅れ (数秒) より十分に長くする。
	delayedBroadcast = time.Minute
	// mergeGap は、セグメントをまたいで続く CM の区間を 1 つにまとめる間隔。引き継ぎで重ねて録った区間では、同じ CM が両方に入る。
	mergeGap = time.Second
)

var (
	errRecordingNotFound = errors.New("the recording no longer exists")
	errStillRecording    = errors.New("the recording is still being recorded")
	errNoSegment         = errors.New("the recording has no segment on the mounted pools")
	errPartiallyMounted  = errors.New("some segments of the recording are on pools that are not mounted")
)

// DetectArgs は、録画の CM の区間を見分けるジョブの引数。
type DetectArgs struct {
	// RecordingID は、見分ける録画。同じ録画のジョブを重ねて投入しないよう、これだけで一意にする。
	RecordingID uuid.UUID `json:"recordingId" river:"unique"`
	// Detector は、予約とルールで選んだ見分け方 (#1505)。空なら、見分けるときの全体の設定に従う。
	Detector string `json:"detector,omitempty"`
}

var _ river.JobArgsWithInsertOpts = new(DetectArgs)

func (DetectArgs) Kind() string { return "recording_cm_detect" }

func (DetectArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		// 録画を読み通すので、同時に 1 つだけ動かす。画像やセグメントをつなぐジョブ (media のキュー) を待たせないよう、別のキューにする。
		Queue:       jobs.QueueCM,
		MaxAttempts: detectMaxAttempts,
		// 同じ録画のジョブは、待っている間に重ねて投入しない。終えたジョブには重ねてよい (見分け直せるようにする)。
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable,
			rivertype.JobStateRunning, rivertype.JobStateScheduled,
		}},
	}
}

// Beginner は、トランザクションを始められるもの。*pgxpool.Pool が満たす。
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Enqueue は、録画 recordingID の CM の区間を見分けるジョブを投入する。録画の詳細から頼まれたときに使う (設計書 6.1)。
// 全体や予約の設定にかかわらず見分ける。見分け終えた録画も見分け直せ、前の区間は置き換える。同じ録画のジョブを待っていれば、入れずに false を返す。
// 入れたら、録画の詳細が見分けを待っていると出せるよう、録画の変更を通知する (#1571)。
func Enqueue(ctx context.Context, db Beginner, inserter Inserter, clk clock.Clock, recordingID uuid.UUID) (bool, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("failed to begin a transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	results, err := inserter.InsertManyTx(ctx, tx, []river.InsertManyParams{{Args: DetectArgs{RecordingID: recordingID, Detector: ""}, InsertOpts: nil}})
	if err != nil {
		return false, fmt.Errorf("failed to insert the CM detection job: %w", err)
	}
	inserted := len(results) == 1 && !results[0].UniqueSkippedAsDuplicate
	if !inserted {
		return false, nil
	}
	if _, err := notify.Publish(ctx, tx, clk, notify.RecordingsChannel); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("failed to commit the CM detection job: %w", err)
	}

	return true, nil
}

// enqueueBatch は、EnqueueMany が 1 つのトランザクションで投入するジョブの数の上限。
const enqueueBatch = 500

// EnqueueMany は、録画 recordingIDs の CM の区間を見分けるジョブをまとめて投入し、入れた数を返す (#1814)。
// 待っている録画には重ねて入れない。録画の詳細が見分けを待っていると出せるよう、入れたトランザクションごとに 1 度だけ、
// 録画の変更を通知する。途中で失敗したら、それまでに入れた数と一緒にエラーを返す。
func EnqueueMany(ctx context.Context, db Beginner, inserter Inserter, clk clock.Clock, recordingIDs []uuid.UUID) (int, error) {
	inserted := 0
	for start := 0; start < len(recordingIDs); start += enqueueBatch {
		ids := recordingIDs[start:min(start+enqueueBatch, len(recordingIDs))]
		params := make([]river.InsertManyParams, 0, len(ids))
		for _, id := range ids {
			params = append(params, river.InsertManyParams{Args: DetectArgs{RecordingID: id, Detector: ""}, InsertOpts: nil})
		}
		batch := 0
		err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			results, err := inserter.InsertManyTx(ctx, tx, params)
			if err != nil {
				return fmt.Errorf("failed to insert the CM detection jobs: %w", err)
			}
			for _, result := range results {
				if !result.UniqueSkippedAsDuplicate {
					batch++
				}
			}
			if batch == 0 {
				return nil
			}
			if _, err := notify.Publish(ctx, tx, clk, notify.RecordingsChannel); err != nil {
				return err
			}

			return nil
		})
		if err != nil {
			return inserted, errors.Join(err, fmt.Errorf("enqueued %d of %d recordings", inserted, len(recordingIDs)))
		}
		inserted += batch
	}

	return inserted, nil
}

// Inserter は、ジョブをトランザクションの中で投入する。*jobs.Client が満たす。
type Inserter interface {
	InsertManyTx(ctx context.Context, tx pgx.Tx, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error)
}

// Enqueuer は、録画の完了のイベントを配信するときに、CM の区間を見分けるジョブを投入する。
// 入れたら、録画の詳細が見分けを待っていると出せるよう、録画の変更を通知する (#1571)。
type Enqueuer struct {
	inserter Inserter
	clock    clock.Clock
}

var _ notification.Hook = new(Enqueuer)

// NewEnqueuer は Enqueuer を返す。
func NewEnqueuer(inserter Inserter, clk clock.Clock) *Enqueuer {
	return &Enqueuer{inserter: inserter, clock: clk}
}

func (e *Enqueuer) OnEvent(ctx context.Context, tx pgx.Tx, event *notification.Event) error {
	if !event.RecordingKept() {
		return nil
	}
	recordingID, ok := recordingIDOf(event.Payload)
	if !ok || !shouldDetect(event.Payload) {
		// 録画の ID のないイベントでは、何もできない。ほかの通知は配信したいので、失敗にはしない。
		return nil
	}
	args := DetectArgs{RecordingID: recordingID, Detector: detectorOf(event.Payload)}
	results, err := e.inserter.InsertManyTx(ctx, tx, []river.InsertManyParams{{Args: args, InsertOpts: nil}})
	if err != nil {
		return fmt.Errorf("failed to enqueue the CM detection: %w", err)
	}
	if len(results) != 1 || results[0].UniqueSkippedAsDuplicate {
		return nil
	}
	if _, err := notify.Publish(ctx, tx, e.clock, notify.RecordingsChannel); err != nil {
		return err
	}

	return nil
}

// shouldDetect は、録画の完了のイベントの材料 payload から、録画の CM の区間を見分けるかどうかを決める。
// 見分けるかどうかは、ここだけで決める。録画の設定の detectCm (設計書 6.1) は、録画を終えるときに、全体の既定値に、
// ルールと予約の上書きを重ねて求めてある (予約やルールで選んでいればその値、なければ録画を終えるときの全体の設定)。
// TS のセグメントを書いた録画のうち、detectCm が true のものだけを見分ける。detectCm のないイベント (足す前のバージョンの mikan が出したもの) は、既定に合わせて見分けない。
func shouldDetect(payload map[string]any) bool {
	detect, _ := payload[detectKey].(bool)

	return detect && segmentCount(payload) > 0
}

// detectorOf は、録画の完了のイベントの材料から、予約とルールで選んだ見分け方を読む (#1505)。選んでいなければ空。
func detectorOf(payload map[string]any) string {
	detector, _ := payload[detectorKey].(string)

	return detector
}

// recordingIDOf は、録画の完了のイベントの材料から、録画の ID を読む。
func recordingIDOf(payload map[string]any) (uuid.UUID, bool) {
	raw, _ := payload["recordingId"].(string)
	recordingID, err := uuid.Parse(raw)

	return recordingID, err == nil
}

// segmentCount は、録画の完了のイベントに載せたセグメントの数を返す。
// イベントを作ったプロセスの中では []map[string]string のまま、DB から読み直したものは []any で届く。
func segmentCount(payload map[string]any) int {
	switch files := payload["files"].(type) {
	case []map[string]string:
		return len(files)
	case []any:
		return len(files)
	default:
		return 0
	}
}

// Database は、CM の区間を見分けるのに使う DB。*pgxpool.Pool が満たす。録画ごとの advisory lock を持つのに、接続を借りる。
type Database interface {
	sqlc.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
	Acquire(ctx context.Context) (*pgxpool.Conn, error)
}

// DetectedHook は、CM の区間を書いたトランザクションの中で、見分け終えたことを受け取る。
// 変換した MP4 にチャプターを書くジョブ (transcode.ChaptersEnqueuer、#1510) を、区間と一緒に投入するのに使う。
// 区間を書くのは録画ごとのロックを持っている間なので、受け取った側も、そのロックの中にいる。
type DetectedHook interface {
	OnDetected(ctx context.Context, tx pgx.Tx, recordingID uuid.UUID) error
}

// DetectedHooks は、見分け終えたことを、並べた順にどれにも渡す。
type DetectedHooks []DetectedHook

var _ DetectedHook = DetectedHooks{}

// OnDetected は、並べた順に OnDetected を呼ぶ。失敗したら、そこで止めて返す。
func (hooks DetectedHooks) OnDetected(ctx context.Context, tx pgx.Tx, recordingID uuid.UUID) error {
	for _, hook := range hooks {
		if err := hook.OnDetected(ctx, tx, recordingID); err != nil {
			return err
		}
	}

	return nil
}

// DetectWorker は、録画のセグメントごとに CM の区間を見分け、録画を始めた日時からの時間にそろえて DB に書く。
type DetectWorker struct {
	river.WorkerDefaults[DetectArgs]

	db    Database
	store *kago.Store
	clock clock.Clock
	// hook は、見分け終えたことを受け取る。nil なら呼ばない。
	hook   DetectedHook
	logger *slog.Logger
	// newDetector は、見分けに使う Detector を作る。requested は、ジョブに載せた見分け方 (空なら全体の設定に従う)。テストでは差し替える。
	newDetector func(ctx context.Context, requested string) (Detector, error)
}

var _ river.Worker[DetectArgs] = new(DetectWorker)

// NewDetectWorker は DetectWorker を返す。store は、このインスタンスにマウントされたプール。
// lowerer は、FFmpeg を最低の優先度で動かす (#1511)。hook は、区間を書いたトランザクションの中で呼ぶ。nil なら呼ばない。
// logger には、見分けの進み具合を出す。
// 見分け方は、ジョブごとに、予約とルールで選んだもの、なければ管理者が全体で選んだもの (#1505) にする。
func NewDetectWorker(db Database, store *kago.Store, clk clock.Clock, lowerer *procprio.Lowerer, hook DetectedHook, logger *slog.Logger) *DetectWorker {
	return newDetectWorker(db, store, clk, hook, logger, func(ctx context.Context, requested string) (Detector, error) {
		name, err := resolveDetector(requested, func() (string, error) { return selectedDetector(ctx, db) })
		if err != nil {
			return nil, err
		}
		if name == LogoDetectorName {
			return NewLogoDetector(lowerer)
		}

		return NewFFmpegDetector(lowerer)
	})
}

// NewSelectedDetector は、管理者が全体で選んだ見分け方 (#1505) の Detector を返す。録画でないファイル (ライブラリのファイル。#1734) を
// 見分けるのに使う。FFmpeg がなければ ErrFFmpegNotFound を包んで返す。
func NewSelectedDetector(ctx context.Context, db sqlc.DBTX, lowerer *procprio.Lowerer) (Detector, error) {
	name, err := selectedDetector(ctx, db)
	if err != nil {
		return nil, err
	}
	if name == LogoDetectorName {
		return NewLogoDetector(lowerer)
	}

	return NewFFmpegDetector(lowerer)
}

// Detect は、detector で input の CM の区間を見分け、添え書きと一緒に返す。
func Detect(ctx context.Context, detector Detector, input *Input) ([]Section, *Report, error) {
	sections, report, _, err := detectWithMaterial(ctx, detector, input)

	return sections, report, err
}

// resolveDetector は、ジョブに載せた見分け方 requested を返す。空か知らない名前なら、全体の設定 (global) に従う。
// 知らない名前は、新しいバイナリが足した見分け方を、古いバイナリが受け取ったときに起きる。
func resolveDetector(requested string, global func() (string, error)) (string, error) {
	if requested == FFmpegDetectorName || requested == LogoDetectorName {
		return requested, nil
	}

	return global()
}

// selectedDetector は、管理者が選んだ見分け方の名前を返す。設定の行がまだなければ、既定の FFmpegDetector にする。
func selectedDetector(ctx context.Context, db sqlc.DBTX) (string, error) {
	row, err := sqlc.New(db).GetSystemSettings(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return FFmpegDetectorName, nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to get the system settings: %w", err)
	}

	return row.CMDetector, nil
}

func newDetectWorker(
	db Database, store *kago.Store, clk clock.Clock, hook DetectedHook, logger *slog.Logger, newDetector func(ctx context.Context, requested string) (Detector, error),
) *DetectWorker {
	return &DetectWorker{
		WorkerDefaults: river.WorkerDefaults[DetectArgs]{}, db: db, store: store, clock: clk, hook: hook, logger: logger, newDetector: newDetector,
	}
}

// Timeout は、時間の上限の上限を返す。録画の長さに合わせた上限は、録画を読んでから work で掛ける (#1505)。
func (w *DetectWorker) Timeout(*river.Job[DetectArgs]) time.Duration {
	return MaxTimeLimit
}

// TimeLimit は、長さ length の録画の CM の区間を見分ける時間の上限を返す (#1505)。長さが分からなければ 0 を渡す。
func TimeLimit(length time.Duration) time.Duration {
	return min(max(minTimeLimit, time.Duration(float64(length)*timeLimitPerRecording)), MaxTimeLimit)
}

// recordingLength は、録画の長さ (録画を始めてから終えるまで) を返す。終えた日時がなければ 0。
func recordingLength(recording *sqlc.Recording) time.Duration {
	if recording.RecordedUntil == nil {
		return 0
	}

	return max(recording.RecordedUntil.Sub(recording.RecordedFrom), 0)
}

// Work は、録画ごとの advisory lock を取ってから、CM の区間を見分ける。
// セグメントをつなぐジョブと同じロックを使い、ほかの nekonote がファイルをつないだり消したりしている間は読まず、後でやり直す。
func (w *DetectWorker) Work(ctx context.Context, job *river.Job[DetectArgs]) error {
	detector, err := w.newDetector(ctx, job.Args.Detector)
	if errors.Is(err, ErrFFmpegNotFound) {
		return river.JobCancel(err)
	}
	if err != nil {
		return err
	}
	conn, err := w.db.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("failed to acquire a connection: %w", err)
	}
	defer conn.Release()
	key := job.Args.RecordingID.String()
	locked, err := sqlc.New(conn).TryLockRecordingJoin(ctx, key)
	if err != nil {
		return fmt.Errorf("failed to lock the recording: %w", err)
	}
	if !locked {
		return river.JobSnooze(lockedSnooze)
	}
	defer func() {
		if _, err := sqlc.New(conn).UnlockRecordingJoin(context.WithoutCancel(ctx), key); err != nil {
			// 接続を閉じれば、ロックも外れる。
			_ = conn.Conn().Close(context.WithoutCancel(ctx))
		}
	}()

	// つないだ後、つないだファイルに置き換えるまでは、ディスクの最初のセグメントがまだつなぐ前のままなので、読まない (#1719)。
	if pending, err := segjoin.FinalizePending(ctx, conn, job.Args.RecordingID); err != nil {
		return err
	} else if pending {
		return river.JobSnooze(finalizingSnooze)
	}

	return w.work(ctx, detector, job)
}

func (w *DetectWorker) work(ctx context.Context, detector Detector, job *river.Job[DetectArgs]) error {
	recordingID := job.Args.RecordingID
	q := sqlc.New(w.db)
	recording, err := q.GetRecording(ctx, recordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return river.JobCancel(errRecordingNotFound)
	}
	if err != nil {
		return fmt.Errorf("failed to get the recording: %w", err)
	}
	if recording.State == stateRecording {
		return river.JobCancel(errStillRecording)
	}
	sid, err := q.GetRecordingSID(ctx, recordingID)
	if err != nil {
		return fmt.Errorf("failed to get the service of the recording: %w", err)
	}
	files, err := q.ListRecordingFiles(ctx, recordingID)
	if err != nil {
		return fmt.Errorf("failed to list the recording files: %w", err)
	}
	segments, err := w.segments(&recording, files)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, TimeLimit(recordingLength(&recording)))
	defer cancel()

	// 材料が残っていれば、読み直さずに判定し直す (#1507)。
	if found, report, ok := w.redetect(ctx, detector, &recording, segments); ok {
		w.logger.InfoContext(ctx, "redetected the CM sections from the materials", slog.String("recording_id", recordingID.String()))

		return w.record(ctx, detector, recordingID, w.align(recording.RecordedFrom, segments, found), report)
	}

	progress := w.progress(ctx, job, segments)
	// 最後の FFmpeg が終わったら、間を空けずに書き戻す。止めたり失敗したりした後も、止める前の値のまま書く。
	defer progress.reporter.Finish(ctx)
	found := make([][]Section, len(segments))
	reports := make([]*Report, len(segments))
	segmentMaterials := make([]*Material, len(segments))
	materials := make([]SegmentMaterial, 0, len(segments))
	for i, segment := range segments {
		sections, segmentReport, material, err := detectWithMaterial(ctx, detector,
			&Input{Path: segment.path, ServiceID: serviceID(sid), Progress: progress.observer(ctx, segments, i), Program: programOf(&recording, segments, i), Open: nil, Duration: 0, Gaps: segment.gaps})
		if errors.Is(err, ErrNoVideo) {
			// 映像のないセグメント (チューナーが絵を出す前に閉じたものなど) は、見分けるものがないので飛ばす。
			continue
		}
		if err != nil {
			return err
		}
		found[i], reports[i], segmentMaterials[i] = sections, segmentReport, material
		if material != nil {
			materials = append(materials, SegmentMaterial{Path: segment.key, Material: material})
		}
	}
	progress.reporter.Finish(ctx)
	// 分かれた録画は、録画全体で番組のウィンドウを置き、材料から判定し直す (#1506)。決められないセグメントはウィンドウなしの結果のままにする。
	if md, programs, ok := w.programWindows(detector, &recording, segments, segmentMaterials); ok {
		for i := range segments {
			if sections, segmentReport, ok := md.Redetect(segmentMaterials[i], programs[i]); ok {
				found[i], reports[i] = sections, segmentReport
			}
		}
	}
	report := &Report{Note: "", Missing: 0}
	for i, segmentReport := range reports {
		report.add(segmentReport, i, len(segments))
	}

	if err := w.record(ctx, detector, recordingID, w.align(recording.RecordedFrom, segments, found), report); err != nil {
		return err
	}
	// 材料は、すべてのセグメントのものが揃ったときだけ残す。書けなくても、見分けは失敗にしない (#1507)。
	if _, ok := detector.(MaterialDetector); ok {
		if err := w.recordMaterials(ctx, detector, recordingID, segments, materials); err != nil {
			w.logger.WarnContext(ctx, "failed to record the CM detection materials", slog.String("recording_id", recordingID.String()), slog.Any("error", err))
		}
	}

	return nil
}

// programOf は、i 番目のセグメントに渡す、番組の時刻を返す (#1506)。番組のウィンドウは録画全体の時間で置く必要があるので、
// セグメントが 1 つの録画だけに渡し、分かれた録画では nil にする (分かれた録画は、見分けた後に programWindows で置く)。
// 番組が始まるはずの時刻は、番組の始まり (programStart) を、セグメントを書き始めた日時からの時間にしたもの。尺は、番組表の終わり − 始まり。
func programOf(recording *sqlc.Recording, segments []segment, i int) *Program {
	if len(segments) != 1 || !recording.EndAt.After(recording.StartAt) {
		return nil
	}

	return &Program{Start: programStart(recording, segments[i].startedAt).Sub(segments[i].startedAt), Duration: recording.EndAt.Sub(recording.StartAt), Fixed: false, Scheduled: 0}
}

// programWindows は、セグメントが分かれた録画で、detector が録画全体で番組のウィンドウを置ければ (WindowDetector)、
// セグメントごとに Redetect に渡す番組の時刻を返す (#1506)。セグメントの時刻は align と同じく、セグメントを書き始めた日時から求める。
// セグメントが 1 つか、材料のないセグメント (映像のないもの、ロゴを学習できなかったもの) があるか、ウィンドウを置けなければ、ok を false にする。
func (w *DetectWorker) programWindows(
	detector Detector, recording *sqlc.Recording, segments []segment, materials []*Material,
) (MaterialDetector, []*Program, bool) {
	md, ok := detector.(MaterialDetector)
	wd, windowed := detector.(WindowDetector)
	if !ok || !windowed || len(segments) < 2 || len(materials) != len(segments) || !recording.EndAt.After(recording.StartAt) {
		return nil, nil, false
	}
	if slices.Contains(materials, nil) {
		return nil, nil, false
	}
	starts := make([]time.Duration, 0, len(segments))
	for _, s := range segments {
		starts = append(starts, s.startedAt.Sub(recording.RecordedFrom))
	}
	program := &Program{
		Start:     programStart(recording, segments[0].startedAt).Sub(recording.RecordedFrom),
		Duration:  recording.EndAt.Sub(recording.StartAt),
		Fixed:     false,
		Scheduled: 0,
	}
	programs, ok := wd.ProgramWindows(materials, starts, program)
	if !ok {
		return nil, nil, false
	}

	return md, programs, true
}

// programStart は、番組が始まった日時を返す。番組が遅れて始まった録画 (前の番組の延長など) では、実際に放送中になった日時
// (BroadcastStartedAt) にし、それ以外は番組表の始まりにする。
//
// 実際に放送中になった日時は、録画中に EIT[p/f] で放送中になったのを最初に見つけた日時なので、番組表の時刻どおりの放送でも
// 数秒遅れる。録画を番組の途中から始めた回では、録画を始めた直後になり、本当の始まりではない。そこで、番組表の始まりと、
// 録画を始めた日時 (recordedFrom) のどちらよりも delayedBroadcast を超えて遅いときだけ、遅れて始まったとみなして使う。
func programStart(recording *sqlc.Recording, recordedFrom time.Time) time.Time {
	started := recording.BroadcastStartedAt
	if started == nil || started.Sub(recording.StartAt) <= delayedBroadcast || started.Sub(recordedFrom) <= delayedBroadcast {
		return recording.StartAt
	}

	return *started
}

// recordingGap は、録画の途切れた区間 (recordings.gaps)。
type recordingGap struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// innerGaps は、録画の途切れた区間 gaps のうち、file の表す時間の途中に入るものを、file を書き始めた日時からの時間で返す。
// 録画の冒頭と終わりの途切れと、分かれたセグメントの間の途切れは、ファイルの中にないので含めない。
func innerGaps(gaps []recordingGap, file *sqlc.RecordingFile) []Section {
	inner := []Section{}
	for _, g := range gaps {
		if g.From.After(file.StartedAt) && file.EndedAt != nil && g.To.Before(*file.EndedAt) {
			// 材料に残した値と比較できるよう、マイクロ秒に丸める。
			start, end := g.From.Sub(file.StartedAt).Truncate(time.Microsecond), g.To.Sub(file.StartedAt).Truncate(time.Microsecond)
			inner = append(inner, Section{Start: start, End: end})
		}
	}

	return inner
}

// align は、セグメントごとの区間を、録画を始めた日時からの時間にそろえて、1 つにまとめる。
// 途切れた区間も時間に含めて数え、再生の位置にするのは画面に任せる。
func (w *DetectWorker) align(recordedFrom time.Time, segments []segment, found [][]Section) []Section {
	sections := []Section{}
	for i, segment := range segments {
		base := segment.startedAt.Sub(recordedFrom)
		for _, s := range found[i] {
			sections = append(sections, Section{Start: max(base+s.Start, 0), End: max(base+s.End, 0)})
		}
	}

	return mergeSections(sections)
}

// redetect は、録画の材料が残っていて、どのセグメントも材料から決められれば、読み直さずに判定し直した区間を返す (#1507)。
// 材料がない、形式のバージョンが違う、壊れている、セグメントが変わった (つないだ、名前を変えた)、途切れた区間が変わった、ロゴで決められないセグメントがある、
// のどれかなら、ok を false にして、読み直させる。
func (w *DetectWorker) redetect(ctx context.Context, detector Detector, recording *sqlc.Recording, segments []segment) ([][]Section, *Report, bool) {
	md, ok := detector.(MaterialDetector)
	if !ok {
		return nil, nil, false
	}
	row, err := sqlc.New(w.db).GetRecordingCMMaterial(ctx, sqlc.GetRecordingCMMaterialParams{RecordingID: recording.ID, Detector: detector.Name()})
	if err != nil || row.FormatVersion != materialFormatVersion {
		return nil, nil, false
	}
	materials, err := DecodeMaterials(row.Data)
	if err != nil || len(materials) != len(segments) {
		return nil, nil, false
	}
	segmentMaterials := make([]*Material, 0, len(segments))
	for i, segment := range segments {
		if materials[i].Path != segment.key || !slices.Equal(materials[i].Material.Gaps, segment.gaps) {
			return nil, nil, false
		}
		segmentMaterials = append(segmentMaterials, materials[i].Material)
	}
	// 分かれた録画は、読み直したときと同じく、録画全体で置いたウィンドウで判定し、決められないセグメントはウィンドウなしで判定する (#1506)。
	_, programs, windowed := w.programWindows(detector, recording, segments, segmentMaterials)
	decide := func(i int) ([]Section, *Report, bool) {
		if windowed {
			if sections, segmentReport, ok := md.Redetect(segmentMaterials[i], programs[i]); ok {
				return sections, segmentReport, true
			}
		}

		return md.Redetect(segmentMaterials[i], programOf(recording, segments, i))
	}
	found := make([][]Section, len(segments))
	report := &Report{Note: "", Missing: 0}
	for i := range segments {
		sections, segmentReport, ok := decide(i)
		if !ok {
			return nil, nil, false
		}
		report.add(segmentReport, i, len(segments))
		found[i] = sections
	}

	return found, report, true
}

// recordMaterials は、すべてのセグメントの材料が揃っていれば残し、揃っていなければ前の材料を消す (#1507)。
// 映像のないセグメントがあるか、ロゴを使えなかったセグメントがあれば、揃わない。読み直したほうがよいからである。
func (w *DetectWorker) recordMaterials(
	ctx context.Context, detector Detector, recordingID uuid.UUID, segments []segment, materials []SegmentMaterial,
) error {
	q := sqlc.New(w.db)
	if len(materials) != len(segments) {
		if err := q.DeleteRecordingCMMaterial(ctx, sqlc.DeleteRecordingCMMaterialParams{RecordingID: recordingID, Detector: detector.Name()}); err != nil {
			return fmt.Errorf("failed to delete the previous CM detection material: %w", err)
		}

		return nil
	}
	data, err := EncodeMaterials(materials)
	if err != nil {
		return err
	}
	err = q.UpsertRecordingCMMaterial(ctx, sqlc.UpsertRecordingCMMaterialParams{
		RecordingID: recordingID, Detector: detector.Name(), FormatVersion: materialFormatVersion, Data: data, Now: w.clock.Now(),
	})
	if err != nil {
		return fmt.Errorf("failed to record the CM detection material: %w", err)
	}

	return nil
}

// detectWithMaterial は、detector が材料を返せれば (MaterialDetector)、区間と添え書きと材料を返す (#1507)。
// 添え書きだけ返せれば (Reporter)、材料を nil にする。どちらも返せなければ、空の添え書きを返す (#1508)。
func detectWithMaterial(ctx context.Context, detector Detector, input *Input) ([]Section, *Report, *Material, error) {
	if md, ok := detector.(MaterialDetector); ok {
		return md.DetectWithMaterial(ctx, input)
	}
	if reporter, ok := detector.(Reporter); ok {
		sections, report, err := reporter.DetectWithReport(ctx, input)

		return sections, report, nil, err
	}
	sections, err := detector.Detect(ctx, input)

	return sections, &Report{Note: "", Missing: 0}, nil, err
}

// add は、i 番目 (全部で n 個) のセグメントの添え書きを足す。欠けの長さは足し合わせ、理由は、セグメントが複数あれば番号を付けて並べる。
func (r *Report) add(segment *Report, i, n int) {
	if segment == nil {
		return
	}
	r.Missing += segment.Missing
	if segment.Note == "" {
		return
	}
	note := segment.Note
	if n > 1 {
		note = fmt.Sprintf("segment %d: %s", i+1, note)
	}
	if r.Note != "" {
		r.Note += "\n"
	}
	r.Note += note
}

// detectProgress は、セグメントを順に見分ける進み具合 (#1511)。
// 見分けの FFmpeg は、シーンの切り替わったフレームだけを出力するので、frame は、見込みの出せない数 (シーンの切り替わりの数) になる。
// そこで、読んだバイト数を、セグメントの大きさの合計で割る。I フレームだけを 1 本のスレッドでデコードし、読むのがほぼ律速なので、
// デマクサが先に読み進む分は、パイプとバッファの数十 KB にとどまる。
type detectProgress struct {
	reporter *ffprogress.Reporter
	read     atomic.Int64
}

func (w *DetectWorker) progress(ctx context.Context, job *river.Job[DetectArgs], segments []segment) *detectProgress {
	var total int64
	for _, s := range segments {
		total += s.size
	}
	logger := w.logger.With(slog.Int64("job_id", job.ID), slog.String("recording_id", job.Args.RecordingID.String()))
	p := &detectProgress{reporter: nil, read: atomic.Int64{}}
	p.reporter = ffprogress.NewReporter(ffprogress.DefaultConfig(), ffprogress.Estimate{Frames: 0, Bytes: total}, w.clock, p.read.Load,
		jobprogress.Saver(ctx, w.db, w.clock, logger, job.ID, job.Attempt), logger)

	return p
}

// observer は、segments の i 番目のセグメントの -progress のまとまりを、録画の全体の読み位置にして読む。
// progress=end は、最後のセグメントのものだけを、終わりとみなす。
func (p *detectProgress) observer(ctx context.Context, segments []segment, i int) func(b *ffprogress.Block, read int64) {
	var base int64
	for _, s := range segments[:i] {
		base += s.size
	}
	last := i == len(segments)-1

	return func(b *ffprogress.Block, read int64) {
		block := *b
		block.End = b.End && last
		p.read.Store(base + read)
		p.reporter.Observe(ctx, &block)
	}
}

// serviceID は、DB のサービス ID (sid) を、TS の program_number にする。範囲の外なら 0 にし、
// ts.CueScanner に、映像のある最初の番組を読ませる (FFmpeg が読む最初の映像と音声と同じ)。
func serviceID(sid int64) uint16 {
	if sid < 0 || sid > math.MaxUint16 {
		return 0
	}

	return uint16(sid)
}

// segment は、見分けるセグメントのファイル。
type segment struct {
	path string
	// key は、材料 (#1507) と照合する、セグメントのファイルの名前。保存先プールとパスと大きさで、つないだり名前を変えたりしたら変わる。
	key       string
	startedAt time.Time
	// gaps は、録画の途切れた区間のうち、ファイルの途中に入るもの。時刻は startedAt からの時間。
	gaps []Section
	// size は、ファイルの大きさ (バイト)。進み具合に使う。
	size int64
}

// segments は、録画ファイルから TS のセグメントを、始まりの順に選ぶ。
// 一部のセグメントだけで見分けると、残りの CM が抜けたまま記録されるので、マウントされていないプールのセグメントがあれば、取りやめる。
func (w *DetectWorker) segments(recording *sqlc.Recording, files []sqlc.RecordingFile) ([]segment, error) {
	gaps := []recordingGap{}
	if err := json.Unmarshal(recording.Gaps, &gaps); err != nil {
		return nil, fmt.Errorf("failed to decode the recording gaps: %w", err)
	}
	segments := []segment{}
	unmounted := 0
	for i := range files {
		file := &files[i]
		if file.Kind != kindSegment || file.Size == 0 {
			continue
		}
		path, err := w.store.Path(file.PoolID, file.Path)
		if errors.Is(err, kago.ErrPoolNotMounted) {
			unmounted++

			continue
		}
		if err != nil {
			return nil, err
		}
		segments = append(segments, segment{
			path: path, key: fmt.Sprintf("%s/%s#%d", file.PoolID, file.Path, file.Size), startedAt: file.StartedAt,
			gaps: innerGaps(gaps, file), size: file.Size,
		})
	}
	if len(segments) == 0 {
		return nil, river.JobCancel(errNoSegment)
	}
	if unmounted > 0 {
		return nil, river.JobCancel(fmt.Errorf("%w: %d of %d segments", errPartiallyMounted, unmounted, unmounted+len(segments)))
	}

	return segments, nil
}

// mergeSections は、区間を始まりの順に並べ、重なるか mergeGap より近い区間を 1 つにまとめる。
func mergeSections(sections []Section) []Section {
	slices.SortFunc(sections, func(a, b Section) int { return cmp.Compare(a.Start, b.Start) })
	merged := make([]Section, 0, len(sections))
	for _, s := range sections {
		if s.End <= s.Start {
			continue
		}
		if n := len(merged); n > 0 && s.Start-merged[n-1].End < mergeGap {
			merged[n-1].End = max(merged[n-1].End, s.End)

			continue
		}
		merged = append(merged, s)
	}

	return merged
}

// record は、見分けた記録と区間を、同じ見分け方の前の区間と置き換えて書く。
func (w *DetectWorker) record(ctx context.Context, detector Detector, recordingID uuid.UUID, sections []Section, report *Report) error {
	err := pgx.BeginFunc(ctx, w.db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		err := q.UpsertRecordingCMDetection(ctx, sqlc.UpsertRecordingCMDetectionParams{
			RecordingID: recordingID, Detector: detector.Name(), DetectorVersion: detector.Version(), Now: w.clock.Now(),
			Note: report.Note, VideoMissingMs: report.Missing.Milliseconds(),
		})
		if err != nil {
			return fmt.Errorf("failed to record the CM detection: %w", err)
		}
		if err := q.DeleteRecordingCMSections(ctx, sqlc.DeleteRecordingCMSectionsParams{RecordingID: recordingID, Detector: detector.Name()}); err != nil {
			return fmt.Errorf("failed to delete the previous CM sections: %w", err)
		}
		for _, s := range sections {
			err := q.InsertRecordingCMSection(ctx, sqlc.InsertRecordingCMSectionParams{
				RecordingID: recordingID, Detector: detector.Name(), StartOffsetMs: s.Start.Milliseconds(), EndOffsetMs: s.End.Milliseconds(),
			})
			if err != nil {
				return fmt.Errorf("failed to record a CM section: %w", err)
			}
		}
		// 録画の詳細と、プレイヤーのシークバーの区間を読み直させる (#1571)。
		if _, err := notify.Publish(ctx, tx, w.clock, notify.RecordingsChannel); err != nil {
			return err
		}
		if w.hook == nil {
			return nil
		}

		return w.hook.OnDetected(ctx, tx, recordingID)
	})
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation {
		return river.JobCancel(errRecordingNotFound)
	}

	return err
}

// RecordingSections は、録画 recordingID の CM の区間を、始まりの順に返す。見分けていなければ空のスライスを返す。
// 区間は、録画を始めた日時からの時間。見分け方が複数あれば、最後に見分けた見分け方の区間を返す (#1505)。
// 管理者が見分け方を替えた後に見分け直した録画は新しい見分け方の区間に、見分け直していない録画は前の見分け方の区間になる。
func RecordingSections(ctx context.Context, db sqlc.DBTX, recordingID uuid.UUID) ([]Section, error) {
	sections, _, err := RecordingSectionsWithOrigin(ctx, db, recordingID)

	return sections, err
}

// RecordingSectionsWithOrigin は、RecordingSections に、区間の時刻の基準を足して返す。
// fromFirstPES は、区間の時刻が、セグメントの最初の映像の PES を 0 にしたものなら true (バージョン 1 の今の見分け方、#1811)。
// それ以外は、セグメントの最初の I フレーム (再生の時間の 0) を 0 にしたもの。見分け直すまで、前の基準の区間が残る。
// 局ロゴの見分け方 (今の見分け方に回った回を含む) は、この基準を入れたのと同じリリースで出したので、バージョン 1 から最初の I フレームを 0 にする。
func RecordingSectionsWithOrigin(ctx context.Context, db sqlc.DBTX, recordingID uuid.UUID) ([]Section, bool, error) {
	q := sqlc.New(db)
	latest, err := q.GetLatestRecordingCMDetection(ctx, recordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return []Section{}, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("failed to get the latest CM detection of the recording: %w", err)
	}
	rows, err := q.ListRecordingCMSections(ctx, sqlc.ListRecordingCMSectionsParams{RecordingID: recordingID, Detector: latest.Detector})
	if err != nil {
		return nil, false, fmt.Errorf("failed to list the CM sections of the recording: %w", err)
	}
	sections := make([]Section, 0, len(rows))
	for _, row := range rows {
		sections = append(sections, Section{Start: time.Duration(row.StartOffsetMs) * time.Millisecond, End: time.Duration(row.EndOffsetMs) * time.Millisecond})
	}

	return sections, latest.Detector == FFmpegDetectorName && latest.DetectorVersion < firstKeyframeFFmpegVersion, nil
}
