package epg

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// relatedShared は、同じイベントを複数のサービスで放送する関係 (イベント共有)。
const relatedShared = "shared"

// stream は、同じ TS で同じ種別の番組を流すサービスのまとまり。イベント共有を補うときに、番組を比較する範囲にする。
type stream struct {
	networkID   int64
	channelType string
	channel     string
	serviceType int64
}

// streams は、サービスの Mirakurun のサービス ID から、そのサービスの stream を検索するマップ。
type streams map[int64]stream

// addUpstream は、上流のサービスをマップに足す。チャンネルを持たないサービスは足さない。
func (s streams) addUpstream(services []*tunerserver.Service) {
	for _, service := range services {
		if service.Channel == nil {
			continue
		}
		s[service.ID] = stream{
			networkID:   int64(service.NetworkID),
			channelType: service.Channel.Type,
			channel:     service.Channel.Channel,
			serviceType: int64(service.Type),
		}
	}
}

// addRows は、DB のサービスをマップに足す。上流に同じサービスがあれば、上流を優先する。
func (s streams) addRows(rows []sqlc.ListServicesRow) {
	for _, row := range rows {
		if _, ok := s[row.ID]; ok {
			continue
		}
		s[row.ID] = stream{networkID: row.NetworkID, channelType: row.ChannelType, channel: row.Channel, serviceType: row.ServiceType}
	}
}

// siblings は、serviceIDs のサービスと同じ stream のサービスを、serviceIDs に足して返す。
// イベント共有を補うのは地上波だけなので、BS と CS のサービスには足さない。1 つの TS に多くのサービスが入り、照合が増えるだけになる。
func (s streams) siblings(serviceIDs []int64) []int64 {
	wanted := map[stream]bool{}
	for _, id := range serviceIDs {
		if st, ok := s[id]; ok && domain.IsTerrestrialNetwork(st.networkID) {
			wanted[st] = true
		}
	}
	result := slices.Clone(serviceIDs)
	for id, st := range s {
		if wanted[st] {
			result = append(result, id)
		}
	}

	return slices.Compact(slices.Sorted(slices.Values(result)))
}

// sameEvent は、イベント共有の記述子がない番組を、同じ番組とみなすときに比較する値。
type sameEvent struct {
	stream   stream
	startAt  int64
	duration int64
	name     string
}

// inferSharedEvents は、地上波の同じ TS のサブチャンネルで、イベント共有の記述子がない同じ番組に、互いを指す shared の関連を足す (設計書 3.3、#1024)。
// 放送の EIT には、event_id が違い、event_group_descriptor もない同じ番組がある (2026 年 10 月に NHK 総合 1 と 2 で確認した)。
// 同じ stream で、開始、長さ、番組名が同じで、どちらも shared の関連を持たない番組を、同じ番組とみなす。
// BS と CS は、1 つの TS に別の放送局のサービスが入り、「インフォメーション」のような番組名が重なるので、対象にしない。
// 関連を足す番組は複製して返し、programs の要素は書き換えない。
// 放送中と次の番組 (EIT[p/f]) の延長が片方のサービスにだけ先に届くと、その間は同じ番組とみなさず、届いたら戻る。
func inferSharedEvents(programs []*tunerserver.Program, streams streams) []*tunerserver.Program {
	groups := map[sameEvent][]int{}
	for i, p := range programs {
		st, ok := streams[serviceKey(p)]
		if !ok || !domain.IsTerrestrialNetwork(st.networkID) || p.Name == "" || hasShared(p) {
			continue
		}
		key := sameEvent{stream: st, startAt: p.StartAt, duration: p.Duration, name: p.Name}
		groups[key] = append(groups[key], i)
	}

	result := slices.Clone(programs)
	for _, indexes := range groups {
		if len(indexes) < 2 || hasDuplicateService(programs, indexes) {
			continue
		}
		for _, i := range indexes {
			p := *programs[i]
			others := []*domain.RelatedItem{}
			for _, j := range indexes {
				if j == i {
					continue
				}
				// 上流の shared の関連と同じく、同じネットワークなのでネットワーク ID は書かない。
				others = append(others, &domain.RelatedItem{Type: relatedShared, NetworkID: 0, ServiceID: programs[j].ServiceID, EventID: programs[j].EventID})
			}
			slices.SortFunc(others, func(a, b *domain.RelatedItem) int {
				return cmp.Or(cmp.Compare(a.ServiceID, b.ServiceID), cmp.Compare(a.EventID, b.EventID))
			})
			p.RelatedItems = slices.Concat(p.RelatedItems, others)
			result[i] = &p
		}
	}

	return result
}

