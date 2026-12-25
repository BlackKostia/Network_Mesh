//go:build !linux && !windows && !darwin

package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
)

func readAsk(c *net.UnixConn) ([]byte, io.ReadWriteCloser, error) { return readLine(c) }

func (m *Manager) startProgram(string, io.ReadWriteCloser) error {
	return errors.New("not supported on this system")
}

func dialThrough(context.Context, string, string, netip.AddrPort) (net.Conn, error) {
	return nil, errors.New("not supported on this system")
}
