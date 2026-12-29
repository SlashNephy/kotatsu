package timeshift_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
	"github.com/SlashNephy/kotatsu/internal/usecase/streamshare"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
)

const (
	waitTimeout = 10 * time.Second
	// testTick は、テストの Recorder が時計と担当の行を確認する間隔。
	testTick = 5 * time.Millisecond
	// grSID は、地上波の 0 番目のサービスの、EIT[p/f] の service_id。
	grSID = 0x0400
)

// fakeTuner は、開いたときの時計の時刻と、渡された StreamOptions を控えるモックのチューナーサーバー。
// cutAtOnce なら、開いたストリームをすぐに切る。そうでなければ、next で送ったデータを 1 つずつ流す。
type fakeTuner struct {
	clk       *clocktest.Fake
	cutAtOnce bool

	mu     sync.Mutex
	opens  []time.Time
	opts   []tunerserver.StreamOptions
	chunks chan *streamChunk
	// reads は、Recorder がストリームを読もうとした回数。読もうとしたなら、それまでに渡したデータを処理し終えている。
	reads atomic.Int64
	// down は、チューナーサーバーに届かず、ストリームを開けないかどうか。
	// cutCh は、開いているストリームを切るときに閉じ、次に開くストリームのために作り直す。mu で守る。
	down  atomic.Bool
	cutCh chan struct{}
}

// errTunerDown は、チューナーサーバーに届かないときの、ストリームを開くエラー。
var errTunerDown = errors.New("the tuner server is unreachable")

// streamChunk は、next で流すデータ。読んだストリームは、何回目の読み込みで読んだかを taken に返す。
type streamChunk struct {
	data  []byte
	taken chan int64
}

func newFakeTuner(clk *clocktest.Fake, cutAtOnce bool) *fakeTuner {
	return &fakeTuner{
		clk: clk, cutAtOnce: cutAtOnce, mu: sync.Mutex{}, opens: []time.Time{}, opts: []tunerserver.StreamOptions{},
		chunks: make(chan *streamChunk), reads: atomic.Int64{}, down: atomic.Bool{}, cutCh: make(chan struct{}),
	}
}

var _ recording.StreamOpener = new(fakeTuner)

func (f *fakeTuner) OpenServiceStream(ctx context.Context, _ int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	f.mu.Lock()
	f.opens = append(f.opens, f.clk.Now())
	f.opts = append(f.opts, *opts)
	f.mu.Unlock()
	if f.down.Load() {
		return nil, errTunerDown
	}
	if f.cutAtOnce {
		return io.NopCloser(strings.NewReader("")), nil
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	return &fakeStream{tuner: f, ctxDone: ctx.Done(), cut: f.cutCh, closed: make(chan struct{}), once: sync.Once{}}, nil
}

// cut は、開いているストリームを切り、それからはストリームを開けなくする。
func (f *fakeTuner) cut() {
	f.down.Store(true)
	f.interrupt()
}

// interrupt は、開いているストリームを切る。次のストリームは開ける。
func (f *fakeTuner) interrupt() {
	f.mu.Lock()
	defer f.mu.Unlock()
	close(f.cutCh)
	f.cutCh = make(chan struct{})
}

// openOptions は、ストリームを開いたときに渡された StreamOptions を、開いた順に返す。
func (f *fakeTuner) openOptions() []tunerserver.StreamOptions {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]tunerserver.StreamOptions{}, f.opts...)
}

// openTimes は、ストリームを開いた時計の時刻を返す。
func (f *fakeTuner) openTimes() []time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]time.Time{}, f.opens...)
}

// next は、data を流し、Recorder が処理し終えて、次を読もうとするまで待つ。
func (f *fakeTuner) next(t *testing.T, data []byte) {
	t.Helper()

	chunk := &streamChunk{data: data, taken: make(chan int64, 1)}
	select {
	case f.chunks <- chunk:
	case <-time.After(waitTimeout):
		require.FailNow(t, "the recorder did not read the stream")
	}
	// data を読んだ読み込みの、次の読み込みまで待つ。
	taken := <-chunk.taken
	require.Eventually(t, func() bool { return f.reads.Load() > taken }, waitTimeout, time.Millisecond)
}

// fakeStream は、fakeTuner の chunks を 1 つずつ返すストリーム。
type fakeStream struct {
	tuner *fakeTuner
	// ctxDone は、開いたときの ctx の Done。本物と同じく、ctx が終わると切れる。
	ctxDone <-chan struct{}
	// cut は、開いたときの fakeTuner の cutCh。
	cut    <-chan struct{}
	closed chan struct{}
	once   sync.Once
}

func (s *fakeStream) Read(p []byte) (int, error) {
	n := s.tuner.reads.Add(1)
	select {
	case chunk := <-s.tuner.chunks:
		chunk.taken <- n

		return copy(p, chunk.data), nil
	case <-s.closed:
		return 0, io.ErrClosedPipe
	case <-s.cut:
		return 0, io.EOF
	case <-s.ctxDone:
		return 0, context.Canceled
	}
}

func (s *fakeStream) Close() error {
	s.once.Do(func() { close(s.closed) })

	return nil
}

// crcMPEG は、MPEG-2 の PSI の CRC32 を求める。
func crcMPEG(b []byte) uint32 {
	crc := uint32(0xFFFFFFFF)
	for _, v := range b {
		crc ^= uint32(v) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04C11DB7
			} else {
				crc <<= 1
			}
		}
	}

	return crc
}

// eitPFPackets は、地上波の 0 番目のサービスの EIT[p/f] (自 TS) の放送中 present と次 following の番組のセクションを、
// continuity_counter を cc から続けて、TS のパケットにして返す。recording の broadcast_record_test.go と同じもの。
func eitPFPackets(cc *byte, present, following uint16) []byte {
	out := make([]byte, 0, 2*188)
	for sectionNumber, eventID := range []uint16{present, following} {
		body := []byte{0x7F, 0xE0, 0x7F, 0xE0, 0x01, 0x4E}
		body = binary.BigEndian.AppendUint16(body, eventID)
		body = append(body, 0xE8, 0x1F, 0x23, 0x00, 0x00, 0x00, 0x30, 0x00, 0x80, 0x00)
		const sectionLength = 5 + 18 + 4
		section := []byte{0x4E, 0xF0, sectionLength}
		section = binary.BigEndian.AppendUint16(section, grSID)
		section = append(section, 0xC1, byte(sectionNumber), 1)
		section = append(section, body...)
		section = binary.BigEndian.AppendUint32(section, crcMPEG(section))
		packet := make([]byte, 188)
		for i := range packet {
			packet[i] = 0xFF
		}
		packet[0], packet[1], packet[2], packet[3] = 0x47, 0x40, 0x12, 0x10|*cc
		packet[4] = 0
		copy(packet[5:], section)
		*cc = (*cc + 1) & 0x0F
		out = append(out, packet...)
	}

	return out
}

// nullPackets は、内容のない TS のパケット (PID 0x1FFF) を n 個返す。
func nullPackets(n int) []byte {
	out := make([]byte, 0, n*188)
	for range n {
		packet := make([]byte, 188)
		for i := range packet {
			packet[i] = 0xFF
		}
		packet[0], packet[1], packet[2], packet[3] = 0x47, 0x1F, 0xFF, 0x10
		out = append(out, packet...)
	}

	return out
}

// recorderEnv は、タイムシフトの Recorder のテストの環境。dir はタイムシフトのディレクトリ、dataDir はデータディレクトリ。
type recorderEnv struct {
	*env

	dir     string
	dataDir string
	store   *kago.Store
}

