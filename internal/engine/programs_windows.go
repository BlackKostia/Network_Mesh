package engine

import (
	"context"
	"io"
	"net"
	"net/netip"
	"syscall"

	"network-mesh/internal/netsetup"
)

func readAsk(c *net.UnixConn) ([]byte, io.ReadWriteCloser, error) { return readLine(c) }

// dialThrough connects through one adapter whatever the routes say.
func dialThrough(ctx context.Context, iface, network string, dst netip.AddrPort) (net.Conn, error) {
	i, err := net.InterfaceByName(iface)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Control: func(_, _ string, rc syscall.RawConn) (err error) {
		cerr := rc.Control(func(fd uintptr) { err = netsetup.Bind(fd, dst.Addr().Is4(), uint32(i.Index)) })
		if cerr != nil {
			return cerr
		}
		return err
	}}
	return d.DialContext(ctx, network, dst.String())
}

func watchProgram(context.Context, io.ReadWriteCloser, func()) {}
