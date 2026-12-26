// Package tssplice は、同じサービスを別に開いた 2 つのストリームを、途切れも重なりもなくつなぎ替える (設計書 5.7、#2664)。
package tssplice

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"sync"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

const (
	// spliceKeyPackets は、つなぎ目を探すときに照合する、前のストリームの最後のパケットの数。
	spliceKeyPackets = 32
	// maxSpliceBuffer は、つなぎ目が見つかるまで、新しいストリームをバッファに置く上限。地上波の 1 秒は約 2 MB である。
	maxSpliceBuffer = 64 << 20
	// maxHandedOverBuffer は、つなぎ替えた後に、読み込みのループが返していない分を置いておく上限。
	maxHandedOverBuffer = 4 << 20
	// spliceReadSize は、新しいストリームを 1 回に読む長さ。
	spliceReadSize = 64 << 10
	// readPackets は、前のストリームを 1 回に読む TS パケットの数。
	readPackets = 256
	// patPID は、PAT の PID。
	patPID = 0
)

// ErrFailed は、新しく開いたストリームへ、つなぎ目を見つけられなかったこと。前のストリームを閉じて、開き直す。
var ErrFailed = errors.New("failed to splice the stream into the newly opened one")

// errPreviousEnded は、つなぎ目を見つける前に前のストリームが切れたので、新しいストリームの初めへ移ったこと。Read は返さない。
var errPreviousEnded = errors.New("the previous stream ended before splicing")

// errSpliceBufferFull は、つなぎ目が見つかる前に、新しいストリームのバッファの上限を超えたこと。
var errSpliceBufferFull = errors.New("the newly opened stream exceeded the splice buffer")

// Options は Splicer の設定。
type Options struct {
	// OnFailure を渡すと、新しいストリームが、つなぎ目を見つける前に切れたか、バッファの上限を超えたとき、Read に ErrFailed を返さず、
	// 新しいストリームを閉じて、前のストリームを読み続ける。そのうえで、OnFailure に理由を渡す。読み込みのループから呼ぶ。
	OnFailure func(err error)
}

// Splicer は、読んでいるストリームを、同じサービスを別に開いたストリームへ、途切れさせずにつなぎ替える (設計書 5.7、#2664)。
// チューナーサーバーは、同じチャンネルのストリームを 1 つのチューナーで流すので、2 つのストリームは同じ並びのパケットを流す。
// ストリームごとに作り直す PAT の continuity_counter だけが違う。そこで、新しいストリームを開いてバッファに読み込みながら、前のストリームを読み続け、
// 前のストリームが最後に書いたパケットの並びを新しいストリームの中に見つけたら、その続きから新しいストリームを読む。
// 前のストリームは閉じる。PAT の continuity_counter は、前のストリームから続くように書き換える。
// Read は読み込みのループだけが呼び、Offer、Pending、Abandon、Close は見張りの goroutine も呼ぶ。
type Splicer struct {
	mu      sync.Mutex
	current io.ReadCloser
	next    *bufferedStream
	closed  bool
	opts    Options
	// abandoned は、Abandon で、つなぎ目を探すのをやめたこと。前のストリームが切れたら、新しいストリームの最新の位置へ移る。
	abandoned bool

	// 以下は読み込みのループだけが触る。
	buf     []byte
	carried int
	out     []byte
	// err は、out を返し終えてから返すエラー。
	err error
	// tail は、前のストリームが最後に書いたパケット (PAT の continuity_counter を 0 にしたもの)。古い順に並べる。
	tail [][]byte
	// lastPAT は、最後に書いた PAT の continuity_counter。wrotePAT が偽なら、まだ書いていない。
	lastPAT  byte
	wrotePAT bool
	// patOffset は、今のストリームの PAT の continuity_counter に足す値。resyncPAT なら、次の PAT で決め直す。
	patOffset byte
	resyncPAT bool
}

// New は、stream を読む Splicer を返す。opts は nil でもよい。
func New(stream io.ReadCloser, opts *Options) *Splicer {
	o := Options{OnFailure: nil}
	if opts != nil {
		o = *opts
	}

	return &Splicer{
		mu: sync.Mutex{}, current: stream, next: nil, closed: false, opts: o, abandoned: false,
		buf: make([]byte, readPackets*ts.PacketSize), carried: 0, out: nil, err: nil, tail: [][]byte{},
		lastPAT: 0, wrotePAT: false, patOffset: 0, resyncPAT: false,
	}
}

