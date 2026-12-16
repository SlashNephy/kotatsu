package kyusu_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/lib/sharedfile"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
	"github.com/SlashNephy/kotatsu/internal/web/kyusuapi"
)

const (
	// keyMaterial は、テストのアプリの秘密キー。
	keyMaterial = "kotatsu-kyusu-test-application-key-0123456789"
	// livePath は、「こたつテスト1」を 360p で見るときのパス。
	livePath = kyusu.LivePathPrefix + "3273601024/360p/1/"
	// shortPlaylist は、セグメントが 2 本しか載っていないプレイリスト。kyusu はこれを視聴者に返さない (#2537)。
	shortPlaylist = "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2.0,\nsegment00000.ts\n#EXTINF:2.0,\nsegment00001.ts\n"
	// fakePlaylist は、fakeEncoder が書くプレイリスト。kyusu が返し始める 3 本のセグメントを載せる。
	fakePlaylist = shortPlaylist + "#EXTINF:2.0,\nsegment00002.ts\n"
)

// fakeEncoder は、セグメントを 1 つとプレイリストを書き、止められるまで待つ。起動した回数と、動いている数を数える。
// warmup があれば、閉じられるまで、プレイリストを書かずに待つ。stopDelay は、止められてから戻るまでの時間。
// filling があれば、先に shortPlaylist を書いて wroteShort を閉じ、filling が閉じられてから fakePlaylist を書く。
type fakeEncoder struct {
	runs atomic.Int32
	// audios は、起動されたときの音声を、起動した順に持つ。
	mu         sync.Mutex
	audios     []kyusu.Audio
	running    atomic.Int32
	warmup     chan struct{}
	stopDelay  time.Duration
	filling    chan struct{}
	wroteShort chan struct{}
}

func (e *fakeEncoder) Run(ctx context.Context, _ io.Reader, _ *kyusu.Preset, audio kyusu.Audio, dir string) error {
	e.runs.Add(1)
	e.mu.Lock()
	e.audios = append(e.audios, audio)
	e.mu.Unlock()
	e.running.Add(1)
	defer e.running.Add(-1)
	if e.warmup != nil {
		select {
		case <-e.warmup:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := writeFileAtomically(filepath.Join(dir, "segment00000.ts"), []byte{0x47}); err != nil {
		return err
	}
	if e.filling != nil {
		if err := writeFileAtomically(filepath.Join(dir, kyusu.PlaylistName), []byte(shortPlaylist)); err != nil {
			return err
		}
		close(e.wroteShort)
		select {
		case <-e.filling:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := writeFileAtomically(filepath.Join(dir, kyusu.PlaylistName), []byte(fakePlaylist)); err != nil {
		return err
	}
	<-ctx.Done()
	time.Sleep(e.stopDelay)

	return ctx.Err()
}

var _ kyusu.Encoder = new(fakeEncoder)

// writeFileAtomically は、一時ファイルに書いてから名前を変える。FFmpeg の hls_flags の temp_file と同じく、
// 書きかけのファイルを読ませない。os.WriteFile で直接書くと、作ったばかりの空のファイルを返してしまうことがある。
// プレイリストは kyusu が読み続けている間に置き換えるので、Windows でも置き換えられる sharedfile.Rename を使う (#2806)。
func writeFileAtomically(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}

	return sharedfile.Rename(tmp, path)
}

// fakeOpener は、空のストリームを開くか、決まったエラーを返す。
type fakeOpener struct {
	err error
}

func (o *fakeOpener) OpenServiceStream(context.Context, int64, *tunerserver.StreamOptions) (io.ReadCloser, error) {
	if o.err != nil {
		return nil, o.err
	}

	return io.NopCloser(strings.NewReader("")), nil
}

var _ kyusu.ServiceOpener = new(fakeOpener)

type liveFixture struct {
	live    *kyusu.Live
	clock   *clocktest.Fake
	server  *httptest.Server
	token   *kyusu.Token
	encoder *fakeEncoder
	workDir string
}

func newLiveFixture(t *testing.T, opener kyusu.ServiceOpener, encoder kyusu.Encoder) *liveFixture {
	t.Helper()

	return newLiveFixtureWithScramble(t, opener, encoder, nil)
}

// newLiveFixtureWithScramble は、newLiveFixture に加えて、スクランブルされたまま届くかを watcher で判定する (#1517)。nil なら判定しない。
func newLiveFixtureWithScramble(t *testing.T, opener kyusu.ServiceOpener, encoder kyusu.Encoder, watcher kyusu.ScrambleWatcher) *liveFixture {
	t.Helper()

	clk := clocktest.NewFake(time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC))
	workDir := t.TempDir()
	live, err := kyusu.NewLive(&kyusu.LiveOptions{
		Opener: opener, Encoder: encoder, WorkDir: workDir, Clock: clk, Logger: slog.New(slog.DiscardHandler), IdleTimeout: 0, MaxSessions: 0,
		Scramble: watcher,
	})
	require.NoError(t, err)
	token, err := kyusu.NewToken(keyMaterial)
	require.NoError(t, err)
	server := httptest.NewServer(kyusuapi.LiveHandler(slog.New(slog.DiscardHandler), live, token))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- live.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		assert.NoError(t, <-done)
	})
	fake, _ := encoder.(*fakeEncoder)

	return &liveFixture{live: live, clock: clk, server: server, token: token, encoder: fake, workDir: workDir}
}

