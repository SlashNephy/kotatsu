package databasetest

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// LostCommit は、コミットの結果が分からなくなる接続プール。COMMIT を送った直後に接続が切れた状態を作るのに使う (#2968)。
type LostCommit struct {
	// Pool は、marker を含む問い合わせをしたトランザクションの、最初の COMMIT で接続が切れるプール。切れるのは 1 回だけ。
	Pool *pgxpool.Pool
	// OnLost は、接続を切った直後に呼ぶ関数。続けて DB に届かなくするのに使う。nil なら何もしない。使い始める前に設定する。
	OnLost func()

	marker    []byte
	delivered bool
	// statement なら、COMMIT ではなく、marker を含む問い合わせを実行したところで切る。
	statement bool
	lost      atomic.Bool
}

// NewLostCommit は、pool と同じ DB につなぐ LostCommit を作る。marker は、切るトランザクションを見分ける、SQL の一部 (sqlc の問い合わせの名前など)。
// delivered なら、COMMIT は DB に届いて確定し、応答だけが失われる。そうでなければ、COMMIT が届く前に切れ、確定しない。
// プールはテストの終了時に閉じる。
func NewLostCommit(tb testing.TB, pool *pgxpool.Pool, marker string, delivered bool) *LostCommit {
	tb.Helper()

	return newLostCommit(tb, pool, marker, delivered, false)
}

// newLostCommit は LostCommit を作る。statement なら、COMMIT ではなく marker を含む問い合わせで切る。
// プールは作った直後から裏で接続することがあるので、切る条件はすべてプールより先に決める。
func newLostCommit(tb testing.TB, pool *pgxpool.Pool, marker string, delivered, statement bool) *LostCommit {
	tb.Helper()

	l := &LostCommit{Pool: nil, OnLost: nil, marker: []byte(marker), delivered: delivered, statement: statement, lost: atomic.Bool{}}
	cfg := pool.Config().Copy()
	dial := cfg.ConnConfig.DialFunc
	cfg.ConnConfig.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}

		return &lostCommitConn{Conn: conn, owner: l, marked: atomic.Bool{}, cut: atomic.Bool{}}, nil
	}
	p, err := pgxpool.NewWithConfig(tb.Context(), cfg)
	require.NoError(tb, err)
	tb.Cleanup(p.Close)
	l.Pool = p

	return l
}

// NewLostResponse は、NewLostCommit と同じく、marker を含む問い合わせの、最初の 1 回の応答だけが失われるプールを作る。
// 引数のない問い合わせは、pgx が準備を分けずに送るので、切れない。
// トランザクションを使わない 1 文の書き込みが、確定したのに失敗に見える状態を作るのに使う。
func NewLostResponse(tb testing.TB, pool *pgxpool.Pool, marker string) *LostCommit {
	tb.Helper()

	return newLostCommit(tb, pool, marker, true, true)
}

// Lost は、COMMIT か問い合わせで接続を切ったかどうかを返す。
func (l *LostCommit) Lost() bool {
	return l.lost.Load()
}

// lostCommitConn は、marker を含む問い合わせを送った後の COMMIT か、その問い合わせの実行で切れる接続。
type lostCommitConn struct {
	net.Conn

	owner  *LostCommit
	marked atomic.Bool
	cut    atomic.Bool
}

var _ net.Conn = new(lostCommitConn)

func (c *lostCommitConn) Write(b []byte) (int, error) {
	// pgx は、問い合わせの文を先に送って準備し、応答を読んでから実行を送るので、実行は、marker を送った次の書き込みになる。
	executes := c.owner.statement && c.marked.Load()
	if bytes.Contains(b, c.owner.marker) {
		c.marked.Store(true)
	}
	commits := !c.owner.statement && c.marked.Load() && bytes.Contains(b, []byte("commit\x00"))
	if !executes && !commits || c.owner.lost.Swap(true) {
		return c.Conn.Write(b)
	}
	if c.owner.OnLost != nil {
		defer c.owner.OnLost()
	}
	c.cut.Store(true)
	if !c.owner.delivered {
		_ = c.Close()

		return 0, io.ErrUnexpectedEOF
	}

	return c.Conn.Write(b)
}

// Read は、切れた後は、届いた応答を渡さずに、接続が切れたことにする。
func (c *lostCommitConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if c.cut.Load() {
		_ = c.Close()

		return 0, io.ErrUnexpectedEOF
	}

	return n, err
}