// Abandon は、つなぎ目を探すのをやめて、前のストリームを閉じる。読み込みのループは、前のストリームが切れたのを見て新しいストリームへ
// 移り、その時点までにバッファに置いた分を破棄して、その後に届いた分から読み続ける。前のストリームが書いた分と重ならないようにするためである。
// その代わり、前のストリームの続きとの間に、穴ができうる。つなぎ目を探していなければ、何もしない。
func (s *Splicer) Abandon() {
	s.mu.Lock()
	// 2 度目からは、前のストリームをもう閉じたので何もしない。
	pending := s.next != nil && !s.abandoned
	current := s.current
	if pending {
		s.abandoned = true
	}
	s.mu.Unlock()
	if pending {
		_ = current.Close()
	}
}

// Close は、今のストリームと、つなぎ目を探しているストリームを閉じる。止まっている Read も抜ける。
func (s *Splicer) Close() error {
	s.mu.Lock()
	s.closed = true
	current, next := s.current, s.next
	s.next = nil
	s.mu.Unlock()
	if next != nil {
		_ = next.Close()
	}

	return current.Close()
}

// Read は、TS パケットの区切りで揃えたデータを返す。
func (s *Splicer) Read(p []byte) (int, error) {
	for len(s.out) == 0 {
		if s.err == nil {
			s.err = s.fill()
		} else if !s.takeOver() {
			return 0, s.err
		}
		// 前のストリームが切れても、新しいストリームへ移ったので、読み続ける。
		if errors.Is(s.err, errPreviousEnded) {
			s.err = nil
		}
	}
	n := copy(p, s.out)
	s.out = s.out[n:]

	return n, nil
}

// offer は、優先度を変えて開いたストリームを渡し、つなぎ目を探し始める。閉じた後なら、渡したストリームを閉じる。
func (s *Splicer) Offer(stream io.ReadCloser) {
	next := newBufferedStream(stream)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.next != nil {
		_ = next.Close()

		return
	}
	s.next = next
}

// pending は、つなぎ目を探しているストリームがあるかどうかを返す。
func (s *Splicer) Pending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.next != nil
}

// fill は、今のストリームを 1 回読み、パケットを out に足す。つなぎ目を見つけたら、新しいストリームへ移る。
func (s *Splicer) fill() error {
	s.mu.Lock()
	current, next := s.current, s.next
	s.mu.Unlock()
	n, readErr := current.Read(s.buf[s.carried:])
	data := s.buf[:s.carried+n]
	whole := len(data) - len(data)%ts.PacketSize
	for offset := 0; offset < whole; offset += ts.PacketSize {
		packet := data[offset : offset+ts.PacketSize]
		s.emit(packet)
		if next == nil {
			continue
		}
		s.remember(packet)
		if at, ok := next.find(s.tail); ok {
			// つなぎ目より後に前のストリームから読んだパケットは、新しいストリームから読み直すので書かない。
			s.carried = 0
			if !s.switchTo(current, next, at+1) {
				return io.ErrClosedPipe
			}

			return nil
		}
	}
	s.carried = copy(s.buf, data[whole:])
	if next == nil {
		return readErr
	}

	return s.settle(current, next, readErr)
}

// takeOver は、前のストリームが切れたエラーを返す前に、つなぎ替える先を読み直し、あれば settle に渡して true を返す。
// fill が前のストリームを読んで待っている間や、読んだ分を返している間に、Offer で渡されることがあるためである (#3282)。
func (s *Splicer) takeOver() bool {
	// 新しいストリームへ移れなかったと決めた後は、録る側が開き直す。
	if errors.Is(s.err, ErrFailed) {
		return false
	}
	s.mu.Lock()
	current, next := s.current, s.next
	s.mu.Unlock()
	if next == nil {
		return false
	}
	err := s.settle(current, next, s.err)
	// 新しいストリームも切れていたら、つなぎ替えの失敗ではなく、前のストリームが切れたことを返す。録る側は、つなぎ替えに失敗したときは
	// 間隔を空けずに開き直すが、どちらも切れたときは、間隔を空けて開き直す。
	if errors.Is(err, ErrFailed) {
		return false
	}
	s.err = err

	return true
}

