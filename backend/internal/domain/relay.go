package domain

import (
	"encoding/json"
	"fmt"
)

// relatedRelay は、別のサービスに引き継ぐ関係 (イベントリレー)。
const relatedRelay = "relay"

// RelayedProgram は、イベントリレーの引き継ぎ先の番組。
type RelayedProgram struct {
	// ServiceID は、Mirakurun のサービス ID。
	ServiceID int64
	EventID   int64
}

// RelayedPrograms は、番組をイベントリレーで引き継ぐ先の番組を、上流の並びのまま返す。引き継がなければ空を返す。
// relatedItems は、上流の番組の relatedItems の JSON。ネットワーク ID を省いた項目は、番組と同じネットワークとみなす。
func RelayedPrograms(serviceID int64, relatedItems []byte) ([]*RelayedProgram, error) {
	programs := []*RelayedProgram{}
	if len(relatedItems) == 0 {
		return programs, nil
	}
	var related []*RelatedItem
	if err := json.Unmarshal(relatedItems, &related); err != nil {
		return nil, fmt.Errorf("failed to decode the related items: %w", err)
	}
	networkID := serviceID / serviceIDBase
	for _, item := range related {
		if item.Type != relatedRelay {
			continue
		}
		itemNetwork := int64(item.NetworkID)
		if itemNetwork == 0 {
			itemNetwork = networkID
		}
		programs = append(programs, &RelayedProgram{ServiceID: itemNetwork*serviceIDBase + int64(item.ServiceID), EventID: int64(item.EventID)})
	}

	return programs, nil
}
