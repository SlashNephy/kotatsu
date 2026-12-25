package recording_test

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
)

const (
	// randomRuns は、障害の順序を変えて試す回数。
	randomRuns = 8
	// randomSteps は、1 回に起こす障害と操作の数。
	randomSteps = 30
	// randomMaxMikans は、同時に動かす mikan の数の上限。
	randomMaxMikans = 3
	// randomLeaseTTL は、mikan の担当のリースの有効期間。
	randomLeaseTTL = 10 * time.Second
	// randomStepWait は、操作の間に、リースの延長と担当を取る問い合わせを進ませる時間。
	randomStepWait = 60 * time.Millisecond
	// randomRenewInterval は、リースを延ばす間隔。引き継ぎを確認する間隔にも使われる。
	randomRenewInterval = 20 * time.Millisecond
	// randomTuningTime は、担当を取ってからストリームを開くまでの時間。リースの延長の間隔より長くし、開く前に引き継ぎを確認させる。
	randomTuningTime = 50 * time.Millisecond
)

// faultSequence は、起こす障害を決める数を順に返す。seed が同じなら、返す数も同じになる。
type faultSequence struct {
	seed, count uint64
}

// next は、0 以上 n 未満の次の数を返す。
func (s *faultSequence) next(n int) int {
	sum := sha256.Sum256(binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint64(nil, s.seed), s.count))
	s.count++

	return int(binary.BigEndian.Uint32(sum[:4])) % n
}

// randomSession は、担当を録画した 1 つの Session の記録。
type randomSession struct {
	mikan      int
	generation int64
	// opened は、ストリームを開いたことを DB に記録したかどうか。
	opened bool
	// ended は、録画を止めたかどうか。cause は、止めた理由。録り終えたなら nil。
	ended bool
	cause error
	// recorded は、録画を始めてから止めるまでの長さ。
	recorded time.Duration
	// stopping は、止めたときに、mikan も止めるところだったかどうか。
	stopping bool
	// successor は、止めたときの DB の、担当の世代番号と、ストリームを開いた世代番号。
	successor recording.AssignmentStream
}

// randomMikan は、障害を起こす対象の mikan。
type randomMikan struct {
	number int
	holder uuid.UUID
	db     *databasetest.Switch
	cancel context.CancelFunc
	done   chan struct{}
	// stopping は、cancel を呼んだかどうか。
	stopping atomic.Bool
}

// stop は、mikan を止め、Run が返るまで待つ。返らなければ false を返す。
func (m *randomMikan) stop() bool {
	m.stopping.Store(true)
	m.cancel()
	select {
	case <-m.done:
		return true
	case <-time.After(waitTimeout):
		return false
	}
}

// randomCluster は、1 つの担当を分け合う複数の mikan と、その録画の記録。
type randomCluster struct {
	*fixture

	// finish は、番組が終わったら閉じる。
	finish chan struct{}
	alive  []*randomMikan
	// steps は、失敗したときに出す、起こした障害と操作の一覧。
	steps []string

	mu       sync.Mutex
	started  int
	sessions []*randomSession
}

func (c *randomCluster) stepf(format string, args ...any) {
	c.steps = append(c.steps, fmt.Sprintf(format, args...))
}

// start は、mikan を動かす。
func (c *randomCluster) start(t *testing.T) {
	t.Helper()

	c.started++
	m := &randomMikan{number: c.started, holder: id.New(), db: databasetest.NewSwitch(t, c.pool), cancel: nil, done: make(chan struct{}), stopping: atomic.Bool{}}
	c.register(t, m.holder)
	worker := recording.NewWorker(m.db.Pool, c.clock, m.holder, slog.New(slog.DiscardHandler), func(ctx context.Context, a *recording.Assignment) error {
		return c.record(ctx, m, a)
	}, recording.NewRecordingLeases(m.db.Pool), &recording.WorkerOptions{
		LeaseTTL: randomLeaseTTL, RenewInterval: randomRenewInterval, AcquireInterval: 30 * time.Millisecond,
		HandoverTimeout: shortHandoverTimeout, ReleaseCooldown: 0, DatabaseTimeout: 50 * time.Millisecond, DatabaseClock: false, PollOnly: true, PollInterval: 30 * time.Millisecond,
		DeferAcquire: nil, OnCooldown: nil,
	})
	ctx, cancel := context.WithCancel(t.Context())
	m.cancel = cancel
	go func() {
		defer close(m.done)
		assert.NoError(t, worker.Run(ctx))
	}()
	// プールを閉じる前に、mikan が止まるのを待つ。
	t.Cleanup(func() { assert.True(t, m.stop(), "mikan %d did not stop", m.number) })
	c.alive = append(c.alive, m)
}