// settle は、つなぎ目を見つけられないまま、新しいストリームが切れたか、前のストリームが切れたときの扱いを決める。
// readErr は、前のストリームを読んだときのエラー。
func (s *Splicer) settle(current io.ReadCloser, next *bufferedStream, readErr error) error {
	previousEnded := readErr != nil
	if err := next.failed(); err != nil {
		if s.opts.OnFailure == nil {
			return errors.Join(ErrFailed, err)
		}
		// つなぎ目を探すのをやめる前に通知する。Pending が偽になったのを見た側が、失敗したことを読めるようにするためである。
		s.opts.OnFailure(err)
		if !s.dropNext(next) {
			// 見張りが閉じた。
			return io.ErrClosedPipe
		}

		return readErr
	}
	if !previousEnded {
		return nil
	}
	// つなぎ目を見つける前に前のストリームが切れたら、新しいストリームの初めから読む。穴か重なりができうるが、開き直すよりは短い。
	// Abandon で閉じたなら、移る時点で新しいストリームのバッファにある分を破棄し、その後に届く分から読む。前のストリームが書いた分と
	// 重ならないようにするためである。Abandon の後に届いた分も破棄するので、穴が広がることはあるが、重なりは作らない。
	s.carried = 0
	at := 0
	s.mu.Lock()
	abandoned := s.abandoned
	s.mu.Unlock()
	if abandoned {
		at = next.packets()
	}
	if !s.switchTo(current, next, at) {
		// 見張りが閉じて、前のストリームが切れた。新しいストリームのバッファは書かない。
		return readErr
	}

	return fmt.Errorf("%w: %w", errPreviousEnded, readErr)
}

// dropNext は、つなぎ目を探すのをやめて、新しいストリームを閉じる。見張りがもう閉じていたら、false を返す。
func (s *Splicer) dropNext(next *bufferedStream) bool {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()

		return false
	}
	s.next, s.abandoned = nil, false
	s.mu.Unlock()
	_ = next.Close()
	s.tail = s.tail[:0]

	return true
}

// remember は、前のストリームが書いたパケットを tail に足す。
func (s *Splicer) remember(packet []byte) {
	if len(s.tail) == spliceKeyPackets {
		s.tail = s.tail[1:]
	}
	s.tail = append(s.tail, normalizePacket(packet))
}

// switchTo は、新しいストリームの at 番目のパケットから読むよう移り、前のストリームを閉じる。
// 見張りがもう閉じていたら、移らずに false を返す。閉じた後に、新しいストリームのバッファを書かないためである。
func (s *Splicer) switchTo(previous io.ReadCloser, next *bufferedStream, at int) bool {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()

		return false
	}
	next.handOver(at)
	s.current, s.next, s.abandoned = next, nil, false
	s.mu.Unlock()
	_ = previous.Close()
	s.tail = s.tail[:0]
	s.resyncPAT = true

	return true
}

// emit は、パケットを out に足す。PAT の continuity_counter は、前に書いた PAT から続くように書き換える。
func (s *Splicer) emit(packet []byte) {
	start := len(s.out)
	s.out = append(s.out, packet...)
	if packetPID(packet) != patPID || packet[3]&0x10 == 0 {
		return
	}
	cc := packet[3] & 0x0f
	if s.resyncPAT {
		if s.wrotePAT {
			s.patOffset = (s.lastPAT + 1 - cc) & 0x0f
		}
		s.resyncPAT = false
	}
	cc = (cc + s.patOffset) & 0x0f
	s.out[start+3] = s.out[start+3]&0xf0 | cc
	s.lastPAT, s.wrotePAT = cc, true
}

// normalizePacket は、照合するために、PAT の continuity_counter を 0 にしたパケットのコピーを返す。
func normalizePacket(packet []byte) []byte {
	normalized := append([]byte{}, packet...)
	if packetPID(normalized) == patPID {
		normalized[3] &= 0xf0
	}

	return normalized
}

// packetPID は、TS パケットの PID を返す。
func packetPID(packet []byte) int {
	return int(packet[1]&0x1f)<<8 | int(packet[2])
}

func packetKey(normalized []byte) uint64 {
	h := fnv.New64a()
	_, _ = h.Write(normalized)

	return h.Sum64()
}

// bufferedStream は、優先度を変えて開いたストリームを、裏で読んでバッファに置く。つなぎ目を探す間は、パケットの位置を引けるようにする。
// つなぎ替えた後は、バッファから順に返す io.ReadCloser になる。
type bufferedStream struct {
	stream io.ReadCloser

	mu   sync.Mutex
	cond *sync.Cond
	data []byte
	// index は、パケットの位置を、PAT の continuity_counter を 0 にしたパケットの値から引く。つなぎ替えた後は nil。
	index   map[uint64][]int
	indexed int
	// pos は、つなぎ替えた後に、次に返す data の位置。
	pos    int
	err    error
	closed bool
}

