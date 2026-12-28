package main

import (
	"context"
	"log/slog"
	"net"
	"sync"
	"time"
)

// stallFor は、stalled-database で、録画を予約する前に DB との通信を止めておく時間。mikan が担当を探す間隔 (5 秒) より長くし、
// 担当を取る問い合わせを、応答のないまま詰まらせる。
const stallFor = 12 * time.Second

// stalledStopTimeout は、stalled-database で、止めた mikan が止まるまでの時間の上限。Kubernetes の既定の猶予 (30 秒) にする。
const stalledStopTimeout = 30 * time.Second

// stalledDatabase は、DB との接続が、切れずに応答だけが止まっても、mikan が録画を続けられることを確認する。DB のあるマシンが落ちて別の
// マシンに移ったときに、つないでいた側で起きる。止まる前につないだ接続には、DB が戻っても応答が来ない。
//
//  1. DB が戻った後に作った予約を、mikan が取って録る。
//  2. 録画中に DB との通信が止まったまま mikan を止めても、強制終了を待たずに止まり、次の mikan が続きを録る。
func stalledDatabase(ctx context.Context, s *stack) error {
	if err := s.migrate(ctx, s.opts.kotatsu); err != nil {
		return err
	}
	if _, err := s.start(ctx, s.opts.kotatsu, "neko"); err != nil {
		return err
	}
	proxy, err := newStallProxy(ctx, s.logger, s.url)
	if err != nil {
		return err
	}
	defer proxy.close()
	first, err := s.startOn(ctx, s.opts.kotatsu, "mikan", proxy.url)
	if err != nil {
		return err
	}
	if err := s.waitForAlive(ctx, first); err != nil {
		return err
	}
	proxy.stall()
	s.logger.InfoContext(ctx, "stalled the database connections of the mikan")
	if err := sleep(ctx, stallFor); err != nil {
		return err
	}
	proxy.resume()
	s.logger.InfoContext(ctx, "the database accepts new connections again")
	rec, err := s.reserveAndRecord(ctx)
	if err != nil {
		return err
	}

	before, err := s.segments(ctx, rec)
	if err != nil {
		return err
	}
	proxy.stall()
	s.logger.InfoContext(ctx, "stalled the database connections again; stopping the mikan that records")
	if err := first.terminate(); err != nil {
		return err
	}
	if err := first.wait(stalledStopTimeout); err != nil {
		return err
	}
	second, err := s.start(ctx, s.opts.kotatsu, "mikan")
	if err != nil {
		return err
	}
	if err := s.waitForTakeOver(ctx, rec, before, second); err != nil {
		return err
	}

	// DB に届かない mikan は、ほかの mikan がいるかを確認できず、引き継ぎを待たずに止まる。続きを録り始めるまでの間は途切れる。
	return s.waitForEnd(ctx, rec, []string{statePartial}, 2)
}

// stallProxy は、PostgreSQL への接続をプロキシし、接続を切らずに通信だけを止められる。止めたときにつながっていた接続は、
// 再開した後も止めたままにする。DB が別のマシンに移ると、前の接続には応答が来ないためである。
type stallProxy struct {
	// url は、プロキシを通して DB につなぐ URL。
	url    string
	target string

	logger   *slog.Logger
	listener net.Listener

	mu sync.Mutex
	// stalled は、通信を止めているかどうか。止めている間の新しい接続も、受け付けて応答しない。
	stalled bool
	// generation は、stall のたびに閉じて作り直す。閉じると、それまでの接続の通信が止まる。
	generation chan struct{}
}

func newStallProxy(ctx context.Context, logger *slog.Logger, dbURL string) (*stallProxy, error) {
	listener, proxied, target, err := listenDatabaseProxy(ctx, dbURL)
	if err != nil {
		return nil, err
	}
	p := &stallProxy{
		url: proxied, target: target, logger: logger, listener: listener, mu: sync.Mutex{}, stalled: false, generation: make(chan struct{}),
	}
	go p.serve(ctx)

	return p, nil
}

func (p *stallProxy) close() {
	_ = p.listener.Close()
}

// stall は、今の接続と、resume までの新しい接続の通信を止める。
func (p *stallProxy) stall() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stalled {
		return
	}
	p.stalled = true
	close(p.generation)
}

// resume は、これからの接続を DB につなぐ。
func (p *stallProxy) resume() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stalled = false
	p.generation = make(chan struct{})
}

func (p *stallProxy) serve(ctx context.Context) {
	for {
		client, err := p.listener.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		stalled := p.generation
		p.mu.Unlock()
		go p.relay(ctx, client, stalled)
	}
}

// relay は、1 つの接続をプロキシする。stalled が閉じたら、どちらへも送らず、接続を開いたままにする。
func (p *stallProxy) relay(ctx context.Context, client net.Conn, stalled <-chan struct{}) {
	defer client.Close()
	server, err := new(net.Dialer).DialContext(ctx, "tcp", p.target)
	if err != nil {
		p.logger.WarnContext(ctx, "the database proxy failed to connect", slog.Any("error", err))

		return
	}
	defer server.Close()
	copied := make(chan struct{})
	go func() {
		defer close(copied)
		forward(client, server, stalled)
		select {
		case <-stalled:
			// 応答のない DB は接続を閉じたことも伝えないので、mikan の接続は開いたままにする。
		default:
			_ = client.Close()
		}
	}()
	forward(server, client, stalled)
	_ = server.Close()
	<-copied
}

// forward は、from から読んだものを to に書く。stalled が閉じた後は、読んだものを破棄し、from が閉じるまで返らない。
func forward(to, from net.Conn, stalled <-chan struct{}) {
	buf := make([]byte, 64<<10)
	for {
		n, err := from.Read(buf)
		if err != nil {
			return
		}
		select {
		case <-stalled:
			continue
		default:
		}
		if _, err := to.Write(buf[:n]); err != nil {
			return
		}
	}
}
