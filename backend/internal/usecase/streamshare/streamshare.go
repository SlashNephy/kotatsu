// Package streamshare は、mikan の中で、同じサービスのストリームを録画とタイムシフトで分け合う (設計書 5.7、#2664)。
package streamshare

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/lib/tssplice"
)

const (
	// DefaultSubscriberBufferSize は、受け手ごとにバッファできるバイト数の既定。EDCB で分け合うときと同じにする (#1535)。
	DefaultSubscriberBufferSize = 32 << 20
	// DefaultSpliceTimeout は、優先度を変えて開いたストリームへのつなぎ目を探す長さ。タイムシフトと同じにする (付録 A)。
	DefaultSpliceTimeout = 10 * time.Second
	// DefaultTick は、受け手の優先度と、つなぎ替えの進み具合を確認する間隔。
	DefaultTick = time.Second
	// DefaultRetryInterval は、優先度を変えたストリームを開けなかったか、つなぎ替えられなかったときに、次に試すまでの間隔。
	DefaultRetryInterval = 5 * time.Second
	// readSize は、上流のストリームを 1 回に読む大きさ。TS パケットの区切りで配信できるよう、パケットの大きさの倍数にする。
	readSize = ts.PacketSize * 348
)

// ErrSubscriberTooSlow は、ほかの受け手がいるのに、読むのが遅く、バッファできる上限を超えたので切ったこと。
// 受け手が 1 つだけなら切らず、読み終えるまで上流を読むのを待つ。分け合わないときと同じく、チューナーサーバーからの受信を止める。
var ErrSubscriberTooSlow = errors.New("the shared stream reader was too slow and was cut off")

// errSubscriberClosed は、閉じた受け手を読んだこと。
var errSubscriberClosed = errors.New("the shared stream is closed")

// Options は Streams の設定。0 の項目は既定値にする。
type Options struct {
	SubscriberBufferSize int
	SpliceTimeout        time.Duration
	Tick                 time.Duration
	RetryInterval        time.Duration
}

// Streams は、tunerserver.Client の OpenServiceStream を、サービスとスクランブルの解除の組ごとに 1 本の上流のストリームで分け合う。
// ほかのメソッドは、そのまま client に渡す。
//   - 上流のストリームは、受け手のうち最も高い優先度で開く。
//   - 今の上流より高い優先度の受け手が来たら、その優先度で上流をもう 1 本開き、開けたら受け手を加えて返す。開けなければ、受け手に
//     そのエラーを返す。分け合わないときと同じく、チューナーを確保できない録画は、開けずに終わる。
//   - 受け手が去って最も高い優先度が下がったら、下がった優先度で上流をもう 1 本開く。
//   - 優先度を変えるとき、チューナーサーバーが開いているストリームの優先度を変えられれば (tunerserver.PriorityChanger、#2753)、
//     上流を開き直さずに変える。変えられなければ、上のとおり上流をもう 1 本開く。
//   - 開いた上流へは、前の上流を読み続けながら、つなぎ目を探してつなぎ替える (tssplice)。受け手には、途切れも重なりもなく届く。
//     つなぎ目が SpliceTimeout のうちに見つからなければ、前の上流を閉じて、新しい上流の初めから読む。穴か重なりができうる。
//     新しい上流がつなぎ目の前に切れたら、前の上流を読み続け、RetryInterval の後に開き直す。
//     前の上流がつなぎ目の前に切れたら、新しい上流の初めから読む (#3282)。このときも、穴か重なりができうる。
//   - 上流が切れたら、すべての受け手に、受け取った分を読み終えた後で同じエラーを返す。
//   - 最後の受け手が去ったら、上流を閉じる。
//
// EDCB は、チューナーサーバーの中で同じサービスを分け合い (#1535)、優先度も持たないので、これを使わない。
type Streams struct {
	tunerserver.Client

	clock  clock.Clock
	logger *slog.Logger
	opts   Options

	mu      sync.Mutex
	streams map[streamKey]*shared
	// locks は、streamKey ごとに、上流を開く処理を 1 つずつにする。消さないが、録るサービスの数までしか増えない。
	locks map[streamKey]*sync.Mutex
}

var _ tunerserver.Client = new(Streams)

