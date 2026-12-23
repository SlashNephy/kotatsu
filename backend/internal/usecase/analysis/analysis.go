// Package analysis は、録画を終えた後に録画ファイルを解析するジョブを扱う (設計書 6.1、6.3)。
//
// EPGStation からインポートした録画には、Kotatsu が録画中に作るインデックスやドロップの集計がない。
// このジョブは、インポートした TS を読み直して、セグメントのインデックスを作り、ドロップ、エラー、スクランブルを数え直す。
// 代表画像かプレビュー画像がないか、インデックスより古ければ (インデックスが変わった)、代表画像とプレビュー画像を作るジョブを投入する (#2012)。
package analysis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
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
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/sharedfile"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/history"
	"github.com/SlashNephy/kotatsu/internal/usecase/scramble"
	"github.com/SlashNephy/kotatsu/internal/usecase/thumbnail"
	"github.com/SlashNephy/kotatsu/internal/usecase/videoformat"
)

const (
	// kindSegment は、recording_files の、TS のセグメントの種類。
	kindSegment = "segment"
	// indexTempSuffix は、作り直している途中のインデックスの一時ファイルの接尾辞。
	indexTempSuffix = ".tmp"
	// stateRecording は、録画中の録画の状態。
	stateRecording = "recording"

	// analyzeMaxAttempts は、解析するジョブを試す回数の上限。
	analyzeMaxAttempts = 3
	// analyzeTimeout は、解析するジョブの時間の上限。数 GB の TS を読み通すので、長めにとる。
	analyzeTimeout = 30 * time.Minute
	// lockedSnooze は、同じ録画のファイルをほかでつないでいるときに、やり直すまで待つ時間。
	lockedSnooze = 10 * time.Minute
	// finalizingSnooze は、つないだファイルへの置き換えが終わっていないときに、やり直すまで待つ時間。置き換えはすぐ終わるので、短くする (#2319)。
	finalizingSnooze = time.Minute
	// foreignKeyViolation は、PostgreSQL の外部キーの違反のエラーコード。解析している間に録画が消されたときに返る。
	foreignKeyViolation = "23503"
)

var (
	errRecordingNotFound = errors.New("the recording no longer exists")
	errStillRecording    = errors.New("the recording is still being recorded")
	errNoSegment         = errors.New("the recording has no segment on the mounted pools")
	errPartiallyMounted  = errors.New("some segments of the recording are on pools that are not mounted")
)

// AnalyzeArgs は、録画を終えた後に録画ファイルを解析するジョブの引数。
type AnalyzeArgs struct {
	RecordingID uuid.UUID `json:"recordingId"`
}

var _ river.JobArgsWithInsertOpts = new(AnalyzeArgs)

func (AnalyzeArgs) Kind() string { return "recording_analyze" }

