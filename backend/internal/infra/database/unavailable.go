package database

import (
	"errors"
	"io"
	"net"

	"github.com/jackc/pgx/v5/pgconn"
)

// IsUnavailable は、err が、DB に届かないか、DB が止まりかけていることによるエラーかどうかを返す。
// そうなら、問い合わせ自体は正しいので、DB が戻ってからやり直せば通る (#1073)。
func IsUnavailable(err error) bool {
	if err == nil {
		return false
	}
	if IsServerDown(err) {
		return true
	}
	if _, ok := errors.AsType[*pgconn.PgError](err); ok {
		return false
	}
	if _, ok := errors.AsType[net.Error](err); ok {
		return true
	}

	// pgconn.ErrConnClosed は、使っている途中で切れた接続を閉じた後に、その接続を使おうとしたときのエラー (#2968)。
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, pgconn.ErrConnClosed) ||
		pgconn.Timeout(err) || pgconn.SafeToRetry(err)
}

// IsServerDown は、err が、DB に接続できないか、DB が止まりかけているか起動しているところであることによるエラーかどうかを返す (#2814)。
// IsUnavailable と違い、DB のエラーと決められるものだけを返す。ほかのサーバーとの通信の失敗も混ざるエラーを分けるのに使う。
func IsServerDown(err error) bool {
	if _, ok := errors.AsType[*pgconn.ConnectError](err); ok {
		return true
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		// 57P01 (admin_shutdown)、57P02 (crash_shutdown)、57P03 (cannot_connect_now) は、DB を止めているか起動しているところ。
		switch pgErr.Code {
		case "57P01", "57P02", "57P03":
			return true
		}
	}

	return false
}

// IsTransient は、err が、やり直せば通るかもしれないエラーかどうかを返す (#2195)。DB に届かないとき (IsUnavailable) のほか、
// DB に届いていても、ほかのトランザクションとぶつかったか、待ちきれずに打ち切られたときである。
// 40001 (serialization_failure)、40P01 (deadlock_detected)、55P03 (lock_not_available)、57014 (query_canceled、問い合わせの時間の上限を含む)。
// 制約に反した、カラムがないなど、同じ問い合わせをやり直しても通らないエラーは含めない。
func IsTransient(err error) bool {
	if IsUnavailable(err) {
		return true
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch pgErr.Code {
		case "40001", "40P01", "55P03", "57014":
			return true
		}
	}

	return false
}
