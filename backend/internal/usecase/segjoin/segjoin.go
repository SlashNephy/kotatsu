// Package segjoin は、引き継ぎや再起動で分かれた録画ファイル (セグメント) を、録画が終わったら 1 つにつなぐ (設計書 5.4)。
//
// つなぐのは 2 つのジョブに分ける。
// JoinWorker は、つないだものを一時ファイルに書き、DB のファイルの記録を置き換えて、FinalizeWorker のジョブを同じトランザクションで投入する。
// FinalizeWorker は、一時ファイルを最初のセグメントの名前に置き換え、つないだ元のファイルを消して、インデックスを作り直させる。
// どちらで止まっても、ジョブをやり直せば同じ結果になる。
package segjoin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/sharedfile"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/analysis"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
	"github.com/SlashNephy/kotatsu/internal/usecase/thumbnail"
)

const (
	kindSegment = "segment"
	// stateRecording は、録画中の録画の状態。
	stateRecording = "recording"
	stateFailed    = "failed"
	// tempSuffix は、つないでいる途中のファイルの名前に付ける接尾辞。
	tempSuffix = ".joining"
	// joinTimeout は、つなぐジョブの時間の上限。数十 GB を読み書きするので、長めにとる。
	joinTimeout = 2 * time.Hour
	// joinReadSize は、つなぐときに 1 回で読む大きさの上限。読んでいる途中では取りやめられないので、遅いディスクでもすぐ終えられる大きさにする。
	joinReadSize = 1 << 20
	// maxAttempts は、ジョブを試す回数。
	maxAttempts = 3
	// finalizeMaxAttempts は、つないだファイルに置き換えるジョブを試す回数。DB はつないだ後の内容で確定しているので、
	// ファイルを置き換えるまで、NFS などが止まっていても諦めずにやり直す (#514)。破棄すると、つなぐ前のセグメントが
	// DB にないファイルとして扱われ、消されて録画の後半を失うので、River が記録できる最大の回数にして破棄させない (#3030)。
	finalizeMaxAttempts = math.MaxInt16
	// finalizeMaxRetryInterval は、置き換えをやり直す間隔の上限。River の既定の間隔は、失敗するたびに延び続ける。
	finalizeMaxRetryInterval = 24 * time.Hour
	// finalizeTimeout は、置き換えるジョブと、名前を確定させるジョブの時間の上限 (#3029)。ファイルの改名と削除だけだが、
	// 数十 GB のファイルの削除に時間のかかる保存先があるので、River の既定の 1 分より長くとる。
	finalizeTimeout = 10 * time.Minute
	// unmountedSnooze は、プールがマウントされていないときに、つなぐ処理、置き換え、名前の確定をやり直すまで待つ時間。
	unmountedSnooze = 5 * time.Minute
	// lockedSnooze は、同じ録画をほかでつないでいるときに、やり直すまで待つ時間。
	lockedSnooze = 10 * time.Minute
	// finalizeLockedSnooze は、ほかのジョブが録画ファイルを読んでいるときに、置き換えをやり直すまで待つ時間。
	// 置き換えを待つ間は、変換、CM の見分け、解析も進まないので、短くする (#1719)。
	finalizeLockedSnooze = time.Minute
	// foreignKeyViolation は、外部キーの制約に反したときの PostgreSQL のエラーコード。
	foreignKeyViolation = "23503"
)

var (
	errRecordingNotFound = errors.New("the recording no longer exists")
	errNotFinished       = errors.New("the recording has not finished")
	errNotReplaced       = errors.New("the joined file is not in place")
	errNotOwned          = errors.New("the file is not the one that was joined")
	errOwnerUnknown      = errors.New("failed to look up the owner of the file")
	errRecordChanged     = errors.New("the record of the first segment changed while replacing it")
)

// Inserter は、ジョブをトランザクションの中で投入する。*jobs.Client が満たす。
type Inserter interface {
	InsertManyTx(ctx context.Context, tx pgx.Tx, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error)
}

// JoinArgs は、録画のセグメントをつなぐジョブの引数。
type JoinArgs struct {
	RecordingID uuid.UUID `json:"recordingId"`
}

var _ river.JobArgsWithInsertOpts = new(JoinArgs)

func (JoinArgs) Kind() string { return "recording_join" }

func (JoinArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		// インデックスやサムネイルのジョブと同じキューで、1 つずつ動かす。録画ファイルを読み書きするのが重いため。
		Queue:       jobs.QueueMedia,
		MaxAttempts: maxAttempts,
		UniqueOpts:  river.UniqueOpts{ByArgs: true},
	}
}

// FinalizeArgs は、つないだファイルを最初のセグメントの名前に置き換え、つないだ元のファイルを消すジョブの引数。
type FinalizeArgs struct {
	RecordingID uuid.UUID `json:"recordingId"`
	// FileID は、つないだファイル (最初のセグメント) の recording_files.id。置き換えたら古くなるインデックスを消すのに使う。
	FileID uuid.UUID `json:"fileId"`
	// PoolID と Path は、つないだファイルの保存先 (最初のセグメントの保存先)。一時ファイルの場所は JoiningPath で求める。
	PoolID string `json:"poolId"`
	Path   string `json:"path"`
	// Joining は、つないだ一時ファイルの、つないだときの大きさと更新日時。これを足す前に投入したジョブでは nil。
	Joining *Stamp `json:"joining,omitempty"`
	// Removed は、消す、つないだ元のセグメント。生成ファイルのディレクトリも一緒に消す。
	Removed []File `json:"removed"`
}

// File は、プールとプール内の相対パスで表すファイル。ID は、生成ファイルのディレクトリを探すのに使う recording_files.id。
type File struct {
	ID     uuid.UUID `json:"id"`
	PoolID string    `json:"poolId"`
	Path   string    `json:"path"`
	// Stamp は、つないだときの大きさと更新日時。これを足す前に投入したジョブでは nil。
	Stamp *Stamp `json:"stamp,omitempty"`
}

// Stamp は、つないだときのファイルの大きさと更新日時。消すときに、名前を使い直した別の録画のファイルと取り違えないよう、比較する。
// 録画のファイルは、作ってから DB に記録する。DB に届かない間は記録が何時間も遅れるので、DB の記録だけでは見分けられない。
type Stamp struct {
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modifiedAt"`
}

func newStamp(info os.FileInfo) *Stamp {
	return &Stamp{Size: info.Size(), ModifiedAt: info.ModTime()}
}

// matches は、info が s を控えたファイルのものかを返す。s が nil なら、見分けられないので false を返す。
// 更新日時は、マウントの方法で細かさが変わることがあるので、秒で比較する。
func (s *Stamp) matches(info os.FileInfo) bool {
	return s != nil && s.Size == info.Size() && s.ModifiedAt.Unix() == info.ModTime().Unix()
}

