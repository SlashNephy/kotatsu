package drama

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/lib/id"
)

// Inserter は、ジョブを入れる River のクライアント。*jobs.Client が満たす。
type Inserter interface {
	InsertManyTx(ctx context.Context, tx pgx.Tx, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error)
}

// 照合のジョブの種類 (MatchArgs.Mode)。
const (
	// MatchModeChanges は、EPG の同期が「EPG が変わった」と通知したサービスと時間帯の番組を照合する。
	MatchModeChanges = "changes"
	// MatchModeHorizon は、これから 1 週間に放送される番組を照合し直す。
	MatchModeHorizon = "horizon"
	// MatchModeFinalize は、放送が終わった番組を照合し直し、結びつきを確定させる。
	MatchModeFinalize = "finalize"
)

const (
	// matchChangesInterval は、EPG の変更の記録を読む間隔 (付録 A)。TMDB への問い合わせは、キャッシュが古いときだけ行う。
	matchChangesInterval = time.Minute
	// matchHorizonInterval は、これから 1 週間に放送される番組を照合し直す間隔 (付録 A)。
	matchHorizonInterval = 6 * time.Hour
	// finalizeInterval は、放送が終わった番組の結びつきを確定させる間隔 (付録 A)。
	finalizeInterval = time.Hour
	// matchTimeout は、照合のジョブの時間の上限。問い合わせの間を空けて、上限 (DefaultMaxRequests) まで問い合わせることがある。
	matchTimeout = 5 * time.Minute
)

// MatchArgs は、ドラマの番組を照合するジョブの引数。
type MatchArgs struct {
	// Mode は、照合の種類 (MatchModeChanges など)。
	Mode string `json:"mode"`
	// Request は、上書きを変えるなど、照合の条件が変わって照合し直すときに、頼むたびに変える ID。定期の照合では空にする。
	// River は、同じ引数のジョブが動いている間は新しいジョブを入れないので、変わる前の条件で動いているジョブと分ける。
	Request string `json:"request,omitempty"`
}

var _ river.JobArgsWithInsertOpts = new(MatchArgs)

func (MatchArgs) Kind() string { return "drama_match" }

// InsertOpts は、同じ種類の定期の照合を二重に動かさないようにする。前の照合が長引いても、次の照合はそれを待つ。
// Request を付けた照合は、動いている定期の照合を待たずに動かす。
func (MatchArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateScheduled,
	}}}
}

// MatchWorker は、ドラマの番組を照合するジョブを実行する。
type MatchWorker struct {
	river.WorkerDefaults[MatchArgs]

	matcher *Matcher
}

var _ river.Worker[MatchArgs] = new(MatchWorker)

// NewMatchWorker は MatchWorker を作る。
func NewMatchWorker(matcher *Matcher) *MatchWorker {
	return &MatchWorker{WorkerDefaults: river.WorkerDefaults[MatchArgs]{}, matcher: matcher}
}

// Timeout は、照合のジョブの時間の上限を返す。
func (w *MatchWorker) Timeout(*river.Job[MatchArgs]) time.Duration {
	return matchTimeout
}

func (w *MatchWorker) Work(ctx context.Context, job *river.Job[MatchArgs]) error {
	var (
		result *MatchResult
		err    error
	)
	switch job.Args.Mode {
	case MatchModeChanges:
		result, err = w.matcher.MatchChanges(ctx)
	case MatchModeHorizon:
		result, err = w.matcher.MatchHorizon(ctx)
	case MatchModeFinalize:
		result, err = w.matcher.Finalize(ctx)
	default:
		return river.JobCancel(fmt.Errorf("unknown drama match mode %q", job.Args.Mode))
	}
	if err != nil {
		return err
	}
	// 照合しきれなかった番組は、次の定期の照合 (6 時間後など) を待たずに、少し空けてから続きを照合する。
	// 変更の記録の照合は、1 分ごとに読み直すので、TMDB が 1 分より長く待たせたときだけ、その間を空ける。
	if result.Stopped && (job.Args.Mode != MatchModeChanges || result.ContinueAfter > matchChangesInterval) {
		return river.JobSnooze(result.ContinueAfter)
	}
	// ほかの照合が 429 で拒否され、問い合わせを控えている間に動いたら、控え終えてから照合する。ここで終えると、管理者が上書きや
	// トークンを変えたときに入れたジョブが、何も照合せずに終わる。River は、JobSnooze で待つジョブの試行の回数を増やさず、
	// 待つ間は、同じ引数の定期のジョブを足さない。
	if result.Paused && result.ContinueAfter > 0 {
		merged, err := w.mergeWaiting(ctx, job.Args, result.ContinueAfter)
		if err != nil {
			return err
		}
		if !merged {
			return river.JobSnooze(result.ContinueAfter)
		}
	}
	if err := river.RecordOutput(ctx, result); err != nil {
		return fmt.Errorf("failed to record the job output: %w", err)
	}

	return nil
}

