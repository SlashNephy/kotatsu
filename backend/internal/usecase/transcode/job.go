package transcode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/ffprogress"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect"
	"github.com/SlashNephy/kotatsu/internal/usecase/jobprogress"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
)

const (
	// kindSegment と kindOther は、recording_files の種類。
	kindSegment = "segment"
	kindOther   = "other"
	// presetKey は、録画の完了のイベントの、変換の画質のキー。
	presetKey = "transcodePreset"
	// frameRateKey は、録画の完了のイベントの、変換で出すフレームレートのキー (#1509)。
	frameRateKey = "transcodeFrameRate"
	// maxAttempts は、変換のジョブを試す回数の上限。
	maxAttempts = 3
	// timeout は、変換のジョブの時間の上限。CPU でエンコードすると、録画の長さと同じくらいかかることがある。
	timeout = 6 * time.Hour
	// lockedSnooze は、同じ録画の録画ファイルをほかでつないでいるときに、やり直すまで待つ時間。
	lockedSnooze = 10 * time.Minute
	// finalizingSnooze は、つないだファイルへの置き換えが終わっていないか、セグメントの名前が確定していないときに、やり直すまで待つ時間。
	// 置き換えはすぐ終わるので、短くする (#1719)。
	finalizingSnooze = time.Minute
	// partialSuffix は、書いている途中の MP4 に付ける拡張子。書き終えたら外す。
	partialSuffix = ".part"
	// foreignKeyViolation は、PostgreSQL の外部キーの違反のエラーコード。変換している間に録画が消されたときに返る。
	foreignKeyViolation = "23503"
)

var (
	errRecordingNotFound = errors.New("the recording no longer exists")
	errStillRecording    = errors.New("the recording is still being recorded")
	errNoSegment         = errors.New("the recording has no segment on the mounted pools")
	errUnknownPreset     = errors.New("unknown transcode preset")
	errUnknownFrameRate  = errors.New("unknown transcode frame rate")
	errPathTaken         = errors.New("the output path is used by another file")
)

// Args は、録画を変換するジョブの引数。
type Args struct {
	RecordingID uuid.UUID `json:"recordingId"`
	// Preset は、変換の画質 (domain.TranscodePresets のどれか)。
	Preset string `json:"preset"`
	// FrameRate は、出すフレームレート (domain.TranscodeFrameRates のどれか、#1509)。空なら既定値 (domain.DefaultTranscodeFrameRate) にする。
	// 足す前のバージョンが入れたジョブと、足す前のバージョンの mikan が出した録画の完了のイベントでは空になる。
	FrameRate string `json:"frameRate,omitempty"`
}

var _ river.JobArgsWithInsertOpts = new(Args)

func (Args) Kind() string { return "recording_transcode" }

func (Args) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		// 録画を読み通してエンコードするので、ほかの後処理を待たせないよう、別のキューで 1 つずつ動かす。
		Queue:       jobs.QueueTranscode,
		MaxAttempts: maxAttempts,
		// 同じ録画と画質のジョブは、待っている間に重ねて投入しない。
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable,
			rivertype.JobStateRunning, rivertype.JobStateScheduled,
		}},
	}
}

// Inserter は、ジョブをトランザクションの中で投入する。*jobs.Client が満たす。
type Inserter interface {
	InsertManyTx(ctx context.Context, tx pgx.Tx, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error)
}

// Enqueuer は、録画の完了のイベントを配信するときに、変換のジョブを投入する。
type Enqueuer struct {
	inserter Inserter
}

var _ notification.Hook = new(Enqueuer)

// NewEnqueuer は Enqueuer を返す。
func NewEnqueuer(inserter Inserter) *Enqueuer {
	return &Enqueuer{inserter: inserter}
}

