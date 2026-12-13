package stream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

const (
	// timeshiftRatesSpan は、バッファの内訳を数える区間の長さ。PCR の進みで計測する。画面に出す間隔 (1 秒) と同じにする (#2665)。
	timeshiftRatesSpan = time.Second
	// timeshiftRatesTimeout は、バッファの内訳を数えるのにかける時間の上限。ライブの端の近くを数えるときは、チャンクが伸びるのを待つので、
	// 待ちすぎないよう打ち切る。
	timeshiftRatesTimeout = 5 * time.Second
	// pcrTicksPerSecond は、PCR の基準部の 1 秒の値。
	pcrTicksPerSecond = 90_000
	// pcrCycle は、33 ビットの PCR の基準部が一周する値。
	pcrCycle = int64(1) << 33
	// pcrGapTicks は、隣り合う PCR の間がこれより空いたら、TS の穴とみなす量 (基準部の 1 秒)。ブラウザが数えるときと同じ (#2665)。
	// 穴をまたいだ区間は数えず、穴の後の PCR から数え直す。
	pcrGapTicks = pcrTicksPerSecond
)

// ErrNoTimeshiftRates は、バッファの、指定した位置の内訳を数えられなかったことを表す。位置が穴かライブの端の近くにあり、
// 区間の長さの TS を読めなかったときに返す。
var ErrNoTimeshiftRates = errors.New("the timeshift buffer has no span to count at the position")

// errSpanCounted は、区間を数え終えたので、バッファを読むのをやめさせるためのエラー。
var errSpanCounted = errors.New("the span is counted")

// SpanRates は、TS の 1 つの区間の、PID の種類ごとのビットレート。
type SpanRates struct {
	// BPS は、種類ごとのビットレート (bps)。
	BPS KindBytes
	// TotalBPS は、全体のビットレート (bps)。
	TotalBPS int64
}

// TimeshiftRates は、タイムシフトのバッファの、指定した放送時刻の位置の内訳を数える (#2665、設計書 7.5)。
// kyusu の経路でバッファを再生している間に、再生している TS の内訳を出すのに使う。kyusu はバッファを先まで変換するので、
// kyusu が読んでいる TS を数えても、映している場面の内訳にならないためである。
type TimeshiftRates struct {
	source *TimeshiftSource
	// timeout は、1 回数えるのにかける時間の上限。
	timeout time.Duration
}

// NewTimeshiftRates は、source のバッファを数える TimeshiftRates を返す。
func NewTimeshiftRates(source *TimeshiftSource) *TimeshiftRates {
	return &TimeshiftRates{source: source, timeout: timeshiftRatesTimeout}
}

// Measure は、サービス serviceID のバッファを、放送時刻 at の手前の I フレームから読み、PCR が timeshiftRatesSpan 進む区間の
// 種類ごとのビットレートを返す。区間は、PCR_PID の PCR を読んだ時点で区切り、分母は PCR の進みにする。ファイルは実時間より速く読めるので、
// 読んだのにかかった時間は使わない。区間の TS を読めなければ ErrNoTimeshiftRates を返す。
// タイムシフトのディレクトリがなければ ErrNotMounted、サービスを録っていなければ ErrTimeshiftNotFound を返す。
func (r *TimeshiftRates) Measure(ctx context.Context, serviceID int64, at time.Time) (*SpanRates, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	// 区間の終わりまでのチャンクがあればよいので、少し先までのチャンクだけを開く。
	recording, err := r.source.open(ctx, serviceID, at, at.Add(2*timeshiftRatesSpan))
	if errors.Is(err, ErrNoSegment) {
		return nil, ErrNoTimeshiftRates
	}
	if err != nil {
		return nil, err
	}
	counter := newSpanCounter(serviceID, timeshiftRatesSpan)
	err = recording.Write(ctx, counter, recording.Seek(0))
	if rates, ok := counter.result(); ok {
		return rates, nil
	}
	if err == nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errSpanCounted) {
		return nil, ErrNoTimeshiftRates
	}

	return nil, fmt.Errorf("failed to read the timeshift buffer: %w", err)
}

// spanAnchor は、区間の始まりの PCR を読んだ時点。pcr は PCR の基準部、packets と pids は、その PCR を含むパケットまでに数えた、
// 全体と PID ごとのパケットの数。
type spanAnchor struct {
	pcr     int64
	packets int64
	pids    map[uint16]int64
}

// spanCounter は、書き込まれた TS を、PCR_PID の PCR が span 進むまで数える。数え終えたら、Write は errSpanCounted を返す。
// PID の種類の分け方は録画の解析と同じ (ts.PIDQualities)。
type spanCounter struct {
	span     int64
	analyzer *ts.Analyzer
	pcr      *ts.PCRClock
	// rest は、前の Write の末尾の、パケットに満たないバイト。
	rest []byte
	// last は、最後に読んだ PCR の基準部。まだ読んでいなければ -1。
	last   int64
	anchor *spanAnchor
	rates  *SpanRates
}