// streamKey は、上流のストリームを分け合う単位。
type streamKey struct {
	serviceID int64
	decode    bool
}

// New は、client のストリームを分け合う Streams を返す。opts は nil でもよい。
func New(client tunerserver.Client, clk clock.Clock, logger *slog.Logger, opts *Options) *Streams {
	o := Options{SubscriberBufferSize: DefaultSubscriberBufferSize, SpliceTimeout: DefaultSpliceTimeout, Tick: DefaultTick, RetryInterval: DefaultRetryInterval}
	if opts != nil {
		if opts.SubscriberBufferSize > 0 {
			o.SubscriberBufferSize = opts.SubscriberBufferSize
		}
		if opts.SpliceTimeout > 0 {
			o.SpliceTimeout = opts.SpliceTimeout
		}
		if opts.Tick > 0 {
			o.Tick = opts.Tick
		}
		if opts.RetryInterval > 0 {
			o.RetryInterval = opts.RetryInterval
		}
	}

	return &Streams{
		Client: client, clock: clk, logger: logger, opts: o,
		mu: sync.Mutex{}, streams: map[streamKey]*shared{}, locks: map[streamKey]*sync.Mutex{},
	}
}

// shared は、1 つの上流のストリームと、その受け手。フィールドは Streams の mu で守る。
type shared struct {
	key     streamKey
	splicer *tssplice.Splicer
	// open は、上流を、分け合う上流の context で開く。開いている間に abort が終わったら、開くのをやめる。
	open func(abort context.Context, priority int) (io.ReadCloser, error)
	// change は、上流のチューナーの利用者 userID の優先度を、分け合う上流の context で変える。受け手が去っても、上流を閉じるまでは続ける。
	change func(userID string, priority int) error
	// cancel は、分け合う上流の context を止める。
	cancel   context.CancelFunc
	subs     map[*subscriber]int
	priority int
	// userID は、最後に開いた上流のチューナーの利用者の ID。fromUserID は、つなぎ替える前の上流のもの。
	userID     string
	fromUserID string
	// splicing は、priority で開いた上流へつなぎ替えている途中かどうか。from は、つなぎ替える前の上流の優先度。
	splicing      bool
	from          int
	spliceStarted time.Time
	spliceFailed  bool
	// spliced は、つなぎ替えを終えたら (失敗しても) 閉じる。つなぎ替えていなければ、閉じている。
	spliced chan struct{}
	// retryAt は、優先度を変えたストリームを開けなかったときに、次に開く時刻。
	retryAt time.Time
	// inPlaceUnsupported は、上流の優先度を開き直さずに変えられないと分かったかどうか (#2753)。分かったら、この上流では試さない。
	inPlaceUnsupported bool
	closing            bool
	// wake は、受け手が読み進めたか、加わったか去ったか、上流を閉じたことを、relieve に通知する。
	wake chan struct{}
	// done は、上流を閉じ終えたら閉じる。
	done     chan struct{}
	doneOnce sync.Once
}

// OpenServiceStream は、serviceID のストリームの受け手を返す。同じサービスの上流を開いていれば、分け合う。
func (s *Streams) OpenServiceStream(ctx context.Context, serviceID int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	o := tunerserver.StreamOptions{Decode: false, Priority: 0}
	if opts != nil {
		o = *opts
	}
	key := streamKey{serviceID: serviceID, decode: o.Decode}
	lock := s.keyLock(key)
	for {
		lock.Lock()
		sub, wait, err := s.tryOpen(ctx, key, &o)
		lock.Unlock()
		if wait == nil {
			return sub, err
		}
		// 待つ間は key の排他を放す。見張りが優先度を変えるのに、同じ排他を取るためである。
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-wait:
		}
	}
}

