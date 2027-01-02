package kyusu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/sharedfile"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
)

const (
	// LivePathPrefix は、kyusu のライブ視聴の HLS のパスの前置き。/internal/kyusu/live/{サービス ID}/{画質}/{音声}/{ファイル} で受け付ける。
	LivePathPrefix = "/internal/kyusu/live/"
	// HoldName は、一時停止している視聴者が、セッションを残すために要求するファイルの名前 (#2524)。プレイリストと同じディレクトリに置く。
	// tenban の中継はクエリーを渡さないので、ファイルの名前で見分ける。
	HoldName = "hold"
	// RatesName は、tenban が、セッションの上流の TS を数えた合計を取得するファイルの名前 (設計書 7.3、#2665)。プレイリストと同じディレクトリに置く。
	RatesName = "rates"
	// DefaultIdleTimeout は、セグメントへのリクエストと残す要求 (HoldName) が途絶えてから、エンコーダーを止めるまでの時間 (設計書 7.3、付録 A)。
	DefaultIdleTimeout = 10 * time.Second
	// DefaultMaxLiveSessions は、同時に動かすライブ視聴のセッションの数の上限の既定値 (設計書 7.3、#2370)。
	// 画質と音声の組を変えれば 1 つのサービスでもいくつも FFmpeg を起動できるので、録画の再生と同じく上限を設ける。
	DefaultMaxLiveSessions = 4
	// playlistTimeout は、エンコーダーを起動してから、プレイリストにセグメントが startSegments 本たまるのを待つ時間の上限。
	playlistTimeout = 20 * time.Second
	// startSegments は、プレイリストを返し始めるのに要るセグメントの数 (設計書 7.3、#2537)。
	// hls.js は最初のプレイリストに載っているセグメントより前へは戻れない。1 本で返すと、ライブの端のすぐ後ろで再生を始めてその位置を保つので、
	// 先のバッファが 1 セグメントほどになり、次のセグメントが少し遅れるだけで止まる。hls.js の既定の位置 (端から 3 セグメント後ろ) に合わせる。低遅延モードの位置 (端から 2 セグメント後ろ) にも足りる。
	startSegments = 3
	// pollInterval は、プレイリストができたかを確認する間隔。
	pollInterval = 100 * time.Millisecond
	// reapInterval は、使われていないセッションを探す間隔。
	reapInterval = time.Second
	// livePriority は、ライブ視聴でチューナーを確保するときの優先度 (設計書 7.2)。
	livePriority = 0
	// liveDir は、作業ディレクトリのうち、ライブ視聴の HLS を置くディレクトリ。
	liveDir = "live"
)

// segmentName は、HLS のセグメントのファイルの名前。これ以外の名前のファイルは配信しない。
var segmentName = regexp.MustCompile(`^segment[0-9]{5}\.ts$`)

var (
	errNoTuner    = errors.New("tuner server is not configured")
	errNoEncoder  = errors.New("FFmpeg or tsreadex is not installed")
	errNoPlaylist = errors.New("the encoder did not write a playlist in time")
	errEnded      = errors.New("the encoder stopped")
	// errTooManyLiveSessions は、ライブ視聴のセッションの数が上限に達していることを表す (#2370)。
	errTooManyLiveSessions = errors.New("too many live sessions")
)

// ServiceOpener は、サービスのストリームを開く。tunerserver.Client が満たす。
type ServiceOpener interface {
	OpenServiceStream(ctx context.Context, serviceID int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error)
}

// Encoder は、TS を HLS にする。*Transcoder が満たす。
type Encoder interface {
	Run(ctx context.Context, src io.Reader, preset *Preset, audio Audio, dir string) error
}

// ScrambleWatcher は、ライブで流す TS が、スクランブルされたまま届いているかを判定する (設計書 7.1、#1517)。*scramble.Reporter が満たす。
type ScrambleWatcher interface {
	// Watch は、src を判定しながら読む io.Reader と、その判定器を返す。スクランブルされたままと決めたら、理由を記録してから読むのを止める。
	Watch(ctx context.Context, serviceID int64, src io.Reader) (io.Reader, *ts.ScrambleDetector)
	// ReportQuietly は、スクランブルされたまま届くと決めたことを記録する。書けなければログに残す。
	ReportQuietly(ctx context.Context, serviceID int64)
}

var (
	_ ServiceOpener = tunerserver.Client(nil)
	_ Encoder       = new(Transcoder)
)

