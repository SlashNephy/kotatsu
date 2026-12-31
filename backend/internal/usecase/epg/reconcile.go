package epg

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
)

const (
	// NotifyChannel は、EPG が変わったことを通知する変更通知のチャンネル。
	NotifyChannel = "epg"
	// changeRetention は、EPG の変更の記録を残す期間。受け取る側は、これより長く止まっていたら全体を読み直す。
	changeRetention = 24 * time.Hour
	// serviceIDBase は、Mirakurun のサービス ID と番組 ID を組み立てる基数 (networkId × 100000 + serviceId)。
	serviceIDBase = 100_000
)

// Upstream は、同期に使うチューナーサーバーの API。tunerserver.Client が満たす。
type Upstream interface {
	Services(ctx context.Context) ([]*tunerserver.Service, error)
	Programs(ctx context.Context, query *tunerserver.ProgramsQuery) ([]*tunerserver.Program, error)
	// OnAirPrograms は、放送中と次の番組 (EIT[p/f]) を返す。持たないサーバーでは空を返す。
	OnAirPrograms(ctx context.Context) ([]*tunerserver.OnAirProgram, error)
}

var _ Upstream = tunerserver.Client(nil)

// Guard は、書き込みのトランザクションの中で、まだ neko のリーダーであることを確認する。
// リーダーでなくなっていればエラーを返し、トランザクションを破棄させる (設計書 1.4)。
type Guard func(ctx context.Context, tx pgx.Tx) error

// Result は、1 回の反映の結果。
type Result struct {
	ServicesUpserted int
	// ServicesPresenceChanged は、上流から消えたか、上流に戻ってきたとして、マークを書き換えたサービスの数 (#1973)。
	ServicesPresenceChanged int
	ProgramsUpserted        int
	ProgramsDeleted         int
	// ProgramsEnded は、上流が消した放送中の番組のうち、終わったものとした数 (#2607)。終了時刻の決まった番組は消えたと分かった時刻に、
	// 終了時刻が未定の番組は上流の番組から推し量った時刻に終わらせる (#2910)。
	ProgramsEnded int
	// Version は、変更を通知したときのバージョン。変更が無く、通知しなかったときは 0。
	Version int64
}

// changed は、DB を書き換えたかどうかを返す。書き換えたときだけ、変更を通知する。
func (r *Result) changed() bool {
	return r.ServicesUpserted > 0 || r.ServicesPresenceChanged > 0 || r.ProgramsUpserted > 0 || r.ProgramsDeleted > 0 ||
		r.ProgramsEnded > 0
}

// Reconciler は、チューナーサーバーの EPG を取得し、DB と差分で照合して反映する (設計書 3.3)。
// 全件を削除して入れ直すことはせず、変わった行だけを書く。
type Reconciler struct {
	pool     *pgxpool.Pool
	upstream Upstream
	clock    clock.Clock
	guard    Guard
}

// NewReconciler は Reconciler を作る。
func NewReconciler(pool *pgxpool.Pool, upstream Upstream, clk clock.Clock, guard Guard) *Reconciler {
	return &Reconciler{pool: pool, upstream: upstream, clock: clk, guard: guard}
}

// SyncAll は、サービスと番組の全量を照合する。
// 上流から消えた未来の番組は削除する。上流から消えたサービスは、予約や録画から参照されうるので残す。
func (r *Reconciler) SyncAll(ctx context.Context) (*Result, error) {
	upstreamServices, err := r.upstream.Services(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch services: %w", err)
	}
	upstreamPrograms, err := r.upstream.Programs(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch programs: %w", err)
	}

	q := sqlc.New(r.pool)
	currentServices, err := q.ListServices(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list services: %w", err)
	}
	currentPrograms, err := q.ListPrograms(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list programs: %w", err)
	}

	services := diffServices(upstreamServices, currentServices)
	// 番組は、映像か音声を流すサービスのうち、DB にあるか、この同期で取り込むサービスの分だけ照合する。
	// それ以外のサービスの番組は、上流が返しても足さず、DB に残っているものも消さない。
	// 取り込まないサービスの番組を足すと、外部キーで挿入が失敗し、同期の全体が戻る (#2306)。
	known := map[int64]bool{}
	for _, service := range upstreamServices {
		if importable(service) {
			known[service.ID] = true
		}
	}
	for _, service := range currentServices {
		if domain.IsMediaService(service.ServiceType) {
			known[service.ID] = true
		}
	}
	currentPrograms = slices.DeleteFunc(currentPrograms, func(p sqlc.ListProgramsRow) bool { return !known[p.ServiceID] })
	scheduled := upstreamPrograms
	upstreamPrograms, err = r.withOnAir(ctx, upstreamPrograms, known)
	if err != nil {
		return nil, err
	}
	upstreamPrograms = filterPrograms(upstreamPrograms, known)
	byService := streams{}
	byService.addUpstream(upstreamServices)
	byService.addRows(currentServices)
	upstreamPrograms = inferSharedEvents(upstreamPrograms, byService)
	upstreamPrograms = completeSharedEvents(upstreamPrograms)
	programs, err := diffPrograms(upstreamPrograms, currentPrograms, r.archiveCutoff(), r.clock.Now())
	if err != nil {
		return nil, err
	}
	programs.deletes = keepSilentServices(programs.deletes, scheduled)
	// 全量の照合では、シリーズ名と話数のカラムを埋めていない番組も埋める (#1564)。
	programs.fillSeries = true

	return r.apply(ctx, services, programs)
}

