package stream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

const (
	// ratesPriority は、内訳を数えるためにサービスのストリームを開くときの優先度 (#812)。
	// 負なので、ほかの利用者からチューナーを奪わない。見ている人がいれば、同じチューナーに相乗りする。
	ratesPriority = -1
	// defaultRatesInterval は、内訳を送る間隔。
	defaultRatesInterval = time.Second
)

// ServiceOpener は、サービスのストリームを開く。tunerserver.Client が満たす。
type ServiceOpener interface {
	OpenServiceStream(ctx context.Context, serviceID int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error)
}

var _ ServiceOpener = tunerserver.Client(nil)

// KindBytes は、PID の種類ごとのバイト数。
type KindBytes struct {
	Video int64 `json:"video"`
	Audio int64 `json:"audio"`
	// Other は、字幕、文字スーパー、データ放送など、映像と音声のほかの ES。
	Other int64 `json:"other"`
	// PSI は、PAT、PMT と、決まった PID で送る SI。
	PSI int64 `json:"psi"`
	// Unknown は、PMT に載っていない PID (ECM、EMM など)。
	Unknown int64 `json:"unknown"`
}

// LiveRates は、ライブのサービスの、種類ごとのビットレートと、ドロップ、エラー、スクランブルの数。
type LiveRates struct {
	// BPS は、直前の間隔の、種類ごとのビットレート (bps)。
	BPS KindBytes
	// TotalBPS は、直前の間隔の、全体のビットレート (bps)。
	TotalBPS int64
	// Drops、Errors、Scrambled は、数え始めてからの合計。
	Drops     int64
	Errors    int64
	Scrambled int64
	// Clock は、放送の時計 (#1515)。PCR と、それを含む TS を受け取った時刻の組。まだ読めていなければ nil。
	Clock *ts.PCRPair
	// ServerTime は、内訳を数えた時点の、数えたサーバーの時計。Clock の受け取った時刻と同じサーバーの時計で取る。
	// 画面は、端末の時計との差を、これで計測する。
	ServerTime time.Time
}

// RatesSnapshot は、数え始めてからの、PID の種類ごとのバイト数と、ドロップ、エラー、スクランブルの数の合計。
// 2 つの時点の差から、その間のビットレートを出す (RatesBetween)。kyusu は、これを JSON にして tenban に渡す (#2665)。
type RatesSnapshot struct {
	// StartedAt は、数え始めた時刻。数え直した (ライブ視聴のセッションが替わった) ことを見分けるのに使う。
	StartedAt time.Time `json:"startedAt"`
	// Elapsed は、数え始めてからの経過時間。単調時計で計測する。
	Elapsed time.Duration `json:"elapsed"`
	// Bytes は、種類ごとのバイト数。TotalBytes は、全体のバイト数。
	Bytes      KindBytes `json:"bytes"`
	TotalBytes int64     `json:"totalBytes"`
	Drops      int64     `json:"drops"`
	Errors     int64     `json:"errors"`
	Scrambled  int64     `json:"scrambled"`
	// Clock は、放送の時計 (#1515)。まだ読めていなければ nil。
	Clock *ts.PCRPair `json:"clock"`
	// ServerTime は、この合計を取った時点の、数えているサーバーの時計。
	ServerTime time.Time `json:"serverTime"`
}

// snapshotOf は、解析の統計 stats を、種類ごとのバイト数と異常の数の合計にまとめる。時刻と放送の時計は入れない。
func snapshotOf(stats *ts.Stats) *RatesSnapshot {
	snapshot := &RatesSnapshot{
		StartedAt: time.Time{}, Elapsed: 0,
		Bytes: KindBytes{Video: 0, Audio: 0, Other: 0, PSI: 0, Unknown: 0}, TotalBytes: stats.Packets * ts.PacketSize,
		Drops: 0, Errors: 0, Scrambled: 0, Clock: nil, ServerTime: time.Time{},
	}
	for _, q := range ts.PIDQualities(stats, stats.PIDs) {
		bytes := q.Packets * ts.PacketSize
		switch q.Kind {
		case ts.PIDKindVideo:
			snapshot.Bytes.Video += bytes
		case ts.PIDKindAudio:
			snapshot.Bytes.Audio += bytes
		case ts.PIDKindOther:
			snapshot.Bytes.Other += bytes
		case ts.PIDKindPSI:
			snapshot.Bytes.PSI += bytes
		default:
			snapshot.Bytes.Unknown += bytes
		}
	}
	for _, pid := range stats.PIDs {
		snapshot.Drops += pid.Drops
		snapshot.Errors += pid.Errors
		snapshot.Scrambled += pid.Scrambled
	}

	return snapshot
}

// RatesBetween は、previous から current までの間の、種類ごとのビットレートを返す。異常の数、放送の時計、サーバーの時計は current のものを返す。
// 2 つが別の数え始めのものか、current が previous より前なら、差を出せないので false を返す。
func RatesBetween(previous, current *RatesSnapshot) (*LiveRates, bool) {
	if !previous.StartedAt.Equal(current.StartedAt) || current.Elapsed < previous.Elapsed {
		return nil, false
	}
	elapsed := current.Elapsed - previous.Elapsed
	bps := func(from, to int64) int64 {
		if elapsed <= 0 {
			return 0
		}

		return (to - from) * 8 * int64(time.Second) / int64(elapsed)
	}

	return &LiveRates{
		BPS: KindBytes{
			Video:   bps(previous.Bytes.Video, current.Bytes.Video),
			Audio:   bps(previous.Bytes.Audio, current.Bytes.Audio),
			Other:   bps(previous.Bytes.Other, current.Bytes.Other),
			PSI:     bps(previous.Bytes.PSI, current.Bytes.PSI),
			Unknown: bps(previous.Bytes.Unknown, current.Bytes.Unknown),
		},
		TotalBPS:   bps(previous.TotalBytes, current.TotalBytes),
		Drops:      current.Drops,
		Errors:     current.Errors,
		Scrambled:  current.Scrambled,
		Clock:      current.Clock,
		ServerTime: current.ServerTime,
	}, true
}

