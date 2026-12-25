package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestStackFreeAddress は、続けて起動するプロセスに、同じアドレスを割り当てないことを確認する。
// 空いているポートの数 (3 万ほど) に対して 1,000 個を選ぶので、選んだものを避けなければ、ほぼ必ず重なる。
func TestStackFreeAddress(t *testing.T) {
	t.Parallel()

	s := new(stack)
	seen := map[string]struct{}{}
	for range 1000 {
		address, err := s.freeAddress(t.Context())
		require.NoError(t, err)
		require.NotContains(t, seen, address)
		seen[address] = struct{}{}
		p := new(process)
		p.address = address
		s.processes = append(s.processes, p)
	}
}
