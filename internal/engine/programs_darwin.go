package engine

import (
	"context"
	"io"
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/sys/unix"
)

func readAsk(c *net.UnixConn) ([]byte, io.ReadWriteCloser, error) { return readLine(c) }

// dialThrough connects through one adapter whatever the routes say.
func dialThrough(ctx context.Context, iface, network string, dst netip.AddrPort) (net.Conn, error) {
	i, err := net.InterfaceByName(iface)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Control: func(_, _ string, rc syscall.RawConn) (err error) {
		cerr := rc.Control(func(fd uintptr) {
			if dst.Addr().Is4() {
				err = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, i.Index)
			} else {
				err = unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF, i.Index)
			}
		})
		if cerr != nil {
			return cerr
		}
		return err
	}}
	return d.DialContext(ctx, network, dst.String())
}

func watchProgram(context.Context, io.ReadWriteCloser, func()) {}
