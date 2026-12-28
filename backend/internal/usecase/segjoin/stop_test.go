package segjoin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
)

// stopper は、DB に送る文を数え、at 番目の文の前か後で cancel を呼ぶ。DB の操作のどの切れ目でもジョブを取りやめさせるのに使う。
type stopper struct {
	cancel context.CancelFunc
	at     int64
	after  bool
	count  atomic.Int64
}

var _ pgx.QueryTracer = new(stopper)

func (s *stopper) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	if s.count.Add(1) == s.at && !s.after {
		s.cancel()
	}

	return ctx
}

func (s *stopper) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {
	if s.count.Load() == s.at && s.after {
		s.cancel()
	}
}

// stoppingPool は、f.pool と同じ DB につなぎ、文を送るたびに stopper を呼ぶプールを返す。
func (f *fixture) stoppingPool(t *testing.T, stopper *stopper) *pgxpool.Pool {
	t.Helper()

	config := f.pool.Config()
	config.ConnConfig.Tracer = stopper
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	return pool
}

// TestStopAtEveryStep は、つなぐジョブ、置き換えのジョブ、名前を確定させるジョブを、DB の操作のどの切れ目で取りやめても、
// やり直せば最後まで進み、録画の内容を失わないことを確認する (#3284)。
// ファイルの操作は DB の操作の間にあるので、改名や削除の前後で取りやめた場合も含む。
func TestStopAtEveryStep(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.DiscardHandler)
	join := func(_ *testing.T, f *fixture, db *pgxpool.Pool, recordingID uuid.UUID) func(ctx context.Context) error {
		worker := segjoin.NewJoinWorker(db, f.store, f.inserter, logger, window)
		job := &river.Job[segjoin.JoinArgs]{JobRow: new(rivertype.JobRow), Args: segjoin.JoinArgs{RecordingID: recordingID}}

		return func(ctx context.Context) error { return worker.Work(ctx, job) }
	}
	finalize := func(t *testing.T, f *fixture, db *pgxpool.Pool, _ uuid.UUID) func(ctx context.Context) error {
		t.Helper()

		worker := segjoin.NewFinalizeWorker(db, f.store, f.inserter, logger, time.Now)
		job := &river.Job[segjoin.FinalizeArgs]{JobRow: new(rivertype.JobRow)}
		require.NoError(t, json.Unmarshal(f.jobs(t)[kindFinalize], &job.Args))

		return func(ctx context.Context) error { return worker.Work(ctx, job) }
	}
	settle := func(_ *testing.T, f *fixture, db *pgxpool.Pool, recordingID uuid.UUID) func(ctx context.Context) error {
		worker := segjoin.NewSettleWorker(db, f.store, logger)
		job := &river.Job[segjoin.SettleArgs]{JobRow: new(rivertype.JobRow), Args: segjoin.SettleArgs{RecordingID: recordingID}}

		return func(ctx context.Context) error { return worker.Work(ctx, job) }
	}
	// joined は、つないだ録画が確定した名前の 1 本だけになっていることを確認する。
	joined := func(t *testing.T, f *fixture, recordingID uuid.UUID, paths []string) {
		t.Helper()

		settled := kago.TrimPart(paths[0])
		assert.Equal(t, []string{fmt.Sprintf("segment %s %d", settled, len(f.original))}, f.files(t, recordingID))
		got, err := os.ReadFile(filepath.Join(f.dir, settled))
		require.NoError(t, err)
		assert.True(t, bytes.Equal(f.original, got), "the joined file differs from the original stream")
		assert.Equal(t, []string{filepath.Base(settled)}, f.recordedFiles(t))
		assert.Contains(t, f.jobs(t), kindAnalyze)
	}
	// kept は、分けたままの録画のセグメントが確定した名前で、内容も変わらずに残っていることを確認する。
	kept := func(t *testing.T, f *fixture, recordingID uuid.UUID, paths []string, segments []segment) {
		t.Helper()

		want := make([]string, 0, len(paths))
		for i, segment := range segments {
			settled := kago.TrimPart(paths[i])
			want = append(want, fmt.Sprintf("segment %s %d", settled, len(segment.data)))
			got, err := os.ReadFile(filepath.Join(f.dir, settled))
			require.NoError(t, err)
			assert.True(t, bytes.Equal(segment.data, got), "the segment must not change")
		}
		assert.Equal(t, want, f.files(t, recordingID))
		assert.Len(t, f.recordedFiles(t), len(paths))
	}
	// different は、重なりのパケットが違うので、つなげない 2 つのセグメント。
	different := func(o []byte) []segment {
		segments := overlapping(o)
		segments[1].data[10*ts.PacketSize+100] ^= 0xFF

		return segments
	}

	tests := []struct {
		name     string
		segments func(original []byte) []segment
		// prepare は、取りやめるジョブを動かす前の状態を作る。
		prepare func(t *testing.T, f *fixture, recordingID uuid.UUID, paths []string)
		// job は、取りやめるジョブを db で動かす関数を返す。
		job func(t *testing.T, f *fixture, db *pgxpool.Pool, recordingID uuid.UUID) func(ctx context.Context) error
		// check は、ジョブが終わった後の状態を確認する。
		check func(t *testing.T, f *fixture, recordingID uuid.UUID, paths []string)
	}{
		{
			name:     "つなぐ",
			segments: overlapping,
			prepare:  func(*testing.T, *fixture, uuid.UUID, []string) {},
			job:      join,
			check: func(t *testing.T, f *fixture, recordingID uuid.UUID, paths []string) {
				t.Helper()

				require.NoError(t, f.finalize(t, f.jobs(t)[kindFinalize]))
				joined(t, f, recordingID, paths)
			},
		},
		{
			name:     "つないだファイルに置き換える",
			segments: overlapping,
			prepare: func(t *testing.T, f *fixture, recordingID uuid.UUID, _ []string) {
				t.Helper()

				require.NoError(t, f.join(t, recordingID))
			},
			job:   finalize,
			check: joined,
		},
		{
			name:     "削除した録画の後片付けをする",
			segments: overlapping,
			prepare: func(t *testing.T, f *fixture, recordingID uuid.UUID, paths []string) {
				t.Helper()

				require.NoError(t, f.join(t, recordingID))
				f.deleteRecording(t, recordingID, paths[0])
			},
			job: finalize,
			check: func(t *testing.T, f *fixture, _ uuid.UUID, _ []string) {
				t.Helper()

				assert.Empty(t, f.recordedFiles(t))
			},
		},
		{
			name:     "重なりのパケットが違うので、分けたまま残す",
			segments: different,
			prepare:  func(*testing.T, *fixture, uuid.UUID, []string) {},
			job:      join,
			check: func(t *testing.T, f *fixture, recordingID uuid.UUID, paths []string) {
				t.Helper()

				kept(t, f, recordingID, paths, different(f.original))
				assert.Contains(t, f.jobs(t), kindThumbnail)
			},
		},
		{
			name:     "名前を確定させる",
			segments: overlapping,
			prepare:  func(*testing.T, *fixture, uuid.UUID, []string) {},
			job:      settle,
			check: func(t *testing.T, f *fixture, recordingID uuid.UUID, paths []string) {
				t.Helper()

				kept(t, f, recordingID, paths, overlapping(f.original))
			},
		},
	}
	for _, tt := range tests {
		for _, after := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/after=%t", tt.name, after), func(t *testing.T) {
				t.Parallel()

				// try は、at 番目の文で取りやめてからやり直し、送った文の数と、取りやめたかを返す。at が 0 なら取りやめない。
				try := func(t *testing.T, at int64) (int64, bool) {
					t.Helper()

					f := newFixture(t)
					// 何度もつなぐので、重なりを見分けられるだけの大きさに縮める。
					f.original = f.original[:3*256*ts.PacketSize]
					recordingID, paths := f.recording(t, tt.segments(f.original))
					tt.prepare(t, f, recordingID, paths)
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					stop := &stopper{cancel: cancel, at: at, after: after}
					err := tt.job(t, f, f.stoppingPool(t, stop), recordingID)(ctx)
					if err != nil {
						// ほかのエラーを返すと、River は失敗に数え、やり直すまでの間隔を延ばす。
						require.ErrorIs(t, err, context.Canceled)
						require.NoError(t, tt.job(t, f, f.pool, recordingID)(t.Context()))
					}
					tt.check(t, f, recordingID, paths)

					return stop.count.Load(), err != nil
				}

				// 先に、取りやめずに終わるまで流して文を数える。DB がなければ、ここで場面ごと飛ばす。
				// 文を数えずに、取りやめなくなるまで繰り返すと、サブテストだけが飛ばされ、ループが終わらない。
				total, _ := try(t, 0)
				stopped := 0
				for at := int64(1); at <= total; at++ {
					// 操作ごとにサブテストを分け、DB の接続をその都度閉じる。
					t.Run(fmt.Sprintf("operation %d", at), func(t *testing.T) {
						count, canceled := try(t, at)
						// River が通知を送るかは時刻で決まり、送った分だけ文が増える。増えた文でも取りやめる。
						total = max(total, count)
						if canceled {
							stopped++
						}
					})
				}
				assert.Positive(t, stopped)
			})
		}
	}
}

