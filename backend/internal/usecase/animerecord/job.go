package animerecord

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

const (
	// recordMaxAttempts は、記録を送る回数の上限。River の間隔で、1 時間ほど送り直してから諦める。
	recordMaxAttempts = 8
	// recordTimeout は、記録を送るジョブの時間の上限。1 話ごとに、作品とエピソードの一覧 (10 ページまで)、記録、作品の状態の
	// 十数回の問い合わせ (1 回 20 秒まで) をするので、River の既定の 1 分では足りない。途中で切れても、送れたエピソードは残る。
	recordTimeout = 15 * time.Minute
	// saveTimeout は、送る記録を読むか、送った結果を書くのを待つ時間。記録先に送れたことを書けないと、送り直しで二重になるので、長めに待つ。
	saveTimeout = time.Minute
	// pruneInterval は、見た区間の古い記録を消す間隔。
	pruneInterval = 24 * time.Hour
	// progressRetention は、見た区間を残す期間 (付録 A)。最後に足してから、この期間がたったものは消す。
	progressRetention = 90 * 24 * time.Hour
)

// 記録の状態 (anime_records の state)。
const (
	stateRecorded = "recorded"
	stateFailed   = "failed"
)

// RecordArgs は、ユーザーが見た番組のエピソードを、1 つの記録先に記録するジョブの引数。トークンは載せず、ジョブが DB から引く。
type RecordArgs struct {
	UserID      uuid.UUID `json:"userId"`
	ServiceID   int64     `json:"serviceId"`
	StartAt     time.Time `json:"startAt"`
	Destination string    `json:"destination"`
}

var _ river.JobArgsWithInsertOpts = new(RecordArgs)

func (RecordArgs) Kind() string { return "anime_record" }

// InsertOpts は、同じ番組と記録先のジョブを、終わるまでは 1 つにする (River は、動いているジョブも重ねない)。
// 動いている間に、照合し直しなどで同じ番組と記録先のエピソードが増えると、ジョブは入らない。そこで、ジョブは、送るエピソードがなくなるまで引き直す (Record)。
func (RecordArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: recordMaxAttempts, UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable, rivertype.JobStateRunning, rivertype.JobStateScheduled,
	}}}
}

// RecordWorker は、記録を送るジョブを実行する。
type RecordWorker struct {
	river.WorkerDefaults[RecordArgs]

	service *Service
	db      Database
}

var _ river.Worker[RecordArgs] = new(RecordWorker)

// NewRecordWorker は RecordWorker を作る。
func NewRecordWorker(service *Service, db Database) *RecordWorker {
	return &RecordWorker{WorkerDefaults: river.WorkerDefaults[RecordArgs]{}, service: service, db: db}
}

// Timeout は、記録を送るジョブの時間の上限を返す。
func (w *RecordWorker) Timeout(*river.Job[RecordArgs]) time.Duration {
	return recordTimeout
}

func (w *RecordWorker) Work(ctx context.Context, job *river.Job[RecordArgs]) error {
	return w.service.Record(ctx, w.db, &job.Args, job.Attempt >= job.MaxAttempts)
}

// Record は、args の番組の、まだ送っていないエピソードを、記録先に 1 話ずつ送る。送れたエピソードは recorded にし、送り直しても送らない。
// 送り直しても記録できないもの (エピソードが見つからない、トークンが使えないなど) は failed にする。
// ほかのエラーは、River の再試行に任せる。last なら、最後の試行なので、送れなかったエピソードを failed にする。
// 結果は、送れたエピソードと送れなかったエピソードに分けて、ユーザーに通知する。
func (s *Service) Record(ctx context.Context, db Database, args *RecordArgs, last bool) error {
	destination, err := s.destination(args.Destination)
	if err != nil {
		return river.JobCancel(err)
	}
	outcome := &recordOutcome{recorded: []*sqlc.AnimeRecord{}, failed: []*sqlc.AnimeRecord{}, url: "", reason: "", shown: false}
	// attempted は、このジョブで送ろうとした記録と、そのときの更新日時。一時的に送れなかった記録は、River の再試行に任せ、このジョブでは送り直さない。
	attempted := map[uuid.UUID]time.Time{}
	var retry error
	for {
		rows, err := s.untried(ctx, db, args, last, attempted)
		if err != nil {
			retry = err

			break
		}
		if len(rows) == 0 {
			break
		}
		if err := s.send(ctx, db, destination, args, rows, last, outcome); err != nil {
			retry = err
		}
	}
	if err := s.notify(ctx, db, args); err != nil {
		return err
	}

	return retry
}

