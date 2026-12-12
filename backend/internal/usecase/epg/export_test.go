package epg

import (
	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// ServiceIDBase は serviceIDBase をテストから使う。
const ServiceIDBase = serviceIDBase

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