func newBufferedStream(stream io.ReadCloser) *bufferedStream {
	b := &bufferedStream{
		stream: stream, mu: sync.Mutex{}, cond: nil, data: []byte{}, index: map[uint64][]int{}, indexed: 0, pos: 0, err: nil, closed: false,
	}
	b.cond = sync.NewCond(&b.mu)
	go b.pump()

	return b
}

func (b *bufferedStream) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for b.pos == len(b.data) && b.err == nil && !b.closed {
		b.cond.Wait()
	}
	if b.closed {
		return 0, io.ErrClosedPipe
	}
	if b.pos == len(b.data) {
		return 0, b.err
	}
	n := copy(p, b.data[b.pos:])
	b.pos += n
	// 返した分は、バッファから外す。つなぎ目を探す間に大きくなった領域は、手放す。
	if b.pos == len(b.data) {
		if cap(b.data) > maxHandedOverBuffer {
			b.data = nil
		}
		b.data, b.pos = b.data[:0], 0
	}
	// 読み込みのループが追いつくまで止めていた pump を起こす。
	b.cond.Broadcast()

	return n, nil
}

func (b *bufferedStream) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()

		return nil
	}
	b.closed = true
	b.cond.Broadcast()
	b.mu.Unlock()

	return b.stream.Close()
}

// pump は、ストリームを読み続けてバッファに置く。つなぎ目を探す間に maxSpliceBuffer を超えたら、やめる。
// つなぎ替えた後は、読み込みのループが返していない分が maxHandedOverBuffer を超えたら、追いつくまで読まずに待つ。
// 書き込みが詰まったときに、メモリーを増やし続けず、今までと同じくチューナーサーバーからの受信を止めるためである。
func (b *bufferedStream) pump() {
	buf := make([]byte, spliceReadSize)
	for {
		b.mu.Lock()
		for b.index == nil && len(b.data)-b.pos > maxHandedOverBuffer && !b.closed {
			b.cond.Wait()
		}
		b.mu.Unlock()
		n, err := b.stream.Read(buf)
		b.mu.Lock()
		b.data = append(b.data, buf[:n]...)
		if b.index != nil {
			for ; b.indexed+ts.PacketSize <= len(b.data); b.indexed += ts.PacketSize {
				key := packetKey(normalizePacket(b.data[b.indexed : b.indexed+ts.PacketSize]))
				b.index[key] = append(b.index[key], b.indexed/ts.PacketSize)
			}
			if err == nil && len(b.data) > maxSpliceBuffer {
				err = errSpliceBufferFull
			}
		}
		if err != nil {
			b.err = err
		}
		b.cond.Broadcast()
		b.mu.Unlock()
		if err != nil {
			return
		}
	}
}

// find は、tail の並びが続く、バッファのパケットの位置を探し、並びの最後のパケットの番号を返す。
func (b *bufferedStream) find(tail [][]byte) (int, bool) {
	if len(tail) < spliceKeyPackets {
		return 0, false
	}
	last := len(tail) - 1
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, at := range b.index[packetKey(tail[last])] {
		if at < last {
			continue
		}
		if b.matches(tail, at-last) {
			return at, true
		}
	}

	return 0, false
}

// matches は、first 番目からのパケットが tail と同じかどうかを返す。mu を取ってから呼ぶ。
func (b *bufferedStream) matches(tail [][]byte, first int) bool {
	for i, want := range tail {
		offset := (first + i) * ts.PacketSize
		if string(normalizePacket(b.data[offset:offset+ts.PacketSize])) != string(want) {
			return false
		}
	}

	return true
}

// packets は、バッファに置いたパケットの数を返す。
func (b *bufferedStream) packets() int {
	b.mu.Lock()
	defer b.mu.Unlock()

	return len(b.data) / ts.PacketSize
}

// failed は、つなぎ目を探す間に、ストリームが切れたか、バッファの上限を超えたなら、その理由を返す。
func (b *bufferedStream) failed() error {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.err
}

// handOver は、at 番目のパケットから返すよう決め、つなぎ目を探すのをやめる。
func (b *bufferedStream) handOver(at int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pos = min(at*ts.PacketSize, len(b.data))
	b.index = nil
}