// untried は、args の番組と記録先の、まだ送っていない記録のうち、このジョブで送ろうとしていないものを返し、送ろうとしたものに足す。
// 動いている間に増えた記録も送るため、送る記録がなくなるまで引き直す。
// 送ろうとした後に更新日時が変わった記録は、記録できなかった後に手で記録し直されたものなので、もう一度返す (#3423)。
// last なら、送れなかったことを残すのに使うので、ジョブの期限が来ていても読む。そうでなければ、次の試行に任せる。
func (s *Service) untried(ctx context.Context, db sqlc.DBTX, args *RecordArgs, last bool, attempted map[uuid.UUID]time.Time) ([]sqlc.AnimeRecord, error) {
	if last {
		var cancel context.CancelFunc
		ctx, cancel = saveContext(ctx)
		defer cancel()
	}
	rows, err := sqlc.New(db).ListPendingAnimeRecords(ctx, sqlc.ListPendingAnimeRecordsParams{
		UserID: args.UserID, ServiceID: args.ServiceID, StartAt: args.StartAt, Destination: args.Destination,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list the pending anime records: %w", err)
	}
	untried := []sqlc.AnimeRecord{}
	for _, row := range rows {
		if updatedAt, ok := attempted[row.ID]; ok && updatedAt.Equal(row.UpdatedAt) {
			continue
		}
		attempted[row.ID] = row.UpdatedAt
		untried = append(untried, row)
	}

	return untried, nil
}

// recordOutcome は、1 回のジョブで送れたエピソードと、諦めたエピソード。
type recordOutcome struct {
	recorded []*sqlc.AnimeRecord
	failed   []*sqlc.AnimeRecord
	// url は、最初に記録した作品かエピソードのページ。
	url string
	// reason は、最初に諦めた理由。
	reason string
	// shown は、結果を画面に返すので、通知しないかどうか。
	shown bool
}

// send は、エピソードを 1 話ずつ送る。送り直すエラーがあれば、それを返す。
func (s *Service) send(
	ctx context.Context, db Database, destination Destination, args *RecordArgs, rows []sqlc.AnimeRecord, last bool, outcome *recordOutcome,
) error {
	// giveUp は、送る前に失敗したとき、諦めるべき失敗か最後の試行なら、どのエピソードも記録できなかったことにする。
	// そうでなければ、再試行に回す。最後の試行で諦めないと、記録が pending のまま残り、見直しでも救われない (#1416)。
	giveUp := func(err error) error {
		if !errors.Is(err, ErrPermanent) && !last {
			return err
		}
		for i := range rows {
			if err := s.finish(ctx, db, &rows[i], stateFailed, nil, err, outcome); err != nil {
				return err
			}
		}

		return nil
	}
	token, err := s.prepare(ctx, db, args)
	if err != nil {
		return giveUp(err)
	}
	userSettings, err := LoadSettings(ctx, db, args.UserID)
	if err != nil {
		return giveUp(err)
	}
	tids := make([]int32, 0, len(rows))
	for i := range rows {
		tids = append(tids, rows[i].SyobocalTid)
	}
	works, err := anime.ListWorks(ctx, db, tids)
	if err != nil {
		return giveUp(err)
	}
	var retry error
	for i := range rows {
		row := &rows[i]
		episode := &Episode{Number: row.EpisodeNumber, Subtitle: row.Subtitle, First: row.IsFirst, Last: row.IsLast}
		workIDs := destination.WorkIDs(works[row.SyobocalTid])
		recorded, err := destination.RecordEpisode(ctx, token, workIDs, episode, userSettings.Rules)
		switch {
		case err == nil:
			// 記録を付けたら、ジョブの期限が来ていても、付けたことを残す。残せないと、送り直しで記録が二重になる。
			if err = s.finish(context.WithoutCancel(ctx), db, row, stateRecorded, &recorded.URL, nil, outcome); err == nil {
				s.followUp(ctx, args, recorded)
				number := row.EpisodeNumber
				if recorded.Episode != nil {
					// 対応する作品のうち、記録した作品だけを、その作品での話数まで進める。
					workIDs, number = []int32{recorded.Episode.WorkID}, &recorded.Episode.Number
				}
				s.advanceWishlist(context.WithoutCancel(ctx), db, args.UserID, args.Destination, workIDs, number)
			}
		case errors.Is(err, ErrPermanent) || last:
			err = s.finish(ctx, db, row, stateFailed, nil, err, outcome)
		default:
			s.logger.WarnContext(ctx, "failed to send an anime record; will retry",
				slog.String("destination", args.Destination), slog.Any("error", err))
			retry = err

			continue
		}
		if err != nil {
			return err
		}
	}

	return retry
}

// followUp は、記録を付けた後の作品の状態の変更を行う。できたらよい操作なので、失敗してもログに残すだけにし、記録は付け直さない。
func (s *Service) followUp(ctx context.Context, args *RecordArgs, recorded *Recorded) {
	if recorded.FollowUp == nil {
		return
	}
	if err := recorded.FollowUp(ctx); err != nil {
		s.logger.WarnContext(ctx, "failed to update the work status after recording",
			slog.String("destination", args.Destination), slog.Any("error", err))
	}
}

// advanceWishlist は、記録先 name に話数 number を記録できたら、見たいリストの作品 workIDs の進み具合を、その話数まで進める (#1230)。
// 次に取り込むまでの間も、見たいリストが古くならないようにする。話数のないエピソード (映画など) と、整数でない話数 (総集編の 12.5 話など) では
// 進めない。できたらよい操作なので、失敗してもログに残すだけにし、記録は付け直さない。
func (s *Service) advanceWishlist(ctx context.Context, db sqlc.DBTX, userID uuid.UUID, name string, workIDs []int32, number *float64) {
	if number == nil || *number < 0 || *number != math.Trunc(*number) || *number > math.MaxInt32 || len(workIDs) == 0 {
		return
	}
	advanced, err := sqlc.New(db).AdvanceAnimeWishlistProgress(ctx, sqlc.AdvanceAnimeWishlistProgressParams{
		EpisodeNumber: int32(*number), UserID: userID, Destination: name, WorkIds: workIDs,
	})
	if err == nil && advanced > 0 {
		// 開いている視聴管理の画面のカードを、次のエピソードに進める。
		_, err = notify.Publish(ctx, db, s.clock, WishlistNotifyChannel)
	}
	if err != nil {
		s.logger.WarnContext(ctx, "failed to advance the wishlist progress after recording",
			slog.String("destination", name), slog.Any("error", err))
	}
}

// prepare は、記録を送れるかを確認し、ユーザーのトークンを返す。連携が無効か、連携していなければ、ErrPermanent を包んで返す。
func (s *Service) prepare(ctx context.Context, db sqlc.DBTX, args *RecordArgs) (string, error) {
	system, err := settings.Load(ctx, db)
	if err != nil {
		return "", err
	}
	if !system.AnimeLinkingEnabled {
		return "", fmt.Errorf("%w: %w", ErrPermanent, ErrUnavailable)
	}
	token, err := s.token(ctx, db, args.UserID, args.Destination)
	if errors.Is(err, ErrNotConnected) {
		return "", fmt.Errorf("%w: %w", ErrPermanent, err)
	}

	return token, err
}

// errFinish は、送った結果を記録の行に書けなかったことを表す。送り直しても直らないので、手で記録するときは利用者に返す。
var errFinish = errors.New("failed to finish the anime record")

// saveContext は、記録の行を読み書きする context を返す。最後の試行でジョブの期限が来るか、プロセスが止まるときも、
// 送れなかったことを残せるよう、ctx の取り消しは引き継がず、saveTimeout で打ち切る。残せないと、送る前のまま残り、手で記録し直すこともできない。
func saveContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
}