// get は、トークンを付けて path を取得し、状態と本文を返す。
func (f *liveFixture) get(t *testing.T, path string) (int, string) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+path, nil)
	require.NoError(t, err)
	f.token.Authorize(req)
	resp, err := httpclienttest.New(t).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return resp.StatusCode, string(body)
}

// sessionDirs は、作業ディレクトリに残っているセッションのディレクトリの数を返す。
func (f *liveFixture) sessionDirs(t *testing.T) int {
	t.Helper()

	entries, err := os.ReadDir(filepath.Join(f.workDir, "live"))
	require.NoError(t, err)

	return len(entries)
}

// TestLiveSharesSession は、同じサービスを同じ画質で見る視聴者が、1 つのエンコーダーを共有することを確認する (設計書 7.3)。
func TestLiveSharesSession(t *testing.T) {
	t.Parallel()

	f := newLiveFixture(t, &fakeOpener{err: nil}, new(fakeEncoder))
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			status, body := f.get(t, livePath+kyusu.PlaylistName)
			assert.Equal(t, http.StatusOK, status)
			assert.Equal(t, fakePlaylist, body)
		})
	}
	wg.Wait()
	status, body := f.get(t, livePath+"segment00000.ts")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "\x47", body)

	assert.Equal(t, int32(1), f.encoder.runs.Load(), "viewers share one encoder")
	// 別の画質と、別の音声は、別のエンコーダーにする。
	status, _ = f.get(t, kyusu.LivePathPrefix+"3273601024/720p/1/"+kyusu.PlaylistName)
	assert.Equal(t, http.StatusOK, status)
	status, _ = f.get(t, kyusu.LivePathPrefix+"3273601024/360p/2/"+kyusu.PlaylistName)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, int32(3), f.encoder.runs.Load())
	f.encoder.mu.Lock()
	defer f.encoder.mu.Unlock()
	assert.Equal(t, []kyusu.Audio{kyusu.AudioFirst, kyusu.AudioFirst, kyusu.AudioSecond}, f.encoder.audios)
}

// TestLiveLimitsSessions は、同時に動かすセッションの数が上限に達したら、新しいセッションを作らずに 503 を返し、
// 動いているセッションへの相乗りは通すことを確認する (設計書 7.3、#2370)。
func TestLiveLimitsSessions(t *testing.T) {
	t.Parallel()

	f := newLiveFixture(t, &fakeOpener{err: nil}, new(fakeEncoder))
	prefix := kyusu.LivePathPrefix + "3273601024/"
	start := f.clock.Now()
	for _, path := range []string{"360p/1/", "360p/2/", "720p/1/", "720p/2/"} {
		status, _ := f.get(t, prefix+path+kyusu.PlaylistName)
		require.Equal(t, http.StatusOK, status, path)
	}
	require.Equal(t, kyusu.DefaultMaxLiveSessions, f.live.Sessions())

	tests := []struct {
		name   string
		path   string
		status int
	}{
		{name: "a new session over the limit", path: "1080p/1/", status: http.StatusServiceUnavailable},
		{name: "joining a running session", path: "360p/1/", status: http.StatusOK},
	}
	for _, tt := range tests {
		status, _ := f.get(t, prefix+tt.path+kyusu.PlaylistName)
		assert.Equal(t, tt.status, status, tt.name)
	}
	assert.Equal(t, int32(kyusu.DefaultMaxLiveSessions), f.encoder.runs.Load(), "no encoder starts over the limit")

	// 360p/1 のセグメントだけを要求し続け、ほかのセッションを止めると、空いた枠で新しいセッションを作れる。
	f.clock.Advance(9 * time.Second)
	status, _ := f.get(t, prefix+"360p/1/segment00000.ts")
	require.Equal(t, http.StatusOK, status)
	f.live.Reap(start.Add(15 * time.Second))
	require.Equal(t, 1, f.live.Sessions())
	status, _ = f.get(t, prefix+"1080p/1/"+kyusu.PlaylistName)
	assert.Equal(t, http.StatusOK, status)
}