func newRecorderEnv(t *testing.T) *recorderEnv {
	t.Helper()

	e := newEnv(t)
	root := t.TempDir()
	dir, dataDir := filepath.Join(root, "timeshift"), filepath.Join(root, "data")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.MkdirAll(dataDir, 0o755))
	store := kago.New(map[string]string{}, nil).WithDataDir(dataDir).WithTimeshiftDir(dir)

	return &recorderEnv{env: e, dir: dir, dataDir: dataDir, store: store}
}

func (e *recorderEnv) newRecorder(tuner recording.StreamOpener) *timeshift.Recorder {
	return e.newRecorderWithPeers(tuner, nil)
}

// newRecorderWithPeers は、ほかに動いている mikan の数を peers で数える Recorder を返す。nil なら、ほかの mikan はいない。
func (e *recorderEnv) newRecorderWithPeers(tuner recording.StreamOpener, peers recording.PeersFunc) *timeshift.Recorder {
	return e.newRecorderOn(e.pool, tuner, peers)
}

// newRecorderOn は、pool で DB を読み書きする Recorder を返す。DB に届かない状態を作るテストで、切り替えられるプールを渡す。
func (e *recorderEnv) newRecorderOn(pool *pgxpool.Pool, tuner recording.StreamOpener, peers recording.PeersFunc) *timeshift.Recorder {
	return timeshift.NewRecorder(pool, e.clk, tuner, e.store, slog.New(slog.DiscardHandler), &timeshift.RecorderOptions{
		ChunkDuration: 5 * time.Minute, Backoff: nil, Tick: testTick, Peers: peers, SpliceTimeout: 0,
	})
}

// shared は、mikan と同じく、tuner を、同じサービスのストリームを分け合う仕組み (streamshare) で包む (#2664)。
func (e *recorderEnv) shared(tuner recording.StreamOpener) recording.StreamOpener {
	return streamshare.New(&openerClient{Client: nil, opener: tuner}, e.clk, slog.New(slog.DiscardHandler), &streamshare.Options{
		SubscriberBufferSize: 0, SpliceTimeout: 0, Tick: testTick, RetryInterval: 0,
	})
}

// openerClient は、テストの StreamOpener を、streamshare に渡す tunerserver.Client にする。OpenServiceStream のほかは呼ばない。
type openerClient struct {
	tunerserver.Client

	opener recording.StreamOpener
}

func (c *openerClient) OpenServiceStream(ctx context.Context, serviceID int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	return c.opener.OpenServiceStream(ctx, serviceID, opts)
}

// assign は、地上波の 0 番目のサービスの、常に録るタイムシフトの担当の行を書き、取ったものとして返す。
func (e *recorderEnv) assign(t *testing.T, handedOver bool) *recording.Assignment {
	t.Helper()

	return e.assignWithPriority(t, handedOver, timeshift.Priority)
}

// assignWithPriority は、地上波の 0 番目のサービスの、優先度 priority の担当の行を書き、取ったものとして返す。
func (e *recorderEnv) assignWithPriority(t *testing.T, handedOver bool, priority int32) *recording.Assignment {
	t.Helper()

	assignmentID := id.New()
	require.NoError(t, e.q.InsertTimeshiftAssignment(t.Context(), sqlc.InsertTimeshiftAssignmentParams{
		ID: assignmentID, ServiceID: grService(0), Priority: priority, Now: e.clk.Now(),
	}))

	return &recording.Assignment{
		ID: assignmentID, ReservationID: uuid.Nil(), ServiceID: grService(0), Priority: int(priority), Generation: 0,
		HandedOver: handedOver, PreviousLeaseExpiresAt: nil,
	}
}

// session は、Recorder の Session を、担当 assignment を取ったものとして、別の goroutine で動かす。
func session(t *testing.T, recorder *timeshift.Recorder, assignment *recording.Assignment) (context.CancelCauseFunc, <-chan error) {
	t.Helper()

	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		done <- recorder.Session()(ctx, assignment)
	}()
	// Session が返るまで待つ。待たないと、Session がまだチャンクを書いている間に、t.TempDir の後始末がタイムシフトの
	// ディレクトリを消そうとして、directory not empty で失敗する。
	t.Cleanup(func() {
		cancel(nil)
		select {
		case <-finished:
		case <-time.After(waitTimeout):
			t.Error("the session did not return after it was canceled")
		}
	})

	return cancel, done
}

func wait(t *testing.T, done <-chan error) error {
	t.Helper()

	select {
	case err := <-done:
		return err
	case <-time.After(waitTimeout):
		require.FailNow(t, "the timeshift session did not return")

		return nil
	}
}

type chunkRow struct {
	id        uuid.UUID
	path      string
	size      int64
	startedAt time.Time
	endedAt   *time.Time
}

func chunks(t *testing.T, e *recorderEnv) []chunkRow {
	t.Helper()

	rows, err := e.pool.Query(t.Context(), "SELECT id, path, size, started_at, ended_at FROM timeshift_chunks ORDER BY started_at, id")
	require.NoError(t, err)
	defer rows.Close()
	got := []chunkRow{}
	for rows.Next() {
		var c chunkRow
		require.NoError(t, rows.Scan(&c.id, &c.path, &c.size, &c.startedAt, &c.endedAt))
		got = append(got, c)
	}
	require.NoError(t, rows.Err())

	return got
}

type programRow struct {
	eventID   int64
	name      string
	startedAt time.Time
	endedAt   *time.Time
}

func programs(t *testing.T, e *recorderEnv) []programRow {
	t.Helper()

	rows, err := e.pool.Query(t.Context(), "SELECT event_id, name, started_at, ended_at FROM timeshift_programs ORDER BY started_at")
	require.NoError(t, err)
	defer rows.Close()
	got := []programRow{}
	for rows.Next() {
		var p programRow
		require.NoError(t, rows.Scan(&p.eventID, &p.name, &p.startedAt, &p.endedAt))
		got = append(got, p)
	}
	require.NoError(t, rows.Err())

	return got
}

// chunkPath は、サービス serviceID の、startedAt に始まるチャンクの、タイムシフトのディレクトリからのパス。
func chunkPath(serviceID int64, startedAt time.Time) string {
	return fmt.Sprintf("%d/%s.m2ts", serviceID, startedAt.UTC().Format("20060102T150405Z"))
}

// TestTimeshiftRecorderRotatesChunks は、ChunkDuration ごとにチャンクを閉じて次を始め、チャンクごとにインデックスを書くことを確認する (設計書 5.7)。
func TestTimeshiftRecorderRotatesChunks(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	tuner := newFakeTuner(e.clk, false)
	start := e.clk.Now()
	_, done := session(t, e.newRecorder(tuner), e.assign(t, false))

	// 12 分の間、1 分ごとにデータを流す。
	tuner.next(t, nullPackets(10))
	for range 12 {
		e.clk.Advance(time.Minute)
		tuner.next(t, nullPackets(10))
	}

	got := chunks(t, e)
	require.Len(t, got, 3)
	wantStarts := []time.Time{start, start.Add(5 * time.Minute), start.Add(10 * time.Minute)}
	wantEnds := []*time.Time{new(start.Add(5 * time.Minute)), new(start.Add(10 * time.Minute)), nil}
	for i, c := range got {
		assert.True(t, wantStarts[i].Equal(c.startedAt), "chunk %d started at %s", i, c.startedAt)
		assert.Equal(t, chunkPath(grService(0), wantStarts[i]), c.path)
		if wantEnds[i] == nil {
			// 書いている途中のチャンクは、終わりも大きさも埋めない。
			assert.Nil(t, c.endedAt, "chunk %d", i)

			continue
		}
		require.NotNil(t, c.endedAt, "chunk %d", i)
		assert.True(t, wantEnds[i].Equal(*c.endedAt), "chunk %d ended at %s", i, *c.endedAt)
		info, err := os.Stat(filepath.Join(e.dir, c.path))
		require.NoError(t, err)
		assert.Positive(t, c.size)
		assert.Equal(t, info.Size(), c.size, "the size in the DB matches the file")
		// TS パケットの区切りで閉じる。
		assert.Zero(t, c.size%188)
		// インデックスは、データディレクトリの、チャンクの ID のディレクトリに置く。
		_, err = os.Stat(filepath.Join(e.dataDir, kago.IndexLocation(c.id).Path))
		require.NoError(t, err)
	}
	// 常に録るタイムシフトのストリームは、デコードして、予約の録画にもライブ視聴にも譲る優先度で開く。
	assert.Equal(t, []tunerserver.StreamOptions{{Decode: true, Priority: -1}}, tuner.openOptions())

	select {
	case err := <-done:
		require.FailNow(t, "the session returned while streaming", "%v", err)
	default:
	}
}