// PendingFiles は、終わっていない FinalizeArgs のジョブが置き換えるファイルと、消すファイルを返す。置き換えるファイルの ID は uuid.Nil() にする。
// つないだ後は、DB の記録はつないだファイルに置き換わるが、つなぐ元のファイルは、ジョブが消すまで残る。
// ジョブは、マウントが戻るまで何日もやり直すことがあるので、その間は使っているとみなす。
func PendingFiles(ctx context.Context, db sqlc.DBTX) ([]File, error) {
	rows, err := db.Query(ctx, `SELECT args FROM river_job WHERE kind = $1 AND state NOT IN ('completed', 'cancelled', 'discarded')`,
		new(FinalizeArgs).Kind())
	if err != nil {
		return nil, fmt.Errorf("failed to list the join jobs: %w", err)
	}
	defer rows.Close()
	files := []File{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("failed to read a join job: %w", err)
		}
		var args FinalizeArgs
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, fmt.Errorf("failed to decode a join job: %w", err)
		}
		files = append(files, File{ID: uuid.Nil(), PoolID: args.PoolID, Path: args.Path, Stamp: nil})
		files = append(files, args.Removed...)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to list the join jobs: %w", err)
	}

	return files, nil
}

var _ river.JobArgsWithInsertOpts = new(FinalizeArgs)

func (FinalizeArgs) Kind() string { return "recording_join_finalize" }

func (FinalizeArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: jobs.QueueMedia, MaxAttempts: finalizeMaxAttempts}
}

// Enqueuer は、録画の完了のイベントを配信するときに、録画ファイルを 1 つにつなぐジョブか、画像を作るジョブを投入する。
// つなぐときは、つないだあとでインデックスと画像を作り直すので、画像のジョブはここでは投入しない。
type Enqueuer struct {
	inserter Inserter
}

var _ notification.Hook = new(Enqueuer)

// NewEnqueuer は Enqueuer を返す。
func NewEnqueuer(inserter Inserter) *Enqueuer {
	return &Enqueuer{inserter: inserter}
}

