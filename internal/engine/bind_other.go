//go:build !darwin

package engine

import (
	"net"
	"net/netip"
)

// bind says how to listen on ip and port.
func bind(proto string, ip netip.Addr, port uint16) (lc net.ListenConfig, network, addr string) {
	return lc, proto, netip.AddrPortFrom(ip, port).String()
}