func (AnalyzeArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		// 録画ファイルを読み通すので、FFmpeg を動かすジョブと同じく、同時に 1 つだけ動かす。
		Queue:       jobs.QueueMedia,
		MaxAttempts: analyzeMaxAttempts,
		// 解析するのは、インポートした録画と、頼まれてやり直す録画 (#476)、セグメントをつないだ録画。インポートした分は、新しく録った録画のジョブより後に回す。
		// 頼まれてやり直すときと、セグメントをつないだ録画では、投入するときに優先度を上げる。
		Priority: jobs.PriorityImported,
		// 同じ録画を解析するジョブは、待っている間に重ねて投入しない。River の既定は、終えたジョブ (completed) にも重ねないので、
		// 待っている状態だけにする。終えたジョブに重ねないと、解析してから 1 日 (River が終えたジョブを残す間) はやり直せない (#897)。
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

// Database は、解析に使う DB。*pgxpool.Pool が満たす。
// 録画ごとの advisory lock を持つのに、接続を借りる。
type Database interface {
	sqlc.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
	Acquire(ctx context.Context) (*pgxpool.Conn, error)
}

// AnalyzeWorker は、録画のセグメントを読み、インデックスを作り、ドロップ、エラー、スクランブルを数え直す。
// 画像を作り直すときは、インデックスと集計を記録するトランザクションで、代表画像とプレビュー画像を作るジョブを投入する。
type AnalyzeWorker struct {
	river.WorkerDefaults[AnalyzeArgs]

	db       Database
	store    *kago.Store
	clock    clock.Clock
	inserter Inserter
	// preview は、プレビュー画像を作るかどうかを返す。作らないなら、プレビュー画像がなくても画像を作り直さない。
	preview func(ctx context.Context) (bool, error)
	// finalizing は、録画のセグメントをつないだ後、つないだファイルへの置き換えが終わっていないかを返す (segjoin.FinalizePending)。
	// segjoin は解析のジョブを投入するためにこのパッケージを読み込むので、segjoin を直接呼ばずに、確認する関数を受け取る。
	finalizing func(ctx context.Context, recordingID uuid.UUID) (bool, error)
}

var _ river.Worker[AnalyzeArgs] = new(AnalyzeWorker)

// NewAnalyzeWorker は AnalyzeWorker を返す。store は、このインスタンスにマウントされたプール。
// preview は、ジョブごとに、プレビュー画像を作るかどうかを返す。画像を作るジョブ (thumbnail.GenerateWorker) と同じ設定を読む。
// finalizing は、録画のセグメントをつないだ後、つないだファイルへの置き換えが終わっていないかを返す (segjoin.FinalizePending)。
func NewAnalyzeWorker(
	db Database, store *kago.Store, clk clock.Clock, inserter Inserter, preview func(ctx context.Context) (bool, error),
	finalizing func(ctx context.Context, recordingID uuid.UUID) (bool, error),
) *AnalyzeWorker {
	return &AnalyzeWorker{
		WorkerDefaults: river.WorkerDefaults[AnalyzeArgs]{}, db: db, store: store, clock: clk, inserter: inserter, preview: preview,
		finalizing: finalizing,
	}
}

func (w *AnalyzeWorker) Timeout(*river.Job[AnalyzeArgs]) time.Duration {
	return analyzeTimeout
}

// analyzed は、解析したセグメントと、そのインデックス。
type analyzed struct {
	segment *sqlc.RecordingFile
	// pidStats は、PID ごとの品質の集計の JSON (#473)。
	pidStats []byte
	// video は、セグメントの映像から読んだ映像の形式 (#1310)。読めなければ nil。
	video *ts.VideoFormat
	// firstTOT と lastTOT は、セグメントの TDT か TOT から読んだ、最初と最後の放送の時刻 (#2680)。読めなければ nil。
	firstTOT, lastTOT *time.Time
	// structure は、セグメントを読み終えたときのストリームの構成の JSON (#2790)。何も読めなければ nil。
	structure []byte
}

// gap は、途切れた区間。録画が録画を終えるときに記録する区間 (recording パッケージ) と同じ形の JSON にする。
type gap struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// importedGapTolerance は、インポートした録画で、ファイルの中の時刻が録った範囲の端からずれていても、録れていないとはみなさない時間 (付録 A)。
// TOT は 5 秒ごとに届くので、端まで録れたファイルでも、最初と最後の TOT は端から 5 秒までずれる。
// プレイヤーは、映像が録画の終わりより 10 秒を超えて手前で終わると、配信が途中で切れたとみなす。片方の端で欠けたのがこの時間までなら、そうならない。
const importedGapTolerance = 10 * time.Second

// importedGaps は、EPGStation からインポートした録画の、途切れた区間を返す (#2680)。
// インポートした録画は、録った範囲に番組の開始と終了を入れているので、録画が途中で止まったファイルでも、番組のすべてを録ったことになっている。
// セグメントの最初の TOT が範囲の始まりより importedGapTolerance を超えて遅ければ冒頭を、最後の TOT が終わりより
// importedGapTolerance を超えて早ければ末尾を、途切れた区間にする。ファイルの途中の途切れは見ない。
// 区間の端は TOT の時刻なので、ファイルの実際の端から、TOT の間隔 (5 秒) までずれる。
// TOT を読めなかったときと、セグメントが 1 つでないときは、区間を決められないので false を返す。
func importedGaps(recording *sqlc.Recording, results []*analyzed) ([]gap, bool) {
	if len(results) != 1 || results[0].firstTOT == nil || results[0].lastTOT == nil || recording.RecordedUntil == nil {
		return nil, false
	}
	from, until := recording.RecordedFrom, *recording.RecordedUntil
	first, last := *results[0].firstTOT, *results[0].lastTOT
	// 録った範囲と重ならない時刻は、別の放送を録ったファイルか、時刻の壊れた TOT なので、区間を決めない。
	if !first.Before(until) || !last.After(from) || last.Before(first) {
		return nil, false
	}
	gaps := []gap{}
	if first.After(from.Add(importedGapTolerance)) {
		gaps = append(gaps, gap{From: from, To: first})
	}
	if last.Before(until.Add(-importedGapTolerance)) {
		gaps = append(gaps, gap{From: last, To: until})
	}

	return gaps, true
}

// Work は、録画ごとの advisory lock を取ってから、録画を解析する。
// セグメントをつなぐジョブと同じロックを使い、ほかの nekonote がファイルをつないだり消したりしている間は読まず、後でやり直す (#476)。
// つないだ後、つないだファイルに置き換え終えるまでも読まず、後でやり直す (#2319)。
func (w *AnalyzeWorker) Work(ctx context.Context, job *river.Job[AnalyzeArgs]) error {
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

	// つないだ後、つないだファイルに置き換えるまでは、DB の記録はつないだ 1 本でも、ディスクの最初のセグメントはまだつなぐ前のままなので、読まない。
	// 読むと、つなぐ前の最初のセグメントだけで、インデックスと集計を上書きする (#2319)。
	if pending, err := w.finalizing(ctx, job.Args.RecordingID); err != nil {
		return err
	} else if pending {
		return river.JobSnooze(finalizingSnooze)
	}

	return w.work(ctx, job)
}

func (w *AnalyzeWorker) work(ctx context.Context, job *river.Job[AnalyzeArgs]) error {
	q := sqlc.New(w.db)
	recording, err := q.GetRecording(ctx, job.Args.RecordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return river.JobCancel(errRecordingNotFound)
	}
	if err != nil {
		return fmt.Errorf("failed to get the recording: %w", err)
	}
	// 録画中の録画は、録画がインデックスと集計を作っている。
	if recording.State == stateRecording {
		return river.JobCancel(errStillRecording)
	}
	files, err := q.ListRecordingFiles(ctx, job.Args.RecordingID)
	if err != nil {
		return fmt.Errorf("failed to list the recording files: %w", err)
	}

	segments, err := w.segments(files)
	if err != nil {
		return err
	}
	results := make([]*analyzed, len(segments))
	total := new(ts.PIDStats)
	// judgedDrops は、判定対象のドロップ。映像と音声の PID のドロップだけを数える (設計書 5.3)。
	var judgedDrops int64
	events := make([][]*ts.EventAudio, len(segments))
	// 引き継ぎで重なった区間は、後のセグメントでも録っているので、前のセグメントの集計からは除く (#525)。
	// 重なりの始まりは、後のセグメントの最初の I フレームの PTS で決めるので、後ろのセグメントから読む。
	var nextFirstPTS *int64
	for i := len(segments) - 1; i >= 0; i-- {
		segment := segments[i]
		var cutoff *int64
		if i+1 < len(segments) && overlaps(segment, segments[i+1]) {
			cutoff = nextFirstPTS
		}
		result, stats, err := w.analyze(ctx, segment, cutoff)
		if err != nil {
			return err
		}
		results[i], events[i], nextFirstPTS = result, stats.Events, stats.FirstPTS
		counted := stats.PIDs
		if stats.PIDsBeforeCutoff != nil {
			counted = stats.PIDsBeforeCutoff
		}
		// PID ごとの内訳も、重なった区間を除いた集計で記録し直す (#473)。
		if result.pidStats, err = json.Marshal(ts.PIDQualities(stats, counted)); err != nil {
			return fmt.Errorf("failed to encode the PID stats: %w", err)
		}
		judgedDrops += ts.JudgedDrops(stats, counted)
		for _, pid := range counted {
			total.Drops += pid.Drops
			total.Errors += pid.Errors
			total.Scrambled += pid.Scrambled
		}
	}

	// EPG から音声の構成を写せなかった録画 (インポートした録画や時刻予約) は、TS の EIT[p/f] から読んだもので埋める (設計書 6.1)。
	audios, ok, err := ts.RecordingAudios(ts.MergeEvents(events...), recording.ServiceID, recording.EventID)
	if err != nil {
		return fmt.Errorf("failed to encode the audio components: %w", err)
	}
	if !ok {
		audios = nil
	}

	regenerate, err := w.needsImages(ctx, files, results)
	if err != nil {
		return err
	}

	// EPGStation からインポートした録画は、ファイルの中の時刻から、途切れた区間を求める (#2680)。
	// Kotatsu が録った録画は、録画を終えるときにセグメントの範囲から区間を記録しているので、書き換えない。
	var gaps []gap
	imported, err := q.IsEPGStationRecording(ctx, job.Args.RecordingID)
	if err != nil {
		return fmt.Errorf("failed to check the import source: %w", err)
	}
	if imported {
		if found, ok := importedGaps(&recording, results); ok {
			gaps = found
		}
	}

	return w.record(ctx, job.Args.RecordingID, job.Priority, results, total, judgedDrops, audios, gaps, streamStructure(results), regenerate)
}

// streamStructure は、録画した TS のストリームの構成の JSON を返す (#2790)。最後のセグメントを読み終えたときの構成にする。
// 構成は番組の途中でも変わるが、録画ごとに 1 つだけ記録する。最後のセグメントで何も読めなければ、その前のセグメントの構成を使う。
// どのセグメントでも読めなければ nil を返す。
func streamStructure(results []*analyzed) []byte {
	for _, result := range slices.Backward(results) {
		if result.structure != nil {
			return result.structure
		}
	}

	return nil
}

// needsImages は、解析の後に、代表画像とプレビュー画像を作り直すかどうかを返す (#2012)。
// 代表画像か、作る設定のときのプレビュー画像がデータディレクトリにないか、どれかのセグメントのインデックスより古ければ作る。
// 画像はインデックスの I フレームの位置から作るので、インデックスが変わったら作り直す。インデックスは、内容が変わったときだけ置き換える (analyze) ので、
// インデックスが画像より新しいことが、画像を作った後にインデックスが変わったしるしになる。インポートした録画の最初の解析と、
// セグメントをつないだ後の解析 (つなぐときにインデックスを消す) では、インデックスを新しく書くので、作り直す。
// しるしをファイルの日時に置くので、画像を作るジョブを入れる前に解析が失敗しても、やり直したときに作り直す。
func (w *AnalyzeWorker) needsImages(ctx context.Context, files []sqlc.RecordingFile, results []*analyzed) (bool, error) {
	owner, ok := thumbnail.ImageSegment(files)
	if !ok {
		return true, nil
	}
	names := []string{thumbnail.ThumbnailFileName}
	preview, err := w.preview(ctx)
	if err != nil {
		return false, fmt.Errorf("failed to read whether to generate the preview: %w", err)
	}
	if preview {
		names = append(names, thumbnail.PreviewFileName, thumbnail.ManifestFileName)
	}
	var newestIndex time.Time
	for _, result := range results {
		info, found, err := w.stat(kago.IndexLocation(result.segment.ID))
		if err != nil {
			return false, err
		}
		if !found {
			return true, nil
		}
		if info.ModTime().After(newestIndex) {
			newestIndex = info.ModTime()
		}
	}
	for _, name := range names {
		info, found, err := w.stat(kago.DataLocation(owner, name))
		if err != nil {
			return false, err
		}
		if !found || info.ModTime().Before(newestIndex) {
			return true, nil
		}
	}

	return false, nil
}

// stat は、データディレクトリのファイル location の情報を返す。なければ false を返す。
func (w *AnalyzeWorker) stat(location *kago.Location) (os.FileInfo, bool, error) {
	abs, err := w.store.Path(location.PoolID, location.Path)
	if err != nil {
		return nil, false, err
	}
	info, err := os.Stat(abs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("failed to inspect the data directory: %w", err)
	}

	return info, true, nil
}

// segments は、録画ファイルから TS のセグメントを選ぶ。
// 一部のセグメントだけで集計を置き換えると、残りのセグメントのドロップが集計から消えるので、
// このインスタンスにマウントされていないプールのセグメントがあれば、取りやめる。
func (w *AnalyzeWorker) segments(files []sqlc.RecordingFile) ([]*sqlc.RecordingFile, error) {
	segments := []*sqlc.RecordingFile{}
	unmounted := 0
	for i := range files {
		file := &files[i]
		if file.Kind != kindSegment {
			continue
		}
		if _, err := w.store.Path(file.PoolID, file.Path); errors.Is(err, kago.ErrPoolNotMounted) {
			unmounted++

			continue
		}
		segments = append(segments, file)
	}
	if len(segments) == 0 {
		return nil, river.JobCancel(errNoSegment)
	}
	if unmounted > 0 {
		return nil, river.JobCancel(fmt.Errorf("%w: %d of %d segments", errPartiallyMounted, unmounted, unmounted+len(segments)))
	}

	return segments, nil
}

// overlaps は、後のセグメント next が、segment を書き始めた後、書き終える前に始まったかどうか。引き継ぎで重ねて録ったときに起きる。
// EPGStation からインポートした録画は、どのセグメントも番組の始まりを始まりとするので、重なりとはしない。
func overlaps(segment, next *sqlc.RecordingFile) bool {
	return segment.EndedAt != nil && next.StartedAt.After(segment.StartedAt) && next.StartedAt.Before(*segment.EndedAt)
}

// analyze は、セグメントを読み通して、データディレクトリにインデックスを書き、統計を返す。
// cutoff を渡せば、PTS がそこに届いたときの統計も返す。インデックスは作り直すたびに切り詰めて書くので、何度実行しても同じインデックスになる。
// 内容が前のインデックスと同じなら、前のインデックスを置き換えない (#2012)。
func (w *AnalyzeWorker) analyze(ctx context.Context, segment *sqlc.RecordingFile, cutoff *int64) (*analyzed, *ts.Stats, error) {
	segmentPath, err := w.store.Path(segment.PoolID, segment.Path)
	if err != nil {
		return nil, nil, err
	}
	input, err := sharedfile.Open(segmentPath)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to open the segment: %w", err)
	}
	defer func() {
		_ = input.Close()
	}()
	if _, err := w.store.CreateSegmentDir(segment.ID); err != nil {
		return nil, nil, err
	}
	index := kago.IndexLocation(segment.ID)
	indexPath, err := w.store.Path(index.PoolID, index.Path)
	if err != nil {
		return nil, nil, err
	}
	// インデックスは一時ファイルに書き、読み終えてから置き換える。途中で止まっても、読む側に書きかけのインデックスを見せない。
	tmpPath := indexPath + indexTempSuffix
	output, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create the index file: %w", err)
	}
	defer func() {
		_ = output.Close()
		_ = os.Remove(tmpPath)
	}()
	writer, err := ts.NewIndexWriter(output)
	if err != nil {
		return nil, nil, err
	}
	var firstTOT, lastTOT *time.Time
	structure := ts.NewStructureCollector()
	analyzer := ts.NewAnalyzer(&ts.AnalyzerOptions{
		Index: writer, CutoffPTS: cutoff, OnLogo: nil, OnNIT: structure.OnNIT, OnSDT: structure.OnSDT, OnBIT: structure.OnBIT, OnPresentFollowing: nil,
		OnTOT: func(at time.Time) {
			// TOT は日本標準時で届く。区間は、録画が記録する区間と同じく UTC で書く。
			at = at.UTC()
			if firstTOT == nil {
				firstTOT = &at
			}
			lastTOT = &at
		},
	})
	// 数 GB のセグメントを読む間でも、nekonote を止めたら読むのをやめる。
	reader := readerFunc(func(p []byte) (int, error) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}

		return input.Read(p)
	})
	if _, err := io.Copy(analyzer, reader); err != nil {
		return nil, nil, fmt.Errorf("failed to read the segment %s/%s: %w", segment.PoolID, segment.Path, err)
	}
	stats := analyzer.Stats()
	// アナライザーは、インデックスを書けなくても解析を続けるので、ここで確認する。
	if stats.IndexError != nil {
		return nil, nil, fmt.Errorf("failed to write the index: %w", stats.IndexError)
	}
	if err := output.Close(); err != nil {
		return nil, nil, fmt.Errorf("failed to close the index file: %w", err)
	}
	// 内容が変わらなければ、今のインデックスを残す。インデックスの日時で、画像を作った後にインデックスが変わったかを見分ける (needsImages)。
	changed, err := indexChanged(indexPath, tmpPath)
	if err != nil {
		return nil, nil, err
	}
	if changed {
		if err := sharedfile.Rename(tmpPath, indexPath); err != nil {
			return nil, nil, fmt.Errorf("failed to replace the index file: %w", err)
		}
	}

	var encoded []byte
	if built := structure.Build(stats); built != nil {
		if encoded, err = json.Marshal(built); err != nil {
			return nil, nil, fmt.Errorf("failed to encode the stream structure: %w", err)
		}
	}

	return &analyzed{segment: segment, pidStats: nil, video: stats.Video, firstTOT: firstTOT, lastTOT: lastTOT, structure: encoded}, stats, nil
}

