package epg

import (
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// ServiceIDBase は serviceIDBase をテストから使う。
const ServiceIDBase = serviceIDBase

// Slot は slot をテストから使う。
type Slot = slot

// InferEnd は inferEnd をテストから使う。
func InferEnd(start time.Time, upstream []Slot, now time.Time) time.Time {
	return inferEnd(start, upstream, now)
}

// NotBroadcast は notBroadcast をテストから使う。
func NotBroadcast(start time.Time, upstream, stored []Slot) bool {
	return notBroadcast(start, upstream, stored)
}

// BatchEvents は、events をまとめたときに、番組を照合するサービスと、サービスの一覧を照合するかどうかと、
// 全量を照合するかどうかを返す。
func BatchEvents(events []*tunerserver.Event) (map[int64]struct{}, bool, bool) {
	batch := newEventBatch()
	for _, event := range events {
		batch.add(event)
	}

	return batch.serviceIDs, batch.services, batch.all
}

// ChannelTypeParams は、種別 channelType を既定値で足すときの EnsureChannelType の引数を返す。
func ChannelTypeParams(channelType string) sqlc.EnsureChannelTypeParams {
	defaults := defaultChannelType(channelType)

	return sqlc.EnsureChannelTypeParams{Type: channelType, DisplayName: defaults.displayName, SortOrder: defaults.sortOrder}
}

// InferSharedEvents は、上流のサービスが upstream、DB のサービスが stored のときに、inferSharedEvents が返す番組を返す。
func InferSharedEvents(programs []*tunerserver.Program, upstream []*tunerserver.Service, stored []sqlc.ListServicesRow) []*tunerserver.Program {
	byService := streams{}
	byService.addUpstream(upstream)
	byService.addRows(stored)

	return inferSharedEvents(programs, byService)
}

// ServiceRow は、serviceRow をテストから使う。
func ServiceRow(service *tunerserver.Service) sqlc.ListServicesRow {
	return serviceRow(service)
}

// DiffServices は、diffServices が決めた、書くサービスと、上流にあるサービスの ID (消えたかどうかを決めないなら nil) を返す。
func DiffServices(upstream []*tunerserver.Service, current []sqlc.ListServicesRow) ([]*tunerserver.Service, []int64) {
	diff := diffServices(upstream, current)

	return diff.upserts, diff.present
}

// VanishedProgram は、上流から消えた番組の放送時間と、消えた時刻 (vanished_at) を残しているかどうか。
type VanishedProgram struct {
	Slot

	Vanished bool
}

// PlanVanished は、同じサービスの番組 vanished が上流から消えたときに、planVanished が放送されなかったとみなす番組の添字を返す。
func PlanVanished(vanished []VanishedProgram, upstream []Slot, now time.Time) []int {
	programs := make([]*program, 0, len(vanished))
	for i, v := range vanished {
		programs = append(programs, &program{
			ServiceID: 1, EventID: int64(i), StartAt: v.Start, EndAt: v.End, EndUndecided: v.Undecided, Vanished: v.Vanished,
		})
	}
	plan := planVanished(programs, map[int64][]slot{1: upstream}, now)
	indices := make([]int, 0, len(plan.notBroadcast))
	for _, p := range plan.notBroadcast {
		indices = append(indices, int(p.EventID))
	}

	return indices
}
