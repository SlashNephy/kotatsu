package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
)

// lostCommit は、録画の完了を確定した直後に、応答を受け取る前に DB との接続が切れても、録画を 1 度だけ終え、
// 記録のパスにファイルがあることを確認する (#2968)。確定していないとみなしてファイル名を戻すと、完了した録画を開けない。
func lostCommit(ctx context.Context, s *stack) error {
	if err := s.migrate(ctx, s.opts.kotatsu); err != nil {
		return err
	}
	// プロキシは、選んだポートをすぐに使い始める。プロセスより先に始めて、起動の途中のプロセスに割り当てたポートを使わないようにする。
	proxy, err := newCommitProxy(ctx, s.logger, s.url, "name: FinishRecording ")
	if err != nil {
		return err
	}
	defer proxy.close()
	if _, err := s.start(ctx, s.opts.kotatsu, "neko"); err != nil {
		return err
	}
	mikan, err := s.startOn(ctx, s.opts.kotatsu, "mikan", proxy.url)
	if err != nil {
		return err
	}
	if err := s.waitForAlive(ctx, mikan); err != nil {
		return err
	}
	rec, err := s.reserve(ctx, leadTime, pendingRecordFor)
	if err != nil {
		return err
	}
	err = s.eventually(ctx, "the mikan starts recording", leadTime+stepTimeout, func(ctx context.Context) (bool, error) {
		state, err := s.state(ctx, rec)

		return err == nil && state.segments > 0, err
	})
	if err != nil {
		return err
	}
	if err := s.waitForEnd(ctx, rec, []string{stateCompleted, stateCompletedWithErrors}, 1); err != nil {
		return err
	}
	if !proxy.lost.Load() {
		return errors.New("the connection was not cut on the commit that finishes the recording")
	}
	// mikan が、コミットのエラーを受け取って後始末を終えるのを待つ。終えた担当は、手放さずに終わったことにする。
	err = s.eventually(ctx, "the assignment finishes", stepTimeout, func(ctx context.Context) (bool, error) {
		var state string
		err := s.pool.QueryRow(ctx, "SELECT state FROM recording_assignments WHERE reservation_id = $1", rec.reservationID).Scan(&state)

		return state == "finished", err
	})
	if err != nil {
		return err
	}

	return s.checkFinishedOnce(ctx, rec)
}

// checkFinishedOnce は、録画の完了を 1 度だけ通知し、セグメントの記録のパスにファイルがあることを確認する。
func (s *stack) checkFinishedOnce(ctx context.Context, rec *recording) error {
	var completed int
	err := s.pool.QueryRow(ctx, "SELECT count(*) FROM notification_events WHERE kind = 'recording_completed'").Scan(&completed)
	if err != nil {
		return fmt.Errorf("failed to count the notifications: %w", err)
	}
	if completed != 1 {
		return fmt.Errorf("the completion was notified %d times", completed)
	}
	var path string
	err = s.pool.QueryRow(ctx, `SELECT f.path FROM recording_files f JOIN recordings r ON r.id = f.recording_id
		WHERE r.reservation_id = $1 AND f.kind = 'segment'`, rec.reservationID).Scan(&path)
	if err != nil {
		return fmt.Errorf("failed to read the path of the segment: %w", err)
	}
	if _, err := s.root.Stat(filepath.Join("recordings", path)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("the recorded path %q has no file", path)
		}

		return fmt.Errorf("failed to look for the recording file: %w", err)
	}

	return nil
}

// commitProxy は、PostgreSQL への接続をプロキシし、marker を含む問い合わせをしたトランザクションの COMMIT を届けた後、
// 応答を返さずに接続を切る。切るのは 1 回だけ。
type commitProxy struct {
	// url は、プロキシを通して DB につなぐ URL。
	url    string
	target string
	marker []byte
	lost   atomic.Bool

	logger   *slog.Logger
	listener net.Listener
}

// newCommitProxy は、dbURL の DB へのプロキシを、空いているポートで始める。
func newCommitProxy(ctx context.Context, logger *slog.Logger, dbURL, marker string) (*commitProxy, error) {
	listener, proxied, target, err := listenDatabaseProxy(ctx, dbURL)
	if err != nil {
		return nil, err
	}
	p := &commitProxy{url: proxied, target: target, marker: []byte(marker), lost: atomic.Bool{}, logger: logger, listener: listener}
	go p.serve(ctx)

	return p, nil
}

// listenDatabaseProxy は、dbURL の DB へのプロキシのために、空いているポートで待ち受ける。
// プロキシを通して DB につなぐ URL と、つなぐ先の DB のアドレスも返す。
func listenDatabaseProxy(ctx context.Context, dbURL string) (net.Listener, string, string, error) {
	u, err := url.Parse(dbURL)
	if err != nil {
		return nil, "", "", fmt.Errorf("failed to parse the database URL: %w", err)
	}
	target := u.Host
	if u.Port() == "" {
		target = net.JoinHostPort(u.Hostname(), "5432")
	}
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, "", "", fmt.Errorf("failed to listen for the database proxy: %w", err)
	}
	// プロキシは平文の通信しか読めないので、TLS は使わせない。
	u.Host = listener.Addr().String()
	query := u.Query()
	query.Set("sslmode", "disable")
	u.RawQuery = query.Encode()

	return listener, u.String(), target, nil
}

func (p *commitProxy) close() {
	_ = p.listener.Close()
}

func (p *commitProxy) serve(ctx context.Context) {
	for {
		client, err := p.listener.Accept()
		if err != nil {
			return
		}
		go p.relay(ctx, client)
	}
}

// relay は、1 つの接続をプロキシする。
func (p *commitProxy) relay(ctx context.Context, client net.Conn) {
	defer client.Close()
	server, err := new(net.Dialer).DialContext(ctx, "tcp", p.target)
	if err != nil {
		p.logger.WarnContext(ctx, "the database proxy failed to connect", slog.Any("error", err))

		return
	}
	defer server.Close()
	// cut は、COMMIT を届けて、応答を返さないことにしたかどうか。
	var cut atomic.Bool
	go func() {
		defer client.Close()
		buf := make([]byte, 64<<10)
		for {
			n, err := server.Read(buf)
			if cut.Load() || err != nil {
				return
			}
			if _, err := client.Write(buf[:n]); err != nil {
				return
			}
		}
	}()
	buf := make([]byte, 64<<10)
	marked := false
	for {
		n, err := client.Read(buf)
		if err != nil {
			return
		}
		marked = marked || bytes.Contains(buf[:n], p.marker)
		if marked && bytes.Contains(buf[:n], []byte("commit\x00")) && !p.lost.Swap(true) {
			cut.Store(true)
			if _, err := server.Write(buf[:n]); err != nil && !errors.Is(err, io.EOF) {
				p.logger.WarnContext(ctx, "the database proxy failed to deliver the commit", slog.Any("error", err))
			}
			// DB がコミットを終えるのを待ってから切る。
			time.Sleep(time.Second)
			p.logger.InfoContext(ctx, "cut the connection after delivering the commit")

			return
		}
		if _, err := server.Write(buf[:n]); err != nil {
			return
		}
	}
}