// completeSharedEvents は、番組が shared に挙げる番組が、さらに shared に挙げる番組も、その番組の shared に足す (設計書 3.3)。
// 放送の EIT では、メインチャンネルの番組はサブチャンネルの番組をすべて挙げるが、サブチャンネルの番組はメインチャンネルの番組しか挙げない。
// 上流のままにすると、サブチャンネルどうしが同じイベントを流していると分からず、サブチャンネルだけに一致するルールが、同じ放送を両方で録る。
//
// 挙げている番組が programs になければ、stored (DB の番組の shared) を見る。サブチャンネルだけを照合するときのためである。
// 関連を足す番組は複製して返し、programs の要素は書き換えない。
func completeSharedEvents(programs []*tunerserver.Program, stored map[programKey][]*domain.RelatedItem) []*tunerserver.Program {
	related := maps.Clone(stored)
	if related == nil {
		related = map[programKey][]*domain.RelatedItem{}
	}
	for _, p := range programs {
		related[upstreamKey(p)] = p.RelatedItems
	}

	result := slices.Clone(programs)
	for i, p := range programs {
		networkID := int64(p.NetworkID)
		seen := map[programKey]bool{upstreamKey(p): true}
		mentioned := sharedKeys(networkID, p.RelatedItems)
		for _, key := range mentioned {
			seen[key] = true
		}
		added := []*domain.RelatedItem{}
		for _, key := range mentioned {
			for _, other := range sharedKeys(key.serviceID/serviceIDBase, related[key]) {
				if seen[other] {
					continue
				}
				seen[other] = true
				item := &domain.RelatedItem{
					Type: relatedShared, NetworkID: 0, ServiceID: int(other.serviceID % serviceIDBase), EventID: int(other.eventID),
				}
				// 上流と同じく、同じネットワークならネットワーク ID は書かない。
				if network := other.serviceID / serviceIDBase; network != networkID {
					item.NetworkID = int(network)
				}
				added = append(added, item)
			}
		}
		if len(added) == 0 {
			continue
		}
		slices.SortFunc(added, func(a, b *domain.RelatedItem) int {
			return cmp.Or(cmp.Compare(a.NetworkID, b.NetworkID), cmp.Compare(a.ServiceID, b.ServiceID), cmp.Compare(a.EventID, b.EventID))
		})
		clone := *p
		clone.RelatedItems = slices.Concat(p.RelatedItems, added)
		result[i] = &clone
	}

	return result
}

// sharedKeys は、ネットワーク networkID の番組の関連 items のうち、shared の番組を返す。
func sharedKeys(networkID int64, items []*domain.RelatedItem) []programKey {
	keys := []programKey{}
	for _, item := range items {
		if item.Type != relatedShared {
			continue
		}
		network := int64(item.NetworkID)
		if network == 0 {
			network = networkID
		}
		keys = append(keys, programKey{serviceID: network*serviceIDBase + int64(item.ServiceID), eventID: int64(item.EventID)})
	}

	return keys
}

// storedShared は、programs が shared に挙げる番組のうち、programs にない番組の関連を DB から読む。
func storedShared(ctx context.Context, q *sqlc.Queries, programs []*tunerserver.Program) (map[programKey][]*domain.RelatedItem, error) {
	present := map[programKey]bool{}
	for _, p := range programs {
		present[upstreamKey(p)] = true
	}
	serviceIDs, eventIDs := []int64{}, []int64{}
	for _, p := range programs {
		for _, key := range sharedKeys(int64(p.NetworkID), p.RelatedItems) {
			if present[key] {
				continue
			}
			present[key] = true
			serviceIDs, eventIDs = append(serviceIDs, key.serviceID), append(eventIDs, key.eventID)
		}
	}
	stored := map[programKey][]*domain.RelatedItem{}
	if len(serviceIDs) == 0 {
		return stored, nil
	}
	rows, err := q.ListProgramRelatedItems(ctx, sqlc.ListProgramRelatedItemsParams{ServiceIds: serviceIDs, EventIds: eventIDs})
	if err != nil {
		return nil, fmt.Errorf("failed to list the related items of the shared programs: %w", err)
	}
	for _, row := range rows {
		items := []*domain.RelatedItem{}
		if err := json.Unmarshal(row.RelatedItems, &items); err != nil {
			return nil, fmt.Errorf("failed to decode the related items of program %d/%d: %w", row.ServiceID, row.EventID, err)
		}
		stored[programKey{serviceID: row.ServiceID, eventID: row.EventID}] = items
	}

	return stored, nil
}

func upstreamKey(p *tunerserver.Program) programKey {
	return programKey{serviceID: serviceKey(p), eventID: int64(p.EventID)}
}

func serviceKey(p *tunerserver.Program) int64 {
	return int64(p.NetworkID)*serviceIDBase + int64(p.ServiceID)
}

func hasShared(p *tunerserver.Program) bool {
	return slices.ContainsFunc(p.RelatedItems, func(item *domain.RelatedItem) bool { return item.Type == relatedShared })
}

// hasDuplicateService は、同じサービスの番組が 2 つ以上あるかどうかを返す。同じサービスの中の番組は、共有とみなさない。
func hasDuplicateService(programs []*tunerserver.Program, indexes []int) bool {
	seen := map[int64]bool{}
	for _, i := range indexes {
		key := serviceKey(programs[i])
		if seen[key] {
			return true
		}
		seen[key] = true
	}

	return false
}