// tryOpen は、key の上流の受け手を返す。上流を閉じている途中か、opts の優先度より低い優先度へつなぎ替えている途中なら、
// 受け手を返さずに、それが終わったら閉じるチャネルを返す。key の排他を取ってから呼ぶ。
func (s *Streams) tryOpen(ctx context.Context, key streamKey, opts *tunerserver.StreamOptions) (io.ReadCloser, <-chan struct{}, error) {
	s.mu.Lock()
	sh := s.streams[key]
	switch {
	case sh == nil:
		s.mu.Unlock()
		sub, err := s.start(ctx, key, opts)

		return sub, nil, err
	case sh.closing:
		s.mu.Unlock()

		return nil, sh.done, nil
	case opts.Priority <= sh.priority:
		// つなぎ替えている途中でも、つなぎ替える先の優先度で足りれば加わる。上流が詰まってつなぎ替えが進まなくても、待たせないためである。
		sub := s.join(ctx, sh, opts.Priority, sh.userID)
		s.mu.Unlock()

		return sub, nil, nil
	case sh.splicing:
		// より高い優先度が要るが、つなぎ替えている途中なので、終わるのを待ってから開く。見張りが SpliceTimeout で打ち切る。
		spliced := sh.spliced
		s.mu.Unlock()

		return nil, spliced, nil
	default:
		s.mu.Unlock()
		sub, err := s.upgrade(ctx, sh, opts)

		return sub, nil, err
	}
}

// keyLock は、key の上流を開く処理の排他を返す。
func (s *Streams) keyLock(key streamKey) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.locks[key]
	if l == nil {
		l = &sync.Mutex{}
		s.locks[key] = l
	}

	return l
}

// start は、key の上流を開き、最初の受け手を返す。key の排他を取ってから呼ぶ。
func (s *Streams) start(ctx context.Context, key streamKey, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	// 受け手の context の値 (トレースなど) は引き継ぎ、止まることは引き継がない。上流は受け手ではなく、分け合う上流が持つ context で開く。
	// 最初の受け手が先に去っても、ほかの受け手のために上流を開いたままにするためである。
	baseCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	upstream, err := s.openDetached(ctx, baseCtx, key.serviceID, opts)
	if err != nil {
		cancel()

		return nil, err
	}

	return s.begin(ctx, baseCtx, cancel, key, upstream, opts.Priority), nil
}

// openDetached は、上流を base で開く。開いている間に ctx が終わったら、開くのをやめる。開いた後は、ctx が終わっても閉じない。
func (s *Streams) openDetached(ctx, base context.Context, serviceID int64, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	openCtx, cancel := context.WithCancel(base)
	stop := context.AfterFunc(ctx, cancel)
	upstream, err := s.Client.OpenServiceStream(openCtx, serviceID, opts)
	if !stop() {
		// 開いている間に ctx が終わった。
		if err == nil {
			_ = upstream.Close()
		}
		cancel()

		return nil, context.Cause(ctx)
	}
	if err != nil {
		cancel()

		return nil, err
	}

	return &detached{ReadCloser: upstream, cancel: cancel}, nil
}

// detached は、openDetached で開いた上流。閉じたら、開いた context も止める。
type detached struct {
	io.ReadCloser

	cancel context.CancelFunc
}

func (d *detached) Close() error {
	err := d.ReadCloser.Close()
	d.cancel()

	return err
}

func (d *detached) TunerUserID() string {
	return userIDOf(d.ReadCloser)
}

// begin は、priority で開いた upstream を key の上流にして、最初の受け手を返す。key の排他を取ってから呼ぶ。
// ctx は最初の受け手の context、base は上流を開いた context で、cancel で止める。
func (s *Streams) begin(
	ctx, base context.Context, cancel context.CancelFunc, key streamKey, upstream io.ReadCloser, priority int,
) io.ReadCloser {
	closed := make(chan struct{})
	close(closed)
	sh := &shared{
		key: key, splicer: nil, cancel: cancel, subs: map[*subscriber]int{}, priority: priority,
		open: func(abort context.Context, priority int) (io.ReadCloser, error) {
			return s.openDetached(abort, base, key.serviceID, &tunerserver.StreamOptions{Decode: key.decode, Priority: priority})
		},
		change: func(userID string, priority int) error {
			changer, ok := s.Client.(tunerserver.PriorityChanger)
			if !ok {
				return tunerserver.ErrPriorityChangeUnsupported
			}

			return changer.ChangeStreamPriority(base, userID, priority)
		},
		userID: userIDOf(upstream), fromUserID: "", splicing: false, from: priority, spliceStarted: time.Time{}, spliceFailed: false, spliced: closed,
		retryAt: time.Time{}, inPlaceUnsupported: false, closing: false, wake: make(chan struct{}, 1), done: make(chan struct{}), doneOnce: sync.Once{},
	}
	sh.splicer = tssplice.New(upstream, &tssplice.Options{OnFailure: func(err error) { s.spliceFailed(sh, err) }})
	s.mu.Lock()
	s.streams[key] = sh
	sub := s.join(ctx, sh, priority, sh.userID)
	s.mu.Unlock()
	go s.pump(sh)
	go s.watch(base, sh)

	return sub
}

