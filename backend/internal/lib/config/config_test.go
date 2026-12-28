package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/lib/config"
)

// TestMetricsListensOnLoopback は、同じホストからしか届かない待ち受けだけを、ループバックとみなすことを確認する (#2829)。
func TestMetricsListensOnLoopback(t *testing.T) {
	t.Parallel()

	for listen, want := range map[string]bool{
		"127.0.0.1:9090":   true,
		"127.0.0.53:9090":  true,
		"[::1]:9090":       true,
		"localhost:9090":   true,
		"localhost.:9090":  true,
		":9090":            false,
		"0.0.0.0:9090":     false,
		"[::]:9090":        false,
		"192.168.1.2:9090": false,
		"metrics:9090":     false,
	} {
		t.Run(listen, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, want, (&config.Metrics{Listen: listen, Pprof: false}).ListensOnLoopback())
		})
	}
}