// TestTimeshiftRecorderRotatesChunksWhileDatabaseIsUnreachable は、DB に届かない間も、ストリームを閉じずにチャンクを替えて書き続け、
// DB が戻ったら、書けなかったチャンクを記録することを確認する (#1073)。DB への問い合わせが詰まっても、読み込みを止めない。
func TestTimeshiftRecorderRotatesChunksWhileDatabaseIsUnreachable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		outage func(db *databasetest.Switch)
	}{
		{name: "connection refused", outage: (*databasetest.Switch).Down},
		{name: "queries hang", outage: (*databasetest.Switch).Hang},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newRecorderEnv(t)
			db := databasetest.NewSwitch(t, e.pool)
			tuner := newFakeTuner(e.clk, false)
			start := e.clk.Now()
			_, done := session(t, e.newRecorderOn(db.Pool, tuner, nil), e.assign(t, false))

			tuner.next(t, nullPackets(10))
			tt.outage(db)
			// 12 分の間、1 分ごとにデータを流す。チャンクは 5 分ごとに替わる。
			for range 12 {
				e.clk.Advance(time.Minute)
				tuner.next(t, nullPackets(10))
			}
			select {
			case err := <-done:
				require.FailNow(t, "the session returned while the database was unreachable", "%v", err)
			default:
			}
			db.Up()

			wantStarts := []time.Time{start, start.Add(5 * time.Minute), start.Add(10 * time.Minute)}
			require.Eventually(t, func() bool {
				got := chunks(t, e)

				return len(got) == 3 && got[1].endedAt != nil
			}, waitTimeout, 10*time.Millisecond)
			got := chunks(t, e)
			for i, c := range got {
				assert.True(t, wantStarts[i].Equal(c.startedAt), "chunk %d started at %s", i, c.startedAt)
				info, err := os.Stat(filepath.Join(e.dir, c.path))
				require.NoError(t, err, "chunk %d is kept on the disk", i)
				if i == len(got)-1 {
					assert.Nil(t, c.endedAt, "the last chunk is still being written")

					continue
				}
				require.NotNil(t, c.endedAt, "chunk %d", i)
				assert.True(t, wantStarts[i+1].Equal(*c.endedAt), "chunk %d ended at %s", i, *c.endedAt)
				assert.Equal(t, info.Size(), c.size, "chunk %d: the size in the DB matches the file", i)
			}
			// ストリームは開き直していない。
			tuner.mu.Lock()
			assert.Len(t, tuner.opts, 1)
			tuner.mu.Unlock()
		})
	}
}

// TestTimeshiftRecorderReadsWhileMarkingHangs は、ストリームを開いたことの記録が、DB の応答のないまま詰まっても、
// 開いたストリームを読み始め、チャンクに書くことを確認する (設計書 5.7、#1073)。
func TestTimeshiftRecorderReadsWhileMarkingHangs(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	db := databasetest.NewSwitch(t, e.pool)
	tuner := newFakeTuner(e.clk, false)
	// 録り始める前の DB の読み書きを済ませるため、1 回目はストリームを開かせない。
	tuner.down.Store(true)
	session(t, e.newRecorderOn(db.Pool, tuner, nil), e.assign(t, false))
	require.Eventually(t, func() bool { return len(tuner.openTimes()) == 1 }, waitTimeout, time.Millisecond)

	db.Hang()
	tuner.down.Store(false)
	e.clk.Advance(5 * time.Second)

	tuner.next(t, nullPackets(10))
	assert.Len(t, chunkFiles(t, e), 1)
	db.Up()
}

// TestTimeshiftRecorderReconnectBackoff は、開いてすぐ切れ続けると、開き直す間隔を、Backoff の間隔で延ばしていくことを確認する。
func TestTimeshiftRecorderReconnectBackoff(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	tuner := newFakeTuner(e.clk, true)
	session(t, e.newRecorder(tuner), e.assign(t, false))
	require.Eventually(t, func() bool { return len(tuner.openTimes()) == 1 }, waitTimeout, time.Millisecond)

	wantIntervals := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 60 * time.Second, 60 * time.Second}
	for i, interval := range wantIntervals {
		// 間隔の 1 秒前までは、開き直さない。
		e.clk.Advance(interval - time.Second)
		time.Sleep(20 * testTick)
		require.Len(t, tuner.openTimes(), i+1, "reopened before %s", interval)
		e.clk.Advance(time.Second)
		require.Eventually(t, func() bool { return len(tuner.openTimes()) == i+2 }, waitTimeout, time.Millisecond, "did not reopen after %s", interval)
	}

	opens := tuner.openTimes()
	got := make([]time.Duration, 0, len(opens)-1)
	for i := 1; i < len(opens); i++ {
		got = append(got, opens[i].Sub(opens[i-1]))
	}
	assert.Equal(t, wantIntervals, got)
	// データが届かなければ、チャンクを作らない。
	assert.Empty(t, chunks(t, e))
}

// setPriority は、neko がするように、地上波の 0 番目のサービスの担当の優先度を変える。
func (e *recorderEnv) setPriority(t *testing.T, priority int32) {
	t.Helper()

	n, err := e.q.UpdateTimeshiftAssignmentPriority(t.Context(), sqlc.UpdateTimeshiftAssignmentPriorityParams{
		Priority: priority, Now: e.clk.Now(), ServiceID: grService(0),
	})
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
}