// TestLiveStopsIdleSession は、セグメントへのリクエストが 10 秒途絶えたら、エンコーダーを止め、HLS を消すことを確認する。
// プレイリストへのリクエストだけでは、止めずにおく理由にならない。
func TestLiveStopsIdleSession(t *testing.T) {
	t.Parallel()

	f := newLiveFixture(t, &fakeOpener{err: nil}, new(fakeEncoder))
	status, _ := f.get(t, livePath+kyusu.PlaylistName)
	require.Equal(t, http.StatusOK, status)
	start := f.clock.Now()

	// 9 秒後にセグメントを要求したので、始めてから 15 秒の時点では、まだ止めない。
	f.clock.Advance(9 * time.Second)
	status, _ = f.get(t, livePath+"segment00000.ts")
	require.Equal(t, http.StatusOK, status)
	f.live.Reap(start.Add(15 * time.Second))
	assert.Never(t, func() bool { return f.encoder.running.Load() == 0 }, 200*time.Millisecond, 10*time.Millisecond)

	// プレイリストを要求しても、最後のセグメントの要求から 10 秒を過ぎたら止める。
	f.clock.Advance(5 * time.Second)
	status, _ = f.get(t, livePath+kyusu.PlaylistName)
	require.Equal(t, http.StatusOK, status)
	f.live.Reap(start.Add(20 * time.Second))
	assert.Eventually(t, func() bool { return f.encoder.running.Load() == 0 && f.sessionDirs(t) == 0 }, 5*time.Second, 10*time.Millisecond)
	status, _ = f.get(t, livePath+"segment00000.ts")
	assert.Equal(t, http.StatusNotFound, status, "segments of a stopped session are gone")
}

// TestLiveHold は、一時停止している視聴者の残す要求で、セッションを止めずに残し、セッションがなければ起動しないことを確認する (#2524)。
func TestLiveHold(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// start は、先にプレイリストを要求して、セッションを起動しておくか。
		start bool
		// holdAfter は、起動してから残す要求を送るまでの時間。reapAt は、起動してから使われていないセッションを探す時刻。
		holdAfter   time.Duration
		reapAt      time.Duration
		wantStatus  int
		wantRunning int32
		wantRuns    int32
	}{
		{name: "残す要求から 10 秒の間は止めない", start: true, holdAfter: 9 * time.Second, reapAt: 15 * time.Second, wantStatus: http.StatusNoContent, wantRunning: 1, wantRuns: 1},
		{name: "残す要求から 10 秒を過ぎたら止める", start: true, holdAfter: 9 * time.Second, reapAt: 20 * time.Second, wantStatus: http.StatusNoContent, wantRunning: 0, wantRuns: 1},
		{name: "セッションがなければ起動しない", start: false, holdAfter: 0, reapAt: 0, wantStatus: http.StatusNotFound, wantRunning: 0, wantRuns: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newLiveFixture(t, &fakeOpener{err: nil}, new(fakeEncoder))
			start := f.clock.Now()
			if tt.start {
				status, _ := f.get(t, livePath+kyusu.PlaylistName)
				require.Equal(t, http.StatusOK, status)
			}
			f.clock.Advance(tt.holdAfter)
			status, _ := f.get(t, livePath+kyusu.HoldName)
			assert.Equal(t, tt.wantStatus, status)
			if tt.start {
				f.live.Reap(start.Add(tt.reapAt))
			}
			if tt.wantRunning == 0 {
				assert.Eventually(t, func() bool { return f.encoder.running.Load() == 0 }, 5*time.Second, 10*time.Millisecond)
			} else {
				assert.Never(t, func() bool { return f.encoder.running.Load() != tt.wantRunning }, 200*time.Millisecond, 10*time.Millisecond)
			}
			assert.Equal(t, tt.wantRuns, f.encoder.runs.Load())
		})
	}
}