// SyncServiceList は、サービスの一覧だけを照合する。番組は照合しない (#2035)。
// サービスのイベントで使う。Mirakurun 互換のチューナーサーバーは、EPG の取得が進むたびにも service の update を送るので、
// そのたびに全量を照合すると、全量の照合の間隔によらず、数十秒ごとに全量を読むことになる。
// 返す changed は、DB になかったか、DB の行と違っていたサービスの ID。呼ぶ側が、そのサービスの番組を照合する。
func (r *Reconciler) SyncServiceList(ctx context.Context) (*Result, []int64, error) {
	upstreamServices, err := r.upstream.Services(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to fetch services: %w", err)
	}
	currentServices, err := sqlc.New(r.pool).ListServices(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list services: %w", err)
	}
	services := diffServices(upstreamServices, currentServices)
	changed := make([]int64, 0, len(services.upserts))
	for _, service := range services.upserts {
		changed = append(changed, service.ID)
	}
	result, err := r.apply(ctx, services, &programDiff{
		upserts: []*program{}, deletes: []*program{}, previous: map[programKey]*program{}, upstream: map[int64][]slot{}, fillSeries: false,
	})
	if err != nil {
		return nil, nil, err
	}

	return result, changed, nil
}

// keepSilentServices は、上流が番組を 1 つも返さなかったサービスの番組を、消すものから除く (#518)。
// チューナーサーバーが一時的に空の一覧を返すと、未来の番組と、そこから作ったルール予約が全部消えてしまう。
// upstream には、放送中と次の番組 (withOnAir) を足す前の番組表を渡す。mirakc は番組表が空でも放送中と次の番組を返すので、
// 足した後の一覧で決めると、その後の番組が消えてしまう (#2305)。
func keepSilentServices(deletes []*program, upstream []*tunerserver.Program) []*program {
	returned := map[int64]bool{}
	for _, p := range upstream {
		returned[fromUpstream(p).key().serviceID] = true
	}

	return slices.DeleteFunc(deletes, func(p *program) bool { return !returned[p.key().serviceID] })
}

