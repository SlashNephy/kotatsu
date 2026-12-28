package graph

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/jobadmin"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// maxJobs は、ジョブの一覧で一度に返す数の上限。
const maxJobs = 200

// errJobsUnavailable は、ジョブを扱う設定がないことを表す。
var errJobsUnavailable = errors.New("jobs are not configured")

// JobAdmin は、River のジョブを読み、再試行し、取り消す。*jobs.Client (river.Client) が満たす。
type JobAdmin interface {
	jobadmin.Client

	JobList(ctx context.Context, params *river.JobListParams) (*river.JobListResult, error)
}

var _ JobAdmin = new(river.Client[pgx.Tx])

// listJobs は、状態 state のジョブを新しい順に返す (#1279)。
func (r *Resolver) listJobs(ctx context.Context, state model.JobState, first int, after *string) (*model.JobPage, error) {
	if _, _, err := r.administratorActor(ctx, "only administrators can list jobs"); err != nil {
		return nil, err
	}
	if r.jobAdmin == nil {
		return nil, errJobsUnavailable
	}
	if first < 1 || first > maxJobs {
		return nil, NewError(CodeBadUserInput, fmt.Sprintf("first must be between 1 and %d", maxJobs))
	}
	params := river.NewJobListParams().States(rivertype.JobState(strings.ToLower(string(state)))).First(first).
		OrderBy(river.JobListOrderByID, river.SortOrderDesc)
	if after != nil {
		raw, err := base64.RawURLEncoding.DecodeString(*after)
		if err != nil {
			return nil, NewError(CodeBadUserInput, "invalid cursor")
		}
		cursor := new(river.JobListCursor)
		if err := cursor.UnmarshalText(raw); err != nil {
			return nil, NewError(CodeBadUserInput, "invalid cursor")
		}
		params = params.After(cursor)
	}
	result, err := r.jobAdmin.JobList(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list jobs: %w", err)
	}
	nodes, err := r.jobModels(ctx, result.Jobs)
	if err != nil {
		return nil, err
	}
	page := &model.JobPage{Nodes: nodes, EndCursor: nil}
	if len(result.Jobs) == first && result.LastCursor != nil {
		text, err := result.LastCursor.MarshalText()
		if err != nil {
			return nil, fmt.Errorf("failed to encode the cursor: %w", err)
		}
		page.EndCursor = new(base64.RawURLEncoding.EncodeToString(text))
	}

	return page, nil
}

// jobCounts は、状態ごとのジョブの数を返す (#1279)。ジョブのない状態も 0 として返す。
func (r *Resolver) jobCounts(ctx context.Context) ([]*model.JobStateCount, error) {
	if _, _, err := r.administratorActor(ctx, "only administrators can list jobs"); err != nil {
		return nil, err
	}
	byState, err := r.queries.CountJobsByState(ctx)
	if err != nil {
		return nil, err
	}
	counts := map[model.JobState]int{}
	for state, count := range byState {
		counts[model.JobState(strings.ToUpper(state))] = count
	}
	result := make([]*model.JobStateCount, 0, len(model.AllJobState))
	for _, state := range model.AllJobState {
		result = append(result, &model.JobStateCount{State: state, Count: counts[state]})
	}

	return result, nil
}

// jobChange は、ジョブを再試行するか取り消す操作 (jobadmin.Retry か jobadmin.Cancel)。
type jobChange func(
	ctx context.Context, db jobadmin.Beginner, client jobadmin.Client, recorder audit.Recorder, actor *audit.Actor, id int64,
) (*rivertype.JobRow, error)

// changeJob は、ジョブ id を、操作 change で変える (#1279)。
func (r *Resolver) changeJob(ctx context.Context, id string, change jobChange) (*model.Job, error) {
	_, actor, err := r.administratorActor(ctx, "only administrators can change jobs")
	if err != nil {
		return nil, err
	}
	if r.jobAdmin == nil {
		return nil, errJobsUnavailable
	}
	jobID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return nil, NewError(CodeBadUserInput, "invalid job ID")
	}
	changed, err := change(ctx, r.db, r.jobAdmin, r.recorder, actor, jobID)
	switch {
	case errors.Is(err, jobadmin.ErrNotFound):
		return nil, NewError(CodeNotFound, "job not found")
	case errors.Is(err, jobadmin.ErrNotRetryable), errors.Is(err, jobadmin.ErrNotCancellable):
		return nil, NewError(CodeBadUserInput, err.Error())
	case errors.Is(err, jobadmin.ErrDuplicate):
		return nil, NewError(CodeConflict, err.Error())
	case err != nil:
		return nil, err
	}

	jobs, err := r.jobModels(ctx, []*rivertype.JobRow{changed})
	if err != nil {
		return nil, err
	}

	return jobs[0], nil
}

