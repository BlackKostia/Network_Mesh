package engine

import (
	"errors"
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/sys/unix"
)

// bind says how to listen on ip and port. In macOS an ordinary user may open a
// low port only for all addresses at once. So that socket is tied to the
// interface that has ip, and gets nothing from others.
func bind(proto string, ip netip.Addr, port uint16) (lc net.ListenConfig, network, addr string) {
	if port >= 1024 || ip.IsUnspecified() {
		return lc, proto, netip.AddrPortFrom(ip, port).String()
	}
	index := interfaceOf(ip)
	// Without the version, Go would open an IPv6 socket for both.
	any, network := netip.IPv4Unspecified(), proto+"4"
	if ip.Is6() {
		network = proto + "6"
		any = netip.IPv6Unspecified()
	}
	lc.Control = func(_, _ string, c syscall.RawConn) (err error) {
		cerr := c.Control(func(fd uintptr) {
			if index == 0 {
				err = unix.EADDRNOTAVAIL
				return
			}
			// One interface can have several addresses, and each network of a
			// bridge to this computer has a socket of its own.
			err = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
			if err == nil && ip.Is6() {
				err = errors.Join(unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_V6ONLY, 1),
					unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF, index))
			} else if err == nil {
				err = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, index)
			}
		})
		return errors.Join(cerr, err)
	}
	return lc, network, netip.AddrPortFrom(any, port).String()
}

func interfaceOf(ip netip.Addr) int {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr() == ip {
				return i.Index
			}
		}
	}
	return 0
}
