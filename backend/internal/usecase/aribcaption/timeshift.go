package aribcaption

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"time"
	"uuid"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

const (
	// TimeshiftInterval は、書き終えたタイムシフトのチャンクから、字幕の文を取り出す間隔 (付録 A)。
	TimeshiftInterval = time.Minute
	// timeshiftTimeout は、タイムシフトの字幕の文を取り出すジョブの時間の上限 (付録 A)。終わらなかったチャンクは、次の回に取り出す。
	timeshiftTimeout = 10 * time.Minute
	// timeshiftLeadSize は、チャンクを読む前に、直前のチャンクの終わりから読む大きさ (付録 A)。
	// PAT、PMT、字幕管理がそろう長さで、地上波と BS の数秒分にあたる。TS のパケットの倍数にする。
	timeshiftLeadSize = 64 * 1024 * ts.PacketSize
)

// TimeshiftArgs は、タイムシフトのチャンクから ARIB 字幕の文を取り出すジョブの引数。
type TimeshiftArgs struct{}

var _ river.JobArgsWithInsertOpts = new(TimeshiftArgs)

func (TimeshiftArgs) Kind() string { return "timeshift_arib_captions" }

// InsertOpts は、前の回が動いている間は、重ねて動かさないようにする。
// 録画を読み通すジョブのキュー (jobs.QueueMedia) では、長いジョブを待つ間に、保持時間の短いチャンクが消えるので、既定のキューで動かす。
func (TimeshiftArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		// 失敗したチャンクは次の回に取り出すので、ジョブは再試行しない。
		MaxAttempts: 1,
		UniqueOpts: river.UniqueOpts{ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable,
			rivertype.JobStateRunning, rivertype.JobStateScheduled,
		}},
	}
}

// TimeshiftWorker は、書き終えたタイムシフトのチャンクを読み、ARIB 字幕の文を DB に書く (設計書 5.7、#3277)。
// 読み方は録画と同じで、録っている mikan には処理を足さない。
type TimeshiftWorker struct {
	river.WorkerDefaults[TimeshiftArgs]

	worker *Worker
}

var _ river.Worker[TimeshiftArgs] = new(TimeshiftWorker)

// NewTimeshiftWorker は TimeshiftWorker を返す。録画の字幕を取り出す worker と、DB、保存先、外字の置き換えを共有する。
func NewTimeshiftWorker(worker *Worker) *TimeshiftWorker {
	return &TimeshiftWorker{WorkerDefaults: river.WorkerDefaults[TimeshiftArgs]{}, worker: worker}
}

func (w *TimeshiftWorker) Timeout(*river.Job[TimeshiftArgs]) time.Duration {
	return timeshiftTimeout
}

func (w *TimeshiftWorker) Work(ctx context.Context, _ *river.Job[TimeshiftArgs]) error {
	_, err := w.RunOnce(ctx)

	return err
}

// RunOnce は、字幕の文を取り出していないチャンクのすべてから取り出し、取り出したチャンクの数を返す。
// タイムシフトのディレクトリを設定していなければ、何もしない。1 つのチャンクを読めなくても、ほかのチャンクは取り出す。
func (w *TimeshiftWorker) RunOnce(ctx context.Context) (int, error) {
	if !w.worker.store.HasTimeshiftDir() {
		return 0, nil
	}
	chunks, err := sqlc.New(w.worker.db).ListTimeshiftChunksWithoutCaptions(ctx)
	if err != nil {
		return 0, fmt.Errorf("failed to list the timeshift chunks without captions: %w", err)
	}
	if len(chunks) == 0 {
		return 0, nil
	}
	replacements, err := w.worker.replacements(ctx)
	if err != nil {
		return 0, err
	}
	extracted := 0
	errs := []error{}
	for i := range chunks {
		if err := ctx.Err(); err != nil {
			return extracted, errors.Join(append(errs, err)...)
		}
		written, err := w.extract(ctx, &chunks[i], replacements)
		if err != nil {
			errs = append(errs, fmt.Errorf("chunk %s: %w", chunks[i].ID, err))

			continue
		}
		if written {
			extracted++
		}
	}

	return extracted, errors.Join(errs...)
}

