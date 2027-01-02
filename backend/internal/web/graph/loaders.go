package graph

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"
	"uuid"

	"github.com/graph-gophers/dataloader/v7"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect"
	"github.com/SlashNephy/kotatsu/internal/usecase/drama"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// loaderWait は、同じリクエストの中で、まとめて引くまで待つ時間。
const loaderWait = time.Millisecond

// Loaders は、1 つのリクエストの中で、同じ種類のデータをまとめて引く dataloader (設計書 9.1)。
// N+1 問題を防ぐため、リゾルバは DB を直接引かずに、ここから引く。リクエストごとに作り直す。
type Loaders struct {
	Users        *dataloader.Loader[uuid.UUID, *domain.User]
	Services     *dataloader.Loader[int64, *domain.Service]
	ChannelTypes *dataloader.Loader[string, *domain.ChannelType]
	// ChannelTypeHasServices は、種別が、上流から消えていないサービスを持つかどうか (#1973)。
	ChannelTypeHasServices *dataloader.Loader[string, bool]
	Rules                  *dataloader.Loader[uuid.UUID, *rule.Rule]
	// RuleGroups は、ID のルールのグループ (#1493)。見つからないグループでは nil にする。
	RuleGroups *dataloader.Loader[uuid.UUID, *rule.Group]
	// RuleIDs は、予約に一致したルールの ID。ルールに一致していない予約では空にする。
	RuleIDs *dataloader.Loader[uuid.UUID, []uuid.UUID]
	// UpcomingReservationCounts は、ルールに一致した予約のうち、終わっていないものの件数。
	UpcomingReservationCounts *dataloader.Loader[uuid.UUID, int]
	// RuleActivities は、止まったか終わったルールの状態 (#3276)。どちらでもないルールでは nil にする。
	RuleActivities *dataloader.Loader[uuid.UUID, *rule.Activity]
	// Reservations は、ID の予約。見つからない予約では nil にする。
	Reservations *dataloader.Loader[uuid.UUID, *domain.Reservation]
	// ProgramReservations は、番組の予約。予約のない番組では nil にする。
	ProgramReservations *dataloader.Loader[domain.ProgramKey, *domain.Reservation]
	// WatchReserved は、ユーザーが番組を視聴予約しているかどうか。
	WatchReserved *dataloader.Loader[watchReservedKey, bool]
	// ProgramRecorded は、番組の録画があるかどうか (#1278)。番組表の番組ごとに引かず、まとめて引く。
	ProgramRecorded *dataloader.Loader[query.ProgramSpan, bool]
	// ProgramRecordings は、番組の放送時間に重なる録画 (#1121)。番組表の番組ごとに引かず、まとめて引く (#2368)。
	ProgramRecordings *dataloader.Loader[query.ProgramSpan, []*model.Recording]
	// ProgramAnimeEpisodes は、番組に結びついたエピソード (設計書 3.8)。番組表の番組ごとに DB に問い合わせず、まとめて引く。
	ProgramAnimeEpisodes *dataloader.Loader[anime.ProgramStart, []*anime.LinkedEpisode]
	// ProgramDramaEpisodes は、番組に結びついた TMDB の作品とエピソード (設計書 3.9)。結びついていなければ nil。番組ごとに DB に問い合わせず、まとめて読む (#2828)。
	ProgramDramaEpisodes *dataloader.Loader[drama.ProgramStart, *drama.LinkedEpisode]
	// RecordingDramaEpisodes は、録画に結びついた TMDB の作品とエピソード (設計書 3.9)。結びついていなければ nil。録画ごとに DB に問い合わせず、まとめて読む (#2828)。
	RecordingDramaEpisodes *dataloader.Loader[uuid.UUID, *drama.LinkedEpisode]
	// JikkyoAccess は、ユーザーが実況を使えるかどうか (設計書 7.4)。一覧のサービスごとに引かず、リクエストにつき 1 度だけ読む。
	JikkyoAccess *dataloader.Loader[uuid.UUID, domain.JikkyoAccess]
	// CaptureUsages は、ユーザーが残したキャプチャの使用量 (#2826)。キャプチャのないユーザーでは 0 にする。
	CaptureUsages *dataloader.Loader[uuid.UUID, query.CaptureUsage]
	// CMReports は、録画ごとの、最後に見分け終えた CM の見分けの添え書き (#1508)。録画の一覧のマークに使う。見分けていなければ空。
	CMReports *dataloader.Loader[uuid.UUID, cmdetect.Report]
}

