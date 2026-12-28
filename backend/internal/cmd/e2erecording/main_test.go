package main

import (
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStackFreeAddress は、続けて起動するプロセスに、同じアドレスを割り当てないことを確認する。
// 選んだアドレスをプロセスが使う前に、ポート 0 で待ち受けるほかのソケットが取らないことも確認する。
// neko がメトリクスを待ち受けるポートが、次に起動する mikan に選んだポートと重なったことがある。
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

	// OS がポート 0 に割り当てるポートは 3 万ほどなので、1,000 個と同じ範囲から選んでいれば、300 個のどれかがほぼ必ず重なる。
	var config net.ListenConfig
	for range 300 {
		ln, err := config.Listen(t.Context(), "tcp", "127.0.0.1:0")
		require.NoError(t, err)
		t.Cleanup(func() { _ = ln.Close() })
		_, taken := seen[ln.Addr().String()]
		assert.False(t, taken, ln.Addr().String())
	}
}
