package desktop

import (
	"context"
	"io"
	"net"
	"time"
)

// Answers reports whether a remote desktop answers at the address. It sends the
// first message of such a connection and hangs up after the reply, before any
// name or password.
func Answers(ctx context.Context, addr string) bool {
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	defer c.Close()
	if until, ok := ctx.Deadline(); ok {
		c.SetDeadline(until)
	} else {
		c.SetDeadline(time.Now().Add(10 * time.Second))
	}
	// TPKT, an X.224 connection request, and the offer of TLS and CredSSP.
	if _, err := c.Write([]byte{3, 0, 0, 19, 14, 0xe0, 0, 0, 0, 0, 0, 1, 0, 8, 0, 3, 0, 0, 0}); err != nil {
		return false
	}
	var b [6]byte
	_, err = io.ReadFull(c, b[:])
	return err == nil && b[0] == 3 && b[5]&0xf0 == 0xd0 // connection confirm
}