// OnEvent は、録画の完了のイベントのうち、変換の画質を選んだ録画 (TS のセグメントを書いたもの) に、変換のジョブを投入する。
// 変換するかどうかは、録画を終えるときに、全体の既定値に、ルールと予約の上書きを重ねて求めてある。
// 画質のないイベント (足す前のバージョンの mikan が出したもの) は、既定に合わせて変換しない。出すフレームレートのないイベントは、既定値で出す。
func (e *Enqueuer) OnEvent(ctx context.Context, tx pgx.Tx, event *notification.Event) error {
	if !event.RecordingKept() {
		return nil
	}
	preset, _ := event.Payload[presetKey].(string)
	frameRate, _ := event.Payload[frameRateKey].(string)
	recordingID, ok := recordingIDOf(event.Payload)
	if preset == "" || !ok || segmentCount(event.Payload) == 0 {
		return nil
	}
	args := Args{RecordingID: recordingID, Preset: preset, FrameRate: frameRate}
	if _, err := e.inserter.InsertManyTx(ctx, tx, []river.InsertManyParams{{Args: args, InsertOpts: nil}}); err != nil {
		return fmt.Errorf("failed to enqueue the transcoding: %w", err)
	}

	return nil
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

// Database は、変換に使う DB。*pgxpool.Pool が満たす。録画ごとの advisory lock を持つのに、接続を借りる。
type Database interface {
	sqlc.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
	Acquire(ctx context.Context) (*pgxpool.Conn, error)
}

// Worker は、録画を、引き継ぎで重なった分を除いた 1 本の TS として読み、MP4 に変換して、録画の最初のセグメントの隣に書く。
type Worker struct {
	river.WorkerDefaults[Args]

	db       Database
	store    *kago.Store
	clock    clock.Clock
	source   *stream.RecordingSource
	inserter Inserter
	logger   *slog.Logger
	// progress は、進み具合の割合と残り時間の決め方。
	progress *ffprogress.Config
	// cadence は、出すフレームレートを自動で選ぶときの、ウィンドウの取り方と閾値 (#1509)。
	cadence *CadenceParams
	// newEncoder は、変換に使う Encoder を作る。テストでは差し替える。
	newEncoder func() (Encoder, error)
}

var _ river.Worker[Args] = new(Worker)

// NewWorker は Worker を返す。store は、このインスタンスにマウントされたプール。
// inserter は、変換し終えたときに、チャプターを書くジョブ (ChaptersArgs) を投入する。logger には、変換の進み具合を出す。
func NewWorker(db Database, store *kago.Store, clk clock.Clock, inserter Inserter, logger *slog.Logger, newEncoder func() (Encoder, error)) *Worker {
	return &Worker{
		WorkerDefaults: river.WorkerDefaults[Args]{}, db: db, store: store, clock: clk,
		source: stream.NewRecordingSource(db, store, 0), inserter: inserter, logger: logger,
		progress: ffprogress.DefaultConfig(), cadence: DefaultCadenceParams(), newEncoder: newEncoder,
	}
}

func (w *Worker) Timeout(*river.Job[Args]) time.Duration {
	return timeout
}

// Work は、録画ごとの advisory lock を取ってから、録画を変換する。
// セグメントをつなぐジョブと同じロックを使い、ほかの nekonote がファイルをつないだり消したりしている間は読まず、後でやり直す。
func (w *Worker) Work(ctx context.Context, job *river.Job[Args]) error {
	preset, ok := kyusu.PresetByName(job.Args.Preset)
	if !ok || !slices.Contains(domain.TranscodePresets(), job.Args.Preset) {
		return river.JobCancel(fmt.Errorf("%w: %q", errUnknownPreset, job.Args.Preset))
	}
	if job.Args.FrameRate != "" && !slices.Contains(domain.TranscodeFrameRates(), job.Args.FrameRate) {
		return river.JobCancel(fmt.Errorf("%w: %q", errUnknownFrameRate, job.Args.FrameRate))
	}
	encoder, err := w.newEncoder()
	if errors.Is(err, ErrFFmpegNotFound) {
		return river.JobCancel(err)
	}
	if err != nil {
		return err
	}

	return WithRecordingLock(ctx, w.db, job.Args.RecordingID, func() error {
		return w.work(ctx, encoder, job, preset)
	})
}

// WithRecordingLock は、録画 recordingID の advisory lock を取ってから fn を呼ぶ。セグメントをつなぐジョブと同じロックを使い、
// 取れなければ (ほかの nekonote がファイルをつないだり消したり、変換したり CM の区間を書き換えたりしていれば)、後でやり直す。
func WithRecordingLock(ctx context.Context, db Database, recordingID uuid.UUID, fn func() error) error {
	conn, err := db.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("failed to acquire a connection: %w", err)
	}
	defer conn.Release()
	key := recordingID.String()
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
	if pending, err := segjoin.FinalizePending(ctx, conn, recordingID); err != nil {
		return err
	} else if pending {
		return river.JobSnooze(finalizingSnooze)
	}

	return fn()
}