// TestTimeshiftRecorderReopensWhenPriorityChangesWhileWaiting は、ストリームを開き直すのを待っている間に neko が担当の優先度を変えたら、
// 待つのをやめて、新しい優先度で開き直すことを確認する (設計書 5.7、#2664)。新しい優先度なら、チューナーを確保できるかもしれない。
// 開き直す間隔も、最初に戻す。
func TestTimeshiftRecorderReopensWhenPriorityChangesWhileWaiting(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// down は、チューナーサーバーがストリームを開かせないかどうか。偽なら、開いたストリームがすぐに切れる。
		down bool
		from int32
		to   int32
	}{
		{name: "開けずに待っている間に優先度が上がる", down: true, from: timeshift.Priority, to: timeshift.WatchPriority},
		{name: "開けずに待っている間に優先度が下がる", down: true, from: timeshift.WatchPriority, to: timeshift.Priority},
		{name: "切れて待っている間に優先度が上がる", down: false, from: timeshift.Priority, to: timeshift.WatchPriority},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newRecorderEnv(t)
			tuner := newFakeTuner(e.clk, true)
			tuner.down.Store(tt.down)
			logs := &countingHandler{}
			recorder := timeshift.NewRecorder(e.pool, e.clk, tuner, e.store, slog.New(logs), &timeshift.RecorderOptions{
				ChunkDuration: 5 * time.Minute, Backoff: nil, Tick: testTick, Peers: nil, SpliceTimeout: 0,
			})
			session(t, recorder, e.assignWithPriority(t, false, tt.from))
			// 2 回続けて失敗させ、次に待つ間隔を 20 秒まで延ばしておく。
			require.Eventually(t, func() bool { return len(tuner.openTimes()) == 1 }, waitTimeout, time.Millisecond)
			e.clk.Advance(5 * time.Second)
			// 開いた直後に優先度を変えると、録画がストリームの切断を処理する前に見張りが変化に気づき、間隔を待たずに開き直すことがある。
			// 見張りが止まった後に出るログを待ってから変える。
			require.Eventually(t, func() bool {
				return logs.count("failed to open the service stream; retrying")+logs.count("the timeshift stream was interrupted; reconnecting") == 2
			}, waitTimeout, time.Millisecond)
			require.Len(t, tuner.openTimes(), 2)

			e.setPriority(t, tt.to)

			// 時計を進めていないので、間隔 (10 秒) を待つなら、開き直さない。
			require.Eventually(t, func() bool { return len(tuner.openTimes()) == 3 }, waitTimeout, time.Millisecond)
			assert.Equal(t, []tunerserver.StreamOptions{
				{Decode: true, Priority: int(tt.from)}, {Decode: true, Priority: int(tt.from)}, {Decode: true, Priority: int(tt.to)},
			}, tuner.openOptions())

			// 新しい優先度でも失敗したら、最初の間隔 (5 秒) から待ち直す。
			e.clk.Advance(4 * time.Second)
			time.Sleep(20 * testTick)
			require.Len(t, tuner.openTimes(), 3, "reopened before the first interval")
			e.clk.Advance(time.Second)
			require.Eventually(t, func() bool { return len(tuner.openTimes()) == 4 }, waitTimeout, time.Millisecond)
		})
	}
}

// TestTimeshiftRecorderResetsBackoffAfterReprioritized は、チャンクの長さ以上録れた後に、優先度が変わって開き直したときも、
// 開き直す間隔を最初に戻すことを確認する (設計書 5.7、#2664)。戻さないと、開き直した後に切れたとき、前の失敗の分まで長く待つ。
func TestTimeshiftRecorderResetsBackoffAfterReprioritized(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	tuner := newFakeTuner(e.clk, false)
	tuner.down.Store(true)
	session(t, e.newRecorder(tuner), e.assignWithPriority(t, false, timeshift.WatchPriority))
	// 2 回続けて開けず、次に待つ間隔が 20 秒まで延びたところで、開けるようになる。
	require.Eventually(t, func() bool { return len(tuner.openTimes()) == 1 }, waitTimeout, time.Millisecond)
	e.clk.Advance(5 * time.Second)
	require.Eventually(t, func() bool { return len(tuner.openTimes()) == 2 }, waitTimeout, time.Millisecond)
	tuner.down.Store(false)
	e.clk.Advance(10 * time.Second)
	require.Eventually(t, func() bool { return len(tuner.openTimes()) == 3 }, waitTimeout, time.Millisecond)
	// チャンクの長さだけ録れてから、優先度が変わる。
	tuner.next(t, nullPackets(1))
	e.clk.Advance(5 * time.Minute)
	e.setPriority(t, timeshift.Priority)
	require.Eventually(t, func() bool { return len(tuner.openTimes()) == 4 }, waitTimeout, time.Millisecond)

	// 開き直したストリームが切れ、開けなくなる。
	tuner.cut()

	e.clk.Advance(4 * time.Second)
	time.Sleep(20 * testTick)
	require.Len(t, tuner.openTimes(), 4, "reopened before the first interval")
	e.clk.Advance(time.Second)
	require.Eventually(t, func() bool { return len(tuner.openTimes()) == 5 }, waitTimeout, time.Millisecond, "did not reopen after the first interval")
}

// TestTimeshiftRecorderWaitsForNextSecondToReopen は、最後のチャンクを始めたのと同じ秒には、ストリームが切れても開き直さないことを
// 確認する (設計書 5.7、#2664)。同じ秒に次のチャンクを始めると、名前が重なって作れない。
func TestTimeshiftRecorderWaitsForNextSecondToReopen(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	tuner := newFakeTuner(e.clk, false)
	session(t, e.newRecorder(tuner), e.assignWithPriority(t, false, timeshift.WatchPriority))
	tuner.next(t, nullPackets(1))
	// チャンクの長さだけ録ってから、次のチャンクに切り替える。開いてからは、つなぎ直しの最初の間隔 (5 秒) より長く経っている。
	e.clk.Advance(5 * time.Minute)
	tuner.next(t, nullPackets(1))
	require.Len(t, chunks(t, e), 2)

	// 切り替えたチャンクと同じ秒に切れる。
	tuner.cut()

	time.Sleep(20 * testTick)
	require.Len(t, tuner.openTimes(), 1, "reopened within the second of the last chunk")
	e.clk.Advance(time.Second)
	require.Eventually(t, func() bool { return len(tuner.openTimes()) == 2 }, waitTimeout, time.Millisecond)
	assert.Equal(t, timeshift.WatchPriority, tuner.openOptions()[1].Priority)
}

// countingOpener は、inner でストリームを開き、開けた回数を数える。
type countingOpener struct {
	inner  recording.StreamOpener
	opened atomic.Int64
}

var _ recording.StreamOpener = new(countingOpener)

func (o *countingOpener) OpenServiceStream(ctx context.Context, serviceID int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	stream, err := o.inner.OpenServiceStream(ctx, serviceID, opts)
	if err == nil {
		o.opened.Add(1)
	}

	return stream, err
}

