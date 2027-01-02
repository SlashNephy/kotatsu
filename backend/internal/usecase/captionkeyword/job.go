package captionkeyword

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/aribcaption"
	"github.com/SlashNephy/kotatsu/internal/usecase/autocaption"
	"github.com/SlashNephy/kotatsu/internal/usecase/usersettings"
)

const (
	// Interval は、字幕キーワードを照合する間隔 (付録 A)。
	Interval = time.Minute
	// sourceARIB と sourceAuto は、DB に残す字幕の種類。
	sourceARIB = "arib"
	sourceAuto = "auto"
	// kind は、照合のジョブの種類。
	kind = "caption_scenes"
)

// Args は、字幕キーワードを照合するジョブの引数。
type Args struct{}

var _ river.JobArgsWithInsertOpts = new(Args)

func (Args) Kind() string { return kind }

// InsertOpts は、前の回が動いている間は、重ねて動かさないようにする。
func (Args) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		// 照合できなかった字幕は次の回に照合するので、ジョブは再試行しない。
		MaxAttempts: 1,
		UniqueOpts: river.UniqueOpts{ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable,
			rivertype.JobStateRunning, rivertype.JobStateScheduled,
		}},
	}
}

// PeriodicJob は、字幕キーワードを照合する定期ジョブを返す。
func PeriodicJob() *river.PeriodicJob {
	return river.NewPeriodicJob(
		river.PeriodicInterval(Interval),
		func() (river.JobArgs, *river.InsertOpts) {
			return Args{}, nil
		},
		&river.PeriodicJobOpts{ID: kind, RunOnStart: true},
	)
}

// Worker は、まだ照合していない字幕を字幕キーワードと照合し、一致した場面を DB に残して、登録したユーザーに通知する (設計書 6.6)。
// 字幕を書くジョブと分け、照合に失敗しても、字幕を書き直さず、字幕の文の検索にも影響しないようにする。
type Worker struct {
	river.WorkerDefaults[Args]

	db     usersettings.Beginner
	clock  clock.Clock
	logger *slog.Logger
	// playURL は、サービスの放送を、その時刻から再生する画面のパスを返す。通知を押したときに開く。
	playURL func(serviceID int64, at time.Time) string
}

var _ river.Worker[Args] = new(Worker)

// NewWorker は Worker を返す。playURL は、サービスの放送を、その時刻から再生する画面のパスを返す。
func NewWorker(db usersettings.Beginner, clk clock.Clock, logger *slog.Logger, playURL func(serviceID int64, at time.Time) string) *Worker {
	return &Worker{WorkerDefaults: river.WorkerDefaults[Args]{}, db: db, clock: clk, logger: logger, playURL: playURL}
}

func (w *Worker) Work(ctx context.Context, _ *river.Job[Args]) error {
	return w.RunOnce(ctx)
}

// captions は、照合する字幕 1 つ分。recordingID と chunkID のどちらかだけを持つ。
type captions struct {
	recordingID *uuid.UUID
	chunkID     *uuid.UUID
	source      string
	serviceID   int64
	// startedAt は、字幕の時刻の起点。録画かチャンクの始まり。
	startedAt time.Time
	// writtenAt は、字幕を書いた日時。
	writtenAt time.Time
	// cues は、DB に残した字幕 (JSONB) を読む。
	cues func() ([]aribcaption.Cue, error)
	// mark は、照合したことを残す。
	mark func(ctx context.Context) error
}

// RunOnce は、まだ照合していない字幕をすべて照合する。字幕ごとに 1 つのトランザクションで行い、途中で止まっても、終えた分は残る。
func (w *Worker) RunOnce(ctx context.Context) error {
	for _, take := range []func(ctx context.Context, q *sqlc.Queries) (*captions, error){takeTimeshiftARIB, takeRecordingARIB, takeRecordingAuto} {
		for {
			found, err := w.matchNext(ctx, take)
			if err != nil {
				return err
			}
			if !found {
				break
			}
		}
	}

	return nil
}

// matchNext は、take で取った字幕を 1 つ照合し、前の場面と置き換える。照合していない字幕がなければ false を返す。
func (w *Worker) matchNext(ctx context.Context, take func(ctx context.Context, q *sqlc.Queries) (*captions, error)) (bool, error) {
	found := false
	err := pgx.BeginFunc(ctx, w.db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		target, err := take(ctx, q)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("failed to take unmatched captions: %w", err)
		}
		found = true
		if err := w.match(ctx, tx, target); err != nil {
			return err
		}
		if err := target.mark(ctx); err != nil {
			return fmt.Errorf("failed to mark the captions as matched: %w", err)
		}

		return nil
	})

	return found, err
}