// jobModels は、River のジョブを GraphQL の形にする。引数の JSON は返さず、録画を対象にするジョブなら、その録画を取得する。
// 一覧は 5 秒ごとに読み直すので、録画はジョブごとに取得せず、まとめて 1 回で取得する。
func (r *Resolver) jobModels(ctx context.Context, rows []*rivertype.JobRow) ([]*model.Job, error) {
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		if id, ok := jobRecordingID(row); ok && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	byID := map[string]*model.Recording{}
	if len(ids) > 0 {
		recordings, err := r.queries.ListRecordingsByIDs(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("failed to list the recordings of the jobs: %w", err)
		}
		models, err := r.recordingModels(ctx, recordings)
		if err != nil {
			return nil, err
		}
		for i := range recordings {
			if i < len(models) {
				byID[recordings[i].ID.String()] = models[i]
			}
		}
	}
	progress, err := r.jobProgress(ctx, rows)
	if err != nil {
		return nil, err
	}
	jobs := make([]*model.Job, 0, len(rows))
	for _, row := range rows {
		job := jobModel(row)
		if id, ok := jobRecordingID(row); ok {
			// 録画が消えていれば、null のままにする。
			job.Recording = byID[id.String()]
		}
		job.Progress = progress[row.ID]
		jobs = append(jobs, job)
	}

	return jobs, nil
}

// jobProgress は、動いているジョブの進み具合を、ジョブの ID ごとにまとめて引く (#1511)。
// 前の試行の行 (再試行する前に書いたもの) と、終えたジョブの行は返さない。
// 止めて試した回数に数えなかったジョブは、同じ試行の番号でやり直すので、今の試行を始める前に書いた行も返さない。
func (r *Resolver) jobProgress(ctx context.Context, rows []*rivertype.JobRow) (map[int64]*model.JobProgress, error) {
	running := map[int64]*rivertype.JobRow{}
	ids := []int64{}
	for _, row := range rows {
		if row.State == rivertype.JobStateRunning {
			running[row.ID] = row
			ids = append(ids, row.ID)
		}
	}
	result := map[int64]*model.JobProgress{}
	if len(ids) == 0 {
		return result, nil
	}
	progress, err := r.queries.ListJobProgress(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to list the progress of the jobs: %w", err)
	}
	for _, p := range progress {
		row := running[p.JobID]
		if int(p.Attempt) != row.Attempt || (row.AttemptedAt != nil && p.UpdatedAt.Before(*row.AttemptedAt)) {
			continue
		}
		job := &model.JobProgress{Ratio: p.Ratio, RemainingSeconds: nil, UpdatedAt: p.UpdatedAt}
		if p.RemainingMs != nil {
			job.RemainingSeconds = new(int((time.Duration(*p.RemainingMs) * time.Millisecond).Round(time.Second).Seconds()))
		}
		result[p.JobID] = job
	}

	return result, nil
}

// jobModel は、River のジョブの、録画のほかの項目を GraphQL の形にする。
func jobModel(row *rivertype.JobRow) *model.Job {
	errs := make([]*model.JobError, 0, len(row.Errors))
	for _, e := range row.Errors {
		errs = append(errs, &model.JobError{At: e.At, Attempt: e.Attempt, Message: e.Error})
	}

	return &model.Job{
		ID: strconv.FormatInt(row.ID, 10), Kind: row.Kind, State: model.JobState(strings.ToUpper(string(row.State))),
		Queue: row.Queue, Attempt: row.Attempt, MaxAttempts: row.MaxAttempts, CreatedAt: row.CreatedAt,
		ScheduledAt: row.ScheduledAt, AttemptedAt: row.AttemptedAt, FinalizedAt: row.FinalizedAt, Errors: errs,
		Recording: nil, Retryable: jobadmin.Retryable(row), Cancellable: jobadmin.Cancellable(row), Progress: nil,
	}
}

// jobRecordingID は、ジョブの引数から、対象の録画の ID を読む。録画を対象にしないジョブでは false を返す。
func jobRecordingID(row *rivertype.JobRow) (uuid.UUID, bool) {
	var args struct {
		RecordingID *uuid.UUID `json:"recordingId"`
	}
	if err := json.Unmarshal(row.EncodedArgs, &args); err != nil || args.RecordingID == nil {
		return uuid.Nil(), false
	}

	return *args.RecordingID, true
}