// RatesMeter は、書き込まれた TS を、録画の解析と同じパーサーと放送の時計に通して数える (#812、#1515)。
// Write は 1 つの goroutine から呼ぶ。Snapshot は、Write と並行に別の goroutine から呼んでよい。
type RatesMeter struct {
	analyzer  *ts.Analyzer
	clock     clock.Clock
	startedAt time.Time
	stopwatch clock.Stopwatch

	// mu は、pcr を守る。書く goroutine と、合計を取る goroutine が触る。
	mu  sync.Mutex
	pcr *ts.PCRClock
}

var _ io.Writer = new(RatesMeter)

// NewRatesMeter は、サービス serviceID の TS を数える RatesMeter を返す。放送の時計は、このサービスの PMT の PCR から作る。
func NewRatesMeter(serviceID int64, clk clock.Clock) *RatesMeter {
	return &RatesMeter{
		analyzer: ts.NewAnalyzer(nil), clock: clk, startedAt: clk.Now(), stopwatch: clk.StartStopwatch(),
		mu: sync.Mutex{}, pcr: ts.NewPCRClock(serviceIDOf(serviceID), 0),
	}
}

// Write は、受け取った TS をパーサーに渡し、受け取った時刻と一緒に放送の時計にも渡す。エラーは返さない。
func (m *RatesMeter) Write(p []byte) (int, error) {
	m.mu.Lock()
	m.pcr.Write(p, m.clock.Now())
	m.mu.Unlock()

	return m.analyzer.Write(p)
}

// Snapshot は、ここまでの合計を返す。
func (m *RatesMeter) Snapshot() *RatesSnapshot {
	snapshot := snapshotOf(m.analyzer.Stats())
	snapshot.StartedAt = m.startedAt
	snapshot.Elapsed = m.stopwatch.Elapsed()
	m.mu.Lock()
	if pair, ok := m.pcr.Pair(); ok {
		snapshot.Clock = &pair
	}
	m.mu.Unlock()
	snapshot.ServerTime = m.clock.Now()

	return snapshot
}

// LiveRatesWatcher は、ライブのサービスのストリームを tenban の中で開いて数え、種類ごとのビットレートを送る (#812)。
// ブラウザ内での変換の経路と、タイムシフトのバッファの再生で使う。kyusu の経路のライブでは、kyusu が数えたものを使う (kyusu.RatesClient、#2665)。
type LiveRatesWatcher struct {
	opener   ServiceOpener
	clock    clock.Clock
	interval time.Duration
}

// NewLiveRatesWatcher は LiveRatesWatcher を返す。opener が nil なら、Watch は失敗する。interval が 0 なら 1 秒にする。
func NewLiveRatesWatcher(opener ServiceOpener, clk clock.Clock, interval time.Duration) *LiveRatesWatcher {
	if interval <= 0 {
		interval = defaultRatesInterval
	}

	return &LiveRatesWatcher{opener: opener, clock: clk, interval: interval}
}

// ErrNoTuner は、チューナーサーバーを設定していないときのエラー。
var ErrNoTuner = errors.New("tuner server is not configured")

// Watch は、サービス serviceID のストリームを開き、interval ごとに内訳を送る。ctx が終わるか、ストリームが切れたら、チャネルを閉じる。
func (w *LiveRatesWatcher) Watch(ctx context.Context, serviceID int64) (<-chan *LiveRates, error) {
	if w.opener == nil {
		return nil, ErrNoTuner
	}
	upstream, err := w.opener.OpenServiceStream(ctx, serviceID, &tunerserver.StreamOptions{Decode: true, Priority: ratesPriority})
	if err != nil {
		return nil, fmt.Errorf("failed to open the service stream: %w", err)
	}
	meter := NewRatesMeter(serviceID, w.clock)
	// 最初の間隔の起点は、読み始める前に取る。読む goroutine が先に TS を読み切ると、間隔ごとの差がすべて 0 になる (#1187)。
	previous := meter.Snapshot()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(meter, upstream)
	}()
	out := make(chan *LiveRates, 1)
	go func() {
		defer close(out)
		defer func() {
			_ = upstream.Close()
		}()
		ticker := time.NewTicker(w.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
			}
			current := meter.Snapshot()
			rates, ok := RatesBetween(previous, current)
			previous = current
			if !ok {
				continue
			}
			SendLatest(out, rates)
		}
	}()

	return out, nil
}

// SendLatest は、容量 1 のチャネル out に rates を送る。受け取る側が遅れていれば、古い値を破棄し、今の値だけを残す。送るのは 1 つの goroutine に限る。
func SendLatest(out chan *LiveRates, rates *LiveRates) {
	select {
	case out <- rates:
	default:
		select {
		case <-out:
		default:
		}
		out <- rates
	}
}

// serviceIDOf は、Kotatsu のサービス ID (networkId × 100000 + serviceId) から、放送の service_id を取り出す。
func serviceIDOf(id int64) uint16 {
	const networkFactor = 100000

	sid := id % networkFactor
	if sid < 0 || sid > math.MaxUint16 {
		return 0
	}

	return uint16(sid)
}