// finish は、記録 row を state にし、結果を outcome に足す。
func (s *Service) finish(ctx context.Context, db sqlc.DBTX, row *sqlc.AnimeRecord, state string, url *string, cause error, outcome *recordOutcome) error {
	var reason *string
	if cause != nil {
		reason = new(failureReason(cause))
	}
	ctx, cancel := saveContext(ctx)
	defer cancel()
	if err := sqlc.New(db).FinishAnimeRecord(ctx, sqlc.FinishAnimeRecordParams{
		State: state, URL: url, Error: reason, Unnotified: !outcome.shown, Now: s.clock.Now(), ID: row.ID,
	}); err != nil {
		return fmt.Errorf("%w: %w", errFinish, err)
	}
	row.State, row.URL, row.Error = state, url, reason
	outcome.add(row)

	return nil
}

// add は、結果の決まった記録 row を足す。
func (o *recordOutcome) add(row *sqlc.AnimeRecord) {
	if row.State == stateRecorded {
		o.recorded = append(o.recorded, row)
		if o.url == "" && row.URL != nil {
			o.url = *row.URL
		}

		return
	}
	o.failed = append(o.failed, row)
	if o.reason == "" && row.Error != nil {
		o.reason = *row.Error
	}
}

// failureReason は、記録できなかった理由を、通知に出す文にする。トークンなどの内容は、もともとエラーに入れない。
func failureReason(err error) string {
	switch {
	case errors.Is(err, ErrNotConnected):
		return "連携していません"
	case errors.Is(err, ErrUnavailable):
		return "連携が無効になっています"
	default:
		return shorten(strings.TrimPrefix(err.Error(), ErrPermanent.Error()+": "))
	}
}

