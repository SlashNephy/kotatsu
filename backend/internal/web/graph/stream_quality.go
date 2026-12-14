package graph

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// streamQuality は、録画のセグメントの PID ごとの品質の集計を、PID ごとに足し合わせて返す (#473)。
func (r *Resolver) streamQuality(ctx context.Context, obj *model.Recording) ([]*model.StreamQuality, error) {
	recordingID, err := parseRecordingID(obj.ID)
	if err != nil {
		return nil, err
	}
	files, err := r.queries.ListRecordingFiles(ctx, recordingID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the recording files: %w", err)
	}
	byPID := map[int]*model.StreamQuality{}
	for i := range files {
		if files[i].PIDStats == nil {
			continue
		}
		var stats []ts.PIDQuality
		if err := json.Unmarshal(files[i].PIDStats, &stats); err != nil {
			return nil, fmt.Errorf("failed to decode the PID stats: %w", err)
		}
		for j := range stats {
			mergeStreamQuality(byPID, &stats[j])
		}
	}
	result := make([]*model.StreamQuality, 0, len(byPID))
	for _, pid := range slices.Sorted(maps.Keys(byPID)) {
		result = append(result, byPID[pid])
	}

	return result, nil
}

// mergeStreamQuality は、セグメントの 1 つの PID の集計 stat を、PID ごとの合計 byPID に足す。
func mergeStreamQuality(byPID map[int]*model.StreamQuality, stat *ts.PIDQuality) {
	kind := model.StreamKind(strings.ToUpper(stat.Kind))
	if !kind.IsValid() {
		kind = model.StreamKindUnknown
	}
	sum, ok := byPID[int(stat.PID)]
	if !ok {
		sum = &model.StreamQuality{Pid: int(stat.PID), Kind: kind, Packets: 0, Drops: 0, Errors: 0, Scrambled: 0, StreamType: nil, ComponentTag: nil, Role: nil}
		byPID[int(stat.PID)] = sum
	}
	// セグメントによって PMT を読めていないことがあるので、種類の分かったものを使う。
	if sum.Kind == model.StreamKindUnknown {
		sum.Kind = kind
	}
	// stream_type と component_tag も、分かったものを使う。
	if sum.StreamType == nil && stat.StreamType != nil {
		sum.StreamType = new(int(*stat.StreamType))
	}
	if sum.ComponentTag == nil && stat.ComponentTag != nil {
		sum.ComponentTag = new(int(*stat.ComponentTag))
	}
	// 役割も、分かったものを使う。番組の境目で PMT や ECM が変わることがある (#2789)。
	// 映像と音声には役割を付けないので、あるセグメントで映像か音声とされた PID は、ほかのセグメントの役割 (PCR など) を付けない。
	if sum.Kind == model.StreamKindVideo || sum.Kind == model.StreamKindAudio {
		sum.Role = nil
	} else if sum.Role == nil {
		if role := model.StreamRole(strings.ToUpper(ts.PIDRoleOf(stat))); role.IsValid() {
			sum.Role = &role
		}
	}
	sum.Packets += stat.Packets
	sum.Drops += stat.Drops
	sum.Errors += stat.Errors
	sum.Scrambled += stat.Scrambled
}
