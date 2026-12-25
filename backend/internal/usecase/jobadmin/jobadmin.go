// Package jobadmin は、管理者がジョブの画面から、River のジョブを再試行し、取り消す操作を扱う (#1279)。
package jobadmin

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
)

const (
	// auditTargetType は、ジョブの操作の監査ログの対象の種類。対象の ID は、ジョブの ID。
	auditTargetType = "job"
	// actionRetry と actionCancel は、ジョブの操作の監査ログの種類。
	actionRetry  = "job.retry"
	actionCancel = "job.cancel"
	// pgUniqueViolation は、一意性の制約に反したときの PostgreSQL のエラーコード。
	pgUniqueViolation = "23505"
	// jobUniqueIndex は、River が、同じ引数のジョブを重ねないために使うインデックス。
	jobUniqueIndex = "river_job_unique_idx"
)

var (
	// ErrNotFound は、ジョブがないことを表す。
	ErrNotFound = errors.New("job not found")
	// ErrNotRetryable は、再試行できないジョブを再試行しようとしたことを表す。
	ErrNotRetryable = errors.New("a running job cannot be retried")
	// ErrDuplicate は、同じ内容のジョブが既に待っているか動いているので、再試行できないことを表す。
	ErrDuplicate = errors.New("the same job is already waiting or running")
	// ErrNotCancellable は、取り消せないジョブを取り消そうとしたことを表す。
	ErrNotCancellable = errors.New("this job cannot be cancelled")
)

// Beginner は、トランザクションを始める。*pgxpool.Pool が満たす。
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Client は、River のジョブを読み、再試行し、取り消す。*river.Client が満たす。
type Client interface {
	JobGet(ctx context.Context, id int64) (*rivertype.JobRow, error)
	JobRetryTx(ctx context.Context, tx pgx.Tx, id int64) (*rivertype.JobRow, error)
	JobCancelTx(ctx context.Context, tx pgx.Tx, id int64) (*rivertype.JobRow, error)
}

var _ Client = new(river.Client[pgx.Tx])

// Retry は、ジョブ id を再試行し、actor の操作として監査ログに残す。監査ログに残せなければ、再試行しない。
// ジョブがなければ ErrNotFound を、再試行できなければ ErrNotRetryable を、同じ内容のジョブが既に待っているか動いていれば ErrDuplicate を返す。
func Retry(ctx context.Context, db Beginner, client Client, recorder audit.Recorder, actor *audit.Actor, id int64) (*rivertype.JobRow, error) {
	job, err := get(ctx, client, id)
	if err != nil {
		return nil, err
	}
	if !Retryable(job) {
		return nil, ErrNotRetryable
	}

	retried, err := change(ctx, db, recorder, actor, actionRetry, job, client.JobRetryTx)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == pgUniqueViolation && pgErr.ConstraintName == jobUniqueIndex {
		return nil, ErrDuplicate
	}

	return retried, err
}

// Cancel は、ジョブ id を取り消し、actor の操作として監査ログに残す。監査ログに残せなければ、取り消さない。
// ジョブがなければ ErrNotFound を、取り消せなければ ErrNotCancellable を返す。
func Cancel(ctx context.Context, db Beginner, client Client, recorder audit.Recorder, actor *audit.Actor, id int64) (*rivertype.JobRow, error) {
	job, err := get(ctx, client, id)
	if err != nil {
		return nil, err
	}
	if !Cancellable(job) {
		return nil, ErrNotCancellable
	}

	return change(ctx, db, recorder, actor, actionCancel, job, client.JobCancelTx)
}

// Retryable は、ジョブを画面から再試行できるかを返す。動いているジョブは再試行できない。
func Retryable(job *rivertype.JobRow) bool {
	return job.State != rivertype.JobStateRunning
}

// Cancellable は、ジョブを画面から取り消せるかを返す。終えたジョブと、取り消すと録画を失いうるジョブは取り消せない。
func Cancellable(job *rivertype.JobRow) bool {
	if slices.Contains(uncancellableKinds(), job.Kind) {
		return false
	}

	return !slices.Contains([]rivertype.JobState{rivertype.JobStateCompleted, rivertype.JobStateCancelled, rivertype.JobStateDiscarded}, job.State)
}

// uncancellableKinds は、画面から取り消させないジョブの種類。取り消すと、録画を失ったり、録画ファイルを壊したりしうる。
func uncancellableKinds() []string {
	return []string{"timeshift_promote", "recording_join", "recording_join_finalize"}
}

func get(ctx context.Context, client Client, id int64) (*rivertype.JobRow, error) {
	job, err := client.JobGet(ctx, id)
	if errors.Is(err, river.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get the job: %w", err)
	}

	return job, nil
}

// change は、ジョブ job を apply で変え、同じトランザクションで、操作 action を監査ログに残す。
func change(
	ctx context.Context, db Beginner, recorder audit.Recorder, actor *audit.Actor, action string, job *rivertype.JobRow,
	apply func(ctx context.Context, tx pgx.Tx, id int64) (*rivertype.JobRow, error),
) (*rivertype.JobRow, error) {
	var changed *rivertype.JobRow
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var err error
		changed, err = apply(ctx, tx, job.ID)
		if err != nil {
			return fmt.Errorf("failed to change the job: %w", err)
		}

		return recorder.Record(ctx, tx, &audit.Event{
			Actor: actor, Action: action, TargetType: auditTargetType, TargetID: strconv.FormatInt(job.ID, 10),
			Summary: map[string]string{"kind": job.Kind, "state": string(job.State)}, SourceIP: netip.Addr{}, UserAgent: "",
		})
	})
	if err != nil {
		return nil, err
	}

	return changed, nil
}
