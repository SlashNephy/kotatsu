package query

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// ListGuideServicesParams は、ListGuideServices の条件。
type ListGuideServicesParams struct {
	IncludeHidden bool
	// IncludeGone なら、上流から消えたサービスも返す (#1973)。ID から引くときや、管理の画面で使う。
	IncludeGone       bool
	MediaServiceTypes []int64
	IDs               []int64
	// Now は、上流から消えたかどうかを決める時刻。
	Now time.Time
}

// GetGuideProgramParams は、GetGuideProgram の条件。
type GetGuideProgramParams struct {
	ServiceID int64
	EventID   int64
}

// clockSkew は、画面の時計がサーバーより進んでいるとみなす長さ。画面は、自分の時計の今の時刻からの時間帯で、放送中の番組を読む。
const clockSkew = 5 * time.Minute

// ListProgramsInRangeParams は、ListProgramsInRange の条件。
type ListProgramsInRangeParams struct {
	ServiceIDs []int64
	FromAt     time.Time
	ToAt       time.Time
	// Now は、終わりが未定の番組が放送中かどうかを決める時刻。
	Now time.Time
}

// ListArchivedProgramsInRangeParams は、ListArchivedProgramsInRange の条件。
type ListArchivedProgramsInRangeParams struct {
	ServiceIDs []int64
	FromAt     time.Time
	ToAt       time.Time
}

// ListCurrentAndUpcomingProgramsParams は、ListCurrentAndUpcomingPrograms の条件。
type ListCurrentAndUpcomingProgramsParams struct {
	ServiceIDs []int64
	Now        time.Time
	ToAt       time.Time
}

// GetArchivedProgramParams は、GetArchivedProgram の条件。
type GetArchivedProgramParams struct {
	ServiceID int64
	EventID   int64
	StartAt   time.Time
}

// ListGuideProgramsByKeysParams は、ListGuideProgramsByKeys の条件。
type ListGuideProgramsByKeysParams struct {
	ServiceIDs []int64
	EventIDs   []int64
}

// SearchProgramCandidatesParams は、SearchProgramCandidates の条件と、続きから読む位置。
type SearchProgramCandidatesParams struct {
	MediaServiceTypes  []int64
	IncludeArchive     bool
	ArchiveFrom        time.Time
	ArchiveTo          time.Time
	Now                time.Time
	ChannelTypes       []string
	ServiceIDs         []int64
	ExcludedServiceIDs []int64
	GenreLv1s          []int64
	ExcludedGenreLv1s  []int64
	FreeOnly           bool
	// ExcludedChannelTypes は、候補から外すチャンネル種別。番組の検索で、管理者が無効にした種別を渡す (設計書 3.1)。
	ExcludedChannelTypes []string
	KeywordPatterns      []string
	KeywordInName        []bool
	KeywordInDescription []bool
	// RequiredGrams は、キーワードが必ず含む gram (#966、match.RequiredGrams)。空でなければ、gram のインデックスで候補を絞る。
	RequiredGrams  []string
	AfterStartAt   time.Time
	AfterServiceID int64
	AfterEventID   int64
	BatchSize      int32
}

// GetProgramForFileNameParams は、GetProgramForFileName の条件。
type GetProgramForFileNameParams struct {
	ServiceID int64
	EventID   int64
}

// GetGuideViewParams は、GetGuideView の条件。
type GetGuideViewParams struct {
	ID     uuid.UUID
	UserID uuid.UUID
}

// GetPresentVideoResolutionParams は、GetPresentVideoResolution の条件。
type GetPresentVideoResolutionParams struct {
	ServiceID int64
	Now       time.Time
}