// upgrade は、sh より高い優先度の受け手のために、その優先度で上流をもう 1 本開き、つなぎ替え始めて、受け手を返す。
// 開けなければ、受け手を加えずにエラーを返す。key の排他を取ってから呼ぶ。
// 上流は、受け手の ctx ではなく、分け合う上流の context で開く。この受け手が先に去っても、ほかの受け手が読み続けるためである。
func (s *Streams) upgrade(ctx context.Context, sh *shared, opts *tunerserver.StreamOptions) (io.ReadCloser, error) {
	if s.changeInPlace(ctx, sh, opts.Priority) {
		s.mu.Lock()
		if !sh.closing {
			sh.priority = opts.Priority
			if ctx.Err() != nil {
				// 変えている間に受け手が去った。上げた優先度は、見張りが残りの受け手の優先度に戻す。
				s.mu.Unlock()

				return nil, context.Cause(ctx)
			}
			sub := s.join(ctx, sh, opts.Priority, sh.userID)
			s.mu.Unlock()

			return sub, nil
		}
		// 変えている間に、上流が切れたか、受け手が全員去った。開き直す。
		s.mu.Unlock()
		<-sh.done

		return s.start(ctx, sh.key, opts)
	}
	upstream, err := sh.open(ctx, opts.Priority)
	if err != nil {
		s.mu.Lock()
		closing := sh.closing
		s.mu.Unlock()
		if !closing || ctx.Err() != nil {
			return nil, err
		}
		// 開いている間に、前の上流が切れたか、受け手が全員去り、開いていた context も止まった。開き直す。
		<-sh.done

		return s.start(ctx, sh.key, opts)
	}
	s.mu.Lock()
	if sh.closing {
		// 開いている間に、前の上流が切れたか、受け手が全員去った。開いた上流は、閉じた上流の context で開いたので閉じ、開き直す。
		s.mu.Unlock()
		_ = upstream.Close()
		<-sh.done

		return s.start(ctx, sh.key, opts)
	}
	s.offer(sh, upstream, opts.Priority)
	sub := s.join(ctx, sh, opts.Priority, sh.userID)
	s.mu.Unlock()

	return sub, nil
}

// offer は、priority で開いた upstream へ、つなぎ替え始める。mu を取ってから呼ぶ。
func (s *Streams) offer(sh *shared, upstream io.ReadCloser, priority int) {
	sh.splicer.Offer(upstream)
	sh.from, sh.priority, sh.fromUserID = sh.priority, priority, sh.userID
	sh.splicing, sh.spliceStarted, sh.spliceFailed = true, s.clock.Now(), false
	sh.spliced = make(chan struct{})
	if id := userIDOf(upstream); id != "" {
		sh.userID = id
	}
	// 新しい上流では、開き直さずに優先度を変えられるかを、もう一度試す。前の上流で分かったのは、その上流のことだからである。
	sh.inPlaceUnsupported = false
	s.logger.Info("splicing the shared stream into one with a new priority",
		slog.Int64("service_id", sh.key.serviceID), slog.Int("from", sh.from), slog.Int("to", priority))
}

// spliceFailed は、新しい上流がつなぎ目の前に切れたことを記録する。読み込みのループから呼ばれる。
func (s *Streams) spliceFailed(sh *shared, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sh.spliceFailed = true
	s.logger.Warn("the stream opened with the new priority ended before splicing; keeping the previous one",
		slog.Int64("service_id", sh.key.serviceID), slog.Int("priority", sh.priority), slog.Any("error", err))
}

