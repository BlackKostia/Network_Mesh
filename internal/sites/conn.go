package sites

import (
	"net"
	"net/netip"
	"sync"
)

// conn reads the name of the site at the start of a connection to port 443.
type conn struct {
	net.Conn
	hello Hello
	done  bool
	found func(site string)
}

// Conn returns c, which reports the site that is opened with it. Only one
// goroutine may write.
func Conn(c net.Conn, found func(site string)) net.Conn { return &conn{Conn: c, found: found} }

func (c *conn) Write(b []byte) (int, error) {
	if !c.done {
		var name string
		if name, c.done = c.hello.TCP(b); name != "" {
			c.found(name)
		}
		if c.done {
			c.hello = Hello{}
		}
	}
	return c.Conn.Write(b)
}

func (c *conn) CloseWrite() error {
	if x, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return x.CloseWrite()
	}
	return c.Conn.Close()
}

type packetConn struct {
	net.PacketConn
	found func(site string)
	mu    sync.Mutex
	to    map[netip.AddrPort]*Hello // nil once it has been read
	open  int                       // not read yet
}

// maxTalks is how many sites one port of a device may open, and maxUnread how
// many of them may be unread.
const maxTalks, maxUnread = 64, 4

// PacketConn returns c, which reports the sites that are asked for or opened
// with it.
func PacketConn(c net.PacketConn, found func(site string)) net.PacketConn {
	return &packetConn{PacketConn: c, found: found, to: map[netip.AddrPort]*Hello{}}
}

func (c *packetConn) WriteTo(b []byte, to net.Addr) (int, error) {
	if a, ok := to.(*net.UDPAddr); ok && (a.Port == 53 || a.Port == 443) {
		if name := c.read(b, a); name != "" {
			c.found(name)
		}
	}
	return c.PacketConn.WriteTo(b, to)
}

func (c *packetConn) read(b []byte, a *net.UDPAddr) string {
	if a.Port == 53 {
		return Question(b)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	h, known := c.to[a.AddrPort()]
	if !known {
		if len(c.to) >= maxTalks || c.open >= maxUnread || len(b) == 0 || b[0]&0xc0 != 0xc0 {
			return ""
		}
		h = &Hello{}
		c.open++
	}
	if h == nil {
		return ""
	}
	name, done := h.QUIC(b)
	if done {
		h = nil
		c.open--
	}
	c.to[a.AddrPort()] = h
	return name
}