// SyncServices は、指定したサービスの番組だけを照合する。イベントで変化が分かったサービスに使う。
// DB に無いサービスは飛ばす。サービス自体は、全量の照合か、サービスの一覧の照合 (SyncServiceList) で足す。
func (r *Reconciler) SyncServices(ctx context.Context, serviceIDs []int64) (*Result, error) {
	q := sqlc.New(r.pool)
	upstreamPrograms := []*tunerserver.Program{}
	currentPrograms := []sqlc.ListProgramsRow{}
	synced := map[int64]bool{}
	// イベントをまとめると同じサービスが何度も出てくるので、1 回ずつにする。
	services, err := q.ListServices(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list services: %w", err)
	}
	// 映像か音声を流すサービスだけを照合する。
	media := map[int64]bool{}
	for _, service := range services {
		if domain.IsMediaService(service.ServiceType) {
			media[service.ID] = true
		}
	}
	// イベント共有を補うには同じ TS の番組を比較するので、同じ TS のサービスもまとめて照合する (#1024)。
	byService := streams{}
	byService.addRows(services)
	// 番組がイベント共有の相手に挙げるサービスも、まとめて照合する。片方だけを照合すると、共有の一覧を互いにそろえられない。
	queue := byService.siblings(serviceIDs)
	for len(queue) > 0 {
		serviceID := queue[0]
		queue = queue[1:]
		if !media[serviceID] || synced[serviceID] {
			continue
		}
		synced[serviceID] = true

		programs, err := r.upstream.Programs(ctx, &tunerserver.ProgramsQuery{
			NetworkID: int(serviceID / serviceIDBase),
			ServiceID: int(serviceID % serviceIDBase),
			EventID:   0,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to fetch programs of service %d: %w", serviceID, err)
		}
		upstreamPrograms = append(upstreamPrograms, programs...)
		for _, p := range programs {
			for _, key := range sharedKeys(int64(p.NetworkID), p.RelatedItems) {
				if !synced[key.serviceID] {
					queue = append(queue, key.serviceID)
				}
			}
		}

		rows, err := q.ListProgramsOfService(ctx, serviceID)
		if err != nil {
			return nil, fmt.Errorf("failed to list programs of service %d: %w", serviceID, err)
		}
		for _, row := range rows {
			currentPrograms = append(currentPrograms, sqlc.ListProgramsRow(row))
		}
	}

	scheduled := upstreamPrograms
	upstreamPrograms, err = r.withOnAir(ctx, upstreamPrograms, synced)
	if err != nil {
		return nil, err
	}
	upstreamPrograms = inferSharedEvents(upstreamPrograms, byService)
	upstreamPrograms = completeSharedEvents(upstreamPrograms)
	programs, err := diffPrograms(upstreamPrograms, currentPrograms, r.archiveCutoff(), r.clock.Now())
	if err != nil {
		return nil, err
	}
	programs.deletes = keepSilentServices(programs.deletes, scheduled)

	return r.apply(ctx, &serviceDiff{upserts: []*tunerserver.Service{}, present: nil}, programs)
}

// withOnAir は、上流の番組に、放送中と次の番組 (EIT[p/f]) の内容を重ねる (設計書 5.1)。
// mirakc の /api/programs は EIT[schedule] から作るので、延長や繰り上げは、番組表を再取得するまで反映されない。
// 重ねるのは、services に含まれるサービスの番組だけにする。番組表にない番組 (差し込まれた番組) は足す。
func (r *Reconciler) withOnAir(ctx context.Context, programs []*tunerserver.Program, services map[int64]bool) ([]*tunerserver.Program, error) {
	if len(services) == 0 {
		return programs, nil
	}
	onair, err := r.upstream.OnAirPrograms(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch on-air programs: %w", err)
	}
	if len(onair) == 0 {
		return programs, nil
	}

	key := func(p *tunerserver.Program) programKey {
		return programKey{serviceID: int64(p.NetworkID)*serviceIDBase + int64(p.ServiceID), eventID: int64(p.EventID)}
	}
	merged := slices.Clone(programs)
	index := map[programKey]int{}
	for i, p := range merged {
		index[key(p)] = i
	}
	for _, service := range onair {
		if !services[service.ServiceID] {
			continue
		}
		for _, p := range []*tunerserver.Program{service.Current, service.Next} {
			if p == nil {
				continue
			}
			if i, ok := index[key(p)]; ok {
				merged[i] = p
			} else {
				index[key(p)] = len(merged)
				merged = append(merged, p)
			}
		}
	}

	return merged, nil
}

// apply は差分を 1 つのトランザクションで書き、変わったものがあれば通知する。
func (r *Reconciler) apply(ctx context.Context, services *serviceDiff, programs *programDiff) (*Result, error) {
	result := &Result{
		ServicesUpserted: len(services.upserts),
		// マークを書き換えた数は、書いてから数える。
		ServicesPresenceChanged: 0,
		ProgramsUpserted:        len(programs.upserts),
		ProgramsDeleted:         0,
		ProgramsEnded:           0,
		Version:                 0,
	}
	now := r.clock.Now()

	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if err := r.guard(ctx, tx); err != nil {
			return err
		}
		q := sqlc.New(tx)
		changed, err := writeServiceDiff(ctx, q, services, now)
		if err != nil {
			return err
		}
		result.ServicesPresenceChanged = changed
		if err := writePrograms(ctx, q, programs.upserts, programs.previous, now); err != nil {
			return err
		}
		if programs.fillSeries {
			if err := fillDerivedColumns(ctx, q); err != nil {
				return err
			}
		}
		deleted, ended, err := writeVanished(ctx, q, programs, now)
		if err != nil {
			return err
		}
		// バックアップから戻した後に待っていた番組 (設計書 11.4) が、番組表に戻ったか、差し替えられていれば、待つのをやめる。
		if _, err := q.ResolveAwaitedPrograms(ctx); err != nil {
			return fmt.Errorf("failed to resolve awaited programs: %w", err)
		}
		result.ProgramsDeleted = len(deleted)
		result.ProgramsEnded = len(ended)

		ranges := changedRanges(programs, append(deleted, ended...))
		if !result.changed() {
			return nil
		}

		result.Version, err = notify.Publish(ctx, tx, r.clock, NotifyChannel)
		if err != nil {
			return err
		}
		for _, serviceID := range slices.Sorted(maps.Keys(ranges)) {
			span := ranges[serviceID]
			err := q.InsertEPGChange(ctx, sqlc.InsertEPGChangeParams{
				Version:   result.Version,
				ServiceID: serviceID,
				StartAt:   span.start,
				EndAt:     span.end,
				CreatedAt: now,
			})
			if err != nil {
				return fmt.Errorf("failed to record an EPG change: %w", err)
			}
		}
		if _, err := q.PruneEPGChanges(ctx, now.Add(-changeRetention)); err != nil {
			return fmt.Errorf("failed to prune EPG changes: %w", err)
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to apply EPG changes: %w", err)
	}

	return result, nil
}

// serviceDiff は、書き込むサービス。
// writeServiceDiff は、サービスを書き足すか書き換え、上流から消えたかどうかのマークを書く。マークを書き換えた行の数を返す。
func writeServiceDiff(ctx context.Context, q *sqlc.Queries, services *serviceDiff, now time.Time) (int, error) {
	if err := writeServices(ctx, q, services.upserts, now); err != nil {
		return 0, err
	}

	return writePresence(ctx, q, services.present, now)
}

// writePresence は、上流にあるサービスの ID (present) と照合し、上流から消えたサービスに気づいた時刻を書き、
// 戻ってきたサービスの時刻を消す (#1973)。present が nil なら何もしない。書き換えた行の数を返す。
func writePresence(ctx context.Context, q *sqlc.Queries, present []int64, now time.Time) (int, error) {
	if present == nil {
		return 0, nil
	}
	changed, err := q.UpdateServicesPresence(ctx, sqlc.UpdateServicesPresenceParams{Present: present, Now: now})
	if err != nil {
		return 0, fmt.Errorf("failed to update the presence of services: %w", err)
	}

	return int(changed), nil
}

type serviceDiff struct {
	upserts []*tunerserver.Service
	// present は、上流にあるサービスの ID。nil なら、上流から消えたかどうかを決めない (#1973)。
	present []int64
}

func diffServices(upstream []*tunerserver.Service, current []sqlc.ListServicesRow) *serviceDiff {
	byID := map[int64]sqlc.ListServicesRow{}
	for _, row := range current {
		byID[row.ID] = row
	}

	diff := &serviceDiff{upserts: []*tunerserver.Service{}, present: nil}
	present := []int64{}
	for _, service := range upstream {
		if !importable(service) {
			continue
		}
		present = append(present, service.ID)
		row, ok := byID[service.ID]
		// 行はポインタのカラムを持つので、== ではなく値で比較する。
		if ok && reflect.DeepEqual(row, serviceRow(service)) {
			continue
		}
		diff.upserts = append(diff.upserts, service)
	}
	// 上流がサービスを 1 つも返さなかったときは、一時的に空の一覧を返したとみなし、全部を消えた扱いにしない (#518 と同じ)。
	if len(present) > 0 {
		diff.present = present
	}

	return diff
}

// importable は、上流のサービスを取り込むかどうかを返す。
// 映像も音声も流さないサービスと、行のチャンネルを埋められない、チャンネルのないサービスは取り込まない。
func importable(service *tunerserver.Service) bool {
	return service.Channel != nil && domain.IsMediaService(int64(service.Type))
}

// serviceRow は、上流のサービスを DB の行と比較できる形にする。
func serviceRow(service *tunerserver.Service) sqlc.ListServicesRow {
	return sqlc.ListServicesRow{
		ID:                 service.ID,
		NetworkID:          int64(service.NetworkID),
		Sid:                int64(service.ServiceID),
		Name:               service.Name,
		ServiceType:        int64(service.Type),
		ChannelType:        service.Channel.Type,
		Channel:            service.Channel.Channel,
		RemoteControlKeyID: int64Ptr(service.RemoteControlKeyID),
		LogoID:             int64Ptr(service.LogoID),
	}
}

func writeServices(ctx context.Context, q *sqlc.Queries, services []*tunerserver.Service, now time.Time) error {
	for _, service := range services {
		channelType := service.Channel.Type
		defaults := defaultChannelType(channelType)
		err := q.EnsureChannelType(ctx, sqlc.EnsureChannelTypeParams{
			Type:        channelType,
			DisplayName: defaults.displayName,
			SortOrder:   defaults.sortOrder,
		})
		if err != nil {
			return fmt.Errorf("failed to add channel type %s: %w", channelType, err)
		}

		row := serviceRow(service)
		err = q.UpsertService(ctx, sqlc.UpsertServiceParams{
			ID:                 row.ID,
			NetworkID:          row.NetworkID,
			Sid:                row.Sid,
			Name:               row.Name,
			NameNormalized:     domain.Normalize(row.Name),
			ServiceType:        row.ServiceType,
			ChannelType:        row.ChannelType,
			Channel:            row.Channel,
			RemoteControlKeyID: row.RemoteControlKeyID,
			LogoID:             row.LogoID,
			Now:                now,
		})
		if err != nil {
			return fmt.Errorf("failed to upsert service %d: %w", service.ID, err)
		}
	}

	return nil
}

// program は、番組を DB の行と比較できる形にしたもの。JSON のカラムは、読み解いた値で比較する。
type program struct {
	ServiceID    int64
	EventID      int64
	MirakurunID  int64
	StartAt      time.Time
	EndAt        time.Time
	EndUndecided bool
	IsFree       bool
	Name         string
	Description  string
	Extended     map[string]string
	Genres       []*domain.Genre
	RelatedItems []*domain.RelatedItem
	Audios       []*domain.Audio
	// VideoResolution は、映像の解像度 (2160p など)。上流が返さなければ空 (#806)。
	VideoResolution string
	// SeriesEpisode と SeriesRepeat は、シリーズの記述子の話数と、再放送かどうか (#1311)。記述子がないか、話数が 0 なら nil。
	SeriesEpisode *int32
	SeriesRepeat  *bool
	// Vanished は、放送中に上流から消え、消えた時刻 (vanished_at) を残した番組かどうか (設計書 3.3)。上流の番組は false。
	// 上流との比較では、ほかが同じでも違う番組とみなし、上流が戻した番組を書き直して、消えた時刻を消す。
	Vanished bool
}

// programKey は番組の主キー (サービスと eventId の組)。
type programKey struct {
	serviceID int64
	eventID   int64
}

func (p *program) key() programKey {
	return programKey{serviceID: p.ServiceID, eventID: p.EventID}
}

// fromUpstream は、上流の番組を program にする。
// 終了時刻が未定のとき、Mirakurun は長さを 1 ミリ秒に、Mahiron は 0 にして返す (#23 の実測)。
func fromUpstream(p *tunerserver.Program) *program {
	start := p.Start()
	extended := p.Extended
	if extended == nil {
		extended = map[string]string{}
	}
	genres := p.Genres
	if genres == nil {
		genres = []*domain.Genre{}
	}
	related := p.RelatedItems
	if related == nil {
		related = []*domain.RelatedItem{}
	}
	audios := p.Audios
	if audios == nil {
		audios = []*domain.Audio{}
	}
	resolution := ""
	if p.Video != nil {
		resolution = p.Video.Resolution
	}
	episode, repeat := seriesOf(p.Series)

	return &program{
		ServiceID:       int64(p.NetworkID)*serviceIDBase + int64(p.ServiceID),
		EventID:         int64(p.EventID),
		MirakurunID:     p.ID,
		StartAt:         start,
		EndAt:           start.Add(time.Duration(p.Duration) * time.Millisecond),
		EndUndecided:    p.Duration <= 1,
		IsFree:          p.IsFree,
		Name:            p.Name,
		Description:     p.Description,
		Extended:        extended,
		Genres:          genres,
		RelatedItems:    related,
		Audios:          audios,
		VideoResolution: resolution,
		SeriesEpisode:   episode,
		SeriesRepeat:    repeat,
		Vanished:        false,
	}
}

// nullBool は、nil を NULL にする。
func nullBool(value *bool) pgtype.Bool {
	if value == nil {
		return pgtype.Bool{Bool: false, Valid: false}
	}

	return pgtype.Bool{Bool: *value, Valid: true}
}

// seriesOf は、シリーズの記述子から、話数と再放送かどうかを返す (#1311)。
// 局によっては、記述子を送っても、どの値も 0 にしている (2026 年 11 月に確認した地上波の 1 局)。話数が 0 なら、どちらも nil にする。
func seriesOf(series *tunerserver.Series) (*int32, *bool) {
	if series == nil || series.Episode <= 0 || series.Episode > math.MaxInt32 {
		return nil, nil
	}

	return new(int32(series.Episode)), new(series.Repeat != 0)
}

// fromRow は、DB の行を program にする。
func fromRow(row sqlc.ListProgramsRow) (*program, error) {
	p := &program{
		ServiceID:       row.ServiceID,
		EventID:         row.EventID,
		MirakurunID:     row.MirakurunID,
		StartAt:         row.StartAt.UTC(),
		EndAt:           row.EndAt.UTC(),
		EndUndecided:    row.EndUndecided,
		IsFree:          row.IsFree,
		Name:            row.Name,
		Description:     row.Description,
		Extended:        map[string]string{},
		Genres:          []*domain.Genre{},
		RelatedItems:    []*domain.RelatedItem{},
		Audios:          []*domain.Audio{},
		VideoResolution: "",
		SeriesEpisode:   row.SeriesEpisode,
		SeriesRepeat:    nil,
		Vanished:        row.Vanished,
	}
	if row.SeriesRepeat.Valid {
		p.SeriesRepeat = new(row.SeriesRepeat.Bool)
	}
	if row.VideoResolution != nil {
		p.VideoResolution = *row.VideoResolution
	}
	for _, column := range []struct {
		raw []byte
		v   any
	}{{row.Extended, &p.Extended}, {row.Genres, &p.Genres}, {row.RelatedItems, &p.RelatedItems}, {row.Audios, &p.Audios}} {
		if err := json.Unmarshal(column.raw, column.v); err != nil {
			return nil, fmt.Errorf("failed to decode program %d/%d: %w", row.ServiceID, row.EventID, err)
		}
	}

	return p, nil
}

// programDiff は、書き込む番組と消す番組。
type programDiff struct {
	upserts []*program
	deletes []*program
	// previous は、upserts の番組の更新前の内容。追加した番組は含まない。変わった時間帯を求めるのに使う。
	previous map[programKey]*program
	// upstream は、サービスごとの上流の番組の放送時間。上流から消えた番組が放送されたかを判断するのに使う (設計書 3.3、#2910)。
	upstream map[int64][]slot
	// fillSeries は、シリーズ名と話数のカラムを埋めていない番組を埋めるかどうか (#1564)。全量の照合のときだけ埋める。
	fillSeries bool
}

// archiveCutoff は、アーカイブへ移す番組の境の時刻。これより前に終わった番組は、照合しない。
func (r *Reconciler) archiveCutoff() time.Time {
	return r.clock.Now().Add(-DefaultArchiveGrace)
}

// archivable は、番組がアーカイブへ移す時期を過ぎているかどうかを返す。ArchivePrograms の条件と揃える。
func (p *program) archivable(cutoff time.Time) bool {
	if p.EndUndecided {
		return !p.StartAt.After(cutoff)
	}

	return !p.EndAt.After(cutoff)
}

// diffPrograms は、上流の番組と DB の番組を照合する。current の範囲に無い番組は消さない。
// アーカイブへ移す時期を過ぎた番組 (cutoff より前に終わった番組) は、照合しない。
// 上流 (Mahiron など) は終わった番組をしばらく返し続けるので、足すと、移したそばから programs に戻ってしまう。
// DB に残っている番組も、消さずに Archiver に移させる。
// 放送の終わった番組は、上流が後から返す予定の情報 (EIT[schedule]) で書き戻さない (設計書 3.3、#2909)。
func diffPrograms(upstream []*tunerserver.Program, current []sqlc.ListProgramsRow, cutoff, now time.Time) (*programDiff, error) {
	byKey := map[programKey]*program{}
	for _, row := range current {
		p, err := fromRow(row)
		if err != nil {
			return nil, err
		}
		if p.archivable(cutoff) {
			continue
		}
		byKey[p.key()] = p
	}

	diff := &programDiff{upserts: []*program{}, deletes: []*program{}, previous: map[programKey]*program{}, upstream: map[int64][]slot{}, fillSeries: false}
	seen := map[programKey]bool{}
	for _, up := range upstream {
		p := fromUpstream(up)
		seen[p.key()] = true
		old, ok := byKey[p.key()]
		switch {
		case !ok || !ended(old, now) || !ended(p, now):
			diff.upstream[p.ServiceID] = append(diff.upstream[p.ServiceID], p.slot())
		case !old.Vanished:
			// 放送の後に届いた時刻は書かないので、放送されたかの判断にも DB の時刻を使う (#2909)。
			diff.upstream[p.ServiceID] = append(diff.upstream[p.ServiceID], old.slot())
		default:
			// 消えた時刻で終わらせた番組の終わりは、放送の終わりとは限らないので、判断に使わない。
		}
		if p.archivable(cutoff) {
			continue
		}
		if ok && (reflect.DeepEqual(old, p) || ended(old, now) && ended(p, now)) {
			continue
		}
		diff.upserts = append(diff.upserts, p)
		if ok {
			diff.previous[p.key()] = old
		}
	}
	for _, key := range slices.SortedFunc(maps.Keys(byKey), compareKeys) {
		if !seen[key] {
			diff.deletes = append(diff.deletes, byKey[key])
		}
	}

	return diff, nil
}

// ended は、番組の終わりが決まっていて、now より前かどうかを返す。
// DB の番組と上流の番組のどちらも終わっていれば、照合で書き換えない。放送中の更新 (番組名の変更、短くなる、延長) は、
// 書き換える前の終わりがまだ来ていないか、新しい終わりが未来か未定なので、今までどおり書き換える。
// 放送の後に届く訂正は受けない。局が差し替えた番組を、予定の番組名と時刻に戻してしまうためである。
func ended(p *program, now time.Time) bool {
	return !p.EndUndecided && p.EndAt.Before(now)
}

func compareKeys(a, b programKey) int {
	return cmp.Or(cmp.Compare(a.serviceID, b.serviceID), cmp.Compare(a.eventID, b.eventID))
}

// filterPrograms は、DB にも上流にも無いサービスの番組を除く。Mirakurun は、サービスの一覧に無いサービスの番組も返すことがある。
func filterPrograms(programs []*tunerserver.Program, known map[int64]bool) []*tunerserver.Program {
	return slices.DeleteFunc(slices.Clone(programs), func(p *tunerserver.Program) bool {
		return !known[int64(p.NetworkID)*serviceIDBase+int64(p.ServiceID)]
	})
}

// writePrograms は、番組 programs を書く。previous は、書く前の DB の番組 (diffPrograms の previous)。
// 正規化した番組名、概要、詳細が前と同じ番組は、番組の検索の gram (#966) を送らず、DB の gram を残す。
// 全角と半角のような、正規化すると同じになる書き換えでは、gram も変わらないからである。
func writePrograms(ctx context.Context, q *sqlc.Queries, programs []*program, previous map[programKey]*program, now time.Time) error {
	if len(programs) == 0 {
		return nil
	}

	params := make([]sqlc.UpsertProgramsParams, 0, len(programs))
	for _, p := range programs {
		columns, err := encodeJSONColumns(p)
		if err != nil {
			return err
		}
		extendedNormalized := domain.NormalizeExtended(p.Extended)
		series, number := episodeSeriesOf(p.Name, p.Description, extendedNormalized, p.SeriesEpisode)
		nameNormalized, descriptionNormalized := domain.Normalize(p.Name), domain.Normalize(p.Description)
		var grams []string
		if old, ok := previous[p.key()]; !ok || !sameSearchText(old, nameNormalized, descriptionNormalized, extendedNormalized) {
			grams = match.SearchGrams(nameNormalized, descriptionNormalized, extendedNormalized)
		}
		params = append(params, sqlc.UpsertProgramsParams{
			ServiceID:             p.ServiceID,
			EventID:               p.EventID,
			MirakurunID:           p.MirakurunID,
			StartAt:               p.StartAt,
			EndAt:                 p.EndAt,
			EndUndecided:          p.EndUndecided,
			IsFree:                p.IsFree,
			Name:                  p.Name,
			Description:           p.Description,
			NameNormalized:        nameNormalized,
			DescriptionNormalized: descriptionNormalized,
			ExtendedNormalized:    &extendedNormalized,
			Extended:              columns.extended,
			Genres:                columns.genres,
			RelatedItems:          columns.related,
			Audios:                columns.audios,
			VideoResolution:       videoResolution(p.VideoResolution),
			SeriesEpisode:         p.SeriesEpisode,
			SeriesRepeat:          nullBool(p.SeriesRepeat),
			Series:                series,
			EpisodeNumber:         number,
			SearchGrams:           grams,
			Now:                   now,
		})
	}

	errs := []error{}
	q.UpsertPrograms(ctx, params).Exec(func(i int, err error) {
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to upsert program %d/%d: %w", params[i].ServiceID, params[i].EventID, err))
		}
	})

	return errors.Join(errs...)
}