func (w *Worker) work(ctx context.Context, encoder Encoder, job *river.Job[Args], preset *kyusu.Preset) error {
	recordingID := job.Args.RecordingID
	q := sqlc.New(w.db)
	recording, err := q.GetRecording(ctx, recordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return river.JobCancel(errRecordingNotFound)
	}
	if err != nil {
		return fmt.Errorf("failed to get the recording: %w", err)
	}
	if recording.RecordedUntil == nil {
		return river.JobCancel(errStillRecording)
	}
	files, err := q.ListRecordingFiles(ctx, recordingID)
	if err != nil {
		return fmt.Errorf("failed to list the recording files: %w", err)
	}
	segments := slices.DeleteFunc(slices.Clone(files), func(f sqlc.RecordingFile) bool { return f.Kind != kindSegment })
	if len(segments) == 0 {
		return river.JobCancel(errNoSegment)
	}
	out, err := w.output(ctx, q, recordingID, segments, preset.Name)
	if err != nil {
		return err
	}

	logger := w.logger.With(slog.Int64("job_id", job.ID), slog.String("recording_id", recordingID.String()))
	plan, err := w.planFrameRate(ctx, encoder, logger, job.Args.FrameRate, segments)
	if err != nil {
		return err
	}
	opened, err := w.source.Open(ctx, recordingID)
	if err != nil {
		return fmt.Errorf("failed to open the recording: %w", err)
	}
	// 書いている途中のファイルは、ジョブごとに重ならない名前で、ここで作る (ほかのファイルを書き換えない)。
	partial, err := createPartial(out.path)
	if err != nil {
		return fmt.Errorf("failed to create the transcoded file: %w", err)
	}
	defer func() { _ = os.Remove(partial) }()
	est := estimate(ctx, opened, plan.outputRate())
	if err := w.encode(ctx, encoder, opened, preset, plan.output, partial, w.reporter(ctx, logger, job, est)); err != nil {
		return err
	}
	created, err := place(os.Link, partial, out.path, out.ours)
	if err != nil {
		return err
	}

	return w.record(ctx, &recording, out, plan.recordedRate(), created)
}

// record は、out に置いた MP4 を、録画 recording のその他のファイルとして記録し、チャプターを書くジョブを投入する。
// created は、out を新しく作ったかどうか。記録できなければ、残してはいけないファイルを消す。
func (w *Worker) record(ctx context.Context, recording *sqlc.Recording, out *outputFile, frameRate *int32, created bool) error {
	info, err := os.Stat(out.path)
	if err != nil {
		return fmt.Errorf("failed to stat the transcoded file: %w", err)
	}
	var upserted int64
	err = pgx.BeginFunc(ctx, w.db, func(tx pgx.Tx) error {
		upserted, err = sqlc.New(tx).UpsertTranscodedRecordingFile(ctx, sqlc.UpsertTranscodedRecordingFileParams{
			ID: id.New(), RecordingID: recording.ID, PoolID: out.poolID, Path: out.rel, Size: info.Size(),
			StartedAt: recording.RecordedFrom, EndedAt: recording.RecordedUntil, TranscodeFrameRate: frameRate, Now: w.clock.Now(),
		})
		if err != nil || upserted == 0 {
			return err
		}

		return w.enqueueChapters(ctx, tx, recording.ID)
	})
	if err != nil || upserted == 0 {
		// 変換している間に録画が消されたり、ほかのファイルがそのパスを使い始めたりしたら、ここで置いたファイルだけを消す。
		// 録画が消されていれば、前に変換した MP4 を置き換えたときも、録画と一緒に消えたファイルを作り直しているので消す。
		deleted := isRecordingDeleted(err)
		if created || deleted {
			_ = os.Remove(out.path)
		}
		if deleted {
			return river.JobCancel(errRecordingNotFound)
		}
		if err != nil {
			return fmt.Errorf("failed to record the transcoded file: %w", err)
		}

		return river.JobCancel(fmt.Errorf("%w: %s/%s", errPathTaken, out.poolID, out.rel))
	}

	return nil
}

