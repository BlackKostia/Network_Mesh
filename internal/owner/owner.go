// Package owner keeps the other accounts of a computer away from local ports.
// Every account can connect to 127.0.0.1, but the networks behind the program's
// ports are only for the one who runs it.
package owner

import (
	"net"
	"net/netip"
)

// Only returns a listener on a loopback address that closes the connections of
// other people. Connections of the system itself stay. Where the system does
// not tell who has connected, everybody can.
func Only(ln net.Listener) net.Listener { return listener{ln} }

type listener struct{ net.Listener }

func (l listener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil || mine(addr(c.RemoteAddr()), addr(c.LocalAddr())) {
			return c, err
		}
		c.Close()
	}
}

func addr(a net.Addr) netip.AddrPort {
	t, ok := a.(*net.TCPAddr)
	if !ok {
		return netip.AddrPort{}
	}
	ap := t.AddrPort()
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}