// notify は、結果を通知していないエピソードを、送れたものと諦めたものに分け、それぞれ 1 件の通知にして、ユーザーだけに届ける。
// 前の試行で通知を書けなかったエピソードも、DB から引いて一緒に通知する (#3295)。通知済みにするのは、通知を書くのと同じトランザクションで行う。
// ジョブの期限が来ても、送れたエピソードを通知できるよう、記録の行と同じ context (saveContext) で書く。
func (s *Service) notify(ctx context.Context, db Database, args *RecordArgs) error {
	ctx, cancel := saveContext(ctx)
	defer cancel()

	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		rows, err := q.ListUnnotifiedAnimeRecords(ctx, sqlc.ListUnnotifiedAnimeRecordsParams{
			UserID: args.UserID, ServiceID: args.ServiceID, StartAt: args.StartAt, Destination: args.Destination,
		})
		if err != nil {
			return fmt.Errorf("failed to list the unnotified anime records: %w", err)
		}
		if len(rows) == 0 {
			return nil
		}
		outcome := &recordOutcome{recorded: []*sqlc.AnimeRecord{}, failed: []*sqlc.AnimeRecord{}, url: "", reason: "", shown: false}
		ids := make([]uuid.UUID, 0, len(rows))
		for i := range rows {
			outcome.add(&rows[i])
			ids = append(ids, rows[i].ID)
		}
		if err := q.MarkAnimeRecordsNotified(ctx, ids); err != nil {
			return fmt.Errorf("failed to mark the anime records as notified: %w", err)
		}
		audience := &notification.Audience{UserIDs: []uuid.UUID{args.UserID}, ByRule: false}
		if len(outcome.recorded) > 0 {
			payload := recordPayload(args, outcome.recorded)
			if outcome.url != "" {
				payload["externalUrl"] = outcome.url
			}
			if err := notification.EmitTo(ctx, tx, s.clock, domain.NotificationKindAnimeRecorded, payload, audience); err != nil {
				return err
			}
		}
		if len(outcome.failed) > 0 {
			payload := recordPayload(args, outcome.failed)
			payload["reason"] = outcome.reason
			if err := notification.EmitTo(ctx, tx, s.clock, domain.NotificationKindAnimeRecordFailed, payload, audience); err != nil {
				return err
			}
		}

		return nil
	})
}