func (e *Enqueuer) OnEvent(ctx context.Context, tx pgx.Tx, event *notification.Event) error {
	if !event.RecordingKept() && event.Kind != domain.NotificationKindRecordingFailed {
		return nil
	}
	recordingID, ok := recordingIDOf(event.Payload)
	if !ok {
		// 録画の ID のないイベントでは、何もできない。ほかの通知は配信したいので、失敗にはしない。
		return nil
	}
	// 失敗した録画はつながないので、セグメントの名前を確定させる (#2449)。録画を失敗にした neko は、プールをマウントしていないことがある。
	params := []river.InsertManyParams{{Args: SettleArgs{RecordingID: recordingID}, InsertOpts: nil}}
	// 何も録れないうちに中止した録画では、画像を作れない。
	if event.RecordingKept() && segmentCount(event.Payload) > 0 {
		// つなぐときは、つないだファイルへの置き換えのジョブが名前を確定させる。つながないときは、録画を終えた mikan が確定させているが、
		// 確定できなかったときのために、確定させるジョブも投入する。
		params = append(params, river.InsertManyParams{
			Args: thumbnail.GenerateArgs{RecordingID: recordingID, Live: false, ThumbnailOnly: false, At: nil}, InsertOpts: nil,
		})
		if join, _ := event.Payload["joinSegments"].(bool); join && segmentCount(event.Payload) > 1 {
			params = []river.InsertManyParams{{Args: JoinArgs{RecordingID: recordingID}, InsertOpts: nil}}
		}
	}
	if _, err := e.inserter.InsertManyTx(ctx, tx, params); err != nil {
		return fmt.Errorf("failed to enqueue the job after the recording: %w", err)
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

// JoinWorker は、録画のセグメントを 1 つにつなぐ。
type JoinWorker struct {
	river.WorkerDefaults[JoinArgs]

	db       sqlc.DBTX
	pool     txBeginner
	conns    connAcquirer
	store    *kago.Store
	inserter Inserter
	logger   *slog.Logger
	window   int
	// joined は、つないだことを受け取る。nil なら呼ばない。
	joined JoinedHook
	waits  poolWaits
}

// JoinedHook は、セグメントをつないだ記録を書いたトランザクションの中で、つないだことを受け取る。
// つなぐと、最初のセグメントの長さが変わり、ほかのセグメントの記録が消えるので、セグメントごとに作ったもの (TvtPlay のチャプターのファイル、#1737) を
// 作り直させるのに使う。
type JoinedHook interface {
	OnJoined(ctx context.Context, tx pgx.Tx, recordingID uuid.UUID) error
}

// txBeginner は、トランザクションを始められる DB。*pgxpool.Pool が満たす。
type txBeginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// connAcquirer は、接続を借りられる DB。*pgxpool.Pool が満たす。セッションの advisory lock を持つのに使う。
type connAcquirer interface {
	Acquire(ctx context.Context) (*pgxpool.Conn, error)
}

var _ river.Worker[JoinArgs] = new(JoinWorker)

// NewJoinWorker は JoinWorker を返す。store は、このインスタンスにマウントされたプール。
// window は重なりを探す範囲 (バイト) で、0 なら ts.DefaultJoinWindow にする。
func NewJoinWorker(db interface {
	sqlc.DBTX
	txBeginner
	connAcquirer
}, store *kago.Store, inserter Inserter, logger *slog.Logger, window int,
) *JoinWorker {
	return &JoinWorker{
		WorkerDefaults: river.WorkerDefaults[JoinArgs]{},
		db:             db, pool: db, conns: db, store: store, inserter: inserter, logger: logger, window: window, joined: nil,
		waits: poolWaits{recordings: sync.Map{}},
	}
}

// WithJoinedHook は、つないだことを hook に渡すようにした w を返す。
func (w *JoinWorker) WithJoinedHook(hook JoinedHook) *JoinWorker {
	w.joined = hook

	return w
}

func (w *JoinWorker) Timeout(*river.Job[JoinArgs]) time.Duration {
	return joinTimeout
}

// Work は、録画ごとの advisory lock を取ってから、録画のセグメントをつなぐ。
// 時間の上限を超えたジョブが救出され、ほかの nekonote が同じ録画をつなぎ始めても、同じ一時ファイルを開き直して壊さないよう、
// ロックが取れなければ、つながずに後でやり直す (#515)。
func (w *JoinWorker) Work(ctx context.Context, job *river.Job[JoinArgs]) error {
	conn, err := w.conns.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("failed to acquire a connection: %w", err)
	}
	defer conn.Release()
	unlock, locked, err := lock(ctx, conn, job.Args.RecordingID.String())
	if err != nil {
		return err
	}
	if !locked {
		return river.JobSnooze(lockedSnooze)
	}
	defer unlock()

	return w.work(ctx, conn, job)
}

// lock は、録画の ID か joiningKey の advisory lock を、セッション conn で取る。取れなければ false を返す。取れたら、返した関数で外す。
func lock(ctx context.Context, conn *pgxpool.Conn, key string) (func(), bool, error) {
	locked, err := sqlc.New(conn).TryLockRecordingJoin(ctx, key)
	if err != nil {
		return nil, false, fmt.Errorf("failed to lock %s: %w", key, err)
	}

	return func() {
		if _, err := sqlc.New(conn).UnlockRecordingJoin(context.WithoutCancel(ctx), key); err != nil {
			// 接続を閉じれば、ロックも外れる。
			_ = conn.Conn().Close(context.WithoutCancel(ctx))
		}
	}, locked, nil
}

// joiningKey は、プール poolID の path につなぐ一時ファイルの、ロックの名前を返す。録画を消すと、同じ名前を別の録画が使えるようになる。
// 一時ファイルは、あれば上書きするので、書くジョブと消すジョブが録画をまたいで重ならないよう、このロックを取る。
func joiningKey(poolID, path string) string {
	return poolID + "/" + filepath.ToSlash(JoiningPath(path))
}

func (w *JoinWorker) work(ctx context.Context, conn *pgxpool.Conn, job *river.Job[JoinArgs]) error {
	q := sqlc.New(w.db)
	recording, err := q.GetRecording(ctx, job.Args.RecordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		w.waits.end(job.Args.RecordingID)

		return river.JobCancel(errRecordingNotFound)
	}
	if err != nil {
		return fmt.Errorf("failed to get the recording: %w", err)
	}
	if recording.State == stateRecording || recording.State == stateFailed {
		return river.JobCancel(errNotFinished)
	}
	logger := w.logger.With(slog.String("recording_id", recording.ID.String()))
	// つないだ結果を確定した直後に落ちるなどして、やり直した。名前の確定も、画像も、置き換えのジョブに任せる。
	// ここで名前を確定させると、置き換えのジョブが、つないだファイルを古い名前に置いて、録画の後半を失う。
	pending, err := FinalizePending(ctx, w.db, recording.ID)
	if err != nil {
		return err
	}
	if pending {
		logger.InfoContext(ctx, "the segments are already joined; leaving the rest to the finalization")

		return nil
	}
	files, err := q.ListRecordingFiles(ctx, recording.ID)
	if err != nil {
		return fmt.Errorf("failed to list the recording files: %w", err)
	}
	segments := split(files)
	// プールが見えない間に取りやめると、やり直しを使い切って破棄され、見えるようになっても分かれたまま残るので、待つ。
	// 空のプールは、外れたディスクのマウントポイントと区別できないので、ファイルを Kotatsu の外で消していても待つ。録画を消せば終わる。
	checker := w.store.NewChecker()
	defer checker.Close()
	for _, segment := range segments {
		if err := checker.Available(segment.PoolID); err != nil {
			logger.Log(ctx, w.waits.begin(recording.ID), "postponed joining the segments; the storage pool may not be mounted",
				slog.String("pool_id", segment.PoolID), slog.Any("error", err))

			return river.JobSnooze(unmountedSnooze)
		}
	}
	w.waits.end(recording.ID)
	if len(segments) < 2 {
		// つなぐものがなければ、名前を確定させて (#2449)、画像だけを作る。
		return w.keepSplit(ctx, logger, recording.ID)
	}

	first := segments[0]
	unlock, locked, err := lock(ctx, conn, joiningKey(first.PoolID, first.Path))
	if err != nil {
		return err
	}
	if !locked {
		return river.JobSnooze(lockedSnooze)
	}
	defer unlock()
	room, err := w.hasRoom(ctx, first.PoolID, segments)
	if err != nil {
		return err
	}
	if !room {
		// つないでいる間は、全長分をもう 1 本使う。容量の管理に古い録画を消させたり、並行する録画を失敗させたりしないよう、
		// 書いても閾値を下回らない空きがなければ、分けたまま残す (#515)。
		logger.WarnContext(ctx, "kept the recording split; the storage pool does not have room for the joined file", slog.String("pool_id", first.PoolID))

		return w.keepSplit(ctx, logger, recording.ID)
	}
	outPath, err := w.store.Path(first.PoolID, JoiningPath(first.Path))
	if err != nil {
		return river.JobCancel(fmt.Errorf("failed to locate the joined file: %w", err))
	}
	result, err := w.join(ctx, segments, outPath)
	if errors.Is(err, ts.ErrNoOverlap) {
		// 重なりのパケットが違えば、つなぐと録画が壊れるので、分けたまま残す (設計書 5.4)。
		logger.WarnContext(ctx, "kept the recording split; the segments do not overlap packet by packet", slog.Any("error", err))
		_ = os.Remove(outPath)

		return w.keepSplit(ctx, logger, recording.ID)
	}
	if err != nil {
		_ = os.Remove(outPath)

		return err
	}

	if err := w.commit(ctx, logger, recording.ID, segments, result, outPath); err != nil {
		return err
	}
	logger.InfoContext(ctx, "joined the recording segments", slog.Int("segments", len(segments)), slog.Int64("size", result.size))

	return nil
}

// poolWaits は、プールが見えるのを待っている録画。5 分ごとに確認し直すたびに同じ警告を出さないよう、待ち始めたときにだけ警告を出す。
// ジョブの snooze の回数は、ロックを待った分も含むので、待ち始めかどうかを見分けられない。プロセスごとに持ち、起動し直すともう一度警告を出す。
type poolWaits struct {
	recordings sync.Map
}

// begin は、録画 recordingID が待っていることを残し、ログのレベルを返す。待ち始めなら warn、待ち続けているなら debug にする。
func (p *poolWaits) begin(recordingID uuid.UUID) slog.Level {
	if _, waiting := p.recordings.LoadOrStore(recordingID, struct{}{}); waiting {
		return slog.LevelDebug
	}

	return slog.LevelWarn
}

// end は、録画 recordingID が待ち終えたことを残す。
func (p *poolWaits) end(recordingID uuid.UUID) {
	p.recordings.Delete(recordingID)
}

// commit は、DB のファイルの記録を、つないだ後の内容に置き換え、同じトランザクションで置き換えのジョブを投入する。
func (w *JoinWorker) commit(
	ctx context.Context, logger *slog.Logger, recordingID uuid.UUID, segments []*sqlc.RecordingFile, result *joinResult, outPath string,
) error {
	first := segments[0]
	removed := make([]File, 0, len(segments)-1)
	ids := make([]uuid.UUID, 0, len(segments)-1)
	for i, segment := range segments[1:] {
		removed = append(removed, File{ID: segment.ID, PoolID: segment.PoolID, Path: segment.Path, Stamp: result.stamps[i+1]})
		ids = append(ids, segment.ID)
	}
	last := segments[len(segments)-1]
	err := database.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		n, err := q.SetJoinedRecordingFile(ctx, sqlc.SetJoinedRecordingFileParams{Size: result.size, EndedAt: last.EndedAt, ID: first.ID})
		if err != nil {
			return fmt.Errorf("failed to update the joined segment: %w", err)
		}
		// つないでいる間に録画が消された。外部キーの違反にはならないので、行の数で確認する (#514)。
		if n == 0 {
			return errRecordingNotFound
		}
		if err := q.DeleteRecordingFiles(ctx, sqlc.DeleteRecordingFilesParams{RecordingID: recordingID, Ids: ids}); err != nil {
			return fmt.Errorf("failed to delete the joined segments: %w", err)
		}
		// つなぐ前に開いた録画を流している間に、元のセグメントが消えても、つないだファイルの同じ位置から流し続けられるよう、
		// セグメントごとの位置の差を残す (#2398)。
		for i, segment := range segments {
			err := q.InsertRecordingJoinShift(ctx, sqlc.InsertRecordingJoinShiftParams{FileID: segment.ID, JoinedFileID: first.ID, Shift: result.shifts[i]})
			if err != nil {
				return fmt.Errorf("failed to save the shift of the joined segment: %w", err)
			}
		}
		args := FinalizeArgs{RecordingID: recordingID, FileID: first.ID, PoolID: first.PoolID, Path: first.Path, Joining: result.joining, Removed: removed}
		if _, err := w.inserter.InsertManyTx(ctx, tx, []river.InsertManyParams{{Args: args, InsertOpts: nil}}); err != nil {
			return fmt.Errorf("failed to enqueue the finalization: %w", err)
		}
		if w.joined != nil {
			if err := w.joined.OnJoined(ctx, tx, recordingID); err != nil {
				return err
			}
		}

		return nil
	})
	if pgErr := (*pgconn.PgError)(nil); errors.Is(err, errRecordingNotFound) || errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation {
		_ = os.Remove(outPath)

		return river.JobCancel(errRecordingNotFound)
	}
	if err != nil {
		return w.recoverCommit(ctx, logger, err, recordingID, first.ID, result.size, outPath)
	}

	return nil
}

