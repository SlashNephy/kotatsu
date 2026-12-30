package filelib

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/lib/ffprogress"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/autocaption"
	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect"
)

// testJobRow は、River が Worker に渡すジョブの行の代わり。
func testJobRow() *rivertype.JobRow { return &rivertype.JobRow{ID: 42, Attempt: 2} }

// fakeProgress は、書いた進み具合の割合を保存する。
type fakeProgress struct {
	ratios []float64
}

func (p *fakeProgress) saver(context.Context, *rivertype.JobRow) ffprogress.SaveFunc {
	return func(_ context.Context, s *ffprogress.Snapshot) error {
		p.ratios = append(p.ratios, s.Ratio)

		return nil
	}
}

func (p *fakeProgress) last() float64 {
	if len(p.ratios) == 0 {
		return -1
	}

	return p.ratios[len(p.ratios)-1]
}

// progressCMDetector は、ファイルの read の割合まで読んだところで進み具合を報告する。
type progressCMDetector struct {
	fakeCMDetector

	size int64
	read float64
	end  bool
}

func (d *progressCMDetector) Detect(_ context.Context, input *cmdetect.Input) ([]cmdetect.Section, error) {
	file, err := input.Open()
	if err != nil {
		return nil, err
	}
	defer file.Close()
	n, err := io.Copy(io.Discard, io.LimitReader(file, int64(d.read*float64(d.size))))
	if err != nil {
		return nil, err
	}
	input.Progress(&ffprogress.Block{Frame: -1, TotalSize: -1, DropFrames: -1, Bitrate: "", Speed: "", End: d.end}, n)

	return d.sections, d.err
}

// TestCMWorkerProgress は、CM の区間を見分ける進み具合を、読んだバイト数をファイルの大きさで割って書き、
// 失敗しても最後の進み具合を残し、FFmpeg が終わったときだけ 1 にすることを確認する (#3384)。
func TestCMWorkerProgress(t *testing.T) {
	t.Parallel()

	failed := errors.New("ffmpeg failed")
	tests := []struct {
		name string
		read float64
		end  bool
		err  error
		want float64
	}{
		{name: "halfway", read: 0.5, end: false, err: failed, want: 0.5},
		{name: "read to the end but FFmpeg has not finished", read: 1, end: false, err: failed, want: 0.99},
		{name: "finished", read: 1, end: true, err: nil, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newImagesFixture(t)
			file := f.open(t)
			detector := &progressCMDetector{
				fakeCMDetector: fakeCMDetector{sections: []cmdetect.Section{}, err: tt.err, input: nil, read: 0},
				size:           file.Entry.Size, read: tt.read, end: tt.end,
			}
			progress := new(fakeProgress)
			worker := newCMWorker(f.worker.libraries, f.reader.Indexer(), clocktest.NewFake(time.Now()), slog.New(slog.DiscardHandler), progress.saver,
				func(context.Context) (cmdetect.Detector, error) { return detector, nil }, nil)
			args := CMArgs{Library: internalLibrary, Path: internalShowTS, FileID: file.ID()}
			require.ErrorIs(t, worker.Work(t.Context(), &river.Job[CMArgs]{JobRow: testJobRow(), Args: args}), tt.err)
			assert.InDelta(t, tt.want, progress.last(), 0.01)
		})
	}
}

// TestCaptionsWorkerProgress は、字幕を生成する進み具合を、whisper-cli が出す割合で書き、失敗しても最後の進み具合を残し、
// 書き起こし終えたときだけ 1 にすることを確認する (#3384)。
func TestCaptionsWorkerProgress(t *testing.T) {
	t.Parallel()

	failed := errors.New("whisper-cli failed")
	tests := []struct {
		name   string
		ratios []float64
		err    error
		want   float64
	}{
		{name: "halfway", ratios: []float64{0.1, 0.5}, err: failed, want: 0.5},
		{name: "no ratio yet", ratios: []float64{}, err: failed, want: -1},
		{name: "finished", ratios: []float64{0.5}, err: nil, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newImagesFixture(t)
			audio := &fakeAudio{offset: 0, err: nil, read: 0, serviceID: 0}
			progress := new(fakeProgress)
			worker := newCaptionsWorker(f.worker.libraries, f.reader.Indexer(), clocktest.NewFake(time.Now()), slog.New(slog.DiscardHandler), progress.saver,
				func(context.Context) (autocaption.Transcriber, error) {
					return &fakeTranscriber{cues: []autocaption.Cue{}, ratios: tt.ratios, err: tt.err}, nil
				},
				func() (autocaption.ReaderExtractor, error) { return audio.extract, nil }, t.TempDir())
			args := CaptionsArgs{Library: internalLibrary, Path: internalShowTS, FileID: f.open(t).ID()}
			require.ErrorIs(t, worker.Work(t.Context(), &river.Job[CaptionsArgs]{JobRow: testJobRow(), Args: args}), tt.err)
			assert.InDelta(t, tt.want, progress.last(), 1e-9)
		})
	}
}

// TestProgressSaver は、進み具合を、ジョブの ID と今の試行の番号で、録画のジョブと同じテーブルに書くことを確認する (#3384)。
func TestProgressSaver(t *testing.T) {
	t.Parallel()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	save := newProgressSaver(pool, clocktest.NewFake(time.Now()), slog.New(slog.DiscardHandler))(t.Context(), testJobRow())
	require.NoError(t, save(t.Context(), &ffprogress.Snapshot{Ratio: 0.25}))
	var (
		attempt int
		ratio   float64
	)
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT attempt, ratio FROM job_progress WHERE job_id = 42").Scan(&attempt, &ratio))
	assert.Equal(t, 2, attempt)
	assert.InDelta(t, 0.25, ratio, 1e-9)
}
