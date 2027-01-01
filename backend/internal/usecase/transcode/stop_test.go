package transcode_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
	"github.com/SlashNephy/kotatsu/internal/usecase/transcode"
)

// stallingEncoder は、本物の FFmpeg に、ctx が終わるまで届かない入力を読ませる Encoder。FFmpeg が動き始めたら started を閉じる。
type stallingEncoder struct {
	*transcode.FFmpegEncoder

	started chan struct{}
}

var _ transcode.Encoder = new(stallingEncoder)

func (e *stallingEncoder) Encode(ctx context.Context, _ io.Reader, preset *kyusu.Preset, output kyusu.FrameOutput, out string, progress io.Writer) error {
	return e.FFmpegEncoder.Encode(ctx, &stallingReader{stopped: ctx.Done(), started: e.started, once: sync.Once{}}, preset, output, out, progress)
}

// stallingReader は、最初に読まれたら started を閉じ、stopped が閉じるまで何も返さない。
type stallingReader struct {
	stopped <-chan struct{}
	started chan struct{}
	once    sync.Once
}

func (r *stallingReader) Read([]byte) (int, error) {
	r.once.Do(func() { close(r.started) })
	<-r.stopped

	return 0, io.EOF
}

// limitedWorker は、ジョブの時間の上限を timeout に替えた Worker。
type limitedWorker struct {
	*transcode.Worker

	timeout time.Duration
}

var _ river.Worker[transcode.Args] = new(limitedWorker)

func (w *limitedWorker) Timeout(*river.Job[transcode.Args]) time.Duration {
	return w.timeout
}

// TestWorkerStopKeepsAttempts は、変換している間に nekonote が止まったら、試した回数に数えず、次に起動したときに
// やり直せるようにすることを確認する (設計書 11.4)。FFmpeg が失敗したときと、時間の上限を過ぎたときは、試した回数に数える。
// 試せる回数を 1 回にして、数えたジョブを破棄させる。FFmpeg がなければ飛ばす。
func TestWorkerStopKeepsAttempts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// stall なら、止められるまで届かない入力を FFmpeg に読ませる。そうでなければ、映像のない録画を読ませて失敗させる。
		stall   bool
		timeout time.Duration
		// stop なら、FFmpeg が動き始めてから、実行中のジョブを取りやめて River を止める。
		stop        bool
		wantState   rivertype.JobState
		wantAttempt int
		wantErrors  int
	}{
		{name: "stopped", stall: true, timeout: time.Hour, stop: true, wantState: rivertype.JobStateAvailable, wantAttempt: 0, wantErrors: 0},
		{name: "FFmpeg fails", stall: false, timeout: time.Hour, stop: false, wantState: rivertype.JobStateDiscarded, wantAttempt: 1, wantErrors: 1},
		{name: "timed out", stall: true, timeout: time.Second, stop: false, wantState: rivertype.JobStateDiscarded, wantAttempt: 1, wantErrors: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ffmpeg, err := transcode.NewFFmpegEncoder(&config.Kyusu{Encoder: "", VAAPIDevice: "", WorkDir: ""}, nil, nil)
			if errors.Is(err, transcode.ErrFFmpegNotFound) {
				t.Skip("FFmpeg is not installed")
			}
			require.NoError(t, err)
			started := make(chan struct{})
			var encoder transcode.Encoder = ffmpeg
			if tt.stall {
				encoder = &stallingEncoder{FFmpegEncoder: ffmpeg, started: started}
			}

			f := newFixture(t)
			recordingID := f.recording(t, tsPackets(10))
			logger := slog.New(slog.DiscardHandler)
			workers := river.NewWorkers()
			river.AddWorker(workers, &limitedWorker{
				Worker:  transcode.NewWorker(f.pool, f.store, f.clock, f.inserter, logger, func() (transcode.Encoder, error) { return encoder, nil }),
				timeout: tt.timeout,
			})
			client, err := jobs.NewClient(f.pool, logger, &jobs.Options{PollOnly: false, Workers: workers, PeriodicJobs: nil, Middleware: nil})
			require.NoError(t, err)
			require.NoError(t, pgx.BeginFunc(t.Context(), f.pool, func(tx pgx.Tx) error {
				_, err := client.InsertTx(t.Context(), tx, transcode.Args{
					RecordingID: recordingID, Preset: preset720p, FrameRate: domain.TranscodeFrameRate30,
				}, &river.InsertOpts{MaxAttempts: 1})

				return err
			}))
			stateOf := func() (rivertype.JobState, int, int) {
				var state rivertype.JobState
				var attempt, failures int
				require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT state, attempt, coalesce(array_length(errors, 1), 0) FROM river_job WHERE kind = $1",
					transcode.Args{}.Kind()).Scan(&state, &attempt, &failures))

				return state, attempt, failures
			}

			require.NoError(t, client.Start(context.WithoutCancel(t.Context())))
			if tt.stop {
				select {
				case <-started:
				case <-time.After(30 * time.Second):
					assert.Fail(t, "FFmpeg did not start")
				}
			} else {
				assert.Eventually(t, func() bool {
					state, _, _ := stateOf()

					return state == rivertype.JobStateDiscarded
				}, 30*time.Second, 50*time.Millisecond)
			}
			stopCtx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			require.NoError(t, client.StopAndCancel(stopCtx))

			state, attempt, failures := stateOf()
			assert.Equal(t, tt.wantState, state)
			assert.Equal(t, tt.wantAttempt, attempt)
			assert.Equal(t, tt.wantErrors, failures)
			assert.Empty(t, leftovers(t, f.dir), "the partial file is removed")
			assert.NoFileExists(t, filepath.Join(f.dir, outputName))
		})
	}
}