// watchReservedKey は、視聴予約を取得するキー。ユーザーと番組の組。
type watchReservedKey struct {
	UserID  uuid.UUID
	Program domain.ProgramKey
}

type loadersKey struct{}

// recordingModelsFunc は、録画の行を、GraphQL の録画にする。タグやファイルを、行ごとに引かず、まとめて引く (Resolver.recordingModels)。
type recordingModelsFunc func(ctx context.Context, rows []domain.Recording) ([]*model.Recording, error)

// newLoaders は、db から引く Loaders を作る。録画の行は recordingModels で GraphQL の録画にする。
func newLoaders(db *pgxpool.Pool, q *query.Queries, clk clock.Clock, rules *rule.Rules, recordingModels recordingModelsFunc) *Loaders {
	return &Loaders{
		Users: newLoader(func(ctx context.Context, ids []uuid.UUID) ([]*domain.User, []error) {
			rows, err := q.ListUsersByIDs(ctx, ids)
			if err != nil {
				return failAll[*domain.User](len(ids), fmt.Errorf("failed to load users: %w", err))
			}
			byID := make(map[uuid.UUID]*domain.User, len(rows))
			for i := range rows {
				byID[rows[i].ID] = &rows[i]
			}

			return orderBy(ids, byID, "user")
		}),
		Services: newLoader(func(ctx context.Context, ids []int64) ([]*domain.Service, []error) {
			rows, err := q.ListGuideServices(ctx, query.ListGuideServicesParams{IncludeHidden: true, IncludeGone: true, MediaServiceTypes: []int64{}, IDs: ids, Now: clk.Now()})
			if err != nil {
				return failAll[*domain.Service](len(ids), fmt.Errorf("failed to load services: %w", err))
			}
			byID := make(map[int64]*domain.Service, len(rows))
			for i := range rows {
				byID[rows[i].ID] = &rows[i]
			}

			return orderBy(ids, byID, "service")
		}),
		ChannelTypes: newLoader(func(ctx context.Context, types []string) ([]*domain.ChannelType, []error) {
			rows, err := q.ListChannelTypesByTypes(ctx, types)
			if err != nil {
				return failAll[*domain.ChannelType](len(types), fmt.Errorf("failed to load channel types: %w", err))
			}
			byType := make(map[string]*domain.ChannelType, len(rows))
			for i := range rows {
				byType[rows[i].Type] = &rows[i]
			}

			return orderBy(types, byType, "channel type")
		}),
		ChannelTypeHasServices: newChannelTypeHasServicesLoader(q, clk),
		Rules: newLoader(func(ctx context.Context, ids []uuid.UUID) ([]*rule.Rule, []error) {
			byID, err := rules.ListByIDs(ctx, db, ids)
			if err != nil {
				return failAll[*rule.Rule](len(ids), err)
			}

			return orderBy(ids, byID, "rule")
		}),
		RuleGroups: newRuleGroupsLoader(db, rules),
		RuleIDs: newLoader(func(ctx context.Context, ids []uuid.UUID) ([][]uuid.UUID, []error) {
			byID, err := q.ReservationRuleIDs(ctx, ids)
			if err != nil {
				return failAll[[]uuid.UUID](len(ids), err)
			}
			ruleIDs := make([][]uuid.UUID, 0, len(ids))
			for _, reservationID := range ids {
				ruleIDs = append(ruleIDs, nonNil(byID[reservationID]))
			}

			return ruleIDs, make([]error, len(ids))
		}),
		UpcomingReservationCounts: newLoader(func(ctx context.Context, ids []uuid.UUID) ([]int, []error) {
			byID, err := q.CountUpcomingReservationsByRules(ctx, ids, clk.Now())
			if err != nil {
				return failAll[int](len(ids), err)
			}
			counts := make([]int, 0, len(ids))
			for _, ruleID := range ids {
				// 予約のないルールは、結果にないので 0 になる。
				counts = append(counts, byID[ruleID])
			}

			return counts, make([]error, len(ids))
		}),
		RuleActivities: newRuleActivitiesLoader(db, rules),
		Reservations: newLoader(func(ctx context.Context, ids []uuid.UUID) ([]*domain.Reservation, []error) {
			byID, err := q.ListReservationsByIDs(ctx, ids)
			if err != nil {
				return failAll[*domain.Reservation](len(ids), err)
			}
			found := make([]*domain.Reservation, 0, len(ids))
			for _, id := range ids {
				found = append(found, byID[id])
			}

			return found, make([]error, len(ids))
		}),
		ProgramReservations: newLoader(func(ctx context.Context, keys []domain.ProgramKey) ([]*domain.Reservation, []error) {
			byKey, err := q.ListReservationsByPrograms(ctx, keys)
			if err != nil {
				return failAll[*domain.Reservation](len(keys), err)
			}
			found := make([]*domain.Reservation, 0, len(keys))
			for _, key := range keys {
				found = append(found, byKey[key])
			}

			return found, make([]error, len(keys))
		}),
		WatchReserved: newLoader(func(ctx context.Context, keys []watchReservedKey) ([]bool, []error) {
			return loadWatchReserved(ctx, q, keys)
		}),
		ProgramRecorded: newLoader(func(ctx context.Context, keys []query.ProgramSpan) ([]bool, []error) {
			return loadProgramRecorded(ctx, q, keys)
		}),
		ProgramRecordings: newLoader(func(ctx context.Context, keys []query.ProgramSpan) ([][]*model.Recording, []error) {
			return loadProgramRecordings(ctx, q, recordingModels, keys)
		}),
		ProgramAnimeEpisodes: newLoader(func(ctx context.Context, keys []anime.ProgramStart) ([][]*anime.LinkedEpisode, []error) {
			return loadProgramAnimeEpisodes(ctx, db, keys)
		}),
		ProgramDramaEpisodes: newLoader(func(ctx context.Context, keys []drama.ProgramStart) ([]*drama.LinkedEpisode, []error) {
			return loadProgramDramaEpisodes(ctx, db, keys)
		}),
		RecordingDramaEpisodes: newLoader(func(ctx context.Context, ids []uuid.UUID) ([]*drama.LinkedEpisode, []error) {
			return loadRecordingDramaEpisodes(ctx, db, ids)
		}),
		JikkyoAccess: newLoader(func(ctx context.Context, userIDs []uuid.UUID) ([]domain.JikkyoAccess, []error) {
			return loadJikkyoAccess(ctx, q, userIDs)
		}),
		CaptureUsages: newLoader(func(ctx context.Context, userIDs []uuid.UUID) ([]query.CaptureUsage, []error) {
			return loadCaptureUsages(ctx, q, userIDs)
		}),
		CMReports: newLoader(func(ctx context.Context, ids []uuid.UUID) ([]cmdetect.Report, []error) {
			return loadCMReports(ctx, db, ids)
		}),
	}
}

