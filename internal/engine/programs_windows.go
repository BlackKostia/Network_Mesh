package engine

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/sys/windows"
)

func readAsk(c *net.UnixConn) ([]byte, io.ReadWriteCloser, error) { return readLine(c) }

const ipUnicastIf = 31 // the same for IPv4 and IPv6

// dialThrough connects through one adapter whatever the routes say.
func dialThrough(ctx context.Context, iface, network string, dst netip.AddrPort) (net.Conn, error) {
	i, err := net.InterfaceByName(iface)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Control: func(_, _ string, rc syscall.RawConn) (err error) {
		cerr := rc.Control(func(fd uintptr) {
			if dst.Addr().Is4() {
				var b [4]byte // IPv4 wants it in network byte order
				binary.BigEndian.PutUint32(b[:], uint32(i.Index))
				err = windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IP, ipUnicastIf, int(binary.NativeEndian.Uint32(b[:])))
			} else {
				err = windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IPV6, ipUnicastIf, i.Index)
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