// match は、字幕 target を字幕キーワードと照合し、場面と、その通知を書く。
func (w *Worker) match(ctx context.Context, tx pgx.Tx, target *captions) error {
	q := sqlc.New(tx)
	keywords, err := q.ListAllCaptionKeywords(ctx)
	if err != nil {
		return fmt.Errorf("failed to list the caption keywords: %w", err)
	}
	if target.recordingID != nil {
		if err := q.DeleteRecordingCaptionScenes(ctx, sqlc.DeleteRecordingCaptionScenesParams{RecordingID: target.recordingID, Source: target.source}); err != nil {
			return fmt.Errorf("failed to delete the previous scenes: %w", err)
		}
	}
	cues, err := target.cues()
	if err != nil {
		// 読めない字幕は、次の回も読めない。照合したことにして、ほかの字幕の照合を止めないようにする。
		w.logger.WarnContext(ctx, "failed to read the captions; no scenes are recorded", slog.String("source", target.source), slog.Any("error", err))

		return nil
	}
	params := sqlc.InsertCaptionScenesParams{
		RecordingID: target.recordingID, ChunkID: target.chunkID, Source: target.source, ServiceID: target.serviceID, Now: w.clock.Now(),
		Ids: []uuid.UUID{}, KeywordIds: []uuid.UUID{}, FromAts: []time.Time{}, ToAts: []time.Time{}, Texts: []string{}, TextsBefore: []string{}, TextsAfter: []string{},
	}
	for i := range keywords {
		// 止めるよう求められたら、残りの字幕キーワードを照合せずに終える。この字幕は、次の回に初めから照合する。
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("stopped matching the captions: %w", err)
		}
		matcher := w.matcherFor(ctx, &keywords[i], target)
		if matcher == nil {
			continue
		}
		scenes := FindScenes(matcher, cues)
		if err := w.notify(ctx, tx, &keywords[i], target, scenes); err != nil {
			return err
		}
		for _, scene := range scenes {
			params.Ids = append(params.Ids, id.New())
			params.KeywordIds = append(params.KeywordIds, keywords[i].ID)
			params.FromAts = append(params.FromAts, target.startedAt.Add(scene.Start))
			params.ToAts = append(params.ToAts, target.startedAt.Add(scene.End))
			params.Texts = append(params.Texts, scene.Text)
			params.TextsBefore = append(params.TextsBefore, scene.Before)
			params.TextsAfter = append(params.TextsAfter, scene.After)
		}
	}
	if len(params.Ids) == 0 {
		return nil
	}
	if _, err := q.InsertCaptionScenes(ctx, params); err != nil {
		return fmt.Errorf("failed to record the scenes: %w", err)
	}

	return nil
}

// matcherFor は、字幕キーワードを字幕 target と照合できる形にする。対象でないサービスの字幕と、登録する前に書いた字幕なら nil を返す。
func (w *Worker) matcherFor(ctx context.Context, keyword *sqlc.CaptionKeyword, target *captions) *match.TextMatcher {
	if len(keyword.ServiceIds) > 0 && !slices.Contains(keyword.ServiceIds, target.serviceID) {
		return nil
	}
	if target.writtenAt.Before(keyword.CreatedAt) {
		return nil
	}
	matcher, err := compile(keyword.Text, keyword.Regexp, keyword.CaseSensitive)
	if err != nil {
		// 保存するときに検証しているので、ふつうは起きない。エラーの文には語が入るので、ログに残さない。
		w.logger.WarnContext(ctx, "failed to compile a caption keyword; it is skipped", slog.String("keyword_id", keyword.ID.String()))

		return nil
	}

	return matcher
}

func takeTimeshiftARIB(ctx context.Context, q *sqlc.Queries) (*captions, error) {
	row, err := q.TakeUnmatchedTimeshiftARIBCaptions(ctx)
	if err != nil {
		return nil, err
	}

	return &captions{
		recordingID: nil, chunkID: &row.ChunkID, source: sourceARIB, serviceID: row.ServiceID, startedAt: row.StartedAt, writtenAt: row.WrittenAt,
		cues: func() ([]aribcaption.Cue, error) { return aribcaption.DecodeCues(row.Cues) },
		mark: func(ctx context.Context) error { return q.MarkTimeshiftARIBCaptionsMatched(ctx, row.ChunkID) },
	}, nil
}

func takeRecordingARIB(ctx context.Context, q *sqlc.Queries) (*captions, error) {
	row, err := q.TakeUnmatchedRecordingARIBCaptions(ctx)
	if err != nil {
		return nil, err
	}

	return &captions{
		recordingID: &row.RecordingID, chunkID: nil, source: sourceARIB, serviceID: row.ServiceID, startedAt: row.RecordedFrom, writtenAt: row.WrittenAt,
		cues: func() ([]aribcaption.Cue, error) { return aribcaption.DecodeCues(row.Cues) },
		mark: func(ctx context.Context) error { return q.MarkRecordingARIBCaptionsMatched(ctx, row.RecordingID) },
	}, nil
}

func takeRecordingAuto(ctx context.Context, q *sqlc.Queries) (*captions, error) {
	row, err := q.TakeUnmatchedRecordingAutoCaptions(ctx)
	if err != nil {
		return nil, err
	}

	return &captions{
		recordingID: &row.RecordingID, chunkID: nil, source: sourceAuto, serviceID: row.ServiceID, startedAt: row.RecordedFrom, writtenAt: row.WrittenAt,
		cues: func() ([]aribcaption.Cue, error) {
			generated, err := autocaption.DecodeCues(row.Cues)
			if err != nil {
				return nil, err
			}
			cues := make([]aribcaption.Cue, 0, len(generated))
			for _, cue := range generated {
				cues = append(cues, aribcaption.Cue(cue))
			}

			return cues, nil
		},
		mark: func(ctx context.Context) error { return q.MarkRecordingAutoCaptionsMatched(ctx, row.RecordingID) },
	}, nil
}