// recoverCommit は、つないだ結果を確定するトランザクションが失敗したときに、確定したかどうかを DB で確認する。
// コミットの結果があいまい (実際には確定したのに、エラーが返った) なら、置き換えのジョブも確定しているので、
// つないだファイルを残す。消すと、置き換えで元のセグメントを消して、録画の後半を失う (#514)。
// 確定していなければ、つないだファイルを消して、やり直す。確認できなければ、残してやり直す。
func (w *JoinWorker) recoverCommit(ctx context.Context, logger *slog.Logger, cause error, recordingID, firstID uuid.UUID, size int64, outPath string) error {
	err := database.ResolveCommit(ctx, database.ResolveCommitTimeout, cause, func(ctx context.Context) (bool, error) {
		return w.joinCommitted(ctx, recordingID, firstID, size)
	})
	if err == nil {
		logger.WarnContext(ctx, "the join was committed although the commit returned an error", slog.Any("error", cause))

		return nil
	}
	if _, unknown := errors.AsType[*database.CommitUnknownError](err); !unknown {
		_ = os.Remove(outPath)
	}

	return err
}

// joinCommitted は、録画の記録が、つないだ後の 1 本 (大きさは size) になっているかどうかを返す。録画が消されていれば false を返す。
// つないだ結果を書いたトランザクションがまだ終わっていなければ、終わるのを待つ。
func (w *JoinWorker) joinCommitted(ctx context.Context, recordingID, firstID uuid.UUID, size int64) (bool, error) {
	committed := false
	err := pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, err := q.LockRecordingFilePath(ctx, firstID); err != nil {
			return err
		}
		row, err := q.CountRecordingSegments(ctx, sqlc.CountRecordingSegmentsParams{FirstID: firstID, RecordingID: recordingID})
		if err != nil {
			return err
		}
		committed = row.Segments == 1 && row.FirstSize == size

		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to check whether the join was committed: %w", err)
	}

	return committed, nil
}

// hasRoom は、セグメントの大きさの合計を書いても、プール poolID の空き容量が閾値を下回らないかを返す。
func (w *JoinWorker) hasRoom(ctx context.Context, poolID string, segments []*sqlc.RecordingFile) (bool, error) {
	total := uint64(0)
	for _, segment := range segments {
		total += uint64(max(segment.Size, 0))
	}
	free, err := w.store.PoolFreeSpace(poolID)
	if err != nil {
		return false, fmt.Errorf("failed to get the free space of pool %s: %w", poolID, err)
	}
	threshold, err := sqlc.New(w.db).GetStoragePoolThreshold(ctx, poolID)
	if err != nil {
		return false, fmt.Errorf("failed to get the threshold of pool %s: %w", poolID, err)
	}

	return free >= total && free-total >= uint64(max(threshold, 0)), nil
}

// joinResult は、つないだ結果。
type joinResult struct {
	size int64
	// shifts は、セグメントごとの位置の差 (#2398)。
	shifts []int64
	// stamps は、つないだ元のセグメントのもの。joining は、書いた一時ファイルのもの。
	stamps  []*Stamp
	joining *Stamp
}

// join は、segments を順につないで outPath に書く。
// 前のセグメントと時間が重なるセグメントは、重なりを除いてつなぎ、重ならないものはそのまま後ろにつなぐ。
// ctx が終わったら途中でやめ、ctx.Err() を包んで返す。書きかけの outPath は、呼ぶ側が消す。
func (w *JoinWorker) join(ctx context.Context, segments []*sqlc.RecordingFile, outPath string) (*joinResult, error) {
	out, err := os.OpenFile(outPath, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, fmt.Errorf("failed to create the joined file: %w", err)
	}
	defer func() {
		_ = out.Close()
	}()

	joiner := ts.NewJoiner(out, w.window)
	result := &joinResult{size: 0, shifts: make([]int64, 0, len(segments)), stamps: make([]*Stamp, 0, len(segments)), joining: nil}
	for i, segment := range segments {
		shift, stamp, err := w.appendSegment(ctx, joiner, segments, i)
		if err != nil {
			return nil, fmt.Errorf("failed to join segment %s: %w", segment.Path, err)
		}
		result.shifts = append(result.shifts, shift)
		result.stamps = append(result.stamps, stamp)
	}
	if err := syncWithContext(ctx, out.Sync); err != nil {
		return nil, fmt.Errorf("failed to sync the joined file: %w", err)
	}
	// 閉じるときに更新日時が変わるファイルシステムもあるので、閉じてから確認する。
	if err := out.Close(); err != nil {
		return nil, fmt.Errorf("failed to close the joined file: %w", err)
	}
	info, err := os.Stat(outPath)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect the joined file: %w", err)
	}
	result.size, result.joining = joiner.Written(), newStamp(info)

	return result, nil
}