// sessionKey は、ライブ視聴のセッションを見分けるもの。同じサービスを同じ画質と音声で見る視聴者は、1 つのセッションを共有する。
type sessionKey struct {
	serviceID int64
	preset    string
	audio     Audio
}

// session は、1 つのエンコーダーと、それが HLS を書くディレクトリ。
type session struct {
	key    sessionKey
	dir    string
	cancel context.CancelFunc
	// done は、エンコーダーが止まって、ディレクトリを消したら閉じる。err は、閉じる前に書く。
	done chan struct{}
	err  error
	// startedAt は、エンコーダーを起動した時刻。
	startedAt time.Time
	// ready は、プレイリストを返せるだけのセグメント (startSegments 本) がたまったかどうか。lastAccess は、最後にセグメントか、残す要求 (HoldName) を受けた時刻。
	// どちらも Live の mu で守る。
	ready      bool
	lastAccess time.Time
	// meter は、上流の TS を数える (#2665)。上流を開くまでは nil。Live の mu で守る。
	meter *stream.RatesMeter
}

// Live は、ライブ視聴のセッションを、(サービス, 画質, 音声) の組ごとに作って共有し、使われなくなったら止める (設計書 7.3)。
// 同時に動かすセッションの数には上限を設け、超えたら新しいセッションを作らずに 503 を返す (#2370)。
type Live struct {
	// opener は、チューナーサーバーのクライアント。設定していなければ nil。
	opener ServiceOpener
	// encoder は、FFmpeg と tsreadex がなければ nil。
	encoder     Encoder
	dir         string
	clock       clock.Clock
	logger      *slog.Logger
	idleTimeout time.Duration
	maxSessions int
	// scramble は、スクランブルされたまま届くかを判定する。nil なら判定しない。
	scramble ScrambleWatcher

	mu       sync.Mutex
	sessions map[sessionKey]*session
	// stopped は、Run が終わったかどうか。終わった後は、新しいセッションを作らない。
	stopped bool
}

// LiveOptions は Live の設定。
type LiveOptions struct {
	// Opener は、チューナーサーバーのクライアント。設定していなければ nil にし、ライブ視聴に 503 を返す。
	Opener ServiceOpener
	// Encoder は、TS を HLS にする。FFmpeg と tsreadex がなければ nil にし、ライブ視聴に 503 を返す。
	Encoder Encoder
	// WorkDir は、HLS を置く作業ディレクトリ。空なら、OS の一時ディレクトリの下にする。
	WorkDir string
	Clock   clock.Clock
	Logger  *slog.Logger
	// IdleTimeout は、セグメントへのリクエストと残す要求 (HoldName) が途絶えてから、エンコーダーを止めるまでの時間。0 なら 10 秒。
	IdleTimeout time.Duration
	// MaxSessions は、同時に動かすセッションの数の上限。0 なら DefaultMaxLiveSessions。
	MaxSessions int
	// Scramble は、エンコーダーに流す TS が、スクランブルされたまま届いているかを判定する (#1517)。nil なら判定しない。
	Scramble ScrambleWatcher
}

// NewLive は Live を返す。前に動いていたときの HLS が作業ディレクトリに残っていれば消す。
func NewLive(opts *LiveOptions) (*Live, error) {
	dir, err := prepareWorkDir(opts.WorkDir, liveDir, os.Geteuid(), opts.Logger)
	if err != nil {
		return nil, err
	}
	idle := opts.IdleTimeout
	if idle == 0 {
		idle = DefaultIdleTimeout
	}
	maxSessions := opts.MaxSessions
	if maxSessions == 0 {
		maxSessions = DefaultMaxLiveSessions
	}

	return &Live{
		opener: opts.Opener, encoder: opts.Encoder, dir: dir, clock: opts.Clock, logger: opts.Logger, idleTimeout: idle, maxSessions: maxSessions,
		scramble: opts.Scramble, mu: sync.Mutex{}, sessions: map[sessionKey]*session{}, stopped: false,
	}, nil
}

// Sessions は、今あるライブ視聴のセッションの数を返す。/metrics に出す (設計書 11.3)。
func (l *Live) Sessions() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	return len(l.sessions)
}

// Run は、ctx が終わるまで、使われなくなったセッションを止める。ctx が終わったら、すべてのセッションを止める。
func (l *Live) Run(ctx context.Context) error {
	ticker := time.NewTicker(reapInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			l.stopAll()

			return nil
		case <-ticker.C:
			l.reap(l.clock.Now())
		}
	}
}