// loadCaptureUsages は、ユーザー userIDs ごとの、キャプチャの使用量を返す (#2826)。
func loadCaptureUsages(ctx context.Context, q *query.Queries, userIDs []uuid.UUID) ([]query.CaptureUsage, []error) {
	byUser, err := q.CaptureUsages(ctx, userIDs)
	if err != nil {
		return failAll[query.CaptureUsage](len(userIDs), err)
	}
	usages := make([]query.CaptureUsage, 0, len(userIDs))
	for _, userID := range userIDs {
		usages = append(usages, byUser[userID])
	}

	return usages, make([]error, len(userIDs))
}

// loadCMReports は、録画 ids ごとの、最後に見分け終えた CM の見分けの添え書きを返す (#1508)。見分けていない録画は、空の添え書きにする。
func loadCMReports(ctx context.Context, db *pgxpool.Pool, ids []uuid.UUID) ([]cmdetect.Report, []error) {
	byID, err := cmdetect.LatestReports(ctx, db, ids)
	if err != nil {
		return failAll[cmdetect.Report](len(ids), err)
	}
	reports := make([]cmdetect.Report, 0, len(ids))
	for _, id := range ids {
		reports = append(reports, byID[id])
	}

	return reports, make([]error, len(ids))
}

// loadProgramAnimeEpisodes は、keys の番組ごとに、結びついたエピソードを返す (設計書 3.8)。エピソードと作品は、番組の数によらず 1 回ずつ問い合わせる。
func loadProgramAnimeEpisodes(ctx context.Context, db *pgxpool.Pool, keys []anime.ProgramStart) ([][]*anime.LinkedEpisode, []error) {
	episodes, err := anime.ListProgramEpisodes(ctx, db, keys)
	if err != nil {
		return failAll[[]*anime.LinkedEpisode](len(keys), err)
	}

	return episodes, make([]error, len(keys))
}