// indexChanged は、新しく書いたインデックス tmpPath が、今のインデックス indexPath と違うかを返す。今のインデックスがなければ true を返す。
// インデックスは、I フレームの位置と PTS を並べたもので、同じ TS からは同じインデックスになるので、内容を比較する。
func indexChanged(indexPath, tmpPath string) (bool, error) {
	current, err := os.ReadFile(indexPath)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to read the current index: %w", err)
	}
	next, err := os.ReadFile(tmpPath)
	if err != nil {
		return false, fmt.Errorf("failed to read the new index: %w", err)
	}

	return !bytes.Equal(current, next), nil
}

// record は、集計を記録し、regenerate なら、同じトランザクションで、代表画像とプレビュー画像を作るジョブを投入する。
// audios は、TS から読んだ音声の構成の JSON。読めなければ nil。gaps は、インポートした録画の、途切れた区間。求めなければ nil。
// structure は、ストリームの構成の JSON。読めなければ nil で、前に記録した構成を残す。
func (w *AnalyzeWorker) record(
	ctx context.Context, recordingID uuid.UUID, priority int, results []*analyzed, total *ts.PIDStats, judgedDrops int64, audios []byte, gaps []gap,
	structure []byte, regenerate bool,
) error {
	now := w.clock.Now()
	err := pgx.BeginFunc(ctx, w.db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		state, err := rejudgeState(ctx, q, recordingID, gaps, judgedDrops, now)
		if err != nil {
			return err
		}
		for _, result := range results {
			if err := q.SetRecordingFilePIDStats(ctx, sqlc.SetRecordingFilePIDStatsParams{PIDStats: result.pidStats, ID: result.segment.ID}); err != nil {
				return fmt.Errorf("failed to record the PID stats: %w", err)
			}
			if err := videoformat.Save(ctx, q, recordingID, result.segment.ID, result.segment.StartedAt, result.video); err != nil {
				return err
			}
		}
		err = q.SetRecordingStats(ctx, sqlc.SetRecordingStatsParams{
			Drops: total.Drops, JudgedDrops: judgedDrops, Errors: total.Errors, Scrambled: total.Scrambled, State: state, Now: now, ID: recordingID,
		})
		if err != nil {
			return fmt.Errorf("failed to record the stats: %w", err)
		}
		// 解析し直した内訳で、スクランブルされたまま録れたかも決め直す (#1517)。録画を終えたときに通知したので、通知は送らず、
		// 管理者に通知するための、続いた録画の数も進めない。警告が変わったら、録画履歴も合わせて直す (設計書 4.4)。
		if err := rejudgeScramble(ctx, q, recordingID, now); err != nil {
			return err
		}
		// 録画の一覧にドロップの数を出すので、録画の変更として通知する (#868)。
		if _, err := notify.Publish(ctx, tx, w.clock, notify.RecordingsChannel); err != nil {
			return err
		}
		if err := recordStreamInfo(ctx, q, recordingID, now, audios, structure); err != nil {
			return err
		}
		if !regenerate {
			return nil
		}
		// 画像は、解析と同じ優先度で作る。インポートした録画の画像は、新しく録った録画の画像より後に回し、
		// 頼まれてやり直す録画と、セグメントをつないだ録画の画像は、インポートした分を待たせない。キューと一意性は、GenerateArgs に従う。
		params := []river.InsertManyParams{{
			Args:       thumbnail.GenerateArgs{RecordingID: recordingID, Live: false, ThumbnailOnly: false, At: nil},
			InsertOpts: &river.InsertOpts{Priority: priority},
		}}
		if _, err := w.inserter.InsertManyTx(ctx, tx, params); err != nil {
			return fmt.Errorf("failed to enqueue the thumbnail generation: %w", err)
		}

		return nil
	})
	if pgErr := (*pgconn.PgError)(nil); errors.Is(err, errRecordingNotFound) || errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation {
		return river.JobCancel(errRecordingNotFound)
	}

	return err
}

