package animerecord

import (
	"context"
	"fmt"
	"log/slog"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

const (
	// wishlistCheckInterval は、見たいリストを取り込み直す時期が来たかを確認する間隔 (付録 A)。
	// 取り込み直すのは、取り込めてから WishlistRefreshInterval が過ぎた連携と、取り込めなかったときは問い合わせ直す日時を過ぎた連携だけである。
	// Retry-After で示された長さに近く問い合わせ直せるよう、問い合わせ直す間隔より短くする。DB を読むだけなので軽い。
	wishlistCheckInterval = 10 * time.Minute
	// wishlistTimeout は、見たいリストを取り込むジョブの時間の上限。連携ごとに、ページの数だけ、間を空けて問い合わせる。
	wishlistTimeout = 15 * time.Minute
)

var _ river.JobArgsWithInsertOpts = new(WishlistArgs)

func (WishlistArgs) Kind() string { return "anime_wishlist_import" }

// InsertOpts は、同じ引数のジョブを、終わるまでは 1 つにする。取り込み直しを何度押しても、問い合わせを重ねない。
// 取り込み直しを押したときのジョブと、画面を開いたときのジョブ (OnlyStale) は、引数が違うので、それぞれ 1 つずつ入る。
// 画面を開いたときのジョブは、同じ連携のほかの取り込みを待ってから時期を確認するので、続けて問い合わせない。
// 取り込めなかった連携は、River では送り直さず、問い合わせ直す日時の後の定期ジョブに任せる。
func (WishlistArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 1, UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable, rivertype.JobStateRunning, rivertype.JobStateScheduled,
	}}}
}

// WishlistWorker は、見たいリストを取り込むジョブを実行する。
type WishlistWorker struct {
	river.WorkerDefaults[WishlistArgs]

	service *Service
	db      Database
}

var _ river.Worker[WishlistArgs] = new(WishlistWorker)

// NewWishlistWorker は WishlistWorker を作る。
func NewWishlistWorker(service *Service, db Database) *WishlistWorker {
	return &WishlistWorker{WorkerDefaults: river.WorkerDefaults[WishlistArgs]{}, service: service, db: db}
}

// Timeout は、見たいリストを取り込むジョブの時間の上限を返す。
func (w *WishlistWorker) Timeout(*river.Job[WishlistArgs]) time.Duration {
	return wishlistTimeout
}

func (w *WishlistWorker) Work(ctx context.Context, job *river.Job[WishlistArgs]) error {
	var err error
	switch {
	case job.Args.UserID == nil:
		err = w.service.ImportDueWishlists(ctx, w.db)
	case job.Args.OnlyStale:
		// 何も問い合わせなかったら、画像も取得しない。画面を開くたびに、画像を取得する先へ問い合わせないためである (#2298)。
		asked, staleErr := w.service.ImportStaleUserWishlists(ctx, w.db, *job.Args.UserID)
		if staleErr != nil || !asked {
			return staleErr
		}
	default:
		err = w.service.ImportUserWishlists(ctx, w.db, *job.Args.UserID)
	}
	if err != nil {
		return err
	}
	// 取り込んだ作品の高画質の画像を取得する (#1315)。取得できなくても、取り込みは失敗にしない。次の機会に再取得する。
	if refreshErr := w.service.RefreshArtworks(ctx, w.db); refreshErr != nil && ctx.Err() == nil {
		w.service.logger.WarnContext(ctx, "failed to refresh the artworks", slog.Any("error", refreshErr))
	}

	return nil
}

// WishlistPeriodicJob は、見たいリストを取り込み直す時期が来たかを、10 分ごとに確認する定期ジョブを返す。
func WishlistPeriodicJob() *river.PeriodicJob {
	return river.NewPeriodicJob(
		river.PeriodicInterval(wishlistCheckInterval),
		func() (river.JobArgs, *river.InsertOpts) {
			return WishlistArgs{UserID: nil, OnlyStale: false}, nil
		},
		&river.PeriodicJobOpts{ID: "anime_wishlist_import", RunOnStart: true},
	)
}

// EnqueueWishlistImport は、ユーザー userID の見たいリストを、今すぐ取り込み直すジョブを tx で入れる。inserter が nil なら何もしない。
func EnqueueWishlistImport(ctx context.Context, tx pgx.Tx, inserter anime.Inserter, userID uuid.UUID) error {
	if inserter == nil {
		return nil
	}
	if _, err := inserter.InsertManyTx(ctx, tx, []river.InsertManyParams{{Args: WishlistArgs{UserID: &userID, OnlyStale: false}, InsertOpts: nil}}); err != nil {
		return fmt.Errorf("failed to enqueue the wishlist import: %w", err)
	}

	return nil
}

// RefreshWishlist は、ユーザー userID の見たいリストを、今すぐ取り込み直すジョブを入れる。
func (s *Service) RefreshWishlist(ctx context.Context, db Database, inserter anime.Inserter, userID uuid.UUID) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		return EnqueueWishlistImport(ctx, tx, inserter, userID)
	})
}

// RequestWishlistImport は、ユーザー userID の連携のうち、前に問い合わせてから WishlistOpenInterval がたったものがあれば、
// それらの見たいリストを取り込み直すジョブを入れる (#2298)。視聴管理の画面と、予約の画面の「見たいリスト」
// 「フォロー中の人が見ている」のタブを開いたときに呼ぶ。ジョブを入れたら true を返す。
// 管理者が連携を無効にしているか、取り込み直す連携がなければ、何もしない。
func (s *Service) RequestWishlistImport(ctx context.Context, db Database, inserter anime.Inserter, userID uuid.UUID) (bool, error) {
	if inserter == nil {
		return false, nil
	}
	system, err := settings.Load(ctx, db)
	if err != nil {
		return false, err
	}
	if !system.AnimeLinkingEnabled {
		return false, nil
	}
	names, err := s.staleWishlists(ctx, db, userID)
	if err != nil || len(names) == 0 {
		return false, err
	}
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		_, err := inserter.InsertManyTx(ctx, tx, []river.InsertManyParams{{Args: WishlistArgs{UserID: &userID, OnlyStale: true}, InsertOpts: nil}})

		return err
	})
	if err != nil {
		return false, fmt.Errorf("failed to enqueue the wishlist import: %w", err)
	}

	return true, nil
}