// recordedFiles は、録画のディレクトリにあるファイルの名前を返す。最後のファイルを消すとディレクトリも消えるので、なければ空にする。
func (f *fixture) recordedFiles(t *testing.T) []string {
	t.Helper()

	entries, err := os.ReadDir(filepath.Join(f.dir, "録画"))
	if !errors.Is(err, os.ErrNotExist) {
		require.NoError(t, err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}

	return names
}

// TestSyncWithContext は、ファイルの sync が終わらなくても、ctx が終われば待つのをやめることを確認する (#3284)。
func TestSyncWithContext(t *testing.T) {
	t.Parallel()

	failure := errors.New("input/output error")
	tests := []struct {
		name string
		// canceled は、sync が終わる前に取りやめるかどうか。
		canceled bool
		result   error
		want     error
	}{
		{name: "sync が終わった", canceled: false, result: nil, want: nil},
		{name: "sync に失敗した", canceled: false, result: failure, want: failure},
		{name: "sync の途中で取りやめた", canceled: true, result: nil, want: context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			err := segjoin.SyncWithContext(ctx, func() error {
				if tt.canceled {
					cancel()
					// 取りやめた後も、テストが終わるまで sync を終えない。
					<-t.Context().Done()
				}

				return tt.result
			})
			assert.ErrorIs(t, err, tt.want)
		})
	}
}