// TestTimeshiftRecorderTunerTakeover は、タイムシフトのストリームが持つチューナーを、どの優先度の利用者が奪えるかを、
// チューナーの奪い合いを再現する偽チューナーサーバーで確認する (設計書 1.6、#2664)。
// 視聴している間だけ録るタイムシフトは、配信を流している間は、録画と競合した録画には譲り、ほかの視聴と EPG の収集には譲らない。
// 配信を流し終えて neko が優先度を下げたら、視聴に譲る。チャンネルを替えたときに、前のサービスのタイムシフトが、次のサービスの視聴を妨げない。
// 常に録るタイムシフトは、今までどおり視聴にも譲る。
// 地上波のチューナー 2 本のうち、1 本を録画が、もう 1 本をタイムシフトが使っている状態で、3 つ目のチャンネルを開く。
func TestTimeshiftRecorderTunerTakeover(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		timeshift int32
		// left は、ストリームを開いた後に、配信を流し終えて、neko が担当の優先度を常に録るものに下げるかどうか。
		left      bool
		contender int
		wantTaken bool
	}{
		{name: "視聴している間だけ録るタイムシフトは、録画に譲る", timeshift: timeshift.WatchPriority, left: false, contender: 2, wantTaken: true},
		{name: "視聴している間だけ録るタイムシフトは、競合した録画に譲る", timeshift: timeshift.WatchPriority, left: false, contender: 1, wantTaken: true},
		{name: "視聴している間だけ録るタイムシフトは、ほかの視聴に譲らない", timeshift: timeshift.WatchPriority, left: false, contender: 0, wantTaken: false},
		{name: "視聴している間だけ録るタイムシフトは、EPG の収集に譲らない", timeshift: timeshift.WatchPriority, left: false, contender: -1, wantTaken: false},
		{name: "配信を流し終えたサービスのタイムシフトは、次のサービスの視聴に譲る", timeshift: timeshift.WatchPriority, left: true, contender: 0, wantTaken: true},
		{name: "常に録るタイムシフトは、録画に譲る", timeshift: timeshift.Priority, left: false, contender: 2, wantTaken: true},
		{name: "常に録るタイムシフトは、競合した録画に譲る", timeshift: timeshift.Priority, left: false, contender: 1, wantTaken: true},
		{name: "常に録るタイムシフトは、視聴に譲る", timeshift: timeshift.Priority, left: false, contender: 0, wantTaken: true},
		{name: "常に録るタイムシフトは、EPG の収集に譲らない", timeshift: timeshift.Priority, left: false, contender: -1, wantTaken: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newRecorderEnv(t)
			server := httptest.NewServer(faketuner.New(faketuner.DefaultOptions(testNow(), nil)))
			t.Cleanup(server.Close)
			client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
			require.NoError(t, err)

			recordingStream, err := client.OpenServiceStream(t.Context(), grService(1), &tunerserver.StreamOptions{Decode: true, Priority: 2})
			require.NoError(t, err)
			t.Cleanup(func() { _ = recordingStream.Close() })
			opener := &countingOpener{inner: client, opened: atomic.Int64{}}
			session(t, e.newRecorder(opener), e.assignWithPriority(t, false, tt.timeshift))
			require.Eventually(t, func() bool { return opener.opened.Load() == 1 }, waitTimeout, time.Millisecond)
			if tt.left {
				// 下げる前は、視聴に譲らない。下げたら、mikan が新しい優先度でストリームを開き直す。
				_, err := client.OpenServiceStream(t.Context(), grService(2), &tunerserver.StreamOptions{Decode: true, Priority: 0})
				require.ErrorIs(t, err, tunerserver.ErrTunerUnavailable)
				e.setPriority(t, timeshift.Priority)
				// チャンクを始めた秒のうちは開き直さないので、時計を次の秒に進める。
				e.clk.Advance(time.Second)
				require.Eventually(t, func() bool { return opener.opened.Load() == 2 }, waitTimeout, time.Millisecond)
			}

			open := func() (io.ReadCloser, error) {
				return client.OpenServiceStream(context.WithoutCancel(t.Context()), grService(2), &tunerserver.StreamOptions{Decode: true, Priority: tt.contender})
			}
			if tt.left {
				// チューナーサーバーが、閉じた前のストリームを利用者から外すまでは、チューナーの優先度が下がらないので、少し待つ。
				require.Eventually(t, func() bool {
					contender, err := open()
					if err != nil {
						return false
					}

					return contender.Close() == nil
				}, waitTimeout, 10*time.Millisecond)

				return
			}
			contender, err := open()
			if !tt.wantTaken {
				require.ErrorIs(t, err, tunerserver.ErrTunerUnavailable)

				return
			}
			require.NoError(t, err)
			require.NoError(t, contender.Close())
		})
	}
}

// TestTimeshiftRecorderRecordsPrograms は、EIT[p/f] の放送中の番組が替わった時刻を、timeshift_programs に記録することを確認する。
// 番組名は programs から引き、なければ空にする。
func TestTimeshiftRecorderRecordsPrograms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// unreachable は、番組が替わる間、DB に届かないかどうか。届くようになってから、同じ順で記録する (#1073)。
		unreachable bool
	}{
		{name: "database reachable", unreachable: false},
		{name: "database unreachable", unreachable: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newRecorderEnv(t)
			db := databasetest.NewSwitch(t, e.pool)
			tuner := newFakeTuner(e.clk, false)
			start := e.clk.Now()
			_, done := session(t, e.newRecorderOn(db.Pool, tuner, nil), e.assign(t, false))

			// 偽チューナーサーバーの EPG では、12:00 から eventId 3、12:30 から eventId 4 を放送する。eventId 9999 は EPG にない。
			cc := byte(0)
			tuner.next(t, eitPFPackets(&cc, 3, 4))
			if tt.unreachable {
				db.Down()
			}
			e.clk.Advance(time.Minute)
			// 同じ番組のままなら、行を足さない。
			tuner.next(t, eitPFPackets(&cc, 3, 4))
			e.clk.Advance(time.Minute)
			tuner.next(t, eitPFPackets(&cc, 4, 5))
			e.clk.Advance(time.Minute)
			tuner.next(t, eitPFPackets(&cc, 9999, 5))
			db.Up()

			want := []programRow{
				{eventID: 3, name: "こたつテスト1 テスト番組 3", startedAt: start, endedAt: new(start.Add(2 * time.Minute))},
				{eventID: 4, name: "こたつテスト1 テスト番組 4", startedAt: start.Add(2 * time.Minute), endedAt: new(start.Add(3 * time.Minute))},
				{eventID: 9999, name: "", startedAt: start.Add(3 * time.Minute), endedAt: nil},
			}
			require.Eventually(t, func() bool {
				return len(programs(t, e)) == len(want)
			}, waitTimeout, 10*time.Millisecond)
			got := programs(t, e)
			for i := range want {
				assert.Equal(t, want[i].eventID, got[i].eventID, "program %d", i)
				assert.Equal(t, want[i].name, got[i].name, "program %d", i)
				assert.True(t, want[i].startedAt.Equal(got[i].startedAt), "program %d started at %s", i, got[i].startedAt)
				if want[i].endedAt == nil {
					assert.Nil(t, got[i].endedAt, "program %d", i)

					continue
				}
				require.NotNil(t, got[i].endedAt, "program %d", i)
				assert.True(t, want[i].endedAt.Equal(*got[i].endedAt), "program %d ended at %s", i, *got[i].endedAt)
			}
			select {
			case err := <-done:
				require.FailNow(t, "the session returned while streaming", "%v", err)
			default:
			}
		})
	}
}

// TestTimeshiftRecorderDiscardsDeferredRecordsAfterTakeover は、DB に届かない間に持っていた記録を、DB が戻ったときに
// ほかの mikan が担当を取っていたら書かないことを確認する (#1073)。新しい mikan の記録を、古い記録で上書きしない。
func TestTimeshiftRecorderDiscardsDeferredRecordsAfterTakeover(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	db := databasetest.NewSwitch(t, e.pool)
	tuner := newFakeTuner(e.clk, false)
	assignment := e.assign(t, false)
	_, _ = session(t, e.newRecorderOn(db.Pool, tuner, nil), assignment)

	cc := byte(0)
	tuner.next(t, eitPFPackets(&cc, 3, 4))
	db.Down()
	e.clk.Advance(time.Minute)
	tuner.next(t, eitPFPackets(&cc, 4, 5))
	// DB に届かない間に、ほかの mikan が担当を取った。
	_, err := e.pool.Exec(t.Context(), "UPDATE timeshift_assignments SET generation = generation + 1 WHERE id = $1", assignment.ID)
	require.NoError(t, err)
	db.Up()
	time.Sleep(20 * testTick)

	got := programs(t, e)
	require.Len(t, got, 1, "the deferred program change is not written")
	assert.Equal(t, int64(3), got[0].eventID)
	assert.Nil(t, got[0].endedAt)
}