// ListGuideServices は、番組表に並べるサービスを返す。
func (q *Queries) ListGuideServices(ctx context.Context, arg ListGuideServicesParams) ([]domain.Service, error) {
	result, err := sqlc.New(q.pool).ListGuideServices(ctx, sqlc.ListGuideServicesParams{
		IncludeHidden:     arg.IncludeHidden,
		IncludeGone:       arg.IncludeGone,
		GoneBefore:        domain.ServiceGoneBefore(arg.Now),
		MediaServiceTypes: arg.MediaServiceTypes,
		Ids:               arg.IDs,
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Service, len(result))
	for i := range result {
		out[i] = domain.Service(result[i])
	}

	return out, nil
}

// ListChannelTypes は、チャンネルの種類を、画面の並び順で返す。includeDisabled でなければ、管理者が無効にした種類を外す。
func (q *Queries) ListChannelTypes(ctx context.Context, includeDisabled bool) ([]domain.ChannelType, error) {
	result, err := sqlc.New(q.pool).ListChannelTypes(ctx, includeDisabled)
	if err != nil {
		return nil, err
	}
	out := make([]domain.ChannelType, len(result))
	for i := range result {
		out[i] = domain.ChannelType(result[i])
	}

	return out, nil
}

// ListChannelTypesByTypes は、types のチャンネルの種類を返す。
func (q *Queries) ListChannelTypesByTypes(ctx context.Context, types []string) ([]domain.ChannelType, error) {
	result, err := sqlc.New(q.pool).ListChannelTypesByTypes(ctx, types)
	if err != nil {
		return nil, err
	}
	out := make([]domain.ChannelType, len(result))
	for i := range result {
		out[i] = domain.ChannelType(result[i])
	}

	return out, nil
}

// ListChannelTypesWithServices は、types のうち、now の時点で上流から消えていないサービスを持つ種別を返す (#1973)。
func (q *Queries) ListChannelTypesWithServices(ctx context.Context, types []string, now time.Time) ([]string, error) {
	return sqlc.New(q.pool).ListChannelTypesWithServices(ctx, sqlc.ListChannelTypesWithServicesParams{
		Types:      types,
		GoneBefore: domain.ServiceGoneBefore(now),
	})
}

// GetGuideProgram は、現役の番組を 1 つ返す。なければ pgx.ErrNoRows を返す。
func (q *Queries) GetGuideProgram(ctx context.Context, arg GetGuideProgramParams) (domain.Program, error) {
	result, err := sqlc.New(q.pool).GetGuideProgram(ctx, sqlc.GetGuideProgramParams(arg))
	if err != nil {
		return domain.Program{}, err
	}

	return domain.Program(result), nil
}

// ListProgramsInRange は、サービスの、期間に重なる番組を返す。終わりが未定の番組は、次の番組が始まるまでを放送中とする。
func (q *Queries) ListProgramsInRange(ctx context.Context, arg ListProgramsInRangeParams) ([]domain.Program, error) {
	result, err := sqlc.New(q.pool).ListProgramsInRange(ctx, sqlc.ListProgramsInRangeParams{ServiceIds: arg.ServiceIDs, ToAt: arg.ToAt, FromAt: arg.FromAt, UndecidedUntil: arg.Now.Add(clockSkew)})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Program, len(result))
	for i := range result {
		out[i] = domain.Program(result[i])
	}

	return out, nil
}

// ListCurrentAndUpcomingPrograms は、サービスで放送中の番組と、to までに始まる番組を返す (#2322)。
// 終了時刻が未定の番組は、始まっていれば放送中とする。
func (q *Queries) ListCurrentAndUpcomingPrograms(ctx context.Context, arg ListCurrentAndUpcomingProgramsParams) ([]domain.Program, error) {
	result, err := sqlc.New(q.pool).ListCurrentAndUpcomingPrograms(ctx, sqlc.ListCurrentAndUpcomingProgramsParams{ServiceIds: arg.ServiceIDs, Now: arg.Now, ToAt: arg.ToAt})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Program, len(result))
	for i := range result {
		out[i] = domain.Program(result[i])
	}

	return out, nil
}

// ListArchivedProgramsInRange は、サービスの、期間に重なる、放送が終わった番組を返す (過去の番組表、#1121)。
func (q *Queries) ListArchivedProgramsInRange(ctx context.Context, arg ListArchivedProgramsInRangeParams) ([]domain.Program, error) {
	result, err := sqlc.New(q.pool).ListArchivedProgramsInRange(ctx, sqlc.ListArchivedProgramsInRangeParams{ServiceIds: arg.ServiceIDs, FromAt: arg.FromAt, ToAt: arg.ToAt})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Program, len(result))
	for i := range result {
		out[i] = domain.Program(result[i])
	}

	return out, nil
}

// HasProgramsInRange は、サービスに、期間に重なる番組が、番組表か過去の番組にあるかどうかを返す (#2933)。
func (q *Queries) HasProgramsInRange(ctx context.Context, serviceID int64, from, to time.Time) (bool, error) {
	return sqlc.New(q.pool).HasProgramsInRange(ctx, sqlc.HasProgramsInRangeParams{ServiceID: serviceID, FromAt: from, ToAt: to})
}