// join は、sh に受け手を加えて返す。mu を取ってから呼ぶ。
func (s *Streams) join(ctx context.Context, sh *shared, priority int, userID string) *subscriber {
	sub := &subscriber{
		streams: s, sh: sh, limit: s.opts.SubscriberBufferSize, userID: userID,
		mu: sync.Mutex{}, signal: make(chan struct{}, 1), queue: [][]byte{}, head: nil, queued: 0,
		err: nil, closed: false, closeErr: nil, stopWatch: func() bool { return false },
	}
	sh.subs[sub] = priority
	notify(sh.wake)
	// ほかのストリームと同じく、ctx が終わったら閉じる。
	sub.stopWatch = context.AfterFunc(ctx, func() { _ = sub.closeWith(context.Cause(ctx)) })

	return sub
}

// pump は、上流を読み、パケットの区切りで受け手に配信する。上流が切れたら、受け手に、受け取った分を読み終えた後で同じエラーを返させる。
func (s *Streams) pump(sh *shared) {
	buf := make([]byte, readSize)
	for {
		n, err := sh.splicer.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			s.publish(sh, chunk)
		}
		if err == nil {
			continue
		}

		s.mu.Lock()
		if sh.closing {
			// 最後の受け手が去って閉じたので、読めなくなった。
			s.mu.Unlock()

			return
		}
		if sh.splicer.Pending() {
			// エラーを受け取ってから mu を取るまでに、新しい上流が開いた。読み続ければ、そちらへ移る (#3282)。
			s.mu.Unlock()

			continue
		}
		subs := s.close(sh)
		s.mu.Unlock()
		s.shutdown(sh)
		for _, sub := range subs {
			sub.end(err)
		}

		return
	}
}

// publish は、chunk を受け手に配信する。バッファが上限を超えた受け手は、relieve で扱う。
func (s *Streams) publish(sh *shared, chunk []byte) {
	s.mu.Lock()
	for sub := range sh.subs {
		if !sub.push(chunk) {
			delete(sh.subs, sub)
		}
	}
	if len(sh.subs) == 0 && !sh.closing {
		s.close(sh)
		s.mu.Unlock()
		s.shutdown(sh)

		return
	}
	s.mu.Unlock()
	s.relieve(sh)
}

// relieve は、バッファが上限を超えた受け手を扱う。全員が超えていれば、切らずに、誰かが読み進めるか、受け手が加わるか去るまで、
// 上流を読むのを待つ。分け合わないときと同じく、チューナーサーバーからの受信を止める。録画とタイムシフトが同じストレージの詰まりで
// 遅れても、両方を切らないためである。上限の下の受け手がいれば待たずに配信を続け、上限の 2 倍を超えた受け手を切る。
// 上限の 2 倍まで待つのは、待った後に読み進める順番の差で、読み進めている受け手を切らないためである。
func (s *Streams) relieve(sh *shared) {
	for {
		s.mu.Lock()
		if sh.closing {
			s.mu.Unlock()

			return
		}
		keeping := false
		for sub := range sh.subs {
			if sub.queuedBytes() <= sub.limit {
				keeping = true

				break
			}
		}
		if keeping {
			for sub := range sh.subs {
				if sub.queuedBytes() > 2*sub.limit {
					delete(sh.subs, sub)
					sub.cut()
				}
			}
			s.mu.Unlock()

			return
		}
		s.mu.Unlock()
		<-sh.wake
	}
}

// close は、sh を閉じ始め、一覧から外し、残っていた受け手を返す。mu を取ってから呼ぶ。
func (s *Streams) close(sh *shared) []*subscriber {
	sh.closing = true
	if s.streams[sh.key] == sh {
		delete(s.streams, sh.key)
	}
	subs := make([]*subscriber, 0, len(sh.subs))
	for sub := range sh.subs {
		subs = append(subs, sub)
	}
	sh.subs = map[*subscriber]int{}
	notify(sh.wake)
	if sh.splicing {
		sh.splicing = false
		close(sh.spliced)
	}

	return subs
}

// shutdown は、上流を閉じ、閉じ終えたことを通知する。
func (s *Streams) shutdown(sh *shared) {
	sh.doneOnce.Do(func() {
		_ = sh.splicer.Close()
		sh.cancel()
		close(sh.done)
	})
}