// deletePrograms は、放送が始まっていない番組を消し、消した番組を返す。
func deletePrograms(ctx context.Context, q *sqlc.Queries, programs []*program, now time.Time) ([]*program, error) {
	deleted := []*program{}
	if len(programs) == 0 {
		return deleted, nil
	}

	params := make([]sqlc.DeleteProgramsParams, 0, len(programs))
	for _, p := range programs {
		params = append(params, sqlc.DeleteProgramsParams{ServiceID: p.ServiceID, EventID: p.EventID, Now: now})
	}
	errs := []error{}
	q.DeletePrograms(ctx, params).Exec(func(i int, err error) {
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to delete program %d/%d: %w", params[i].ServiceID, params[i].EventID, err))
		}
	})
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	for _, p := range programs {
		if p.StartAt.After(now) {
			deleted = append(deleted, p)
		}
	}

	return deleted, nil
}

// writeVanished は、上流から消えた番組を書く (設計書 3.3)。放送の始まっていない番組と、放送されなかったとみなした番組を消し (#2910)、
// 残る放送中の番組を終わらせる。消した番組と、終わらせた番組を返す。
func writeVanished(ctx context.Context, q *sqlc.Queries, programs *programDiff, now time.Time) ([]*program, []*program, error) {
	deleted, err := deletePrograms(ctx, q, programs.deletes, now)
	if err != nil {
		return nil, nil, err
	}
	plan := planVanished(programs.deletes, programs.upstream, now)
	notBroadcast, err := deleteNotBroadcastPrograms(ctx, q, plan.notBroadcast, now)
	if err != nil {
		return nil, nil, err
	}
	gone := map[programKey]bool{}
	for _, p := range notBroadcast {
		gone[p.key()] = true
	}
	if err := markVanishedPrograms(ctx, q, plan.notBroadcast, gone, now); err != nil {
		return nil, nil, err
	}
	remaining := slices.DeleteFunc(slices.Clone(programs.deletes), func(p *program) bool { return gone[p.key()] })
	ended, err := endVanishedPrograms(ctx, q, remaining, plan.ends, now)
	if err != nil {
		return nil, nil, err
	}

	return append(deleted, notBroadcast...), ended, nil
}