// GetOldestArchivedProgramStartAt は、最も古い、放送が終わった番組の開始時刻を返す。なければ pgx.ErrNoRows を返す。
func (q *Queries) GetOldestArchivedProgramStartAt(ctx context.Context) (time.Time, error) {
	return sqlc.New(q.pool).GetOldestArchivedProgramStartAt(ctx)
}

// GetArchivedProgram は、アーカイブの番組を 1 つ返す。なければ pgx.ErrNoRows を返す。
func (q *Queries) GetArchivedProgram(ctx context.Context, arg GetArchivedProgramParams) (domain.Program, error) {
	result, err := sqlc.New(q.pool).GetArchivedProgram(ctx, sqlc.GetArchivedProgramParams(arg))
	if err != nil {
		return domain.Program{}, err
	}

	return domain.Program(result), nil
}

// ListGuideProgramsByKeys は、番組 (サービス, eventId) をまとめて返す。ない番組は返さない。
func (q *Queries) ListGuideProgramsByKeys(ctx context.Context, arg ListGuideProgramsByKeysParams) ([]domain.Program, error) {
	result, err := sqlc.New(q.pool).ListGuideProgramsByKeys(ctx, sqlc.ListGuideProgramsByKeysParams{ServiceIds: arg.ServiceIDs, EventIds: arg.EventIDs})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Program, len(result))
	for i := range result {
		out[i] = domain.Program(result[i])
	}

	return out, nil
}