// leave は、sub を受け手から外す。最後の受け手なら、上流を閉じる。優先度が下がったら、見張りが開き直す。
func (s *Streams) leave(sh *shared, sub *subscriber) {
	s.mu.Lock()
	if _, ok := sh.subs[sub]; !ok {
		s.mu.Unlock()

		return
	}
	delete(sh.subs, sub)
	notify(sh.wake)
	last := len(sh.subs) == 0 && !sh.closing
	if last {
		s.close(sh)
	}
	s.mu.Unlock()
	if last {
		s.shutdown(sh)
	}
}

// watch は、Tick ごとに、つなぎ替えの進み具合と、受け手の最も高い優先度を確認する。上流を閉じたら返る。
// ctx は、分け合う上流の context。
func (s *Streams) watch(ctx context.Context, sh *shared) {
	ticker := time.NewTicker(s.opts.Tick)
	defer ticker.Stop()
	for {
		select {
		case <-sh.done:
			return
		case <-ticker.C:
		}
		s.check(ctx, sh)
	}
}

// check は、つなぎ替えを終えたかを確認し、上流の優先度が受け手の最も高い優先度と違えば、その優先度で上流を開き直す。
func (s *Streams) check(ctx context.Context, sh *shared) {
	s.mu.Lock()
	if sh.closing {
		s.mu.Unlock()

		return
	}
	now := s.clock.Now()
	if sh.splicing {
		switch {
		case !sh.splicer.Pending():
			if sh.spliceFailed {
				sh.priority, sh.userID, sh.retryAt = sh.from, sh.fromUserID, now.Add(s.opts.RetryInterval)
			}
			sh.splicing = false
			close(sh.spliced)
		case !now.Before(sh.spliceStarted.Add(s.opts.SpliceTimeout)):
			s.logger.Warn("could not find where to splice the shared stream; switching to the start of the new one",
				slog.Int64("service_id", sh.key.serviceID), slog.Int("priority", sh.priority))
			// 前の上流を閉じれば、読み込みのループが新しい上流へ移る。次の確認で、つなぎ替えを終えたとみなす。
			// 上流を閉じるのを、mu を持ったまま待たない。
			splicer := sh.splicer
			s.mu.Unlock()
			splicer.Abandon()

			return
		default:
			s.mu.Unlock()

			return
		}
	}
	desired, ok := highest(sh.subs)
	if !ok || desired == sh.priority || now.Before(sh.retryAt) {
		s.mu.Unlock()

		return
	}
	s.mu.Unlock()
	s.reprioritize(ctx, sh)
}

// reprioritize は、受け手の最も高い優先度で上流を開き、つなぎ替え始める。開けなければ、RetryInterval の後に開き直す。
func (s *Streams) reprioritize(ctx context.Context, sh *shared) {
	lock := s.keyLock(sh.key)
	lock.Lock()
	defer lock.Unlock()

	s.mu.Lock()
	desired, ok := highest(sh.subs)
	if sh.closing || sh.splicing || !ok || desired == sh.priority {
		s.mu.Unlock()

		return
	}
	s.mu.Unlock()
	if s.changeInPlace(ctx, sh, desired) {
		s.mu.Lock()
		if !sh.closing {
			sh.priority = desired
		}
		s.mu.Unlock()

		return
	}
	upstream, err := sh.open(ctx, desired)
	s.mu.Lock()
	if err != nil {
		if !sh.closing {
			sh.retryAt = s.clock.Now().Add(s.opts.RetryInterval)
			s.logger.Warn("failed to open the shared stream with the new priority; retrying",
				slog.Int64("service_id", sh.key.serviceID), slog.Int("from", sh.priority), slog.Int("to", desired), slog.Any("error", err))
		}
		s.mu.Unlock()

		return
	}
	if sh.closing {
		s.mu.Unlock()
		_ = upstream.Close()

		return
	}
	s.offer(sh, upstream, desired)
	s.mu.Unlock()
}