// outputFile は、変換した MP4 を書く場所。
type outputFile struct {
	// poolID と rel は、プールと、プールの中のパス。path は、ファイルシステムのパス。
	poolID, rel, path string
	// ours は、この録画を前に変換した MP4 が、その場所にあるかどうか。
	ours bool
}

// output は、録画のセグメント segments の最初のものの名前から、画質 preset の MP4 を書く場所を決め、書いてよいかを確認する。
// 変換した MP4 は、後から同じ作り方の名前で探すので (transcodedFiles)、セグメントの名前が確定していなければ、確定するまで待つ (設計書 5.2)。
func (w *Worker) output(ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID, segments []sqlc.RecordingFile, preset string) (*outputFile, error) {
	poolID, rel := segments[0].PoolID, domain.TranscodedPath(segments[0].Path, preset)
	out, err := w.store.Path(poolID, rel)
	if err != nil {
		return nil, river.JobCancel(fmt.Errorf("%w: %w", errNoSegment, err))
	}
	pending, err := segjoin.SettlePending(ctx, w.db, w.store, segments)
	if err != nil {
		return nil, err
	}
	if pending {
		return nil, river.JobSnooze(finalizingSnooze)
	}
	ours, err := checkOutput(ctx, q, recordingID, poolID, rel, out)
	if err != nil {
		return nil, err
	}

	return &outputFile{poolID: poolID, rel: rel, path: out, ours: ours}, nil
}

// enqueueChapters は、録画の CM の区間を見分けてあれば、変換した MP4 にチャプターを書くジョブを投入する (#1510)。
// 変換したての MP4 にはチャプターがないので、区間がなければ入れない。CM の区間を見分けるジョブとは別々に終わるので、
// 見分ける方も、終えたときに変換した MP4 があれば投入する (ChaptersEnqueuer)。どちらも録画ごとのロックを持っている間に入れる。
func (w *Worker) enqueueChapters(ctx context.Context, tx pgx.Tx, recordingID uuid.UUID) error {
	sections, err := cmdetect.RecordingSections(ctx, tx, recordingID)
	if err != nil || len(sections) == 0 {
		return err
	}

	return insertChapters(ctx, w.inserter, tx, recordingID)
}

// estimate は、変換の進み具合の分母を求める (#1511)。見込みのフレーム数は、最初の I フレームから流した再生の時間に、
// 出すフレームレート rate (frameRatePlan.outputRate) を掛ける。変換は、最初の I フレームから流すので、それより前の映像 (先頭を破棄した分) は含めない。
// rate は、フィールドごとに 1 フレームにするなら 59.94、24p に組み直すなら 23.976、フレームごとに解除するなら、最初のセグメントの映像のフレームレートになる (#1509)。
// 見込みのフレーム数が出せなければ、入力の大きさで割る。
func estimate(ctx context.Context, recording *stream.Recording, rate float64) ffprogress.Estimate {
	est := ffprogress.Estimate{Frames: 0, Bytes: 0}
	if content, err := recording.Content(ctx); err == nil {
		est.Bytes = content.Size()
		_ = content.Close()
	}
	if duration, ok := recording.Duration(); ok {
		est.Frames = duration.Seconds() * rate
	}

	return est
}

// reporter は、ジョブ job の進み具合を DB に書き戻す ffprogress.Reporter を作る関数を返す。
func (w *Worker) reporter(ctx context.Context, logger *slog.Logger, job *river.Job[Args], est ffprogress.Estimate) func(read func() int64) *ffprogress.Reporter {
	save := jobprogress.Saver(ctx, w.db, w.clock, logger, job.ID, job.Attempt)

	return func(read func() int64) *ffprogress.Reporter {
		return ffprogress.NewReporter(w.progress, est, w.clock, read, save, logger)
	}
}

// countingReader は、読んだバイト数を数える。FFmpeg に流した入力の読み位置を、進み具合の見込みが出せないときに使う。
type countingReader struct {
	r io.Reader
	n atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))

	return n, err
}

