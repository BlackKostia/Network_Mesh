//go:build !linux

package engine

import (
	"bytes"
	"io"
	"net"
)

func readLine(c *net.UnixConn) (line []byte, _ io.ReadWriteCloser, err error) {
	b := make([]byte, 4096)
	for !bytes.HasSuffix(line, []byte("\n")) {
		n, err := c.Read(b)
		if err != nil || len(line) > 1<<16 {
			return nil, nil, io.EOF
		}
		line = append(line, b[:n]...)
	}
	return line, nil, nil
}