// record は、ストリームを開いて録り続ける代わりに、Session の始まりと終わりを記録する。
func (c *randomCluster) record(ctx context.Context, m *randomMikan, a *recording.Assignment) error {
	a.MarkOpening()
	started := time.Now()
	s := &randomSession{mikan: m.number, generation: a.Generation, opened: false, ended: false, cause: nil, recorded: 0, stopping: false, successor: recording.AssignmentStream{Generation: 0, StreamGeneration: 0}}
	c.mu.Lock()
	c.sessions = append(c.sessions, s)
	c.mu.Unlock()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if !s.opened && time.Since(started) > randomTuningTime {
			openCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
			err := sqlc.New(m.db.Pool).MarkRecordingStreamOpened(openCtx, sqlc.MarkRecordingStreamOpenedParams{Generation: a.Generation, Now: c.clock.Now(), ID: a.ID})
			cancel()
			c.mu.Lock()
			s.opened = err == nil
			c.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			recorded := time.Since(started)
			// 障害の起きないプールで、録画を止めた時点の担当を読む。
			successor, err := recording.NewRecordingLeases(c.pool).Stream(context.WithoutCancel(ctx), a.ID)
			c.mu.Lock()
			defer c.mu.Unlock()
			s.ended, s.cause, s.recorded, s.stopping = true, context.Cause(ctx), recorded, m.stopping.Load()
			if err == nil {
				s.successor = *successor
			}

			return nil
		case <-c.finish:
			c.mu.Lock()
			defer c.mu.Unlock()
			s.ended = true

			return nil
		case <-ticker.C:
		}
	}
}

// remove は、i 番目の mikan を、動いている mikan から外し、Run が返るまで待つ。
func (c *randomCluster) remove(t *testing.T, i int) {
	t.Helper()

	m := c.alive[i]
	c.alive = append(c.alive[:i:i], c.alive[i+1:]...)
	require.True(t, m.stop(), "mikan %d did not stop", m.number)
}

// advance は、動いている mikan のハートビートを書きながら、時計を進める。
func (c *randomCluster) advance(t *testing.T, d time.Duration) {
	t.Helper()

	c.clock.Advance(d)
	for _, m := range c.alive {
		_, err := c.pool.Exec(t.Context(), "UPDATE instances SET heartbeat_at = $1 WHERE id = $2", c.clock.Now(), m.holder)
		require.NoError(t, err)
	}
}

// waitWhileAdvancingf は、時計を進めながら、condition が true を返すまで待つ。
// condition はテストの goroutine で呼ぶので、中で require を使える。
func (c *randomCluster) waitWhileAdvancingf(t *testing.T, condition func() bool, format string, args ...any) {
	t.Helper()

	for started := time.Now(); time.Since(started) < waitTimeout; time.Sleep(50 * time.Millisecond) {
		c.advance(t, time.Second)
		if condition() {
			return
		}
	}
	require.Failf(t, "timed out", format, args...)
}

// act は、障害か操作を 1 つ起こす。
func (c *randomCluster) act(t *testing.T, faults *faultSequence) {
	t.Helper()

	if len(c.alive) == 0 {
		c.start(t)
		c.stepf("start mikan %d", c.started)

		return
	}
	i := faults.next(len(c.alive))
	m := c.alive[i]
	switch faults.next(9) {
	case 0, 1:
		if len(c.alive) < randomMaxMikans {
			c.start(t)
			c.stepf("start mikan %d", c.started)
		}
	case 2:
		c.stepf("stop mikan %d", m.number)
		c.remove(t, i)
	case 3:
		// 落ちた mikan は、担当を手放すことも、引き継ぎ待ちにすることもできない。
		c.stepf("crash mikan %d", m.number)
		m.db.Down()
		c.remove(t, i)
	case 4:
		c.stepf("refuse database connections from mikan %d", m.number)
		m.db.Down()
	case 5:
		c.stepf("hang database connections from mikan %d", m.number)
		m.db.Hang()
	case 6:
		c.stepf("restore the database for mikan %d", m.number)
		m.db.Up()
	default:
		d := time.Duration(1+faults.next(12)) * time.Second
		c.stepf("advance the clock by %s", d)
		c.advance(t, d)
	}
}

// history は、Session の記録のコピーを返す。
func (c *randomCluster) history() []randomSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	sessions := make([]randomSession, 0, len(c.sessions))
	for _, s := range c.sessions {
		sessions = append(sessions, *s)
	}

	return sessions
}

