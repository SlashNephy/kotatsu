package publicnet_test

import (
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/publicnet"
)

// TestGuardControl は、グローバルなアドレスでも、自身のインターフェースと同じネットワークと、設定で足したネットワークへは
// 接続させないことを確認する (#2827)。
func TestGuardControl(t *testing.T) {
	t.Parallel()

	const (
		lan   = "[2606:4700:1:1::53]:80"
		other = "[2606:4700:1:2::53]:80"
	)
	interfaces := func(cidrs ...string) func() ([]net.Addr, error) {
		return func() ([]net.Addr, error) {
			addrs := []net.Addr{}
			for _, cidr := range cidrs {
				ip, network, err := net.ParseCIDR(cidr)
				if err != nil {
					return nil, err
				}
				addrs = append(addrs, &net.IPNet{IP: ip, Mask: network.Mask})
			}

			return addrs, nil
		}
	}
	tests := []struct {
		name       string
		denied     []netip.Prefix
		interfaces func() ([]net.Addr, error)
		address    string
		wantErr    error
	}{
		{name: "same network", interfaces: interfaces("2606:4700:1:1::2/64"), address: lan, wantErr: publicnet.ErrNonPublicAddress},
		{name: "another network", interfaces: interfaces("2606:4700:1:1::2/64"), address: other, wantErr: nil},
		{name: "address assigned as /128", interfaces: interfaces("2606:4700:1:1::2/128"), address: lan, wantErr: publicnet.ErrNonPublicAddress},
		{name: "wider network than /64", interfaces: interfaces("2606:4700:1:1::2/56"), address: other, wantErr: publicnet.ErrNonPublicAddress},
		{name: "same IPv4 network", interfaces: interfaces("8.8.8.1/24"), address: "8.8.8.8:80", wantErr: publicnet.ErrNonPublicAddress},
		{name: "IPv4-mapped address in the same network", interfaces: interfaces("8.8.8.1/24"), address: "[::ffff:8.8.8.8]:80", wantErr: publicnet.ErrNonPublicAddress},
		{name: "private interfaces only", interfaces: interfaces("172.18.0.2/16", "fd00::2/64", "::1/128"), address: lan, wantErr: nil},
		{
			name: "configured network", denied: []netip.Prefix{netip.MustParsePrefix("2606:4700:1::/48")},
			interfaces: interfaces("172.18.0.2/16"), address: lan, wantErr: publicnet.ErrNonPublicAddress,
		},
		{
			name: "configured network as IPv4-mapped addresses", denied: []netip.Prefix{netip.MustParsePrefix("::ffff:8.8.8.0/120")},
			interfaces: interfaces(), address: "8.8.8.8:80", wantErr: publicnet.ErrNonPublicAddress,
		},
		{
			name: "unreadable interfaces", denied: []netip.Prefix{netip.MustParsePrefix("2606:4700:1:1::/64")},
			interfaces: func() ([]net.Addr, error) { return nil, errors.New("not permitted") }, address: lan, wantErr: publicnet.ErrNonPublicAddress,
		},
		{
			name:       "unreadable interfaces do not block the internet",
			interfaces: func() ([]net.Addr, error) { return nil, errors.New("not permitted") }, address: lan, wantErr: nil,
		},
		{name: "private address", interfaces: interfaces(), address: "192.168.1.1:80", wantErr: publicnet.ErrNonPublicAddress},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			guard := publicnet.NewGuard(tt.denied, slog.New(slog.DiscardHandler)).WithInterfaces(tt.interfaces)
			require.ErrorIs(t, guard.Control("tcp", tt.address, nil), tt.wantErr)
		})
	}
	assert.Error(t, publicnet.NewGuard([]netip.Prefix{}, slog.New(slog.DiscardHandler)).Control("tcp", "example.com:80", nil), "a name is not an address")
}