// TestTimeshiftRecorderRemovesChunksWhoseRecordsAreDiscarded は、DB に届かない間に作ったチャンクの記録を、
// DB が戻ったときに担当の行が消えていたので破棄したら、そのチャンクのファイルも消すことを確認する (#1722)。
// DB に記録のないチャンクは、破棄のジョブも、DB にないファイルの探索も見ないので、残すと誰にも消されない。
func TestTimeshiftRecorderRemovesChunksWhoseRecordsAreDiscarded(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	db := databasetest.NewSwitch(t, e.pool)
	tuner := newFakeTuner(e.clk, false)
	assignment := e.assign(t, false)
	_, _ = session(t, e.newRecorderOn(db.Pool, tuner, nil), assignment)

	tuner.next(t, nullPackets(10))
	require.Eventually(t, func() bool { return len(chunks(t, e)) == 1 }, waitTimeout, 10*time.Millisecond)
	db.Down()
	// チャンクは 5 分ごとに替わる。DB に届かない間に、2 つ目のチャンクを作る。
	for range 6 {
		e.clk.Advance(time.Minute)
		tuner.next(t, nullPackets(10))
	}
	require.Eventually(t, func() bool { return len(chunkFiles(t, e)) == 2 }, waitTimeout, 10*time.Millisecond)
	// DB に届かない間に、neko がタイムシフトを止めた。
	_, err := e.pool.Exec(t.Context(), "DELETE FROM timeshift_assignments WHERE id = $1", assignment.ID)
	require.NoError(t, err)
	db.Up()

	require.Eventually(t, func() bool { return len(chunkFiles(t, e)) == 1 }, waitTimeout, 10*time.Millisecond,
		"the chunk whose record was discarded is removed")
	got := chunks(t, e)
	require.Len(t, got, 1)
	assert.Equal(t, []string{got[0].path}, chunkFiles(t, e), "the recorded chunk is kept")
}

// TestTimeshiftRecorderRemovesChunkWhenRecordFails は、チャンクの記録が一時的でない DB のエラーで失敗したら、
// チャンクのファイルとインデックスのディレクトリを消し、何も残さないことを確認する (#2311)。
func TestTimeshiftRecorderRemovesChunkWhenRecordFails(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	// 制約の違反のような、一時的でないエラーで、チャンクの記録を拒む。
	_, err := e.pool.Exec(t.Context(), `
CREATE FUNCTION reject_timeshift_chunk() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	RAISE EXCEPTION 'rejected by the test' USING ERRCODE = 'check_violation';
END
$$;
CREATE TRIGGER reject_timeshift_chunk BEFORE INSERT ON timeshift_chunks FOR EACH ROW EXECUTE FUNCTION reject_timeshift_chunk();
`)
	require.NoError(t, err)
	tuner := newFakeTuner(e.clk, false)
	_, done := session(t, e.newRecorder(tuner), e.assign(t, false))
	// チャンクを記録できずにストリームを閉じるので、次の読み込みは待たない。
	select {
	case tuner.chunks <- &streamChunk{data: nullPackets(10), taken: make(chan int64, 1)}:
	case <-time.After(waitTimeout):
		require.FailNow(t, "the recorder did not read the stream")
	}
	// 開き直すまで待てば、記録に失敗したチャンクの後始末は済んでいる。開き直したストリームには何も流さない。
	e.clk.Advance(5 * time.Second)
	require.Eventually(t, func() bool { return len(tuner.openTimes()) == 2 }, waitTimeout, time.Millisecond)
	select {
	case err := <-done:
		require.FailNow(t, "the session returned", "%v", err)
	default:
	}

	assert.Empty(t, chunks(t, e))
	assert.Empty(t, dirEntries(t, e.dir), "no chunk file or service directory is left")
	assert.Empty(t, dirEntries(t, e.dataDir), "no index directory is left")
}

// dirEntries は、dir の下にあるファイルとディレクトリの相対パスを返す。
func dirEntries(t *testing.T, dir string) []string {
	t.Helper()

	entries := []string{}
	require.NoError(t, filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		entries = append(entries, filepath.ToSlash(rel))

		return err
	}))

	return entries
}

// chunkFiles は、タイムシフトのディレクトリにあるチャンクのファイルの相対パスを返す。
func chunkFiles(t *testing.T, e *recorderEnv) []string {
	t.Helper()

	files := []string{}
	require.NoError(t, filepath.WalkDir(e.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(p) != ".m2ts" {
			return err
		}
		rel, err := filepath.Rel(e.dir, p)
		files = append(files, filepath.ToSlash(rel))

		return err
	}))

	return files
}

// TestTimeshiftRecorderLogsUnreachableOnce は、DB に届かない間、担当の行を確認できないことを、毎回ではなく 1 度だけログに残すことを確認する (#1073)。
func TestTimeshiftRecorderLogsUnreachableOnce(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	db := databasetest.NewSwitch(t, e.pool)
	tuner := newFakeTuner(e.clk, false)
	logs := &countingHandler{}
	recorder := timeshift.NewRecorder(db.Pool, e.clk, tuner, e.store, slog.New(logs), &timeshift.RecorderOptions{
		ChunkDuration: 5 * time.Minute, Backoff: nil, Tick: testTick, Peers: nil, SpliceTimeout: 0,
	})
	_, _ = session(t, recorder, e.assign(t, false))
	tuner.next(t, nullPackets(10))
	db.Down()
	time.Sleep(30 * testTick)
	db.Up()

	assert.LessOrEqual(t, logs.count("failed to check the timeshift assignment"), 1)
}

// countingHandler は、ログのメッセージの数を数える slog.Handler。
type countingHandler struct {
	mu       sync.Mutex
	messages map[string]int
}

func (h *countingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *countingHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.messages == nil {
		h.messages = map[string]int{}
	}
	h.messages[r.Message]++

	return nil
}

func (h *countingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *countingHandler) WithGroup(string) slog.Handler { return h }

func (h *countingHandler) count(message string) int {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.messages[message]
}

// TestTimeshiftRecorderClosesChunkOnStop は、Session を止めると、書きかけのチャンクを閉じて返ることを確認する。
// 止めても番組は放送中のままなので、番組は閉じない。
func TestTimeshiftRecorderClosesChunkOnStop(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	tuner := newFakeTuner(e.clk, false)
	start := e.clk.Now()
	cancel, done := session(t, e.newRecorder(tuner), e.assign(t, false))
	cc := byte(0)
	tuner.next(t, eitPFPackets(&cc, 3, 4))
	e.clk.Advance(time.Minute)
	tuner.next(t, nullPackets(10))

	cancel(recording.ErrStopped)
	require.ErrorIs(t, wait(t, done), recording.ErrStopped)

	got := chunks(t, e)
	require.Len(t, got, 1)
	require.NotNil(t, got[0].endedAt)
	assert.True(t, start.Add(time.Minute).Equal(*got[0].endedAt))
	info, err := os.Stat(filepath.Join(e.dir, got[0].path))
	require.NoError(t, err)
	assert.Equal(t, info.Size(), got[0].size)
	assert.Equal(t, int64(12*188), got[0].size)
	gotPrograms := programs(t, e)
	require.Len(t, gotPrograms, 1)
	assert.Nil(t, gotPrograms[0].endedAt)
}

// TestTimeshiftRecorderStopsWhenAssignmentDeleted は、neko が担当の行を消したら (チューナーを予約に渡すとき)、
// ストリームを閉じ、チャンクと番組を閉じて返ることを確認する (設計書 5.7)。
func TestTimeshiftRecorderStopsWhenAssignmentDeleted(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	tuner := newFakeTuner(e.clk, false)
	start := e.clk.Now()
	_, done := session(t, e.newRecorder(tuner), e.assign(t, false))
	cc := byte(0)
	tuner.next(t, eitPFPackets(&cc, 3, 4))
	e.clk.Advance(time.Minute)

	_, err := e.q.DeleteTimeshiftAssignment(t.Context(), grService(0))
	require.NoError(t, err)
	require.NoError(t, wait(t, done))

	got := chunks(t, e)
	require.Len(t, got, 1)
	require.NotNil(t, got[0].endedAt)
	assert.True(t, start.Add(time.Minute).Equal(*got[0].endedAt))
	gotPrograms := programs(t, e)
	require.Len(t, gotPrograms, 1)
	require.NotNil(t, gotPrograms[0].endedAt)
	assert.True(t, start.Add(time.Minute).Equal(*gotPrograms[0].endedAt))
}