// recordPayload は、通知の材料を作る。番組名、記録先、話数 (「#1、#2」の形) を載せる。
// 番組名は EPG のまま載せ、通知の文を作るときに作品名にする (#1925)。
func recordPayload(args *RecordArgs, rows []*sqlc.AnimeRecord) map[string]any {
	episodes := []string{}
	for _, row := range rows {
		if row.EpisodeNumber != nil {
			episodes = append(episodes, "#"+strconv.FormatFloat(*row.EpisodeNumber, 'f', -1, 64))
		}
	}
	name := ""
	if len(rows) > 0 {
		name = rows[0].ProgramName
	}

	return map[string]any{
		"name": name, "destination": args.Destination, "episodes": strings.Join(episodes, "、"),
		"serviceId": args.ServiceID, "startAt": args.StartAt.UTC().Format(time.RFC3339Nano),
	}
}

// PruneArgs は、見た区間の古い記録を消すジョブの引数。
type PruneArgs struct{}

var _ river.JobArgs = new(PruneArgs)

func (PruneArgs) Kind() string { return "anime_watch_progress_prune" }

// PruneWorker は、見た区間の古い記録を消すジョブを実行する。
type PruneWorker struct {
	river.WorkerDefaults[PruneArgs]

	service *Service
	db      sqlc.DBTX
}

var _ river.Worker[PruneArgs] = new(PruneWorker)

// NewPruneWorker は PruneWorker を作る。
func NewPruneWorker(service *Service, db sqlc.DBTX) *PruneWorker {
	return &PruneWorker{WorkerDefaults: river.WorkerDefaults[PruneArgs]{}, service: service, db: db}
}

func (w *PruneWorker) Work(ctx context.Context, _ *river.Job[PruneArgs]) error {
	q := sqlc.New(w.db)
	now := w.service.clock.Now()
	if _, err := q.PruneAnimeWatchProgress(ctx, now.Add(-progressRetention)); err != nil {
		return fmt.Errorf("failed to prune the watch progress: %w", err)
	}
	if _, err := q.DeleteExpiredAnimeRecordAuthorizations(ctx, now); err != nil {
		return fmt.Errorf("failed to delete expired anime record authorizations: %w", err)
	}
	if _, err := q.PruneAnimeFollowingFetches(ctx, now.Add(-FollowingRetention)); err != nil {
		return fmt.Errorf("failed to prune the following viewings: %w", err)
	}
	if _, err := q.PruneAnimeFollowingWatching(ctx, now.Add(-FollowingRetention)); err != nil {
		return fmt.Errorf("failed to prune the works the following users are watching: %w", err)
	}

	return nil
}

// PrunePeriodicJob は、見た区間の古い記録を 1 日ごとに消す定期ジョブを返す。
func PrunePeriodicJob() *river.PeriodicJob {
	return river.NewPeriodicJob(
		river.PeriodicInterval(pruneInterval),
		func() (river.JobArgs, *river.InsertOpts) {
			return PruneArgs{}, nil
		},
		&river.PeriodicJobOpts{ID: "anime_watch_progress_prune", RunOnStart: false},
	)
}
