package httpserver_test

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/web/httpserver"
)

// TestHostFilterAllows は、許したホスト名と、IP アドレスと localhost だけを受け付けることを確認する (#546、#2829)。
// 一覧が空なら、strict のときだけ、ほかのホスト名を拒む。
func TestHostFilterAllows(t *testing.T) {
	t.Parallel()

	listed := []string{"Kotatsu.example.com."}
	tests := []struct {
		name    string
		allowed []string
		strict  bool
		host    string
		want    bool
	}{
		{name: "listed name", allowed: listed, host: "kotatsu.example.com:9090", want: true},
		{name: "unlisted name", allowed: listed, host: "rebind.example.net:9090", want: false},
		{name: "IPv4 address", allowed: listed, host: "192.168.1.2:9090", want: true},
		{name: "IPv6 address", allowed: listed, host: "[::1]:9090", want: true},
		{name: "localhost", allowed: listed, host: "localhost:9090", want: true},
		{name: "empty list accepts any name", allowed: []string{}, host: "kotatsu-metrics:9090", want: true},
		{name: "strict empty list rejects names", allowed: []string{}, strict: true, host: "rebind.example.net:9090", want: false},
		{name: "strict empty list accepts addresses", allowed: []string{}, strict: true, host: "127.0.0.1:9090", want: true},
		{name: "strict empty list accepts localhost", allowed: []string{}, strict: true, host: "localhost", want: true},
		{name: "strict list accepts the listed name", allowed: listed, strict: true, host: "kotatsu.example.com", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, httpserver.NewHostFilter(tt.allowed, tt.strict, slog.New(slog.DiscardHandler)).Allows(tt.host))
		})
	}
}