// CanTranscode は、エンコーダーがあり、トランスコードできるかどうかを返す。
// FFmpeg か tsreadex がなければ、kyusu は起動しても、トランスコードの要求に 503 を返す。
func (l *Live) CanTranscode() bool {
	return l.encoder != nil
}

var _ http.Handler = new(Live)

// ServeHTTP は、ライブ視聴の HLS のプレイリストかセグメントを返し、残す要求 (HoldName) と、上流の TS を数えた合計の要求 (RatesName) に答える。パスの service、preset、audio、file を r.PathValue で読む。
// ルートは web の層 (web/kyusuapi) で登録する (#2016)。
func (l *Live) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	serviceID, err := strconv.ParseInt(r.PathValue("service"), 10, 64)
	if err != nil {
		http.Error(w, "invalid service ID", http.StatusBadRequest)

		return
	}
	preset, ok := PresetByName(r.PathValue("preset"))
	if !ok {
		http.Error(w, "unknown preset", http.StatusNotFound)

		return
	}
	audio, err := ParseAudio(r.PathValue("audio"))
	if err != nil {
		http.Error(w, "unknown audio", http.StatusNotFound)

		return
	}
	file := r.PathValue("file")
	switch {
	case file == PlaylistName:
		l.servePlaylist(w, r, serviceID, preset, audio)
	case segmentName.MatchString(file):
		l.serveSegment(w, r, serviceID, preset, audio, file)
	case file == HoldName:
		l.serveHold(w, serviceID, preset, audio)
	case file == RatesName:
		l.serveRates(w, r, serviceID, preset, audio)
	default:
		http.NotFound(w, r)
	}
}

// reap は、now の時点で、セグメントも残す要求 (HoldName) も idleTimeout より長く受けていないセッションを止める。
// プレイリストを返せるようになるまでの間は、プレイリストを待つ時間の上限まで止めない。
// 止めたセッションは、すぐに一覧から外すので、止まり終わる前に来た視聴者には、新しいセッションを作る。
func (l *Live) reap(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, s := range l.sessions {
		if !s.ready && now.Sub(s.startedAt) <= playlistTimeout {
			continue
		}
		if now.Sub(s.lastAccess) > l.idleTimeout {
			l.logger.Info("stopping an idle live session",
				slog.Int64("service_id", s.key.serviceID), slog.String("preset", s.key.preset), slog.String("audio", s.key.audio.String()))
			delete(l.sessions, key)
			s.cancel()
		}
	}
}

// stopAll は、新しいセッションを作らないようにし、すべてのセッションを止めて、止まるまで待つ。
func (l *Live) stopAll() {
	l.mu.Lock()
	l.stopped = true
	sessions := make([]*session, 0, len(l.sessions))
	for _, s := range l.sessions {
		s.cancel()
		sessions = append(sessions, s)
	}
	l.mu.Unlock()
	for _, s := range sessions {
		<-s.done
	}
}

// start は、(サービス, 画質, 音声) のセッションを返す。なければ、エンコーダーを起動して作る。
// エンコーダーは、リクエストより長く動くので、ctx の値だけを引き継ぎ、ctx が終わっても止めない。
func (l *Live) start(ctx context.Context, serviceID int64, preset *Preset, audio Audio) (*session, error) {
	if l.opener == nil {
		return nil, errNoTuner
	}
	if l.encoder == nil {
		return nil, errNoEncoder
	}
	key := sessionKey{serviceID: serviceID, preset: preset.Name, audio: audio}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped {
		return nil, errEnded
	}
	if s, ok := l.sessions[key]; ok {
		return s, nil
	}
	// 動いているセッションに相乗りする視聴者は、上限に関わらず通す。新しく FFmpeg を起動するときだけ数える。
	if len(l.sessions) >= l.maxSessions {
		return nil, errTooManyLiveSessions
	}
	dir, err := os.MkdirTemp(l.dir, strconv.FormatInt(serviceID, 10)+"-"+preset.Name+"-a"+audio.String()+"-")
	if err != nil {
		return nil, fmt.Errorf("failed to create the session directory: %w", err)
	}
	sessionCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	now := l.clock.Now()
	s := &session{key: key, dir: dir, cancel: cancel, done: make(chan struct{}), err: nil, startedAt: now, ready: false, lastAccess: now, meter: nil}
	l.sessions[key] = s
	l.logger.InfoContext(ctx, "starting a live session",
		slog.Int64("service_id", serviceID), slog.String("preset", preset.Name), slog.String("audio", audio.String()))
	go l.encode(sessionCtx, s, preset)

	return s, nil
}