// TestLiveWaitsForSlowStart は、最初のセグメントができるまでに 10 秒以上かかっても、セッションを止めないことを確認する。
func TestLiveWaitsForSlowStart(t *testing.T) {
	t.Parallel()

	encoder := &fakeEncoder{warmup: make(chan struct{})}
	f := newLiveFixture(t, &fakeOpener{err: nil}, encoder)
	start := f.clock.Now()
	type result struct {
		status int
		body   string
		err    error
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+livePath+kyusu.PlaylistName, nil)
	require.NoError(t, err)
	f.token.Authorize(req)
	done := make(chan result, 1)
	go func() {
		resp, err := httpclienttest.New(t).Do(req)
		if err != nil {
			done <- result{status: 0, body: "", err: err}

			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		done <- result{status: resp.StatusCode, body: string(body), err: err}
	}()
	require.Eventually(t, func() bool { return encoder.runs.Load() == 1 }, 5*time.Second, 10*time.Millisecond)

	f.live.Reap(start.Add(15 * time.Second))
	close(encoder.warmup)
	got := <-done
	assert.Equal(t, result{status: http.StatusOK, body: fakePlaylist, err: nil}, got)
	assert.Equal(t, int32(1), encoder.running.Load(), "the session keeps running")
}

// TestLiveWaitsForStartSegments は、プレイリストにセグメントが 3 本たまるまで、プレイリストを返さないことを確認する (#2537)。
// 1 本や 2 本で返すと、hls.js がライブの端のすぐ後ろで再生を始め、先のバッファが薄くなる。
func TestLiveWaitsForStartSegments(t *testing.T) {
	t.Parallel()

	encoder := &fakeEncoder{filling: make(chan struct{}), wroteShort: make(chan struct{})}
	f := newLiveFixture(t, &fakeOpener{err: nil}, encoder)
	type result struct {
		status int
		body   string
		err    error
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+livePath+kyusu.PlaylistName, nil)
	require.NoError(t, err)
	f.token.Authorize(req)
	done := make(chan result, 1)
	go func() {
		resp, err := httpclienttest.New(t).Do(req)
		if err != nil {
			done <- result{status: 0, body: "", err: err}

			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		done <- result{status: resp.StatusCode, body: string(body), err: err}
	}()
	<-encoder.wroteShort
	select {
	case got := <-done:
		require.Failf(t, "the playlist was returned too early", "status %d, body %q, error %v", got.status, got.body, got.err)
	case <-time.After(500 * time.Millisecond):
	}
	status, _ := f.get(t, livePath+kyusu.HoldName)
	assert.Equal(t, http.StatusNotFound, status, "the session is not ready yet")

	close(encoder.filling)
	assert.Equal(t, result{status: http.StatusOK, body: fakePlaylist, err: nil}, <-done)
}

// TestLiveReplacesStoppingSession は、使われなくなって止めているセッションと同じ組の視聴者が来たら、
// 止まり終わるのを待たずに、新しいセッションを作ることを確認する。
func TestLiveReplacesStoppingSession(t *testing.T) {
	t.Parallel()

	encoder := &fakeEncoder{stopDelay: 2 * time.Second}
	f := newLiveFixture(t, &fakeOpener{err: nil}, encoder)
	status, _ := f.get(t, livePath+kyusu.PlaylistName)
	require.Equal(t, http.StatusOK, status)

	f.live.Reap(f.clock.Now().Add(time.Minute))
	status, body := f.get(t, livePath+kyusu.PlaylistName)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, fakePlaylist, body)
	assert.Equal(t, int32(2), encoder.runs.Load())
}

// TestNewTokenRequiresSecret は、アプリの秘密キーがなければ、トークンを作らないことを確認する。
func TestNewTokenRequiresSecret(t *testing.T) {
	t.Parallel()

	_, err := kyusu.NewToken("")
	require.ErrorIs(t, err, kyusu.ErrNoKey)
}

// TestLiveErrors は、配信できない理由に応じた状態を返すことを確認する。
func TestLiveErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		opener     kyusu.ServiceOpener
		encoder    kyusu.Encoder
		path       string
		wantStatus int
		wantBody   string
	}{
		{
			name: "知らない画質", opener: &fakeOpener{err: nil}, encoder: new(fakeEncoder),
			path: kyusu.LivePathPrefix + "3273601024/4k/1/" + kyusu.PlaylistName, wantStatus: http.StatusNotFound, wantBody: "unknown preset",
		},
		{
			name: "知らない音声", opener: &fakeOpener{err: nil}, encoder: new(fakeEncoder),
			path: kyusu.LivePathPrefix + "3273601024/360p/3/" + kyusu.PlaylistName, wantStatus: http.StatusNotFound, wantBody: "unknown audio",
		},
		{
			name: "HLS でないファイル", opener: &fakeOpener{err: nil}, encoder: new(fakeEncoder),
			path: livePath + "..%2F..%2Fetc%2Fpasswd", wantStatus: http.StatusNotFound, wantBody: "404 page not found",
		},
		{
			name: "動いていないセッションのセグメント", opener: &fakeOpener{err: nil}, encoder: new(fakeEncoder),
			path: livePath + "segment00000.ts", wantStatus: http.StatusNotFound, wantBody: "the live session is not running",
		},
		{
			name: "チューナーサーバーを設定していない", opener: nil, encoder: new(fakeEncoder),
			path: livePath + kyusu.PlaylistName, wantStatus: http.StatusServiceUnavailable, wantBody: "tuner server is not configured",
		},
		{
			name: "FFmpeg がない", opener: &fakeOpener{err: nil}, encoder: nil,
			path: livePath + kyusu.PlaylistName, wantStatus: http.StatusServiceUnavailable, wantBody: "FFmpeg or tsreadex is not installed",
		},
		{
			name: "チューナーが空いていない", encoder: new(fakeEncoder),
			opener: &fakeOpener{err: tunerserver.ErrTunerUnavailable},
			path:   livePath + kyusu.PlaylistName, wantStatus: http.StatusServiceUnavailable, wantBody: "no tuner is available",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newLiveFixture(t, tt.opener, tt.encoder)
			status, body := f.get(t, tt.path)
			assert.Equal(t, tt.wantStatus, status)
			assert.Equal(t, tt.wantBody, strings.TrimSpace(body))
		})
	}
}