// TestReaderWithContext は、1 回で大きく読もうとしても、途中で取りやめられたら、読み終える前にやめることを確認する (#3284)。
// 重なりを探すときは数十 MB をまとめて読むので、上限がないと、遅いディスクではその間やめられない。
func TestReaderWithContext(t *testing.T) {
	t.Parallel()

	const size = 8 << 20
	tests := []struct {
		name string
		// canceled は、最初に読んだときに取りやめるかどうか。
		canceled bool
		want     error
	}{
		{name: "取りやめなければ、最後まで読む", canceled: false, want: nil},
		{name: "途中で取りやめたら、残りを読まない", canceled: true, want: context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			data := bytes.Repeat([]byte{0x47}, size)
			source := io.TeeReader(bytes.NewReader(data), writerFunc(func(p []byte) (int, error) {
				if tt.canceled {
					cancel()
				}

				return len(p), nil
			}))
			got := make([]byte, size)
			n, err := io.ReadFull(segjoin.ReaderWithContext(ctx, source), got)
			require.ErrorIs(t, err, tt.want)
			if tt.canceled {
				assert.Less(t, n, size)

				return
			}
			assert.True(t, bytes.Equal(data, got), "the data must not change")
		})
	}
}

// writerFunc は、関数を io.Writer として使う。
type writerFunc func(p []byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