// appendSegment は、segments[i] を joiner の後ろにつなぎ、位置の差と、つないだファイルの Stamp を返す。
func (w *JoinWorker) appendSegment(ctx context.Context, joiner *ts.Joiner, segments []*sqlc.RecordingFile, i int) (int64, *Stamp, error) {
	segment := segments[i]
	in, err := w.store.Open(segment.PoolID, segment.Path)
	if err != nil {
		return 0, nil, err
	}
	defer func() {
		_ = in.Close()
	}()
	info, err := in.Stat()
	if err != nil {
		return 0, nil, err
	}
	appendFile := joiner.Append
	if i > 0 && overlaps(segments[i-1], segment) {
		appendFile = joiner.AppendOverlapping
	}
	shift, err := appendFile(readerWithContext(ctx, in))

	return shift, newStamp(info), err
}

// readerFunc は、関数を io.Reader として使う。
type readerFunc func(p []byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// readerWithContext は、r を読む io.Reader を返す。読むたびに ctx を確認し、終わっていれば、読まずに ctx.Err() を返す。
// 1 回に読むのは joinReadSize までにする。
// 数十 GB を読む間でも、nekonote が止まるときは読むのをやめる (#3284)。やめないと、ジョブは DB に実行中のまま残り、
// River が救い出すまでやり直されない。
func readerWithContext(ctx context.Context, r io.Reader) io.Reader {
	return readerFunc(func(p []byte) (int, error) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}

		return r.Read(p[:min(len(p), joinReadSize)])
	})
}

// syncWithContext は、ファイルの sync (os.File.Sync) を呼び、終わるのを待つ。ctx が終わったら、待たずに ctx.Err() を返す。
// sync は途中でやめられず、書いた量によっては、nekonote が止まるときにジョブを待つ時間より長くかかる (#3284)。
// sync が終わる前に、呼ぶ側はファイルを閉じて消してよい。ただし、FUSE のように、閉じるか消す操作が sync の終わりを待つ
// ファイルシステムでは、その操作が sync の終わりまで戻らない。
func syncWithContext(ctx context.Context, sync func() error) error {
	done := make(chan error, 1)
	go func() { done <- sync() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// overlaps は、next が、前のセグメント prev の終わりより前に始まっているかを返す。
// 引き継ぎでは、新しい mikan が録り始めてから、古い mikan が録り終えるので、時間が重なる。
func overlaps(prev, next *sqlc.RecordingFile) bool {
	return prev.EndedAt != nil && next.StartedAt.Before(*prev.EndedAt)
}

// split は、録画ファイルから、書いたものがあるセグメントを、始まりの順に選ぶ。
func split(files []sqlc.RecordingFile) []*sqlc.RecordingFile {
	segments := []*sqlc.RecordingFile{}
	for i := range files {
		if file := &files[i]; file.Kind == kindSegment && file.Size > 0 {
			segments = append(segments, file)
		}
	}

	return segments
}

// keepSplit は、つながずに分けたまま残す録画の、セグメントの名前を確定させ (#2449)、画像を作るジョブを投入する。
// 録画ごとのロックは、呼ぶ側が持つ。
func (w *JoinWorker) keepSplit(ctx context.Context, logger *slog.Logger, recordingID uuid.UUID) error {
	err := settle(ctx, w.pool, w.store, logger, recordingID)
	if errors.Is(err, kago.ErrPoolNotMounted) {
		// 名前を確定させるまで、取りやめずに、マウントされるのを待つ。
		return river.JobSnooze(unmountedSnooze)
	}
	if err != nil {
		return fmt.Errorf("failed to settle the recording files: %w", err)
	}

	return w.enqueue(ctx, thumbnail.GenerateArgs{RecordingID: recordingID, Live: false, ThumbnailOnly: false, At: nil})
}

// enqueue は、ジョブを投入する。
func (w *JoinWorker) enqueue(ctx context.Context, args river.JobArgs) error {
	return pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		if _, err := w.inserter.InsertManyTx(ctx, tx, []river.InsertManyParams{{Args: args, InsertOpts: nil}}); err != nil {
			return fmt.Errorf("failed to enqueue %s: %w", args.Kind(), err)
		}

		return nil
	})
}

