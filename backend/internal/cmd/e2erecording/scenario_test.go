package main

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func scenarioNames(scenarios []*scenario) []string {
	names := make([]string, 0, len(scenarios))
	for _, s := range scenarios {
		names = append(names, s.name)
	}

	return names
}

// TestShardScenariosCoversAll は、いくつに分けても、すべての場面がどれか 1 つの組にだけ入ることを確認する。
func TestShardScenariosCoversAll(t *testing.T) {
	t.Parallel()

	all := allScenarios()
	for total := 1; total <= len(all); total++ {
		got := []string{}
		for index := 1; index <= total; index++ {
			shard, err := shardScenarios(all, fmt.Sprintf("%d/%d", index, total))
			require.NoError(t, err)
			got = append(got, scenarioNames(shard)...)
		}
		assert.ElementsMatch(t, scenarioNames(all), got, "total=%d", total)
	}
}

func TestShardScenarios(t *testing.T) {
	t.Parallel()

	scenarios := []*scenario{{name: "a", run: nil}, {name: "b", run: nil}, {name: "c", run: nil}}
	tests := []struct {
		name    string
		shard   string
		want    []string
		wantErr bool
	}{
		{name: "empty runs everything", shard: "", want: []string{"a", "b", "c"}, wantErr: false},
		{name: "first shard", shard: "1/2", want: []string{"a", "c"}, wantErr: false},
		{name: "last shard", shard: "2/2", want: []string{"b"}, wantErr: false},
		{name: "index zero", shard: "0/2", want: nil, wantErr: true},
		{name: "index over total", shard: "3/2", want: nil, wantErr: true},
		{name: "no total", shard: "1", want: nil, wantErr: true},
		{name: "not a number", shard: "a/b", want: nil, wantErr: true},
		{name: "shard without scenarios", shard: "4/4", want: nil, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := shardScenarios(scenarios, tt.shard)
			if tt.wantErr {
				require.Error(t, err)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, scenarioNames(got))
		})
	}
}

func TestSelectScenarios(t *testing.T) {
	t.Parallel()

	got, err := selectScenarios("cut-stream,lost-commit")
	require.NoError(t, err)
	assert.Equal(t, []string{"cut-stream", "lost-commit"}, scenarioNames(got))

	_, err = selectScenarios("cut-stream,unknown")
	require.Error(t, err)
}