// TestTimeshiftRecorderStopsWhenAssignmentDeletedWhileCut は、ストリームが切れて開き直せない間に担当の行が消えたら、
// 放送中の番組を、今ではなく、録れていた最後の時刻 (最後のチャンクの終わり) で閉じることを確認する (#1414)。
// 今で閉じると、録れていない時間まで番組に含め、再生の長さが延びる。
func TestTimeshiftRecorderStopsWhenAssignmentDeletedWhileCut(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	tuner := newFakeTuner(e.clk, false)
	start := e.clk.Now()
	_, done := session(t, e.newRecorder(tuner), e.assign(t, false))
	cc := byte(0)
	tuner.next(t, eitPFPackets(&cc, 3, 4))
	e.clk.Advance(time.Minute)
	tuner.cut()
	require.Eventually(t, func() bool {
		got := chunks(t, e)

		return len(got) == 1 && got[0].endedAt != nil
	}, waitTimeout, time.Millisecond)
	// 開き直せないまま、10 分経つ。
	e.clk.Advance(10 * time.Minute)

	_, err := e.q.DeleteTimeshiftAssignment(t.Context(), grService(0))
	require.NoError(t, err)
	require.NoError(t, wait(t, done))

	gotPrograms := programs(t, e)
	require.Len(t, gotPrograms, 1)
	require.NotNil(t, gotPrograms[0].endedAt)
	assert.True(t, start.Add(time.Minute).Equal(*gotPrograms[0].endedAt), "the program ended at %s", *gotPrograms[0].endedAt)
}

// TestTimeshiftRecorderProgramAfterCut は、ストリームが切れている間に番組が替わり、次の番組の途中で開き直したら、
// 次の番組を頭から録れていないものとすることを確認する (設計書 5.7)。すぐに開き直せたら、頭から録れたものとする。
func TestTimeshiftRecorderProgramAfterCut(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// down は、切れてすぐには開き直せないかどうか。
		down bool
		// gap は、ストリームが切れてから、開き直したストリームの最初のデータが届くまでの時間。
		gap           time.Duration
		wantFromStart bool
	}{
		{name: "長く切れた後に開き直した", down: true, gap: 40 * time.Minute, wantFromStart: false},
		{name: "すぐに開き直した", down: false, gap: 5 * time.Second, wantFromStart: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newRecorderEnv(t)
			e.configure(t, 0)
			tuner := newFakeTuner(e.clk, false)
			start := e.clk.Now()
			session(t, e.newRecorder(tuner), e.assign(t, false))
			cc := byte(0)
			tuner.next(t, eitPFPackets(&cc, 3, 4))
			e.clk.Advance(time.Minute)
			if tt.down {
				tuner.cut()
			} else {
				tuner.interrupt()
			}
			// 切れたら、待たずに 1 度は開き直す。
			require.Eventually(t, func() bool { return len(tuner.openTimes()) == 2 }, waitTimeout, time.Millisecond)

			tuner.down.Store(false)
			e.clk.Advance(tt.gap)
			// EIT[p/f] は繰り返し送られるので、開き直した最初のデータより遅れて届く。
			tuner.next(t, nullPackets(4))
			e.clk.Advance(3 * time.Second)
			cc = 0
			tuner.next(t, eitPFPackets(&cc, 4, 5))
			e.clk.Advance(time.Minute)

			got, err := timeshift.PlayablePrograms(t.Context(), e.pool, grService(0), e.clk.Now())
			require.NoError(t, err)
			require.Len(t, got, 2)
			// 切れている間は、前の番組の途切れた区間になる。
			reopened := start.Add(time.Minute + tt.gap)
			require.Len(t, got[0].Gaps, 1)
			assert.True(t, start.Add(time.Minute).Equal(got[0].Gaps[0].From), "the gap starts at %s", got[0].Gaps[0].From)
			assert.True(t, reopened.Equal(got[0].Gaps[0].To), "the gap ends at %s", got[0].Gaps[0].To)
			assert.Equal(t, int64(4), got[1].EventID)
			assert.True(t, reopened.Add(3*time.Second).Equal(got[1].StartedAt), "the program started at %s", got[1].StartedAt)
			assert.Equal(t, tt.wantFromStart, got[1].FromStart)
		})
	}
}

// TestTimeshiftRecorderStopsWithoutChunks は、引き継いでからチャンクを書かないまま担当の行が消えたら、
// 放送中の番組を、サービスのチャンクの最後の終わりで閉じることを確認する (#1414)。
func TestTimeshiftRecorderStopsWithoutChunks(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	// 前の mikan が、10 分前から 2 分前まで録り、番組を 9 分前から放送中のまま残した。
	now := e.clk.Now()
	chunkID := id.New()
	require.NoError(t, e.q.InsertTimeshiftChunk(t.Context(), sqlc.InsertTimeshiftChunkParams{
		ID: chunkID, ServiceID: grService(0), Path: "chunk.m2ts", Size: 0, StartedAt: now.Add(-10 * time.Minute), Now: now.Add(-10 * time.Minute),
	}))
	_, err := e.q.CloseTimeshiftChunk(t.Context(), sqlc.CloseTimeshiftChunkParams{ID: chunkID, Size: 0, EndedAt: new(now.Add(-2 * time.Minute))})
	require.NoError(t, err)
	require.NoError(t, e.q.StartTimeshiftProgram(t.Context(), sqlc.StartTimeshiftProgramParams{
		ServiceID: grService(0), StartedAt: now.Add(-9 * time.Minute), EventID: 3, Name: "番組",
	}))
	// 引き継いだので、後始末をせず、ストリームはすぐに切れる。
	_, done := session(t, e.newRecorder(newFakeTuner(e.clk, true)), e.assign(t, true))

	_, err = e.q.DeleteTimeshiftAssignment(t.Context(), grService(0))
	require.NoError(t, err)
	require.NoError(t, wait(t, done))

	gotPrograms := programs(t, e)
	require.Len(t, gotPrograms, 1)
	require.NotNil(t, gotPrograms[0].endedAt)
	assert.True(t, now.Add(-2*time.Minute).Equal(*gotPrograms[0].endedAt), "the program ended at %s", *gotPrograms[0].endedAt)
}