// rejudgeState は、録画の行をロックして、解析の結果で決め直した状態を返す (設計書 5.5)。gaps は、インポートした録画の、途切れた区間で、
// 求めていれば記録する。録画がなければ errRecordingNotFound を返す。
func rejudgeState(
	ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID, gaps []gap, judgedDrops int64, now time.Time,
) (domain.RecordingState, error) {
	current, err := q.LockRecordingState(ctx, recordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errRecordingNotFound
	}
	if err != nil {
		return "", fmt.Errorf("failed to lock the recording: %w", err)
	}
	if gaps == nil {
		return domain.RejudgeRecordingState(current, nil, judgedDrops), nil
	}
	encoded, err := json.Marshal(gaps)
	if err != nil {
		return "", fmt.Errorf("failed to encode the gaps: %w", err)
	}
	if err := q.SetRecordingGaps(ctx, sqlc.SetRecordingGapsParams{Gaps: encoded, Now: now, ID: recordingID}); err != nil {
		return "", fmt.Errorf("failed to record the gaps: %w", err)
	}

	return domain.RejudgeRecordingState(current, new(len(gaps) > 0), judgedDrops), nil
}

// recordStreamInfo は、TS から読んだ音声の構成 audios と、ストリームの構成 structure を記録する。nil のものは書かない。
func recordStreamInfo(ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID, now time.Time, audios, structure []byte) error {
	if structure != nil {
		if err := q.SetRecordingStreamStructure(ctx, sqlc.SetRecordingStreamStructureParams{StreamStructure: structure, Now: now, ID: recordingID}); err != nil {
			return fmt.Errorf("failed to record the stream structure: %w", err)
		}
	}
	if audios != nil {
		if err := q.SetRecordingAudiosIfUnknown(ctx, sqlc.SetRecordingAudiosIfUnknownParams{Audios: audios, Now: now, ID: recordingID}); err != nil {
			return fmt.Errorf("failed to record the audio components: %w", err)
		}
	}

	return nil
}

// rejudgeScramble は、録画 recordingID がスクランブルされたまま録れたかを決め直し、警告が変わったら録画履歴を直す (#1517)。
func rejudgeScramble(ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID, now time.Time) error {
	before, err := q.GetRecording(ctx, recordingID)
	if err != nil {
		return fmt.Errorf("failed to get the recording: %w", err)
	}
	if _, err := scramble.Judge(ctx, q, recordingID, now); err != nil {
		return err
	}
	after, err := q.GetRecording(ctx, recordingID)
	if err != nil {
		return fmt.Errorf("failed to get the recording: %w", err)
	}

	return history.Resync(ctx, q, &after, before.ScrambleWarning, now)
}

// readerFunc は、関数を io.Reader にする。
type readerFunc func(p []byte) (int, error)

var _ io.Reader = readerFunc(nil)

func (f readerFunc) Read(p []byte) (int, error) {
	return f(p)
}