// deleteNotBroadcastPrograms は、放送が始まった後に上流から消え、放送されなかったとみなした番組を消し、消した番組を返す (設計書 3.3、#2910)。
// 予約か録画のある番組は消さない。
func deleteNotBroadcastPrograms(ctx context.Context, q *sqlc.Queries, programs []*program, now time.Time) ([]*program, error) {
	deleted := []*program{}
	if len(programs) == 0 {
		return deleted, nil
	}

	params := sqlc.DeleteNotBroadcastProgramsParams{
		ServiceIds: make([]int64, 0, len(programs)),
		EventIds:   make([]int64, 0, len(programs)),
		Now:        now,
	}
	byKey := make(map[programKey]*program, len(programs))
	for _, p := range programs {
		params.ServiceIds = append(params.ServiceIds, p.ServiceID)
		params.EventIds = append(params.EventIds, p.EventID)
		byKey[p.key()] = p
	}
	rows, err := q.DeleteNotBroadcastPrograms(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to delete programs not broadcast: %w", err)
	}
	for _, row := range rows {
		if p, ok := byKey[programKey{serviceID: row.ServiceID, eventID: row.EventID}]; ok {
			deleted = append(deleted, p)
		}
	}

	return deleted, nil
}

// markVanishedPrograms は、放送されなかったとみなした番組 programs のうち、予約か録画があって消さなかった (deleted にない)、
// 放送の終わった番組に、消えた時刻を残す (設計書 3.3、#2910)。後に始まる番組が放送されたかの判断に使わないためである。
func markVanishedPrograms(ctx context.Context, q *sqlc.Queries, programs []*program, deleted map[programKey]bool, now time.Time) error {
	params := []sqlc.MarkVanishedProgramsParams{}
	for _, p := range programs {
		if deleted[p.key()] || p.Vanished || p.EndUndecided || p.EndAt.After(now) {
			continue
		}
		params = append(params, sqlc.MarkVanishedProgramsParams{Now: now, ServiceID: p.ServiceID, EventID: p.EventID})
	}
	if len(params) == 0 {
		return nil
	}
	errs := []error{}
	q.MarkVanishedPrograms(ctx, params).Exec(func(i int, err error) {
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to mark program %d/%d vanished: %w", params[i].ServiceID, params[i].EventID, err))
		}
	})

	return errors.Join(errs...)
}