// TestLiveRequiresToken は、tenban のトークンのないリクエストを拒むことを確認する。
func TestLiveRequiresToken(t *testing.T) {
	t.Parallel()

	f := newLiveFixture(t, &fakeOpener{err: nil}, new(fakeEncoder))
	other, err := kyusu.NewToken(keyMaterial + "!")
	require.NoError(t, err)
	for _, authorize := range []func(*http.Request){func(*http.Request) {}, other.Authorize} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+livePath+kyusu.PlaylistName, nil)
		require.NoError(t, err)
		authorize(req)
		resp, err := httpclienttest.New(t).Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	}
	assert.Zero(t, f.encoder.runs.Load())
}

// TestLiveTranscodesTunerStream は、チューナーサーバーのストリームを、実際の tsreadex と FFmpeg で HLS にして配信し、
// セッションを止めるとチューナーを解放することを確認する。FFmpeg か tsreadex がなければ飛ばす。
func TestLiveTranscodesTunerStream(t *testing.T) {
	t.Parallel()

	transcoder := newTranscoder(t)
	clk := clocktest.NewFake(time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC))
	// faketuner は TS を繰り返して流すので、test.ts では FFmpeg がセグメントを書かない (generateContinuousTS)。
	fake := faketuner.New(faketuner.DefaultOptions(clk.Now(), generateContinuousTS(t)))
	upstream := httptest.NewServer(fake)
	t.Cleanup(upstream.Close)
	client, err := mirakurun.New(&mirakurun.Options{
		URL: upstream.URL, Username: "", Password: "", UserAgent: "", HTTPClient: httpclienttest.New(t), RequestTimeout: 0, DetectInterval: 0, Clock: clk,
	})
	require.NoError(t, err)
	f := newLiveFixture(t, client, transcoder)

	status, body := f.get(t, livePath+kyusu.PlaylistName)
	require.Equal(t, http.StatusOK, status, body)
	var segment string
	for line := range strings.Lines(body) {
		if strings.HasPrefix(line, "segment") {
			segment = strings.TrimSpace(line)

			break
		}
	}
	require.NotEmpty(t, segment)
	status, data := f.get(t, livePath+segment)
	require.Equal(t, http.StatusOK, status)
	require.NotEmpty(t, data)
	assert.Equal(t, byte(0x47), data[0])

	users := func() int {
		n := 0
		for _, tuner := range fake.Tuners() {
			n += len(tuner.Users)
		}

		return n
	}
	assert.Equal(t, 1, users())
	f.live.Reap(f.clock.Now().Add(time.Minute))
	assert.Eventually(t, func() bool { return users() == 0 && f.sessionDirs(t) == 0 }, 10*time.Second, 50*time.Millisecond)
}
