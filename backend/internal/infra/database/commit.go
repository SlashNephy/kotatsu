package database

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	// ResolveCommitTimeout は、コミットの結果を ResolveCommit で確認する時間の上限。
	ResolveCommitTimeout = 30 * time.Second
	// resolveCommitInterval は、確認できなかったときに、確認し直すまで待つ時間。
	resolveCommitInterval = time.Second
)

// CommitUnknownError は、COMMIT を送った後に接続が切れるなどして、確定したかどうかが分からないこと。
// 確定した後で応答だけが失われることもあるので、トランザクションの外でしたこと (ファイルの移動など) を、確認せずに取り消してはならない。
type CommitUnknownError struct {
	// Cause は、コミットが返したエラー。
	Cause error
}

func (e *CommitUnknownError) Error() string {
	return "the outcome of the commit is unknown: " + e.Cause.Error()
}

func (e *CommitUnknownError) Unwrap() error {
	return e.Cause
}

// BeginFunc は、pgx.BeginFunc と同じく fn をトランザクションの中で実行する。
// fn が成功した後のコミットの結果が分からなければ、エラーを CommitUnknownError で包む。
func BeginFunc(ctx context.Context, db interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}, fn func(tx pgx.Tx) error,
) error {
	committing := false
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := fn(tx); err != nil {
			return err
		}
		committing = true

		return nil
	})
	if err == nil || !committing || errors.Is(err, pgx.ErrTxCommitRollback) {
		return err
	}
	// PostgreSQL が返したエラー (遅延制約の違反など) なら、確定していない。DB が止まるときのエラーは、確定した後にも届きうる。
	if _, ok := errors.AsType[*pgconn.PgError](err); ok && !IsUnavailable(err) {
		return err
	}

	return &CommitUnknownError{Cause: err}
}

// ResolveCommit は、BeginFunc が返したエラー err が CommitUnknownError なら、確定したかどうかを committed で確認する。
// 確定していれば nil を、していなければコミットが返したエラーを返す。timeout の間、DB に届かずに確認できなければ、err をそのまま返す。
// ほかのエラーと nil は、そのまま返す。
//
// committed は、トランザクションが書き換えた行を、ロックして (FOR UPDATE) 読まなければならない。
// 接続が切れても、サーバーではコミットの途中のことがある。ロックせずに読むと、確定する前の値を読む。
func ResolveCommit(ctx context.Context, timeout time.Duration, err error, committed func(ctx context.Context) (bool, error)) error {
	unknown, ok := errors.AsType[*CommitUnknownError](err)
	if !ok {
		return err
	}
	// 要求が取り消されてコミットが失敗したときも確認できるよう、取り消しを引き継がない。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	for {
		done, checkErr := committed(ctx)
		switch {
		case checkErr == nil && done:
			return nil
		case checkErr == nil:
			return unknown.Cause
		}
		timer := time.NewTimer(resolveCommitInterval)
		select {
		case <-ctx.Done():
			timer.Stop()

			return err
		case <-timer.C:
		}
	}
}
