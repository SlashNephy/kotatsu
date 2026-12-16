// Package publicnet は、ユーザーが渡した URL へ接続するときに、LAN の中のアドレスへ接続させないための部品。
// 名前を引いた後のアドレスで確認するので、DNS の応答を後から変えられても、LAN の中には接続しない。
package publicnet

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"syscall"
)

// ErrNonPublicAddress は、接続先がインターネットのグローバルなアドレスでないことを表す。
var ErrNonPublicAddress = errors.New("the destination must have a public address")

// nonPublicPrefixes は、netip.Addr の IsGlobalUnicast と IsPrivate では除けない、インターネットのグローバルでないアドレスの範囲。
// IPv4 を埋め込む IPv6 の範囲 (NAT64、6to4、Teredo、IPv4 互換) は、経路によっては LAN の中の IPv4 アドレスに届くので、まとめて除く。
func nonPublicPrefixes() []netip.Prefix {
	return []netip.Prefix{
		// 「このネットワーク」(RFC 1122)。Linux では、0.0.0.0 への接続は自分自身に届く。
		netip.MustParsePrefix("0.0.0.0/8"),
		// CGNAT や Tailscale が使う共有アドレス空間 (RFC 6598)。
		netip.MustParsePrefix("100.64.0.0/10"),
		// IETF のプロトコルの割り当て (RFC 6890)。
		netip.MustParsePrefix("192.0.0.0/24"),
		// 文書用のアドレス (RFC 5737)。
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		// ベンチマーク用のアドレス (RFC 2544)。
		netip.MustParsePrefix("198.18.0.0/15"),
		// 予約済みのアドレス (RFC 1112)。
		netip.MustParsePrefix("240.0.0.0/4"),
		// IPv4 互換の IPv6 アドレス (RFC 4291 で廃止)。
		netip.MustParsePrefix("::/96"),
		// NAT64 (RFC 6052、RFC 8215)。
		netip.MustParsePrefix("64:ff9b::/96"),
		netip.MustParsePrefix("64:ff9b:1::/48"),
		// 破棄用のアドレス (RFC 6666)。
		netip.MustParsePrefix("100::/64"),
		// 文書用のアドレス (RFC 3849)。
		netip.MustParsePrefix("2001:db8::/32"),
		// 6to4 (RFC 3056)。
		netip.MustParsePrefix("2002::/16"),
		// Teredo (RFC 4380)。サーバーとクライアントの IPv4 アドレスを埋め込む (#2722)。
		netip.MustParsePrefix("2001::/32"),
		// サイトローカル (RFC 3879 で廃止)。今も使うネットワークでは、LAN の中を指す (#2722)。
		netip.MustParsePrefix("fec0::/10"),
	}
}

// IsPublic は、addr が、インターネットのグローバルなユニキャストのアドレスかどうかを返す。
// IPv4 射影アドレス (::ffff:0:0/96) は、IPv4 アドレスとして確認する。
// ゾーン ID の付いたアドレス (fe80::1%eth0 など) は、グローバルなアドレスとして扱わない (#2371)。
// ゾーン ID は手元のどのインターフェースから送るかを決めるもので、インターネットのアドレスには付かない。
// また、netip.Prefix の Contains はゾーン ID の付いたアドレスを含まないと答えるので、下の範囲でも除けない。
func IsPublic(addr netip.Addr) bool {
	if addr.Zone() != "" {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return false
	}
	for _, prefix := range nonPublicPrefixes() {
		if prefix.Contains(addr) {
			return false
		}
	}

	return true
}

// lanPrefixBits は、IPv6 のネットワークの 1 つのリンクに割り当てる、プレフィックスの長さ (RFC 4291)。
// DHCPv6 で割り当てたアドレスは、インターフェースに /128 で付くことがあるので、これより長いプレフィックスは、この長さに広げる。
const lanPrefixBits = 64

// Guard は、インターネットのアドレスへの接続だけを許す (設計書 7.4)。
// LAN の機器がグローバルな IPv6 アドレスを持つことがあるので、IsPublic のアドレスでも、自身のインターフェースと同じネットワークと、
// 設定で足したネットワークへの接続は拒否する (#2827)。
type Guard struct {
	denied     []netip.Prefix
	interfaces func() ([]net.Addr, error)
	logger     *slog.Logger
}

// NewGuard は、denied のネットワークへの接続も拒否する Guard を返す。
func NewGuard(denied []netip.Prefix, logger *slog.Logger) *Guard {
	networks := make([]netip.Prefix, 0, len(denied))
	for _, prefix := range denied {
		networks = append(networks, unmap(prefix))
	}

	return &Guard{denied: networks, interfaces: net.InterfaceAddrs, logger: logger}
}

// unmap は、IPv4 射影アドレス (::ffff:0:0/96) の範囲を、IPv4 の範囲に直す。接続先は IPv4 アドレスに直してから確認するので、
// 射影アドレスのままでは、どの接続先にも当たらない。
func unmap(prefix netip.Prefix) netip.Prefix {
	const mappedBits = 96
	if !prefix.Addr().Is4In6() || prefix.Bits() < mappedBits {
		return prefix
	}

	return netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-mappedBits)
}

// Control は、net.Dialer の Control に渡し、インターネットでないアドレスへの接続を ErrNonPublicAddress で拒否する。
func (g *Guard) Control(_, address string, _ syscall.RawConn) error {
	addrPort, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("failed to parse the address %s: %w", address, err)
	}
	if !g.allows(addrPort.Addr()) {
		return fmt.Errorf("%w: %s", ErrNonPublicAddress, addrPort.Addr())
	}

	return nil
}

func (g *Guard) allows(addr netip.Addr) bool {
	if !IsPublic(addr) {
		return false
	}
	addr = addr.Unmap()
	contains := func(prefix netip.Prefix) bool { return prefix.Contains(addr) }

	return !slices.ContainsFunc(g.denied, contains) && !slices.ContainsFunc(g.ownNetworks(), contains)
}

// ownNetworks は、自身のインターフェースに付いたグローバルなアドレスのネットワークを返す。
// アドレスは動いている間にも変わる (IPv6 のプレフィックスの振り直しなど) ので、接続するたびに読む。
// 読めなければ、IsPublic と設定で足したネットワークだけで確認する。読めない環境で、外部との通信をすべて止めないためである。
func (g *Guard) ownNetworks() []netip.Prefix {
	addrs, err := g.interfaces()
	if err != nil {
		g.logger.Warn("failed to list the interface addresses; hosts in the same network are not detected", slog.Any("error", err))

		return []netip.Prefix{}
	}
	networks := make([]netip.Prefix, 0, len(addrs))
	for _, addr := range addrs {
		prefix, err := netip.ParsePrefix(addr.String())
		if err != nil || !IsPublic(prefix.Addr()) || prefix.Bits() == 0 {
			continue
		}
		if prefix.Addr().Is6() && prefix.Bits() > lanPrefixBits {
			prefix = netip.PrefixFrom(prefix.Addr(), lanPrefixBits)
		}
		networks = append(networks, prefix.Masked())
	}

	return networks
}
