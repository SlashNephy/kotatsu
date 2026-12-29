package recording_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
)

// reopenInterval は、開き直す間隔。テストの待つ上限 (waitTimeout) より長くし、この間隔を待っていれば、テストが落ちるようにする。
const reopenInterval = time.Minute

// cutStream は、最初に開いたストリームを head だけ流し、cut を閉じたら切り、failures 回は開くのに失敗し、その後は data を流して、閉じられるまで待つ。
type cutStream struct {
	head, data []byte
	failures   int32
	opened     atomic.Int32
	// played は、録画が head を解析し終えたら閉じる。
	played, cut chan struct{}
	// reopened は、切れた後にストリームを開けたら閉じる。drained は、録画がそのストリームの data を解析し終えたら、closed は、
	// 録画がそのストリームを閉じたら閉じる。
	reopened, drained, closed chan struct{}
}

var _ recording.StreamOpener = new(cutStream)

func newCutStream(data []byte, failures int32) *cutStream {
	return &cutStream{
		head: data[:188*1000], data: data, failures: failures, opened: atomic.Int32{},
		played: make(chan struct{}), cut: make(chan struct{}),
		reopened: make(chan struct{}), drained: make(chan struct{}), closed: make(chan struct{}),
	}
}

func (s *cutStream) OpenServiceStream(context.Context, int64, *tunerserver.StreamOptions) (io.ReadCloser, error) {
	switch n := s.opened.Add(1); {
	case n == 1:
		reader, writer := io.Pipe()
		go func() {
			// 読む側は解析を終えてから次を読むので、空の Write が戻るまで待つ。
			_, _ = writer.Write(s.head)
			_, _ = writer.Write(nil)
			close(s.played)
			<-s.cut
			_ = writer.CloseWithError(io.ErrUnexpectedEOF)
		}()

		return reader, nil
	case n <= 1+s.failures:
		return nil, errors.New("the tuner is not available yet")
	case n > 2+s.failures:
		return nil, errors.New("the stream was opened too many times")
	}
	reader, writer := io.Pipe()
	go func() {
		defer close(s.closed)
		// 読む側は解析を終えてから次を読むので、空の Write が戻るまで待つ。録画が閉じると、書き込みはエラーで戻る。
		_, err := writer.Write(s.data)
		if err == nil {
			_, err = writer.Write(nil)
		}
		if err == nil {
			close(s.drained)
		}
		for err == nil {
			time.Sleep(time.Millisecond)
			_, err = writer.Write(nil)
		}
	}()
	close(s.reopened)

	return reader, nil
}

// blockedSync は、録画ファイルを最初に fsync するときに、release を呼ぶまで待つ。待ち始めたら started を閉じる。
type blockedSync struct {
	count            atomic.Int32
	started, blocked chan struct{}
	// release は、待つのをやめさせる。何度呼んでもよい。
	release func()
}

func newBlockedSync() *blockedSync {
	blocked := make(chan struct{})

	return &blockedSync{count: atomic.Int32{}, started: make(chan struct{}), blocked: blocked, release: sync.OnceFunc(func() { close(blocked) })}
}

func (b *blockedSync) sync(file *os.File) error {
	if strings.HasSuffix(file.Name(), kago.PartSuffix) && b.count.Add(1) == 1 {
		close(b.started)
		<-b.blocked
	}

	return nil
}

func receive(t *testing.T, ch <-chan struct{}, message string) {
	t.Helper()

	select {
	case <-ch:
	case <-time.After(waitTimeout):
		require.FailNow(t, message)
	}
}

// startInterrupted は、ストリームが切れて、前のセグメントの fsync が終わらない録画を始める。
func startInterrupted(t *testing.T, failures int32) (*fixture, *interrupted) {
	t.Helper()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	f := newFixture(t)
	blocked := newBlockedSync()
	t.Cleanup(blocked.release)
	f.syncFile = blocked.sync
	f.retryInterval = reopenInterval
	stream := newCutStream(data, failures)
	r := &interrupted{reservationID: f.reserveTime(t), stream: stream, blocked: blocked, dir: "", cancel: nil, done: nil}
	recorder, dir := f.newRecorder(t, stream, nil)
	r.dir = dir
	r.cancel, r.done = f.session(t, recorder, r.reservationID)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	receive(t, stream.played, "the recorder did not read the stream")
	// 長く録れていたストリームが切れたら、待たずに開き直す。
	f.clock.Advance(reopenInterval)
	close(stream.cut)
	receive(t, blocked.started, "the recorder did not sync the segment that was cut")

	return f, r
}

type interrupted struct {
	reservationID uuid.UUID
	stream        *cutStream
	blocked       *blockedSync
	dir           string
	cancel        context.CancelCauseFunc
	done          <-chan error
}