// encode は、サービスのストリームを開き、止められるか途切れるまでエンコードする。止まったら、セッションを外して、HLS を消す。
func (l *Live) encode(ctx context.Context, s *session, preset *Preset) {
	err := func() error {
		upstream, err := l.opener.OpenServiceStream(ctx, s.key.serviceID, &tunerserver.StreamOptions{Decode: true, Priority: livePriority})
		if err != nil {
			return err
		}
		defer func() {
			_ = upstream.Close()
		}()
		// エンコーダーが読む上流の TS を、そのまま数える。tenban は、これを放送の内訳と時計として画面に送る (#2665)。
		meter := stream.NewRatesMeter(s.key.serviceID, l.clock)
		l.mu.Lock()
		s.meter = meter
		l.mu.Unlock()
		metered := io.TeeReader(upstream, meter)
		if l.scramble == nil {
			return l.encoder.Run(ctx, metered, preset, s.key.audio, s.dir)
		}
		// スクランブルされた ES を渡すと、エンコーダーは理由の分からないエラーで降りるので、パケットを数えて理由を決める (#1517)。
		src, detector := l.scramble.Watch(ctx, s.key.serviceID, metered)
		err = l.encoder.Run(ctx, src, preset, s.key.audio, s.dir)

		return l.scrambleVerdict(ctx, s, detector, err)
	}()
	if ctx.Err() != nil {
		// 使われなくなったか、kyusu を止めたので止めた。
		err = errEnded
	}
	// スクランブルされたまま届いたことは、決めたときにログに残している。
	if err != nil && !errors.Is(err, errEnded) && !errors.Is(err, ts.ErrScrambled) {
		l.logger.WarnContext(ctx, "the live session failed", slog.Int64("service_id", s.key.serviceID), slog.String("preset", preset.Name), slog.Any("error", err))
	}
	l.mu.Lock()
	if l.sessions[s.key] == s {
		delete(l.sessions, s.key)
	}
	l.mu.Unlock()
	s.cancel()
	if removeErr := os.RemoveAll(s.dir); removeErr != nil {
		l.logger.WarnContext(ctx, "failed to remove the session directory", slog.Any("error", removeErr))
	}
	if err == nil {
		err = errEnded
	}
	s.err = err
	close(s.done)
}

// scrambleVerdict は、エンコーダーが止まった後に、スクランブルされたまま届いていたかを確認し、そうなら ts.ErrScrambled を返す。
// プレイリストを返し始める前 (セグメントが startSegments 本たまる前) にエンコーダーが降りたら、いちばん新しいウィンドウだけで決める (設計書 7.1)。
// 原因はエンコーダーではないので、エンコードの方式を変えて起動し直すことはしない。そうでなければ err をそのまま返す。
func (l *Live) scrambleVerdict(ctx context.Context, s *session, detector *ts.ScrambleDetector, err error) error {
	if detector == nil || ctx.Err() != nil {
		return err
	}
	if detector.Verdict() == ts.ScrambleVerdictScrambled {
		return ts.ErrScrambled
	}
	l.mu.Lock()
	ready := s.ready
	l.mu.Unlock()
	if ready || detector.Finish() != ts.ScrambleVerdictScrambled {
		return err
	}
	l.scramble.ReportQuietly(ctx, s.key.serviceID)

	return ts.ErrScrambled
}

// playlist は、セッションのプレイリストにセグメントが startSegments 本たまるまで待ち、プレイリストを返す。
func (l *Live) playlist(ctx context.Context, s *session) ([]byte, error) {
	deadline := time.NewTimer(playlistTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		data, err := sharedfile.ReadFile(filepath.Join(s.dir, PlaylistName))
		if err == nil && bytes.Count(data, []byte("#EXTINF:")) >= startSegments {
			l.markReady(s)

			return data, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.done:
			return nil, s.err
		case <-deadline.C:
			return nil, errNoPlaylist
		case <-ticker.C:
		}
	}
}

// markReady は、セッションがプレイリストを返せるようになったことを記録する。セグメントを要求されるまでの猶予は、ここから数える。
func (l *Live) markReady(s *session) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !s.ready {
		s.ready = true
		s.lastAccess = l.clock.Now()
	}
}

