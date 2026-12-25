//go:build !darwin

package engine

import (
	"net"
	"net/netip"
)

// bind says how to listen on ip and port.
func bind(ip netip.Addr, port uint16) (net.ListenConfig, string) {
	return net.ListenConfig{}, netip.AddrPortFrom(ip, port).String()
}