// endVanishedPrograms は、上流が消した番組のうち、放送中の番組を終わったものとし、その番組を返す (設計書 3.3)。
// 終了時刻の決まった番組は now に終わらせる。終了時刻が未定の番組は、ends にある推し量った終わりに終わらせる (#2910)。
// 上流は、終了時刻が未定の番組 (緊急のニュースなど) が終わったことを、終了時刻を決めずに番組表から消して表すことがある (ARIB TR-B14、#2607)。
// 終了時刻の決まった番組は、局が番組表を組み直したとき (ニュースの延長などで別の番組に差し替えたときや、別の時刻に移したとき) に消す。
// 消えた時刻は照合で消えたと分かった時刻で、放送の終わりとは限らない。放送されなかったとみなした番組は、writeVanished が先に消す (#2910)。
// 終わったものとしないと、アーカイブへ移すまで放送中として残り、組み直した後の番組と重なる。番組表と視聴予約と録画が放送中とみなし続け、
// ライブ視聴は先に始まった古い番組の説明を出す。行は消さずに残す。予約の追従と、イベントリレーに追従してリレー予約を作る処理は、番組の行を読んで動くからである。
// 終了時刻の決まった番組には消えた時刻 (vanished_at) を残す。予約の追従はその番組の予約の終わりを縮めず、録画は番組を見失ったものとして
// 予定の終わりまで録る (設計書 5.1)。同じ番組をイベント ID だけ替えて出し直したときに、録画を途中で止めないためである。
// 返す番組の時間帯は変わった時間帯の記録に使うので、始まりから、元の終わりと now の遅いほうまでにする。
func endVanishedPrograms(ctx context.Context, q *sqlc.Queries, programs []*program, ends map[programKey]time.Time, now time.Time) ([]*program, error) {
	ended := []*program{}
	params := []sqlc.EndVanishedProgramsParams{}
	for _, p := range programs {
		if p.StartAt.After(now) || (!p.EndUndecided && !p.EndAt.After(now)) {
			continue
		}
		end := now
		if inferred, ok := ends[p.key()]; ok && p.EndUndecided {
			end = inferred
		}
		params = append(params, sqlc.EndVanishedProgramsParams{EndAt: end, Now: now, ServiceID: p.ServiceID, EventID: p.EventID})
		e := *p
		e.EndAt, e.EndUndecided = latest(p.EndAt, now), false
		ended = append(ended, &e)
	}
	if len(params) == 0 {
		return ended, nil
	}
	errs := []error{}
	q.EndVanishedPrograms(ctx, params).Exec(func(i int, err error) {
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to end program %d/%d: %w", params[i].ServiceID, params[i].EventID, err))
		}
	})
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	return ended, nil
}