// segment は、セッションのセグメントのパスを返し、セッションを使われているものとして残す。セッションがなければ false を返す。
func (l *Live) segment(serviceID int64, preset *Preset, audio Audio, name string) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.sessions[sessionKey{serviceID: serviceID, preset: preset.Name, audio: audio}]
	if !ok {
		return "", false
	}
	s.lastAccess = l.clock.Now()

	return filepath.Join(s.dir, name), true
}

// hold は、セッションを使われているものとして残す。セッションがないか、まだプレイリストを返せなければ false を返す。
// 起動はしない。一時停止している視聴者のためのもので、止まったセッションを起こし直すと、チューナーと FFmpeg を無駄に動かすため。
func (l *Live) hold(serviceID int64, preset *Preset, audio Audio) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.sessions[sessionKey{serviceID: serviceID, preset: preset.Name, audio: audio}]
	if !ok || !s.ready {
		return false
	}
	s.lastAccess = l.clock.Now()

	return true
}

// serveHold は、一時停止している視聴者のために、セッションを残す (設計書 7.3、#2524)。残したら 204、セッションがなければ 404 を返す。
func (l *Live) serveHold(w http.ResponseWriter, serviceID int64, preset *Preset, audio Audio) {
	w.Header().Set("Cache-Control", "no-store")
	if !l.hold(serviceID, preset, audio) {
		http.Error(w, "the live session is not running", http.StatusNotFound)

		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// rates は、セッションの上流の TS を数えた合計を返す。セッションがないか、上流をまだ開いていなければ false を返す。
// 起動はせず、セッションを使われているものとしても数えない。見ている視聴者がいなくなれば、数えるのもやめるため。
func (l *Live) rates(serviceID int64, preset *Preset, audio Audio) (*stream.RatesSnapshot, bool) {
	l.mu.Lock()
	s, ok := l.sessions[sessionKey{serviceID: serviceID, preset: preset.Name, audio: audio}]
	var meter *stream.RatesMeter
	if ok {
		meter = s.meter
	}
	l.mu.Unlock()
	if meter == nil {
		return nil, false
	}

	return meter.Snapshot(), true
}

// serveRates は、セッションの上流の TS を数えた合計を JSON で返す (設計書 7.3、#2665)。セッションがなければ 404 を返す。
func (l *Live) serveRates(w http.ResponseWriter, r *http.Request, serviceID int64, preset *Preset, audio Audio) {
	w.Header().Set("Cache-Control", "no-store")
	snapshot, ok := l.rates(serviceID, preset, audio)
	if !ok {
		http.Error(w, "the live session is not running", http.StatusNotFound)

		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(snapshot); err != nil && r.Context().Err() == nil {
		l.logger.WarnContext(r.Context(), "failed to write the live stream rates", slog.Any("error", err))
	}
}

func (l *Live) servePlaylist(w http.ResponseWriter, r *http.Request, serviceID int64, preset *Preset, audio Audio) {
	s, err := l.start(r.Context(), serviceID, preset, audio)
	var data []byte
	if err == nil {
		data, err = l.playlist(r.Context(), s)
	}
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	case r.Context().Err() != nil:
	case errors.Is(err, tunerserver.ErrNotFound):
		http.Error(w, "service not found", http.StatusNotFound)
	case errors.Is(err, tunerserver.ErrTunerUnavailable):
		http.Error(w, "no tuner is available", http.StatusServiceUnavailable)
	case errors.Is(err, errNoTuner), errors.Is(err, errNoEncoder), errors.Is(err, errNoPlaylist), errors.Is(err, errEnded),
		errors.Is(err, errTooManyLiveSessions):
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	case errors.Is(err, ErrVideoTooLarge):
		http.Error(w, err.Error(), http.StatusUnsupportedMediaType)
	case errors.Is(err, ts.ErrScrambled):
		// 理由は、subscription でプレイヤーに届ける (#1517)。
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	default:
		l.logger.ErrorContext(r.Context(), "failed to start the live session", slog.Any("error", err))
		http.Error(w, "failed to start the live session", http.StatusBadGateway)
	}
}

func (l *Live) serveSegment(w http.ResponseWriter, r *http.Request, serviceID int64, preset *Preset, audio Audio, name string) {
	path, ok := l.segment(serviceID, preset, audio, name)
	if !ok {
		http.Error(w, "the live session is not running", http.StatusNotFound)

		return
	}
	file, err := sharedfile.Open(path)
	if err != nil {
		http.NotFound(w, r)

		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, file)
}