// rowQuerier は、1 行を引ける DB。*pgxpool.Pool と *pgxpool.Conn が満たす。
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// FinalizePending は、録画 recordingID の、つないだファイルへの置き換えが終わっていないかを返す。
// 終わっていなければ、DB の記録はつないだ後の 1 本でも、ディスクの最初のセグメントはまだつなぐ前のままである。
// 録画ファイルを読むジョブは、録画ごとのロックを取ったあとでこれを確認し、終わっていなければ後でやり直す (#1719)。
func FinalizePending(ctx context.Context, db rowQuerier, recordingID uuid.UUID) (bool, error) {
	// River のテーブルは sqlc のスキーマにないので、直接引く。
	var pending bool
	err := db.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM river_job
			WHERE kind = $1 AND args->>'recordingId' = $2::text AND state NOT IN ('completed', 'cancelled', 'discarded')
		)`, new(FinalizeArgs).Kind(), recordingID.String()).Scan(&pending)
	if err != nil {
		return false, fmt.Errorf("failed to check the finalization of the joined recording: %w", err)
	}

	return pending, nil
}

// FinalizeWorker は、つないだファイルを最初のセグメントの名前に置き換え、つないだ元のファイルを消して、名前を確定させ (#2449)、
// インデックスを作り直させる。
type FinalizeWorker struct {
	river.WorkerDefaults[FinalizeArgs]

	pool     txBeginner
	conns    connAcquirer
	store    *kago.Store
	inserter Inserter
	logger   *slog.Logger
	clock    func() time.Time
	waits    poolWaits
}

var _ river.Worker[FinalizeArgs] = new(FinalizeWorker)

// NewFinalizeWorker は FinalizeWorker を返す。now は、今の時刻を返す。やり直す間隔に使う River の既定の間隔は実際の時計から数えるので、
// now も実際の時計に合わせる。
func NewFinalizeWorker(db interface {
	txBeginner
	connAcquirer
}, store *kago.Store, inserter Inserter, logger *slog.Logger, now func() time.Time,
) *FinalizeWorker {
	return &FinalizeWorker{
		WorkerDefaults: river.WorkerDefaults[FinalizeArgs]{}, pool: db, conns: db, store: store, inserter: inserter, logger: logger, clock: now,
		waits: poolWaits{recordings: sync.Map{}},
	}
}

func (w *FinalizeWorker) Timeout(*river.Job[FinalizeArgs]) time.Duration {
	return finalizeTimeout
}

// NextRetry は、次にやり直す時刻を返す。River の既定の間隔で延ばし、finalizeMaxRetryInterval で頭打ちにする (#3030)。
func (w *FinalizeWorker) NextRetry(job *river.Job[FinalizeArgs]) time.Time {
	next := new(river.DefaultClientRetryPolicy).NextRetry(job.JobRow)
	if limit := w.clock().Add(finalizeMaxRetryInterval); next.After(limit) {
		return limit
	}

	return next
}

// Work は、録画ごとの advisory lock を取ってから、つないだファイルに置き換える。
// 録画ファイルを読むジョブ (変換、CM の見分け、解析) が読んでいる間に、ファイルを置き換えたりインデックスを消したりしないよう、
// ロックが取れなければ、後でやり直す (#1719)。
func (w *FinalizeWorker) Work(ctx context.Context, job *river.Job[FinalizeArgs]) error {
	conn, err := w.conns.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("failed to acquire a connection: %w", err)
	}
	defer conn.Release()
	for _, key := range []string{job.Args.RecordingID.String(), joiningKey(job.Args.PoolID, job.Args.Path)} {
		unlock, locked, err := lock(ctx, conn, key)
		if err != nil {
			return err
		}
		if !locked {
			return river.JobSnooze(finalizeLockedSnooze)
		}
		defer unlock()
	}

	return w.work(ctx, job)
}

func (w *FinalizeWorker) work(ctx context.Context, job *river.Job[FinalizeArgs]) error {
	args := &job.Args
	path, recorded, err := w.firstPath(ctx, args)
	if err != nil {
		return err
	}
	switch {
	case !recorded:
		w.waits.end(args.RecordingID)
		exists, err := w.recordingExists(ctx, args.RecordingID)
		if err != nil {
			return err
		}
		if !exists {
			// つないだ後に録画が消された。録画の削除は、DB にある最初のセグメントしか消さないので、
			// つないだファイルと元のセグメントを消す。置き換えると、消した録画のファイルを作り直してしまう (#514)。
			return w.removeAll(ctx, args)
		}
		// 録画は残り、最初のセグメントの記録だけが消えた。つないだファイルを録画に入れられず、元のセグメントを消すと内容を失いうるので、どれも残す。
		w.logger.WarnContext(ctx, "left the joined file and the joined segments; the record of the first segment no longer exists",
			slog.String("recording_id", args.RecordingID.String()), slog.String("pool_id", args.PoolID), slog.String("path", args.Path),
			domain.InvariantOwnFilesOnly.Attr())
	case path == args.Path:
		if err := w.replace(ctx, args); err != nil {
			return err
		}
	default:
		// 名前は、置き換えて元のセグメントを消した後に確定させるので、置き換えは終えている。終えた後は、別の録画が同じ名前を
		// 使い直すことがあるので、ファイルには触らない (設計書 0.7)。解析を投入する前に落ちたかもしれないので、投入だけをする。
		if err := w.checkMoved(ctx, args); err != nil {
			return err
		}
	}

	// つないだファイルのインデックスと集計、画像を作り直す。解析のジョブが、終わったら画像のジョブを投入する。
	return pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		// 新しく録った録画なので、インポートした録画の解析より先に回す。解析の後の画像も、同じ優先度で作る。
		params := []river.InsertManyParams{{
			Args:       analysis.AnalyzeArgs{RecordingID: args.RecordingID},
			InsertOpts: &river.InsertOpts{Priority: jobs.PriorityDefault},
		}}
		if _, err := w.inserter.InsertManyTx(ctx, tx, params); err != nil {
			return fmt.Errorf("failed to enqueue the analysis: %w", err)
		}

		return nil
	})
}

// firstPath は、最初のセグメントの記録のパスと、記録があるかを返す。録画の削除が始まっていれば、終わるのを待つ。
func (w *FinalizeWorker) firstPath(ctx context.Context, args *FinalizeArgs) (string, bool, error) {
	path := ""
	err := pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		var err error
		path, err = sqlc.New(tx).LockRecordingFilePath(ctx, args.FileID)

		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("failed to read the record of the first segment: %w", err)
	}

	return path, true, nil
}

// replace は、つないだファイルに置き換え、つないだ元のセグメントを消して、名前を確定させる (#2449)。
func (w *FinalizeWorker) replace(ctx context.Context, args *FinalizeArgs) error {
	// DB はつないだ後の内容で確定しているので、取りやめずに、マウントされるのを待つ (#514)。
	if err := w.awaitPools(ctx, args); err != nil {
		return err
	}
	if err := w.moveJoined(ctx, args); err != nil {
		return err
	}
	// 元のセグメントを消すと、つないだファイルを作り直せないので、置き換わったことを確認してから消す。
	if err := w.checkReplaced(ctx, args); err != nil {
		return err
	}
	if err := w.removeSegments(ctx, args); err != nil {
		return err
	}
	err := settle(ctx, w.pool, w.store, w.logger.With(slog.String("recording_id", args.RecordingID.String())), args.RecordingID)
	if errors.Is(err, kago.ErrPoolNotMounted) {
		return river.JobSnooze(unmountedSnooze)
	}
	if err != nil {
		return fmt.Errorf("failed to settle the joined file: %w", err)
	}

	return nil
}

// checkMoved は、最初のセグメントの名前が変わっているときに、つないだ一時ファイルが残っていれば errNotReplaced を返す。
// つなぐジョブが録画ごとのロックを持つ接続を失っている間に、残っていた SettleArgs のジョブが名前を確定させると、置き換えないまま名前が変わる。
// 成功で終えると、つないだファイルと元のセグメントが DB にないファイルとして扱われ、消されて録画の後半を失う。
// 残っているかを確認できないときも、成功にはしない。プールの中が見えなければ待たせ、ほかの理由ならエラーを返す。
// 待つ間に別のディスクへコピーすると更新日時だけが変わるので、大きさだけを比較する。同じ名前を使い直した別の録画の一時ファイルが、
// たまたま同じ大きさでも、その録画の置き換えが終わればなくなるので、やり直すと終わる。
// 大きさを控えていないジョブでは、別の録画の一時ファイルと見分けられないので、確認しない。
func (w *FinalizeWorker) checkMoved(ctx context.Context, args *FinalizeArgs) error {
	if args.Joining == nil {
		return nil
	}
	checker := w.store.NewChecker()
	defer checker.Close()
	if err := checker.Available(args.PoolID); err != nil {
		return w.postpone(ctx, args.RecordingID, args.PoolID, err)
	}
	w.waits.end(args.RecordingID)
	info, err := w.store.Stat(args.PoolID, JoiningPath(args.Path))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to inspect the file being joined: %w", err)
	}
	if info.Size() == args.Joining.Size {
		return fmt.Errorf("%w: %s", errNotReplaced, args.Path)
	}

	return nil
}

// moveJoined は、つないだファイルを、最初のセグメントの名前に置き換える。
// 録画が消されると、別の録画が同じ名前を使い直せるようになる。その録画のファイルを上書きしないよう、最初のセグメントの記録をロックし、
// 置き換え終えるまで削除を待たせる。記録がある間は、別の録画は同じ名前を記録できない。
func (w *FinalizeWorker) moveJoined(ctx context.Context, args *FinalizeArgs) error {
	target, err := w.store.Path(args.PoolID, args.Path)
	if err != nil {
		return river.JobCancel(fmt.Errorf("failed to locate the joined file: %w", err))
	}
	joining, err := w.store.Path(args.PoolID, JoiningPath(args.Path))
	if err != nil {
		return river.JobCancel(fmt.Errorf("failed to locate the file being joined: %w", err))
	}

	return pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		path, err := sqlc.New(tx).LockRecordingFilePath(ctx, args.FileID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("failed to lock the record of the first segment: %w", err)
		}
		if err != nil || path != args.Path {
			return errRecordChanged
		}
		if joined, err := w.joinedOrGone(ctx, args); err != nil || !joined {
			return err
		}
		// 最初のセグメントのインデックスは、置き換えると合わなくなるので、先に消す。解析のジョブが作り直す。
		index := kago.IndexLocation(args.FileID)
		if indexPath, err := w.store.Path(index.PoolID, index.Path); err != nil {
			return fmt.Errorf("failed to locate the index of the joined file: %w", err)
		} else if err := os.Remove(indexPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("failed to remove the index of the joined file: %w", err)
		}
		// やり直したときは、一時ファイルはもう置き換えてある。
		if err := sharedfile.Rename(joining, target); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("failed to replace the first segment with the joined file: %w", err)
		}

		return nil
	})
}

// joinedOrGone は、一時ファイルがつないだときと同じ大きさか、もうないかを返す。大きさが違えば、ログに残して false を返す。
// 置き換えた後も名前が変わらない録画では、次につなぐ途中で落ちた書きかけが、同じ名前で残ることがある。置き換えると録画を失う。
// 最初のセグメントの記録がある間は、別の録画のファイルではないので、更新日時は比較しない。ディスクを交換してコピーすると、
// 更新日時だけが変わり、比較すると置き換わらなくなる。大きさを控えていないジョブでは、確認せずに true を返す。
func (w *FinalizeWorker) joinedOrGone(ctx context.Context, args *FinalizeArgs) (bool, error) {
	if args.Joining == nil {
		return true, nil
	}
	info, err := w.store.Stat(args.PoolID, JoiningPath(args.Path))
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to inspect the file being joined: %w", err)
	}
	if info.Size() == args.Joining.Size {
		return true, nil
	}
	w.logger.WarnContext(ctx, "kept the file being joined; its size differs from that of the joined file",
		slog.String("recording_id", args.RecordingID.String()), slog.String("pool_id", args.PoolID), slog.String("path", JoiningPath(args.Path)),
		slog.Int64("size", info.Size()), slog.Int64("joined_size", args.Joining.Size))

	return false, nil
}

// postpone は、プール poolID の中を確認できない理由 reason をログに残し、確認し直すまで待たせるエラーを返す。
func (w *FinalizeWorker) postpone(ctx context.Context, recordingID uuid.UUID, poolID string, reason error) error {
	w.logger.Log(ctx, w.waits.begin(recordingID), "postponed replacing the first segment with the joined file; the storage pool may not be mounted",
		slog.String("recording_id", recordingID.String()), slog.String("pool_id", poolID), slog.Any("error", reason))

	return river.JobSnooze(unmountedSnooze)
}

// awaitPools は、つないだファイルと消すセグメントのプールの中を確認できなければ、確認できるまで一定の間隔で待たせるエラーを返す。
// 待たずに進めても、checkReplaced が失敗にするので録画は失わないが、やり直す間隔が延び、ディスクをつなぎ直してから置き換わるまでに
// 最長で 1 日かかる (#3225)。
// 消すセグメントのプールは、見えない間に消したとみなすとファイルが残り続けるので、同じく待つ。置き換えた後のやり直しでは、
// ディレクトリがあるかだけを確認する。最後のファイルを消して空になったプールを、外れているとみなして待ち続けないためである。
func (w *FinalizeWorker) awaitPools(ctx context.Context, args *FinalizeArgs) error {
	checker := w.store.NewChecker()
	defer checker.Close()
	poolID, err := args.PoolID, checker.Available(args.PoolID)
	if err == nil {
		check := checker.Available
		if exists, err := checker.Exists(args.PoolID, JoiningPath(args.Path)); err == nil && !exists {
			check = w.store.CheckMounted
		}
		for _, file := range args.Removed {
			if poolID, err = file.PoolID, check(file.PoolID); err != nil {
				break
			}
		}
	}
	if err != nil {
		return w.postpone(ctx, args.RecordingID, poolID, err)
	}
	w.waits.end(args.RecordingID)

	return nil
}

// checkReplaced は、つないだファイルが、記録のとおりの場所と大きさであることを確認する。違えば errNotReplaced を返す。
// やり直したときは、名前を確定させた後か、名前を移してから記録を書き換える前 (adoptable) のこともある。
func (w *FinalizeWorker) checkReplaced(ctx context.Context, args *FinalizeArgs) error {
	return pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		files, err := q.ListRecordingFiles(ctx, args.RecordingID)
		if err != nil {
			return fmt.Errorf("failed to list the recording files: %w", err)
		}
		i := slices.IndexFunc(files, func(file sqlc.RecordingFile) bool { return file.ID == args.FileID })
		if i < 0 {
			// 置き換えを待つ間に、記録が消された。
			return nil
		}
		file := &files[i]
		info, err := w.store.Stat(file.PoolID, file.Path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("failed to inspect the joined file: %w", err)
		}
		if err == nil && info.Size() == file.Size {
			return nil
		}
		if err != nil && kago.IsPart(file.Path) {
			if ok, err := adoptable(ctx, q, w.store, file); ok || err != nil {
				return err
			}
		}

		return fmt.Errorf("%w: %s", errNotReplaced, file.Path)
	})
}

// recordingExists は、録画がまだあるかを返す。
func (w *FinalizeWorker) recordingExists(ctx context.Context, recordingID uuid.UUID) (bool, error) {
	exists := false
	err := pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		_, err := sqlc.New(tx).GetRecording(ctx, recordingID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("failed to get the recording: %w", err)
		}
		exists = true

		return nil
	})

	return exists, err
}

// JoiningPath は、つないだ後にプール内のパス rel に置くファイルの、つないでいる途中のパス (プール内の相対パス) を返す。
// 名前が長さの上限を超えるときは切り詰めるので、接尾辞を外しても rel に戻らないことがある。
func JoiningPath(rel string) string {
	dir, name := path.Split(rel)

	return dir + domain.FitFileName(name, tempSuffix)
}

// removeSegments は、つないだファイルに置き換えた後に、つないだ元のセグメントを消す。
// 消せないファイルがあれば、残りを消してからエラーを返し、やり直させる。
func (w *FinalizeWorker) removeSegments(ctx context.Context, args *FinalizeArgs) error {
	checker := w.store.NewChecker()
	defer checker.Close()
	errs := []error{}
	for i := range args.Removed {
		file := &args.Removed[i]
		err := w.removeFile(ctx, args.RecordingID, file, processed(checker, file))
		if err == nil {
			// データディレクトリが見えないだけなら待たない。残した生成ファイルのディレクトリは、DB にないファイルとして消せる。
			if err = w.removeDerived(file); errors.Is(err, os.ErrNotExist) {
				err = nil
			}
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to remove the joined segment %s: %w", file.Path, err))
		}
	}

	return errors.Join(errs...)
}

// removeAll は、消された録画の、つないだファイルと、つないだ元のセグメントを消す。
// 録画がないので、プールが見えないか、ファイルを消せなくても待たず、消せるものだけを消して、残したファイルをログに残す。
// 残したファイルは、プールが戻ると DB にないファイルとして見つかり、管理者が保存先の画面から消せる (設計書 5.6)。
func (w *FinalizeWorker) removeAll(ctx context.Context, args *FinalizeArgs) error {
	checker := w.store.NewChecker()
	defer checker.Close()
	joined := File{ID: uuid.Nil(), PoolID: args.PoolID, Path: JoiningPath(args.Path), Stamp: args.Joining}
	// つないだファイルは最初に消すので、セグメントを 1 つでも処理していれば、処理してある。
	joinedProcessed := slices.ContainsFunc(args.Removed, func(file File) bool { return processed(checker, &file) })
	if err := w.removeOrLeave(ctx, args.RecordingID, &joined, joinedProcessed); err != nil {
		return err
	}
	for i := range args.Removed {
		file := &args.Removed[i]
		if err := w.removeOrLeave(ctx, args.RecordingID, file, processed(checker, file)); err != nil {
			return err
		}
		if err := w.removeDerived(file); err != nil {
			w.logger.WarnContext(ctx, "failed to remove the derived files of a joined segment",
				slog.String("recording_id", args.RecordingID.String()), slog.String("file_id", file.ID.String()), slog.Any("error", err))
		}
	}

	return nil
}

// removeOrLeave は、removeFile と同じくファイルを消し、消せなければ、残したことをログに残す。DB を確認できないときだけ、エラーを返す。
func (w *FinalizeWorker) removeOrLeave(ctx context.Context, recordingID uuid.UUID, file *File, processed bool) error {
	err := w.removeFile(ctx, recordingID, file, processed)
	if err == nil || errors.Is(err, errOwnerUnknown) {
		return err
	}
	w.logger.WarnContext(ctx, "left a file of a deleted recording; it could not be removed", fileAttrs(recordingID, file, err)...)

	return nil
}

// removeFile は、後片付けで消すファイル file を消す。DB を確認できなければ errOwnerUnknown を、消せなければその理由を返す。
// 録画を消した後や、ジョブをやり直すまでの間に、別の録画が同じ名前を使い直すことがある。つないだときのファイルと大きさと更新日時が違うか、
// DB に記録のあるファイルは、別の録画のものかもしれないので、消さずに終える (設計書 0.7)。
// 録画のファイルは、同じ名前があれば作らないので、確認したファイルが残っている間に、別の録画のファイルに替わることはない。
// 一時ファイルは上書きするので、呼ぶ側が joiningKey のロックを取る。
//
// processed は、前に試したときに処理してあるかどうか。処理していないのに見つからなければ、外れたディスクに残っているかもしれないので、ログに残す。
func (w *FinalizeWorker) removeFile(ctx context.Context, recordingID uuid.UUID, file *File, processed bool) error {
	info, err := w.store.Stat(file.PoolID, file.Path)
	if errors.Is(err, os.ErrNotExist) {
		if !processed {
			w.logger.WarnContext(ctx, "did not find a file to remove; it is left if the storage pool is not mounted", fileAttrs(recordingID, file, err)...)
		}

		return nil
	}
	if err != nil {
		return err
	}
	owned, err := w.owned(ctx, file, info)
	if err != nil {
		return err
	}
	if !owned {
		w.logger.WarnContext(ctx, "kept a file that may belong to another recording",
			append(fileAttrs(recordingID, file, errNotOwned), domain.InvariantOwnFilesOnly.Attr())...)

		return nil
	}

	return w.store.Remove(file.PoolID, file.Path, uuid.Nil())
}

// owned は、info のファイルが、つないだときの file のままで、どの録画の記録も使っていないかを返す。
func (w *FinalizeWorker) owned(ctx context.Context, file *File, info os.FileInfo) (bool, error) {
	if !file.Stamp.matches(info) {
		return false, nil
	}
	recorded := false
	err := pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		_, err := sqlc.New(tx).GetRecordingFileOwner(ctx, sqlc.GetRecordingFileOwnerParams{PoolID: file.PoolID, Path: file.Path})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		recorded = err == nil

		return err
	})
	if err != nil {
		return false, fmt.Errorf("%w: %w", errOwnerUnknown, err)
	}

	return !recorded, nil
}

// removeDerived は、セグメント file の生成ファイルのディレクトリを消す。セグメントのファイルを処理した後に消し、処理したことの目印にする。
func (w *FinalizeWorker) removeDerived(file *File) error {
	if !w.store.HasDataDir() {
		return nil
	}

	return w.store.RemoveSegmentDir(file.ID)
}

// processed は、セグメント file を、前に試したときに処理してあるかを、生成ファイルのディレクトリの有無から返す。
// データディレクトリの中を確認できなければ false を返す。
func processed(checker *kago.Checker, file *File) bool {
	if err := checker.Available(kago.DataPoolID); err != nil {
		return false
	}
	exists, err := checker.Exists(kago.DataPoolID, kago.SegmentDir(file.ID).Path)

	return err == nil && !exists
}

// fileAttrs は、後片付けで消さなかったファイルのログの属性を返す。
func fileAttrs(recordingID uuid.UUID, file *File, reason error) []any {
	return []any{
		slog.String("recording_id", recordingID.String()), slog.String("pool_id", file.PoolID), slog.String("path", file.Path), slog.Any("error", reason),
	}
}