// latest は、a と b の遅いほうを返す。
func latest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}

	return b
}

// videoResolution は、映像の解像度をカラムの値にする。分からなければ NULL にする。
func videoResolution(resolution string) *string {
	if resolution == "" {
		return nil
	}

	return &resolution
}

// jsonColumns は、番組の JSON のカラム。
type jsonColumns struct {
	extended, genres, related, audios []byte
}

func encodeJSONColumns(p *program) (*jsonColumns, error) {
	c := new(jsonColumns)
	for _, column := range []struct {
		name string
		v    any
		dst  *[]byte
	}{
		{"extended", p.Extended, &c.extended},
		{"genres", p.Genres, &c.genres},
		{"related items", p.RelatedItems, &c.related},
		{"audios", p.Audios, &c.audios},
	} {
		b, err := json.Marshal(column.v)
		if err != nil {
			return nil, fmt.Errorf("failed to encode %s: %w", column.name, err)
		}
		*column.dst = b
	}

	return c, nil
}

// span は時間帯。
type span struct {
	start time.Time
	end   time.Time
}

func (s *span) include(start, end time.Time) {
	if start.Before(s.start) {
		s.start = start
	}
	if end.After(s.end) {
		s.end = end
	}
}

// changedRanges は、サービスごとに、変更のあった時間帯をまとめる。更新では、更新の前と後の両方の時間帯を含める。
func changedRanges(diff *programDiff, deleted []*program) map[int64]*span {
	ranges := map[int64]*span{}
	add := func(serviceID int64, start, end time.Time) {
		if s, ok := ranges[serviceID]; ok {
			s.include(start, end)

			return
		}
		ranges[serviceID] = &span{start: start, end: end}
	}
	for _, p := range diff.upserts {
		add(p.ServiceID, p.StartAt, p.EndAt)
		if old, ok := diff.previous[p.key()]; ok {
			add(old.ServiceID, old.StartAt, old.EndAt)
		}
	}
	for _, p := range deleted {
		add(p.ServiceID, p.StartAt, p.EndAt)
	}

	return ranges
}

func int64Ptr(v *int) *int64 {
	if v == nil {
		return nil
	}

	return new(int64(*v))
}

// sameSearchText は、前の番組 old の正規化した番組名、概要、詳細が、新しいものと同じかどうかを返す (#966)。
func sameSearchText(old *program, nameNormalized, descriptionNormalized, extendedNormalized string) bool {
	return domain.Normalize(old.Name) == nameNormalized && domain.Normalize(old.Description) == descriptionNormalized &&
		domain.NormalizeExtended(old.Extended) == extendedNormalized
}