// changeInPlace は、上流のチューナーの利用者の優先度を、上流を開き直さずに priority に変え、変えられたら true を返す (#2753)。
// チューナーサーバーが変えられないか、上流の利用者の ID が分からないか、つなぎ替えている途中 (利用者が 2 人いる) なら、試さずに false を返す。
// 変えられなければ、呼び出し側が priority で上流を開き直す。チューナーサーバーが API を持たないか、上流がもう終わっていると分かったら、
// この上流では、以後は試さない。key の排他を取ってから呼ぶ。HTTP の要求を送るので、mu は取らずに呼ぶ。sh.priority は呼び出し側が書く。
func (s *Streams) changeInPlace(ctx context.Context, sh *shared, priority int) bool {
	if ctx.Err() != nil {
		return false
	}
	s.mu.Lock()
	userID, skip := sh.userID, sh.closing || sh.splicing || sh.inPlaceUnsupported
	s.mu.Unlock()
	if userID == "" || skip {
		return false
	}
	// 要求が届いた後に受け手の ctx が終わると、チューナーサーバーでは変わったのに、変えられなかったとみなし、見張りが元に戻せない。
	// 受け手の ctx は使わず、受け手が去っても結果を受け取る。要求の時間の上限は、チューナーサーバーのクライアントが付ける。
	if err := sh.change(userID, priority); err != nil {
		s.mu.Lock()
		closing := sh.closing
		if errors.Is(err, tunerserver.ErrPriorityChangeUnsupported) {
			sh.inPlaceUnsupported = true
		}
		s.mu.Unlock()
		// API を持たないサーバー (Mirakurun など) では、要求を送らずに返るので、ログに残さない。
		if ctx.Err() == nil && !closing && !errors.Is(err, tunerserver.ErrPriorityChangeUnsupported) {
			s.logger.Warn("failed to change the priority of the shared stream in place; reopening it with the new priority",
				slog.Int64("service_id", sh.key.serviceID), slog.Int("to", priority), slog.Any("error", err))
		}

		return false
	}
	s.logger.Info("changed the priority of the shared stream in place",
		slog.Int64("service_id", sh.key.serviceID), slog.Int("to", priority))

	return true
}

// setPriority は、受け手 sub の優先度を priority に変える (#2753)。上流の優先度で足りれば、受け手の優先度だけを変える。下がった分は、
// 見張りが上流の優先度を下げる。上流より高い優先度が要るなら、上流を開き直さずに変えられたときだけ変える。変えられなければ、
// tunerserver.ErrPriorityChangeUnsupported を返し、受け手の優先度は変えない。受け手は、新しい優先度で開き直してつなぎ替える。
func (s *Streams) setPriority(ctx context.Context, sub *subscriber, priority int) error {
	sh := sub.sh
	lock := s.keyLock(sh.key)
	lock.Lock()
	defer lock.Unlock()

	s.mu.Lock()
	_, ok := sh.subs[sub]
	switch {
	case !ok || sh.closing:
		s.mu.Unlock()

		return fmt.Errorf("%w: the shared stream is closed", tunerserver.ErrPriorityChangeUnsupported)
	case priority <= sh.priority:
		sh.subs[sub] = priority
		s.mu.Unlock()

		return nil
	}
	s.mu.Unlock()
	if !s.changeInPlace(ctx, sh, priority) {
		return tunerserver.ErrPriorityChangeUnsupported
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !sh.closing {
		// 変えている間に受け手が去っていても、見張りが残りの受け手の優先度に戻せるよう、変えたことを記録する。
		sh.priority = priority
	}
	if _, ok := sh.subs[sub]; !ok || sh.closing {
		return fmt.Errorf("%w: the shared stream is closed", tunerserver.ErrPriorityChangeUnsupported)
	}
	sh.subs[sub] = priority

	return nil
}

// highest は、受け手の最も高い優先度を返す。受け手がいなければ false を返す。
func highest(subs map[*subscriber]int) (int, bool) {
	first := true
	var top int
	for _, priority := range subs {
		if first || priority > top {
			top, first = priority, false
		}
	}

	return top, !first
}

// userIDOf は、ストリームのチューナーの利用者の ID を返す。返さないストリームなら空を返す。
func userIDOf(stream io.ReadCloser) string {
	if identified, ok := stream.(tunerserver.TunerUserIdentifier); ok {
		return identified.TunerUserID()
	}

	return ""
}