// SearchProgramCandidates は、番組の検索の候補を、開始時刻、サービス、eventId の順に 1 回分返す。
// キーワードが必ず含む gram (RequiredGrams) があれば、gram のインデックスで絞る SQL を使う (#966)。
func (q *Queries) SearchProgramCandidates(ctx context.Context, arg SearchProgramCandidatesParams) ([]domain.ProgramCandidate, error) {
	if len(arg.RequiredGrams) > 0 {
		return q.searchProgramCandidatesByGrams(ctx, arg)
	}
	var out []domain.ProgramCandidate
	err := q.withCustomPlans(ctx, func(sq *sqlc.Queries) error {
		result, err := sq.SearchProgramCandidates(ctx, sqlc.SearchProgramCandidatesParams{MediaServiceTypes: arg.MediaServiceTypes, IncludeArchive: arg.IncludeArchive, ArchiveFrom: arg.ArchiveFrom, ArchiveTo: arg.ArchiveTo, Now: arg.Now, ChannelTypes: arg.ChannelTypes, ServiceIds: arg.ServiceIDs, ExcludedServiceIds: arg.ExcludedServiceIDs, GenreLv1s: arg.GenreLv1s, ExcludedGenreLv1s: arg.ExcludedGenreLv1s, FreeOnly: arg.FreeOnly, ExcludedChannelTypes: arg.ExcludedChannelTypes, KeywordPatterns: arg.KeywordPatterns, KeywordInName: arg.KeywordInName, KeywordInDescription: arg.KeywordInDescription, AfterStartAt: arg.AfterStartAt, AfterServiceID: arg.AfterServiceID, AfterEventID: arg.AfterEventID, BatchSize: arg.BatchSize})
		if err != nil {
			return err
		}
		out = make([]domain.ProgramCandidate, len(result))
		for i := range result {
			out[i] = domain.ProgramCandidate(result[i])
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return out, nil
}

// searchProgramCandidatesByGrams は、gram のインデックスで絞って、番組の検索の候補を 1 回分返す (#966)。
func (q *Queries) searchProgramCandidatesByGrams(ctx context.Context, arg SearchProgramCandidatesParams) ([]domain.ProgramCandidate, error) {
	var out []domain.ProgramCandidate
	err := q.withCustomPlans(ctx, func(sq *sqlc.Queries) error {
		result, err := sq.SearchProgramCandidatesByGrams(ctx, sqlc.SearchProgramCandidatesByGramsParams{MediaServiceTypes: arg.MediaServiceTypes, IncludeArchive: arg.IncludeArchive, ArchiveFrom: arg.ArchiveFrom, ArchiveTo: arg.ArchiveTo, Now: arg.Now, ChannelTypes: arg.ChannelTypes, ServiceIds: arg.ServiceIDs, ExcludedServiceIds: arg.ExcludedServiceIDs, GenreLv1s: arg.GenreLv1s, ExcludedGenreLv1s: arg.ExcludedGenreLv1s, FreeOnly: arg.FreeOnly, ExcludedChannelTypes: arg.ExcludedChannelTypes, KeywordPatterns: arg.KeywordPatterns, KeywordInName: arg.KeywordInName, KeywordInDescription: arg.KeywordInDescription, RequiredGrams: arg.RequiredGrams, AfterStartAt: arg.AfterStartAt, AfterServiceID: arg.AfterServiceID, AfterEventID: arg.AfterEventID, BatchSize: arg.BatchSize})
		if err != nil {
			return err
		}
		out = make([]domain.ProgramCandidate, len(result))
		for i := range result {
			out[i] = domain.ProgramCandidate(result[i])
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return out, nil
}

// withCustomPlans は、read の問い合わせの計画を、引数の値ごとに作らせる (plan_cache_mode = force_custom_plan)。
// プリペアドステートメントの汎用の計画では、番組の検索の候補の数を少なく見積もり、1 回分を返すのに期間の番組をすべて読む (設計書 3.5)。
// SET LOCAL はトランザクションの中だけに効く。
func (q *Queries) withCustomPlans(ctx context.Context, read func(sq *sqlc.Queries) error) error {
	return pgx.BeginFunc(ctx, q.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL plan_cache_mode = force_custom_plan"); err != nil {
			return fmt.Errorf("failed to set the plan cache mode: %w", err)
		}

		return read(sqlc.New(tx))
	})
}

// GetProgramForFileName は、録画ファイルの名前の見本に当てはめる番組を返す。なければ pgx.ErrNoRows を返す。
func (q *Queries) GetProgramForFileName(ctx context.Context, arg GetProgramForFileNameParams) (domain.FileNameProgram, error) {
	result, err := sqlc.New(q.pool).GetProgramForFileName(ctx, sqlc.GetProgramForFileNameParams(arg))
	if err != nil {
		return domain.FileNameProgram{}, err
	}

	return domain.FileNameProgram(result), nil
}

// GetPresentVideoResolution は、サービスで放送中の番組の映像の解像度を返す。
func (q *Queries) GetPresentVideoResolution(ctx context.Context, arg GetPresentVideoResolutionParams) (*string, error) {
	result, err := sqlc.New(q.pool).GetPresentVideoResolution(ctx, sqlc.GetPresentVideoResolutionParams(arg))
	if err != nil {
		return nil, err
	}

	return result, nil
}

// GetGuideView は、ユーザーの番組表ビューを 1 つ返す。なければ pgx.ErrNoRows を返す。
func (q *Queries) GetGuideView(ctx context.Context, arg GetGuideViewParams) (domain.GuideView, error) {
	result, err := sqlc.New(q.pool).GetGuideView(ctx, sqlc.GetGuideViewParams(arg))
	if err != nil {
		return domain.GuideView{}, err
	}

	return domain.GuideView(result), nil
}

// ListGuideViews は、ユーザーの番組表ビューを返す。
func (q *Queries) ListGuideViews(ctx context.Context, userID uuid.UUID) ([]domain.GuideView, error) {
	result, err := sqlc.New(q.pool).ListGuideViews(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.GuideView, len(result))
	for i := range result {
		out[i] = domain.GuideView(result[i])
	}

	return out, nil
}

// ListWatchReservations は、ユーザーの視聴予約と、その番組を返す。
func (q *Queries) ListWatchReservations(ctx context.Context, userID uuid.UUID) ([]domain.WatchReservation, error) {
	result, err := sqlc.New(q.pool).ListWatchReservations(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.WatchReservation, len(result))
	for i := range result {
		out[i] = domain.WatchReservation(result[i])
	}

	return out, nil
}

// ListPinnedServiceIDs は、ユーザーがピン留めしたサービスの ID を、ピン留めした順に返す。
func (q *Queries) ListPinnedServiceIDs(ctx context.Context, userID uuid.UUID) ([]int64, error) {
	result, err := sqlc.New(q.pool).ListPinnedServiceIDs(ctx, userID)
	if err != nil {
		return nil, err
	}

	return result, nil
}

// ProgramSpan は、番組 (サービス, eventId) とその放送時間。eventId は使い回されるので、時間と組にして番組を指す。
type ProgramSpan struct {
	ServiceID int64
	EventID   int64
	StartAt   time.Time
	EndAt     time.Time
}

// RecordedProgramKey は、RecordedPrograms が返す、録画のある番組を検索するキー。時刻はミリ秒で持ち、タイムゾーンの違いで外さない。
type RecordedProgramKey struct {
	ServiceID   int64
	EventID     int64
	StartUnixMs int64
}

// Key は、番組 p を RecordedPrograms の結果から引くキーを返す。
func (p *ProgramSpan) Key() RecordedProgramKey {
	return RecordedProgramKey{ServiceID: p.ServiceID, EventID: p.EventID, StartUnixMs: p.StartAt.UnixMilli()}
}

// RecordedPrograms は、programs のうち、録画のある番組を返す (#1278)。失敗した録画は数えない。
func (q *Queries) RecordedPrograms(ctx context.Context, programs []*ProgramSpan) (map[RecordedProgramKey]bool, error) {
	recorded := make(map[RecordedProgramKey]bool, len(programs))
	if len(programs) == 0 {
		return recorded, nil
	}
	params := sqlc.ListRecordedProgramsParams{
		ServiceIds: make([]int64, 0, len(programs)),
		EventIds:   make([]int64, 0, len(programs)),
		StartAts:   make([]time.Time, 0, len(programs)),
		EndAts:     make([]time.Time, 0, len(programs)),
	}
	for _, program := range programs {
		params.ServiceIds = append(params.ServiceIds, program.ServiceID)
		params.EventIds = append(params.EventIds, program.EventID)
		params.StartAts = append(params.StartAts, program.StartAt)
		params.EndAts = append(params.EndAts, program.EndAt)
	}
	rows, err := sqlc.New(q.pool).ListRecordedPrograms(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list recorded programs: %w", err)
	}
	for _, row := range rows {
		recorded[RecordedProgramKey{ServiceID: row.ServiceID, EventID: row.EventID, StartUnixMs: row.StartAt.UnixMilli()}] = true
	}

	return recorded, nil
}

// ListProgramRecordings は、programs の番組ごとに、放送時間に重なる録画を、開始の順に返す (#1121)。
// 番組表の番組ごとに引かず、まとめて引く (#2368)。録画のない番組は、結果に含めない。
func (q *Queries) ListProgramRecordings(ctx context.Context, programs []*ProgramSpan) (map[RecordedProgramKey][]domain.Recording, error) {
	recordings := make(map[RecordedProgramKey][]domain.Recording, len(programs))
	if len(programs) == 0 {
		return recordings, nil
	}
	params := sqlc.ListProgramRecordingsParams{
		ServiceIds: make([]int64, 0, len(programs)),
		EventIds:   make([]int64, 0, len(programs)),
		StartAts:   make([]time.Time, 0, len(programs)),
		EndAts:     make([]time.Time, 0, len(programs)),
	}
	for _, program := range programs {
		params.ServiceIds = append(params.ServiceIds, program.ServiceID)
		params.EventIds = append(params.EventIds, program.EventID)
		params.StartAts = append(params.StartAts, program.StartAt)
		params.EndAts = append(params.EndAts, program.EndAt)
	}
	rows, err := sqlc.New(q.pool).ListProgramRecordings(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list the recordings of programs: %w", err)
	}
	for _, row := range rows {
		key := RecordedProgramKey{ServiceID: row.ProgramServiceID, EventID: row.ProgramEventID, StartUnixMs: row.ProgramStartAt.UnixMilli()}
		recordings[key] = append(recordings[key], domain.Recording(row.Recording))
	}

	return recordings, nil
}

// ListServiceProgramNamesLike は、サービス serviceID の番組表の番組のうち、正規化した番組名が LIKE のパターン pattern に当たるものの、
// 正規化した番組名を返す。eventID の番組は除く (#2041)。
func (q *Queries) ListServiceProgramNamesLike(ctx context.Context, serviceID, eventID int64, pattern string) ([]string, error) {
	return sqlc.New(q.pool).ListServiceProgramNamesLike(ctx, sqlc.ListServiceProgramNamesLikeParams{
		ServiceID: serviceID, EventID: eventID, Pattern: pattern,
	})
}