// extract は、チャンク chunk の字幕の文を取り出して書き、書いたら true を返す。読んでいる間に破棄されていれば、書かずに false を返す。
// ファイルがなければ、読み直しても見つからないので、字幕がないものとして書く。
func (w *TimeshiftWorker) extract(ctx context.Context, chunk *sqlc.ListTimeshiftChunksWithoutCaptionsRow, replacements map[string]string) (bool, error) {
	path, err := w.worker.store.Path(kago.TimeshiftPoolID, chunk.Path)
	if err != nil {
		return false, err
	}
	lead, err := w.lead(chunk)
	if err != nil {
		return false, err
	}
	// 置き換えられなかった外字は集めない。外字の記録は見つけた録画を持つもので、チャンクはすぐに消えるためである。
	cues, _, err := w.worker.scan(ctx, segment{path: path, key: "", startedAt: time.Time{}}, lead, serviceID(chunk.Sid), replacements, 0)
	if errors.Is(err, fs.ErrNotExist) {
		w.worker.logger.WarnContext(ctx, "the timeshift chunk file is missing; no captions are extracted", slog.String("chunk_id", chunk.ID.String()))
		cues = []Cue{}
	} else if err != nil {
		return false, err
	}
	data, err := encodeCues(cues)
	if err != nil {
		return false, err
	}
	written, err := sqlc.New(w.worker.db).InsertTimeshiftARIBCaptions(ctx, sqlc.InsertTimeshiftARIBCaptionsParams{Now: w.worker.clock.Now(), Cues: data, ChunkID: chunk.ID})
	if err != nil {
		return false, fmt.Errorf("failed to record the ARIB captions: %w", err)
	}

	return written > 0, nil
}

// lead は、チャンク chunk の直前に続いていたチャンクの、終わりの部分を返す。続いていたチャンクがないか、もう破棄されていれば、空を返す。
// チャンクは一定の長さで区切っただけなので、境目の直後の字幕文は、字幕管理が次に届くのを待たずに始まる。
func (w *TimeshiftWorker) lead(chunk *sqlc.ListTimeshiftChunksWithoutCaptionsRow) ([]byte, error) {
	if chunk.PreviousPath == "" {
		return []byte{}, nil
	}
	path, err := w.worker.store.Path(kago.TimeshiftPoolID, chunk.PreviousPath)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return []byte{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to open the previous chunk: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("failed to stat the previous chunk: %w", err)
	}
	from := max(info.Size()-timeshiftLeadSize, 0)
	data, err := io.ReadAll(io.NewSectionReader(file, from, info.Size()-from))
	if err != nil {
		return nil, fmt.Errorf("failed to read the previous chunk: %w", err)
	}

	return data, nil
}

// TimeshiftPeriodicJob は、書き終えたチャンクから字幕の文を取り出す定期ジョブを返す。
func TimeshiftPeriodicJob() *river.PeriodicJob {
	return river.NewPeriodicJob(
		river.PeriodicInterval(TimeshiftInterval),
		func() (river.JobArgs, *river.InsertOpts) {
			return TimeshiftArgs{}, nil
		},
		&river.PeriodicJobOpts{ID: "timeshift_arib_captions", RunOnStart: true},
	)
}

// TimeshiftChunkCues は、タイムシフトのチャンク 1 つの字幕。Cues の時刻は、チャンクの始まり (StartedAt) からの時間。
type TimeshiftChunkCues struct {
	ChunkID   uuid.UUID
	ServiceID int64
	StartedAt time.Time
	Cues      []Cue
}

// TimeshiftCues は、タイムシフトで録っているサービスの、チャンクごとの字幕を、サービスごとに始まりの順に返す。serviceID が nil なら、すべてのサービスのものを返す。
func TimeshiftCues(ctx context.Context, db sqlc.DBTX, serviceID *int64) ([]*TimeshiftChunkCues, error) {
	rows, err := sqlc.New(db).ListTimeshiftARIBCaptions(ctx, serviceID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the ARIB captions of the timeshift chunks: %w", err)
	}
	chunks := make([]*TimeshiftChunkCues, 0, len(rows))
	for i := range rows {
		cues, err := decodeCues(rows[i].Cues)
		if err != nil {
			return nil, fmt.Errorf("failed to decode the ARIB captions of chunk %s: %w", rows[i].ID, err)
		}
		chunks = append(chunks, &TimeshiftChunkCues{ChunkID: rows[i].ID, ServiceID: rows[i].ServiceID, StartedAt: rows[i].StartedAt, Cues: cues})
	}

	return chunks, nil
}

// encodeCues は、字幕を DB の cues (JSONB) に残す形にする。
func encodeCues(cues []Cue) ([]byte, error) {
	stored := make([]storedCue, 0, len(cues))
	for _, c := range cues {
		stored = append(stored, storedCue{StartMs: c.Start.Milliseconds(), EndMs: c.End.Milliseconds(), Text: c.Text})
	}
	data, err := json.Marshal(stored)
	if err != nil {
		return nil, fmt.Errorf("failed to encode the captions: %w", err)
	}

	return data, nil
}

// decodeCues は、DB の cues (JSONB) を字幕にする。
func decodeCues(data []byte) ([]Cue, error) {
	var stored []storedCue
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, err
	}
	cues := make([]Cue, 0, len(stored))
	for _, c := range stored {
		cues = append(cues, Cue{Start: time.Duration(c.StartMs) * time.Millisecond, End: time.Duration(c.EndMs) * time.Millisecond, Text: c.Text})
	}

	return cues, nil
}