// TestTimeshiftRecorderClosesStaleChunks は、担当を取ったときに、落ちた mikan が残した書きかけのチャンクを、ファイルの大きさと
// 最後に書き込んだ時刻で閉じ、放送中のままの番組を、チャンクの最後の終わりで閉じることを確認する。落ちてから今までは、バッファの穴になる。
// 止まる mikan から引き継いだときは、古い mikan がまだ書いているので、閉じない。
func TestTimeshiftRecorderClosesStaleChunks(t *testing.T) {
	t.Parallel()

	const stalePackets = 5
	tests := []struct {
		name       string
		handedOver bool
		// writeFile は、落ちた mikan のチャンクのファイルを、ディスクに残すかどうか。
		writeFile  bool
		wantClosed bool
		wantSize   int64
		// wantEnd は、チャンクと番組を閉じた時刻の、チャンクの開始からの長さ。
		wantEnd time.Duration
	}{
		{name: "落ちた mikan の代わり", handedOver: false, writeFile: true, wantClosed: true, wantSize: stalePackets * 188, wantEnd: 3 * time.Minute},
		// ファイルを読めなければ、書き始めた時刻で閉じる。
		{name: "ファイルがない", handedOver: false, writeFile: false, wantClosed: true, wantSize: 0, wantEnd: 0},
		{name: "引き継ぎ", handedOver: true, writeFile: true, wantClosed: false, wantSize: 0, wantEnd: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newRecorderEnv(t)
			staleStart := e.clk.Now().Add(-10 * time.Minute)
			staleID := id.New()
			stalePath := chunkPath(grService(0), staleStart)
			require.NoError(t, e.q.InsertTimeshiftChunk(t.Context(), sqlc.InsertTimeshiftChunkParams{
				ID: staleID, ServiceID: grService(0), Path: stalePath, Size: 0, StartedAt: staleStart, Now: staleStart,
			}))
			if tt.writeFile {
				// 落ちた mikan は、チャンクを始めて 3 分後まで書いていた。
				file := filepath.Join(e.dir, stalePath)
				require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
				require.NoError(t, os.WriteFile(file, nullPackets(stalePackets), 0o600))
				lastWrite := staleStart.Add(3 * time.Minute)
				require.NoError(t, os.Chtimes(file, lastWrite, lastWrite))
			}
			require.NoError(t, e.q.StartTimeshiftProgram(t.Context(), sqlc.StartTimeshiftProgramParams{
				ServiceID: grService(0), StartedAt: staleStart, EventID: 3, Name: "こたつテスト1 テスト番組 3",
			}))
			tuner := newFakeTuner(e.clk, false)
			_, done := session(t, e.newRecorder(tuner), e.assign(t, tt.handedOver))
			// 同じ番組を読む。引き継いだなら、前の mikan の行の続きとして扱う。
			cc := byte(0)
			tuner.next(t, eitPFPackets(&cc, 3, 4))

			got := chunks(t, e)
			require.Len(t, got, 2)
			assert.Equal(t, staleID, got[0].id)
			gotPrograms := programs(t, e)
			if tt.wantClosed {
				wantEnd := staleStart.Add(tt.wantEnd)
				require.NotNil(t, got[0].endedAt)
				assert.True(t, wantEnd.Equal(*got[0].endedAt), "the stale chunk ended at %s", *got[0].endedAt)
				assert.Equal(t, tt.wantSize, got[0].size)
				// 閉じた番組と、読み直した番組の 2 行になる。間は、録れていない穴になる。
				require.Len(t, gotPrograms, 2)
				require.NotNil(t, gotPrograms[0].endedAt)
				assert.True(t, wantEnd.Equal(*gotPrograms[0].endedAt), "the stale program ended at %s", *gotPrograms[0].endedAt)
				assert.True(t, e.clk.Now().Equal(gotPrograms[1].startedAt))
				assert.Nil(t, gotPrograms[1].endedAt)
			} else {
				assert.Nil(t, got[0].endedAt)
				require.Len(t, gotPrograms, 1)
				assert.Nil(t, gotPrograms[0].endedAt)
			}
			select {
			case err := <-done:
				require.FailNow(t, "the session returned while streaming", "%v", err)
			default:
			}
		})
	}
}

// TestTimeshiftRecorderReleasesWhenUnwritable は、タイムシフトのディレクトリにチャンクを作れないとき、ほかに mikan がいれば、
// 担当を手放すために ErrRecorderUnavailable を返し、いなければ、開き直してやり直すことを確認する (#524)。
func TestTimeshiftRecorderReleasesWhenUnwritable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		peers        int
		wantReleased bool
	}{
		{name: "ほかに mikan がいる", peers: 1, wantReleased: true},
		{name: "ほかに mikan がいない", peers: 0, wantReleased: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newRecorderEnv(t)
			// タイムシフトのディレクトリが、マウントが外れるなどして、ディレクトリでなくなった。
			require.NoError(t, os.RemoveAll(e.dir))
			require.NoError(t, os.WriteFile(e.dir, nil, 0o600))
			tuner := newFakeTuner(e.clk, false)
			recorder := e.newRecorderWithPeers(tuner, func(context.Context) (int, error) { return tt.peers, nil })
			_, done := session(t, recorder, e.assign(t, false))
			// チャンクを作れずにストリームを閉じるので、次の読み込みは待たない。
			select {
			case tuner.chunks <- &streamChunk{data: nullPackets(10), taken: make(chan int64, 1)}:
			case <-time.After(waitTimeout):
				require.FailNow(t, "the recorder did not read the stream")
			}

			if tt.wantReleased {
				require.ErrorIs(t, wait(t, done), recording.ErrRecorderUnavailable)
				assert.Len(t, tuner.openTimes(), 1)
			} else {
				e.clk.Advance(5 * time.Second)
				require.Eventually(t, func() bool { return len(tuner.openTimes()) == 2 }, waitTimeout, time.Millisecond)
				select {
				case err := <-done:
					require.FailNow(t, "the session returned", "%v", err)
				default:
				}
			}
			assert.Empty(t, chunks(t, e))
		})
	}
}

// panicTuner は、ストリームを開くとき (atOpen) か、data を流した後の読み込みで panic するモックのチューナーサーバー。
type panicTuner struct {
	atOpen bool
	data   []byte
}

var _ recording.StreamOpener = new(panicTuner)

func (p *panicTuner) OpenServiceStream(context.Context, int64, *tunerserver.StreamOptions) (io.ReadCloser, error) {
	if p.atOpen {
		panic("the tuner exploded on open")
	}

	return &panicStream{data: p.data, read: false}, nil
}

// panicStream は、最初の読み込みで data を返し、次の読み込みで panic するストリーム。
type panicStream struct {
	data []byte
	read bool
}

func (s *panicStream) Read(p []byte) (int, error) {
	if s.read {
		panic("the tuner exploded while streaming")
	}
	s.read = true

	return copy(p, s.data), nil
}

func (s *panicStream) Close() error { return nil }

// TestTimeshiftRecorderRecoversPanic は、タイムシフトの Session の中で panic しても、mikan を落とさず、
// スタックをログに残して、エラーとして返ることを確認する。書いていたチャンクは閉じる (#1055)。
func TestTimeshiftRecorderRecoversPanic(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		atOpen     bool
		wantChunks int
	}{
		{name: "ストリームを開くときの panic", atOpen: true, wantChunks: 0},
		{name: "書いている途中の panic では、チャンクを閉じる", atOpen: false, wantChunks: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newRecorderEnv(t)
			var logs bytes.Buffer
			recorder := timeshift.NewRecorder(e.pool, e.clk, &panicTuner{atOpen: tt.atOpen, data: nullPackets(10)}, e.store,
				slog.New(slog.NewTextHandler(&logs, nil)), &timeshift.RecorderOptions{ChunkDuration: 5 * time.Minute, Backoff: nil, Tick: testTick, Peers: nil, SpliceTimeout: 0})
			_, done := session(t, recorder, e.assign(t, false))

			err := wait(t, done)
			require.ErrorContains(t, err, "panicked")
			assert.Contains(t, logs.String(), "the timeshift session panicked")
			assert.Contains(t, logs.String(), "the tuner exploded")
			assert.Contains(t, logs.String(), "goroutine", "the stack is logged")
			got := chunks(t, e)
			require.Len(t, got, tt.wantChunks)
			for _, c := range got {
				require.NotNil(t, c.endedAt, "the chunk is closed")
				assert.Equal(t, int64(10*188), c.size)
			}
		})
	}
}