// encode は、録画を始まりから流し、encoder で out に書く。output は、フレームの作り方。
// FFmpeg の -progress の出力を、newReporter の Reporter で書き戻す。
func (w *Worker) encode(ctx context.Context, encoder Encoder, recording *stream.Recording, preset *kyusu.Preset, output kyusu.FrameOutput, out string,
	newReporter func(read func() int64) *ffprogress.Reporter,
) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	reader, writer := io.Pipe()
	written := make(chan error, 1)
	go func() {
		err := recording.Write(ctx, writer, recording.Seek(0))
		_ = writer.CloseWithError(err)
		written <- err
	}()
	src := &countingReader{r: reader, n: atomic.Int64{}}
	reporter := newReporter(src.n.Load)
	parser := ffprogress.NewParser(func(b *ffprogress.Block) { reporter.Observe(ctx, b) }, nil)
	err := encoder.Encode(ctx, src, preset, output, out, parser)
	// FFmpeg が終わったら、間を空けずに書き戻す。止めた後も、止める前の値のまま書く。
	parser.Flush()
	reporter.Finish(ctx)
	_ = reader.Close()
	cancel()
	writeErr := <-written
	if err != nil {
		return err
	}
	if writeErr != nil && !errors.Is(writeErr, io.ErrClosedPipe) && !errors.Is(writeErr, context.Canceled) {
		return fmt.Errorf("failed to read the recording: %w", writeErr)
	}

	return nil
}

// checkOutput は、出力のパス (プール poolID の rel、ファイルシステムの out) に書いてよいかを確認し、
// この録画を前に変換した MP4 のものかどうかを返す。ほかのファイルが使っていれば、取りやめる。
func checkOutput(ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID, poolID, rel, out string) (bool, error) {
	owner, err := q.GetRecordingFileOwner(ctx, sqlc.GetRecordingFileOwnerParams{PoolID: poolID, Path: rel})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// DB に記録がなくても、ほかの誰かが置いたファイルがあれば、上書きしない。
		if _, err := os.Lstat(out); err == nil {
			return false, river.JobCancel(fmt.Errorf("%w: %s/%s", errPathTaken, poolID, rel))
		}

		return false, nil
	case err != nil:
		return false, fmt.Errorf("failed to check the output path: %w", err)
	case owner.RecordingID != recordingID || owner.Kind != kindOther:
		return false, river.JobCancel(fmt.Errorf("%w: %s/%s", errPathTaken, poolID, rel))
	default:
		return true, nil
	}
}

// createPartial は、out に置く MP4 を書くための空の一時ファイルを、同じディレクトリに、ほかのジョブと重ならない名前で作り、そのパスを返す。
// os.CreateTemp は持ち主だけが読める権限 (0600) で作り、置いた後もそのまま残るので、録画ファイルと同じ権限で作る。
func createPartial(out string) (string, error) {
	// 名前の長さの上限を超えないように、out の名前は入れない。
	path := filepath.Join(filepath.Dir(out), "transcode-"+id.New().String()+partialSuffix)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}

	if err := file.Close(); err != nil {
		_ = os.Remove(path)

		return "", err
	}

	return path, nil
}

// isRecordingDeleted は、変換した MP4 を記録するときのエラー err が、録画が消されていたためのものかを返す。
func isRecordingDeleted(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)

	return ok && pgErr.Code == foreignKeyViolation
}

// place は、書き終えた partial を out に置き、out を新しく作ったかを返す。
// 前に変換した MP4 (ours) なら置き換える。そうでなければ、置いている間にほかのファイルが現れても上書きしないよう、
// ハードリンクで、まだないときだけ置く。ハードリンクを作れないファイルシステムでは、確認してから名前を変えて置く。
// link は、ハードリンクを作る関数 (os.Link)。テストでは差し替える。
func place(link func(oldname, newname string) error, partial, out string, ours bool) (bool, error) {
	if ours {
		if err := os.Rename(partial, out); err != nil {
			return false, fmt.Errorf("failed to move the transcoded file: %w", err)
		}

		return false, nil
	}
	errTaken := river.JobCancel(fmt.Errorf("%w: %s", errPathTaken, out))
	err := link(partial, out)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, os.ErrExist):
		return false, errTaken
	}
	if _, err := os.Lstat(out); err == nil {
		return false, errTaken
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("failed to check the output path: %w", err)
	}
	if err := os.Rename(partial, out); err != nil {
		return false, fmt.Errorf("failed to move the transcoded file: %w", err)
	}

	return true, nil
}