// mergeWaiting は、管理者の操作で入れたジョブ args が wait だけ待つ代わりに、同じ種類の定期の照合と同じ引数のジョブに任せ、任せられたら true を返す。
// 操作ごとのジョブが別々に待つと、控え終えたときに一斉に動き、どれも同じ番組を問い合わせるためである。
// 任せたジョブは、控え終えてから照合の条件を読むので、待つ間に変わった条件をすべて反映する。
// 同じ引数のジョブが動いている最中なら、変わる前の条件で照合しているかもしれないので、任せない。
func (w *MatchWorker) mergeWaiting(ctx context.Context, args MatchArgs, wait time.Duration) (bool, error) {
	if args.Request == "" {
		return false, nil
	}
	client, err := river.ClientFromContextSafely[pgx.Tx](ctx)
	if err != nil {
		return false, fmt.Errorf("failed to get the River client: %w", err)
	}
	opts := &river.InsertOpts{ScheduledAt: w.matcher.clock.Now().Add(wait)}
	inserted, err := client.Insert(ctx, MatchArgs{Mode: args.Mode, Request: ""}, opts)
	if err != nil {
		return false, fmt.Errorf("failed to enqueue the drama match after the wait: %w", err)
	}

	return !inserted.UniqueSkippedAsDuplicate || inserted.Job.State != rivertype.JobStateRunning, nil
}

// MatchPeriodicJobs は、ドラマの番組を照合する定期ジョブを返す。
// EPG の変更の記録は 1 分ごとに、これから 1 週間の番組は 6 時間ごとに、放送が終わった番組の確定は 1 時間ごとに照合する。
func MatchPeriodicJobs() []*river.PeriodicJob {
	periodic := func(mode string, interval time.Duration) *river.PeriodicJob {
		return river.NewPeriodicJob(
			river.PeriodicInterval(interval),
			func() (river.JobArgs, *river.InsertOpts) {
				return MatchArgs{Mode: mode, Request: ""}, nil
			},
			&river.PeriodicJobOpts{ID: "drama_match_" + mode, RunOnStart: true},
		)
	}

	return []*river.PeriodicJob{
		periodic(MatchModeChanges, matchChangesInterval),
		periodic(MatchModeHorizon, matchHorizonInterval),
		periodic(MatchModeFinalize, finalizeInterval),
	}
}

// EnqueueMatchTx は、tx の中で、これから 1 週間の番組を照合し直すジョブを入れる。
// 管理者が連携を有効にしたときと、上書きを変えたときに、6 時間ごとの照合し直しを待たずに照合するのに使う。
//
// 前の照合が動いていても、変わる前の条件で照合しているかもしれないので、それとは別に動かす。
func EnqueueMatchTx(ctx context.Context, tx pgx.Tx, inserter Inserter) error {
	request := id.New().String()
	if _, err := inserter.InsertManyTx(ctx, tx, []river.InsertManyParams{
		{Args: MatchArgs{Mode: MatchModeHorizon, Request: request}, InsertOpts: nil},
		{Args: MatchArgs{Mode: MatchModeFinalize, Request: request}, InsertOpts: nil},
	}); err != nil {
		return fmt.Errorf("failed to enqueue the drama match: %w", err)
	}

	return nil
}

// EnqueueStart は、これから 1 週間の番組と、放送が終わった番組を照合するジョブを入れる。管理者が連携を有効にしたときに使う。
func EnqueueStart(ctx context.Context, db Database, inserter Inserter) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		return EnqueueMatchTx(ctx, tx, inserter)
	})
}