// TestWorkersSurviveRandomFaults は、mikan の停止と異常終了、DB への接続の失敗と詰まり、時計の進みをランダムな順序で起こしても、
// 1 つの担当を守る条件のとおりに録り続けることを確認する (設計書 0.7、1.5)。
func TestWorkersSurviveRandomFaults(t *testing.T) {
	t.Parallel()

	for seed := range uint64(randomRuns) {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.assignOne(t)
			// 録画の行がなければ、録り終えた担当は消える。
			f.insertRecording(t.Context(), t, reservationID)
			c := &randomCluster{
				fixture: f, finish: make(chan struct{}), alive: []*randomMikan{}, steps: []string{},
				mu: sync.Mutex{}, started: 0, sessions: []*randomSession{},
			}
			t.Cleanup(func() {
				if t.Failed() {
					var row string
					err := f.pool.QueryRow(context.WithoutCancel(t.Context()), "SELECT to_json(a)::text FROM recording_assignments a").Scan(&row)
					t.Logf("steps:\n%s\nsessions: %+v\nassignment: %s (%v)\nnow: %s", strings.Join(c.steps, "\n"), c.history(), row, err, c.clock.Now())
				}
			})
			c.run(t, reservationID, &faultSequence{seed: seed, count: 0})
		})
	}
}

func (c *randomCluster) run(t *testing.T, reservationID uuid.UUID, faults *faultSequence) {
	t.Helper()

	c.start(t)
	c.stepf("start mikan %d", c.started)
	last := int64(0)
	for range randomSteps {
		c.act(t, faults)
		time.Sleep(randomStepWait)
		row := c.assignment(t, reservationID)
		require.GreaterOrEqual(t, row.generation, last, "the generation went back (%s)", domain.InvariantStaleGenerationRejected)
		require.NotEqual(t, string(domain.RecordingAssignmentStateFinished), row.state, "the assignment finished before the program ended")
		last = row.generation
	}

	// 障害がすべて直り、リースが切れれば、ちょうど 1 台が今の世代で録っている。担当を取れたのに応答を受け取れなかった mikan の
	// リースも切れるよう、時計を進めながら待つ。
	c.stepf("restore everything")
	if len(c.alive) == 0 {
		c.start(t)
		c.stepf("start mikan %d", c.started)
	}
	for _, m := range c.alive {
		m.db.Up()
	}
	c.waitWhileAdvancingf(t, func() bool {
		row := c.assignment(t, reservationID)
		running := []randomSession{}
		for _, s := range c.history() {
			if !s.ended {
				running = append(running, s)
			}
		}

		return row.state == string(domain.RecordingAssignmentStateRecording) && len(running) == 1 && running[0].opened && running[0].generation == row.generation
	}, "exactly one mikan must keep recording (%s)", domain.InvariantSingleHolder)

	c.stepf("finish the program")
	close(c.finish)
	// 終わったことにする問い合わせが失敗すると、リースが切れた後にほかの mikan が終えるので、時計を進めながら待つ。
	c.waitWhileAdvancingf(t, func() bool {
		return c.assignment(t, reservationID).state == string(domain.RecordingAssignmentStateFinished)
	}, "the assignment did not finish")
	c.checkSessions(t)
}

// checkSessions は、Session の記録が、守る条件に合うことを確認する。
func (c *randomCluster) checkSessions(t *testing.T) {
	t.Helper()

	generations := map[int64]int{}
	for _, s := range c.history() {
		require.NotContains(t, generations, s.generation, "two sessions recorded the same generation (%s)", domain.InvariantSingleHolder)
		generations[s.generation] = s.mikan
		require.True(t, s.ended, "mikan %d is still recording after the assignment finished", s.mikan)
		// ほかの mikan が続きを録っていないのに、録るのをやめてはならない。
		switch {
		case s.cause == nil:
		case errors.Is(s.cause, recording.ErrLeaseLost):
			assert.Greater(t, s.successor.Generation, s.generation, "mikan %d stopped recording although no other mikan had taken over", s.mikan)
		case errors.Is(s.cause, recording.ErrHandedOver) && s.recorded < randomRenewInterval:
			// ストリームを開き始めたと記録する直前に、ほかの mikan が担当を取ったと確認したなら、ストリームを待たずに止めてよい。
			assert.Greater(t, s.successor.Generation, s.generation, "mikan %d stopped recording although no other mikan had taken over", s.mikan)
		case errors.Is(s.cause, recording.ErrHandedOver):
			assert.Greater(t, s.successor.StreamGeneration, s.generation, "mikan %d stopped recording before its successor opened the stream", s.mikan)
		default:
			require.ErrorIs(t, s.cause, recording.ErrStopped)
			assert.True(t, s.stopping, "mikan %d stopped recording although it was not stopping", s.mikan)
		}
	}
}
