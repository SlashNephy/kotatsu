package timeshift_test

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
)

// cutTuner は、開いているストリームを切れるモックのチューナーサーバー。ストリームには何も流さない。
type cutTuner struct {
	// refuseWatch は、優先度 timeshift.WatchPriority のストリームを開けないかどうか。
	refuseWatch atomic.Bool

	mu sync.Mutex
	// opens は、開いたストリームの優先度。
	opens   []int
	current *cutStream
	// cutNextOpen は、次にストリームを開く途中で、録っているストリームを切るかどうか。
	cutNextOpen bool
}

var _ recording.StreamOpener = new(cutTuner)

func (c *cutTuner) OpenServiceStream(ctx context.Context, _ int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.refuseWatch.Load() && opts.Priority == int(timeshift.WatchPriority) {
		return nil, errTunerDown
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cutNextOpen {
		c.cutNextOpen = false
		_ = c.current.Close()
		// 録っているストリームを読み終えた Recorder が、見張りを止めるまで待つ。
		<-ctx.Done()

		return nil, ctx.Err()
	}
	stream := &cutStream{ended: make(chan struct{}), once: sync.Once{}}
	c.opens = append(c.opens, opts.Priority)
	c.current = stream

	return stream, nil
}

// cut は、最後に開いたストリームを切る。
func (c *cutTuner) cut() {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.current.Close()
}

// cutWhileOpening は、次にストリームを開く途中で、録っているストリームを切らせる。
func (c *cutTuner) cutWhileOpening() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cutNextOpen = true
}

// priorities は、開いたストリームの優先度を、開いた順に返す。開けなかったものは含めない。
func (c *cutTuner) priorities() []int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return append([]int{}, c.opens...)
}

// cutStream は、閉じるまで何も流さないストリーム。閉じると EOF になる。
type cutStream struct {
	ended chan struct{}
	once  sync.Once
}

func (s *cutStream) Read([]byte) (int, error) {
	<-s.ended

	return 0, io.EOF
}

func (s *cutStream) Close() error {
	s.once.Do(func() { close(s.ended) })

	return nil
}

// TestTimeshiftRecorderReopensWhenCutWhilePriorityChanges は、優先度が変わり、新しい優先度のストリームを開いている途中で、
// 録っているストリームが切れたら、つなぎ直しの間隔を待たずに、新しい優先度で開き直し、間隔を最初に戻すことを確認する (設計書 5.7)。
func TestTimeshiftRecorderReopensWhenCutWhilePriorityChanges(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	before, after := int(timeshift.Priority), int(timeshift.WatchPriority)
	tuner := new(cutTuner)
	session(t, e.newRecorder(tuner), e.assignWithPriority(t, false, timeshift.Priority))
	opened := func(want ...int) {
		t.Helper()
		require.Eventually(t, func() bool { return len(tuner.priorities()) >= len(want) }, waitTimeout, time.Millisecond)
		require.Equal(t, want, tuner.priorities())
	}
	opened(before)
	// 1 度つなぎ直して、次の間隔を 2 番目 (10 秒) にしておく。
	backoff := timeshift.DefaultBackoff()
	tuner.cut()
	e.clk.Advance(backoff[0])
	opened(before, before)

	tuner.cutWhileOpening()
	e.setPriority(t, timeshift.WatchPriority)

	// 時計を進めていないので、間隔を待っていれば開き直さない。
	opened(before, before, after)
	// 間隔は最初に戻っている。
	tuner.cut()
	time.Sleep(20 * testTick)
	assert.Len(t, tuner.priorities(), 3, "reopened the stream without waiting for the backoff")
	e.clk.Advance(backoff[0])
	opened(before, before, after, after)
}

// TestTimeshiftRecorderReopensOnceWhenNewPriorityIsRefused は、新しい優先度でストリームを開けないまま、録っているストリームが切れたら、
// 間隔を待たずに新しい優先度で 1 度だけ開き直し、それでも開けなければ、つなぎ直しの間隔を最初から待つことを確認する (設計書 5.7)。
func TestTimeshiftRecorderReopensOnceWhenNewPriorityIsRefused(t *testing.T) {
	t.Parallel()

	const refused = "failed to open the service stream; retrying"
	e := newRecorderEnv(t)
	tuner := new(cutTuner)
	logs := &countingHandler{mu: sync.Mutex{}, messages: map[string]int{}}
	recorder := timeshift.NewRecorder(e.pool, e.clk, tuner, e.store, slog.New(logs), &timeshift.RecorderOptions{
		ChunkDuration: 0, Backoff: nil, Tick: testTick, Peers: nil, SpliceTimeout: 0,
	})
	session(t, recorder, e.assignWithPriority(t, false, timeshift.Priority))
	require.Eventually(t, func() bool { return len(tuner.priorities()) == 1 }, waitTimeout, time.Millisecond)
	tuner.refuseWatch.Store(true)
	e.setPriority(t, timeshift.WatchPriority)
	require.Eventually(t, func() bool {
		return logs.count("failed to open the stream with the new priority; retrying") == 1
	}, waitTimeout, time.Millisecond)

	tuner.cut()

	backoff := timeshift.DefaultBackoff()
	require.Eventually(t, func() bool { return logs.count(refused) == 1 }, waitTimeout, time.Millisecond)
	time.Sleep(20 * testTick)
	require.Equal(t, 1, logs.count(refused), "retried without waiting for the backoff")
	e.clk.Advance(backoff[0])
	require.Eventually(t, func() bool { return logs.count(refused) == 2 }, waitTimeout, time.Millisecond)
	time.Sleep(20 * testTick)
	require.Equal(t, 2, logs.count(refused), "retried without waiting for the backoff")

	tuner.refuseWatch.Store(false)
	e.clk.Advance(backoff[1])
	require.Eventually(t, func() bool { return len(tuner.priorities()) == 2 }, waitTimeout, time.Millisecond)
	assert.Equal(t, []int{int(timeshift.Priority), int(timeshift.WatchPriority)}, tuner.priorities())
}