var _ io.Writer = new(spanCounter)

func newSpanCounter(serviceID int64, span time.Duration) *spanCounter {
	return &spanCounter{
		span: int64(span) * pcrTicksPerSecond / int64(time.Second), analyzer: ts.NewAnalyzer(nil),
		pcr: ts.NewPCRClock(serviceIDOf(serviceID), 0), rest: []byte{}, last: -1, anchor: nil, rates: nil,
	}
}

// Write は、TS をパケットごとにパーサーと PCR に通す。区間の終わりの PCR を含むパケットまで数えたら、errSpanCounted を返す。
func (c *spanCounter) Write(p []byte) (int, error) {
	if c.rates != nil {
		return 0, errSpanCounted
	}
	data := p
	if len(c.rest) > 0 {
		// 前の Write の末尾と合わせて、1 つのパケットにする。
		need := min(ts.PacketSize-len(c.rest), len(data))
		c.rest = append(c.rest, data[:need]...)
		data = data[need:]
		if len(c.rest) < ts.PacketSize {
			return len(p), nil
		}
		packet := c.rest
		c.rest = []byte{}
		if c.feed(packet) {
			return len(p), errSpanCounted
		}
	}
	for len(data) >= ts.PacketSize {
		if c.feed(data[:ts.PacketSize]) {
			return len(p), errSpanCounted
		}
		data = data[ts.PacketSize:]
	}
	c.rest = append(c.rest, data...)

	return len(p), nil
}

// feed は、1 つのパケットをパーサーと PCR に通す。区間を数え終えたら true を返す。
func (c *spanCounter) feed(packet []byte) bool {
	_, _ = c.analyzer.Write(packet)
	c.pcr.Write(packet, time.Time{})

	return c.observe()
}

// observe は、直前のパケットで PCR_PID の PCR を読んでいれば、区間の始まりか終わりとして扱う。区間を数え終えたら true を返す。
func (c *spanCounter) observe() bool {
	pcr, ok := c.pcr.LastPCR()
	if !ok || pcr == c.last {
		return false
	}
	previous := c.last
	c.last = pcr
	// 最初の PCR か、前の PCR から 1 秒より空いたか戻ったら、そこから数え直す。
	if c.anchor == nil || previous < 0 || ticksBetween(previous, pcr) > pcrGapTicks {
		c.anchor = c.anchorAt(pcr)

		return false
	}
	elapsed := ticksBetween(c.anchor.pcr, pcr)
	if elapsed < c.span {
		return false
	}
	c.rates = c.ratesSince(c.anchor, elapsed)

	return true
}

// anchorAt は、今までに数えたパケットの数を、PCR pcr の時点として控える。
func (c *spanCounter) anchorAt(pcr int64) *spanAnchor {
	stats := c.analyzer.Stats()
	pids := make(map[uint16]int64, len(stats.PIDs))
	for _, pid := range stats.PIDs {
		pids[pid.PID] = pid.Packets
	}

	return &spanAnchor{pcr: pcr, packets: stats.Packets, pids: pids}
}

// ratesSince は、anchor から今までに数えたパケットを、PCR の進み elapsed (基準部) で割ったビットレートを返す。
func (c *spanCounter) ratesSince(anchor *spanAnchor, elapsed int64) *SpanRates {
	stats := c.analyzer.Stats()
	pids := make([]*ts.PIDStats, 0, len(stats.PIDs))
	for _, pid := range stats.PIDs {
		diff := *pid
		diff.Packets -= anchor.pids[pid.PID]
		pids = append(pids, &diff)
	}
	bps := func(packets int64) int64 {
		return packets * ts.PacketSize * 8 * pcrTicksPerSecond / elapsed
	}
	rates := &SpanRates{BPS: KindBytes{Video: 0, Audio: 0, Other: 0, PSI: 0, Unknown: 0}, TotalBPS: bps(stats.Packets - anchor.packets)}
	for _, q := range ts.PIDQualities(stats, pids) {
		switch q.Kind {
		case ts.PIDKindVideo:
			rates.BPS.Video += bps(q.Packets)
		case ts.PIDKindAudio:
			rates.BPS.Audio += bps(q.Packets)
		case ts.PIDKindOther:
			rates.BPS.Other += bps(q.Packets)
		case ts.PIDKindPSI:
			rates.BPS.PSI += bps(q.Packets)
		default:
			rates.BPS.Unknown += bps(q.Packets)
		}
	}

	return rates
}

// result は、数え終えていれば、区間のビットレートを返す。
func (c *spanCounter) result() (*SpanRates, bool) {
	return c.rates, c.rates != nil
}

// ticksBetween は、PCR の基準部 from から to までの進みを、一周をまたいでも正の値で返す。to が戻っていれば、一周に近い大きな値になる。
func ticksBetween(from, to int64) int64 {
	return ((to-from)%pcrCycle + pcrCycle) % pcrCycle
}