// loadProgramDramaEpisodes は、keys の番組ごとに、結びついた TMDB の作品とエピソードを返す (設計書 3.9)。DB への問い合わせは、番組の数によらない。
func loadProgramDramaEpisodes(ctx context.Context, db *pgxpool.Pool, keys []drama.ProgramStart) ([]*drama.LinkedEpisode, []error) {
	episodes, err := drama.ListProgramEpisodes(ctx, db, keys)
	if err != nil {
		return failAll[*drama.LinkedEpisode](len(keys), err)
	}

	return episodes, make([]error, len(keys))
}

// loadRecordingDramaEpisodes は、録画 ids ごとに、結びついた TMDB の作品とエピソードを返す (設計書 3.9)。DB への問い合わせは、録画の数によらない。
func loadRecordingDramaEpisodes(ctx context.Context, db *pgxpool.Pool, ids []uuid.UUID) ([]*drama.LinkedEpisode, []error) {
	episodes, err := drama.ListRecordingEpisodes(ctx, db, ids)
	if err != nil {
		return failAll[*drama.LinkedEpisode](len(ids), err)
	}

	return episodes, make([]error, len(ids))
}

// loadJikkyoAccess は、ユーザーごとに、実況を使えるかどうかを読む。リクエストのユーザーは 1 人なので、まとめて引かない。
func loadJikkyoAccess(ctx context.Context, q *query.Queries, userIDs []uuid.UUID) ([]domain.JikkyoAccess, []error) {
	accesses := make([]domain.JikkyoAccess, len(userIDs))
	errs := make([]error, len(userIDs))
	for i, userID := range userIDs {
		accesses[i], errs[i] = q.GetJikkyoAccess(ctx, userID)
	}

	return accesses, errs
}

// loadProgramRecorded は、keys の番組に、それぞれ録画があるかどうかを返す (#1278)。
func loadProgramRecorded(ctx context.Context, q *query.Queries, keys []query.ProgramSpan) ([]bool, []error) {
	programs := make([]*query.ProgramSpan, 0, len(keys))
	for i := range keys {
		programs = append(programs, &keys[i])
	}
	recorded, err := q.RecordedPrograms(ctx, programs)
	if err != nil {
		return failAll[bool](len(keys), err)
	}
	found := make([]bool, 0, len(keys))
	for _, program := range programs {
		found = append(found, recorded[program.Key()])
	}

	return found, make([]error, len(keys))
}

// loadProgramRecordings は、keys の番組ごとに、放送時間に重なる録画を返す (#1121、#2368)。
// 録画の行は、番組ごとにではなく、まとめて GraphQL の録画にする。2 つの番組に重なる録画は、1 回だけ変換する。
func loadProgramRecordings(
	ctx context.Context, q *query.Queries, recordingModels recordingModelsFunc, keys []query.ProgramSpan,
) ([][]*model.Recording, []error) {
	programs := make([]*query.ProgramSpan, 0, len(keys))
	for i := range keys {
		programs = append(programs, &keys[i])
	}
	byProgram, err := q.ListProgramRecordings(ctx, programs)
	if err != nil {
		return failAll[[]*model.Recording](len(keys), err)
	}
	rows := []domain.Recording{}
	seen := map[uuid.UUID]bool{}
	for _, program := range programs {
		for _, row := range byProgram[program.Key()] {
			if !seen[row.ID] {
				seen[row.ID] = true
				rows = append(rows, row)
			}
		}
	}
	recordings, err := recordingModels(ctx, rows)
	if err != nil {
		return failAll[[]*model.Recording](len(keys), err)
	}
	byID := make(map[uuid.UUID]*model.Recording, len(rows))
	for i := range rows {
		byID[rows[i].ID] = recordings[i]
	}
	found := make([][]*model.Recording, 0, len(keys))
	for _, program := range programs {
		list := []*model.Recording{}
		for _, row := range byProgram[program.Key()] {
			list = append(list, byID[row.ID])
		}
		found = append(found, list)
	}

	return found, make([]error, len(keys))
}

// loadWatchReserved は、keys の番組を、それぞれのユーザーが視聴予約しているかどうかを返す。
// 1 つのリクエストはログイン中のユーザー 1 人のものなので、ユーザーごとにまとめて引く。
func loadWatchReserved(ctx context.Context, q *query.Queries, keys []watchReservedKey) ([]bool, []error) {
	programsByUser := map[uuid.UUID][]domain.ProgramKey{}
	for _, key := range keys {
		programsByUser[key.UserID] = append(programsByUser[key.UserID], key.Program)
	}
	reservedByUser := make(map[uuid.UUID]map[domain.ProgramKey]bool, len(programsByUser))
	for userID, programs := range programsByUser {
		reserved, err := q.WatchReservedPrograms(ctx, userID, programs)
		if err != nil {
			return failAll[bool](len(keys), err)
		}
		reservedByUser[userID] = reserved
	}
	found := make([]bool, 0, len(keys))
	for _, key := range keys {
		found = append(found, reservedByUser[key.UserID][key.Program])
	}

	return found, make([]error, len(keys))
}

