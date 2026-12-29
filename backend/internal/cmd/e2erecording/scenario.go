package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// scenario は名前を付けた場面。
type scenario struct {
	name string
	run  func(ctx context.Context, s *stack) error
}

// allScenarios はすべての場面を、流す順に返す。-scenario を渡さなければ、これをすべて流す。
func allScenarios() []*scenario {
	return []*scenario{
		{name: "unreadable-settings", run: unreadableSettings},
		{name: "outdated-mikan", run: outdatedMikan},
		{name: "crashed-mikan", run: crashedMikan},
		{name: "database-error-at-end", run: databaseErrorAtEnd},
		{name: "handover-before-start", run: handoverBeforeStart},
		{name: "vanished-program", run: vanishedProgram},
		{name: "replaced-program", run: replacedProgram},
		{name: "replaced-from-start", run: replacedFromStart},
		{name: "cancelled-after-start", run: cancelledAfterStart},
		{name: "lost-commit", run: lostCommit},
		{name: "stalled-database", run: stalledDatabase},
		{name: "stop-recording", run: stopRecording},
		{name: "stop-without-mikan", run: stopWithoutMikan},
		{name: "time-reservation-links", run: timeReservationLinks},
		{name: "handover-overtime", run: handoverOvertime},
		{name: "yield-tuner", run: yieldTuner},
		{name: "cut-stream", run: cutStream},
		{name: "cut-while-splicing", run: cutWhileSplicing},
		{name: "relay-overtime", run: relayOvertime},
		{name: "daily-program", run: dailyProgram},
		{name: "delayed-after-start", run: delayedAfterStart},
		{name: "moved-next-day", run: movedNextDay},
		{name: "overtime-conflict", run: overtimeConflict},
	}
}

// selectScenarios はカンマ区切りの名前 names の場面を、書いた順に返す。names が空なら、すべての場面を返す。
func selectScenarios(names string) ([]*scenario, error) {
	all := allScenarios()
	if names == "" {
		return all, nil
	}
	selected := []*scenario{}
	for name := range strings.SplitSeq(names, ",") {
		i := slices.IndexFunc(all, func(s *scenario) bool { return s.name == name })
		if i < 0 {
			return nil, fmt.Errorf("unknown scenario %q", name)
		}
		selected = append(selected, all[i])
	}

	return selected, nil
}

// shardScenarios は scenarios を分けたうちの、shard ("1/4" なら 4 つに分けた 1 つ目) の場面を返す。shard が空なら、分けずに返す。
// 並び順に 1 つずつ各組に割り当てるので、場面を足しても、どれかの組に必ず入る。
func shardScenarios(scenarios []*scenario, shard string) ([]*scenario, error) {
	if shard == "" {
		return scenarios, nil
	}
	left, right, _ := strings.Cut(shard, "/")
	index, indexErr := strconv.Atoi(left)
	total, totalErr := strconv.Atoi(right)
	if indexErr != nil || totalErr != nil || index < 1 || index > total {
		return nil, fmt.Errorf("the shard must be <index>/<total> with 1 <= index <= total: %q", shard)
	}
	// 流す場面がないまま、通ったことにしない。
	if index > len(scenarios) {
		return nil, fmt.Errorf("the shard %q has no scenarios to run", shard)
	}
	selected := []*scenario{}
	for i := index - 1; i < len(scenarios); i += total {
		selected = append(selected, scenarios[i])
	}

	return selected, nil
}
