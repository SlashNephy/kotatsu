package publicnet

import "net"

// WithInterfaces は、自身のインターフェースのアドレスを interfaces で返す Guard にする。
func (g *Guard) WithInterfaces(interfaces func() ([]net.Addr, error)) *Guard {
	g.interfaces = interfaces

	return g
}