// newLoader は、fetch でまとめて引く dataloader を作る。fetch は、値とエラーをキーの順に、キーと同じ数だけ返す。
func newLoader[K comparable, V any](fetch func(ctx context.Context, keys []K) ([]V, []error)) *dataloader.Loader[K, V] {
	return dataloader.NewBatchedLoader(func(ctx context.Context, keys []K) []*dataloader.Result[V] {
		values, errs := fetch(ctx, keys)
		results := make([]*dataloader.Result[V], len(keys))
		for i := range keys {
			results[i] = &dataloader.Result[V]{Data: values[i], Error: errs[i]}
		}

		return results
	}, dataloader.WithWait[K, V](loaderWait))
}

// loadAll は、keys の値をまとめて引く。引けなかったキーがあれば、キーごとのエラーを 1 つにまとめて返す。
// 値は、エラーがあってもキーの順にキーと同じ数だけ返す。
func loadAll[K comparable, V any](ctx context.Context, loader *dataloader.Loader[K, V], keys []K) ([]V, error) {
	values, errs := loader.LoadMany(ctx, keys)()

	return values, errors.Join(errs...)
}

// failAll は、まとめて引いたすべてのキーに、同じエラーを返す。
func failAll[V any](n int, err error) ([]V, []error) {
	errs := make([]error, n)
	for i := range errs {
		errs[i] = err
	}

	return make([]V, n), errs
}

// newRuleActivitiesLoader は、止まったか終わったルールの状態をまとめて読む dataloader を作る (#3276)。
func newRuleActivitiesLoader(db *pgxpool.Pool, rules *rule.Rules) *dataloader.Loader[uuid.UUID, *rule.Activity] {
	return newLoader(func(ctx context.Context, ids []uuid.UUID) ([]*rule.Activity, []error) {
		byID, err := rules.Activities(ctx, db, ids)
		if err != nil {
			return failAll[*rule.Activity](len(ids), err)
		}
		activities := make([]*rule.Activity, 0, len(ids))
		for _, ruleID := range ids {
			// 止まっても終わってもいないルールは、結果にないので nil になる。
			activities = append(activities, byID[ruleID])
		}

		return activities, make([]error, len(ids))
	})
}

// orderBy は、キーの順に値を並べる。見つからないキーには NOT_FOUND のエラーを返す。
func orderBy[K comparable, V any](keys []K, byKey map[K]V, name string) ([]V, []error) {
	values := make([]V, len(keys))
	errs := make([]error, len(keys))
	for i, key := range keys {
		value, ok := byKey[key]
		if !ok {
			errs[i] = NewError(CodeNotFound, name+" not found")

			continue
		}
		values[i] = value
	}

	return values, errs
}

// withLoaders は、リクエストごとに Loaders を作って context に入れるミドルウェアを返す。
func withLoaders(db *pgxpool.Pool, q *query.Queries, clk clock.Clock, rules *rule.Rules, recordingModels recordingModelsFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), loadersKey{}, newLoaders(db, q, clk, rules, recordingModels))))
		})
	}
}

// newChannelTypeHasServicesLoader は、種別が、上流から消えていないサービスを持つかどうかを取得する dataloader を作る (#1973)。
func newChannelTypeHasServicesLoader(q *query.Queries, clk clock.Clock) *dataloader.Loader[string, bool] {
	return newLoader(func(ctx context.Context, types []string) ([]bool, []error) {
		found, err := q.ListChannelTypesWithServices(ctx, types, clk.Now())
		if err != nil {
			return failAll[bool](len(types), fmt.Errorf("failed to load channel types with services: %w", err))
		}
		out := make([]bool, len(types))
		for i, t := range types {
			out[i] = slices.Contains(found, t)
		}

		return out, make([]error, len(types))
	})
}

// loadersFrom は、context に入れた Loaders を返す。
func loadersFrom(ctx context.Context) *Loaders {
	loaders, _ := ctx.Value(loadersKey{}).(*Loaders)

	return loaders
}