// assertUnfinished は、fsync が終わるまでは、切れたセグメントの終わりを記録せず、録画も終えていないことを確認する (設計書 5.2)。
func (r *interrupted) assertUnfinished(t *testing.T, f *fixture) {
	t.Helper()

	select {
	case err := <-r.done:
		require.FailNow(t, "the session returned before the segment was synced", "%v", err)
	case <-time.After(100 * time.Millisecond):
	}
	got, ok := f.recording(t, r.reservationID)
	require.True(t, ok)
	assert.Equal(t, string(domain.RecordingStateRecording), got.state)
	files := f.files(t, r.reservationID)
	assert.Equal(t, []bool{false}, closedSegments(files))
	assert.True(t, kago.IsPart(files[0].path), files[0].path)
}

// TestRecorderReopensWhileSyncing は、ストリームが切れたら、前のセグメントを fsync し終えるのを待たずに開き直し、開き直した時刻から
// 次のセグメントに書くことを確認する。前のセグメントの終わりは、fsync し終えてから記録する (設計書 5.2)。
func TestRecorderReopensWhileSyncing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		failures int32
	}{
		{name: "すぐに開き直せる", failures: 0},
		// 開けなければ、fsync し終えるのを待ち、間隔を空けずにもう一度開く。
		{name: "1 回目は開き直せない", failures: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f, r := startInterrupted(t, tt.failures)
			require.Eventually(t, func() bool { return r.stream.opened.Load() == 2 }, waitTimeout, 10*time.Millisecond,
				"the recorder does not reopen the stream until the segment is synced")
			r.assertUnfinished(t, f)
			reopenedAt := f.clock.Now()
			if tt.failures == 0 {
				// fsync している間に進んだ時間は、次のセグメントの始まりを遅らせない。
				f.clock.Advance(3 * time.Second)
			}
			r.blocked.release()
			receive(t, r.stream.reopened, "the recorder did not reopen the stream")

			receive(t, r.stream.drained, "the recorder did not read the reopened stream")
			files := f.files(t, r.reservationID)
			require.ElementsMatch(t, []bool{true, false}, closedSegments(files))
			second := files[slices.IndexFunc(files, func(file recordedFile) bool { return !file.closed })]
			var startedAt time.Time
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT started_at FROM recording_files WHERE id = $1", second.id).Scan(&startedAt))
			assert.True(t, reopenedAt.Equal(startedAt), "started at %s, reopened at %s", startedAt, reopenedAt)
			f.clock.Advance(time.Hour)
			require.NoError(t, wait(t, r.done))

			files = f.files(t, r.reservationID)
			assert.Equal(t, []bool{true, true}, closedSegments(files))
			for _, file := range files {
				content, err := os.ReadFile(filepath.Join(r.dir, file.path))
				require.NoError(t, err)
				assert.Equal(t, int64(len(content)), file.size, file.path)
				want := r.stream.head
				if file.id == second.id {
					want = r.stream.data
				}
				assert.True(t, bytes.Equal(want, content), file.path)
			}
		})
	}
}

// TestRecorderWaitsForSyncBeforeEnding は、前のセグメントを fsync している間に録画をやめるときが来たら、開き直したストリームはすぐに閉じ、
// fsync し終えてから、録画を終えるか、担当を手放すことを確認する (設計書 5.2、5.4)。
func TestRecorderWaitsForSyncBeforeEnding(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		end       func(f *fixture, r *interrupted)
		wantErr   error
		wantState domain.RecordingState
		wantPart  bool
	}{
		{
			name:      "予定の終わりが来る",
			end:       func(f *fixture, _ *interrupted) { f.clock.Advance(time.Hour) },
			wantErr:   nil,
			wantState: domain.RecordingStateCompleted,
			wantPart:  false,
		},
		{
			// 録画中のまま残し、続きを録る mikan に任せる。
			name:      "mikan を止める",
			end:       func(_ *fixture, r *interrupted) { r.cancel(recording.ErrStopped) },
			wantErr:   recording.ErrStopped,
			wantState: domain.RecordingStateRecording,
			wantPart:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f, r := startInterrupted(t, 0)
			receive(t, r.stream.reopened, "the recorder does not reopen the stream until the segment is synced")
			tt.end(f, r)
			receive(t, r.stream.closed, "the recorder keeps the tuner until the segment is synced")
			r.assertUnfinished(t, f)
			r.blocked.release()
			require.ErrorIs(t, wait(t, r.done), tt.wantErr)

			got, _ := f.recording(t, r.reservationID)
			assert.Equal(t, string(tt.wantState), got.state)
			files := f.files(t, r.reservationID)
			require.Equal(t, []bool{true}, closedSegments(files))
			assert.Equal(t, tt.wantPart, kago.IsPart(files[0].path), files[0].path)
			content, err := os.ReadFile(filepath.Join(r.dir, files[0].path))
			require.NoError(t, err)
			assert.True(t, bytes.Equal(r.stream.head, content))
		})
	}
}
