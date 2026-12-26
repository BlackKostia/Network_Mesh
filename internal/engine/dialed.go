package engine

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"time"
)

// countedPackets is a UDP socket whose traffic the state shows.
type countedPackets struct {
	net.PacketConn
	cnt  *counters
	once sync.Once
}

func (c *countedPackets) ReadFrom(b []byte) (int, net.Addr, error) {
	n, a, err := c.PacketConn.ReadFrom(b)
	c.cnt.toPeer.Add(int64(n))
	return n, a, err
}

func (c *countedPackets) WriteTo(b []byte, a net.Addr) (int, error) {
	n, err := c.PacketConn.WriteTo(b, a)
	c.cnt.toTarget.Add(int64(n))
	return n, err
}

func (c *countedPackets) Close() error {
	c.once.Do(func() { c.cnt.active.Add(-1) })
	return c.PacketConn.Close()
}

// dialed is a UDP socket for a network that only knows connections: it makes
// one for each address that something is sent to.
type dialed struct {
	dial   func(ctx context.Context, dst netip.AddrPort) (net.Conn, error)
	cnt    *counters
	ctx    context.Context
	cancel context.CancelFunc
	in     chan arrived
	idle   *time.Timer

	mu  sync.Mutex
	out map[netip.AddrPort]chan []byte
}

type arrived struct {
	from netip.AddrPort
	data []byte
}

func newDialed(dial func(context.Context, netip.AddrPort) (net.Conn, error), cnt *counters) *dialed {
	ctx, cancel := context.WithCancel(context.Background())
	d := &dialed{dial: dial, cnt: cnt, ctx: ctx, cancel: cancel, in: make(chan arrived, 256), out: map[netip.AddrPort]chan []byte{}}
	d.idle = time.AfterFunc(udpIdle, cancel)
	cnt.total.Add(1)
	cnt.active.Add(1)
	context.AfterFunc(ctx, func() { d.idle.Stop(); cnt.active.Add(-1) })
	return d
}

func (d *dialed) ReadFrom(b []byte) (int, net.Addr, error) {
	select {
	case p := <-d.in:
		return copy(b, p.data), net.UDPAddrFromAddrPort(p.from), nil
	case <-d.ctx.Done():
		return 0, nil, net.ErrClosed
	}
}

func (d *dialed) WriteTo(b []byte, a net.Addr) (int, error) {
	if d.ctx.Err() != nil {
		return 0, net.ErrClosed
	}
	dst := addrOf(a)
	d.mu.Lock()
	c := d.out[dst]
	if c == nil {
		if len(d.out) >= udpMaxSessions {
			d.mu.Unlock()
			return len(b), nil
		}
		c = make(chan []byte, 64)
		d.out[dst] = c
		go d.serve(dst, c)
	}
	d.mu.Unlock()
	select {
	case c <- append([]byte(nil), b...):
	default: // a slow target drops packets, as UDP does
	}
	return len(b), nil
}

func (d *dialed) serve(dst netip.AddrPort, packets <-chan []byte) {
	defer func() {
		d.mu.Lock()
		delete(d.out, dst)
		d.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(d.ctx, dialTimeout)
	c, err := d.dial(ctx, dst)
	cancel()
	if err != nil {
		return
	}
	stop := context.AfterFunc(d.ctx, func() { c.Close() })
	defer stop()
	defer c.Close()
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		b := make([]byte, 65535)
		for {
			n, err := c.Read(b)
			if err != nil {
				return
			}
			d.cnt.toPeer.Add(int64(n))
			select {
			case d.in <- arrived{dst, append([]byte(nil), b[:n]...)}:
			default:
			}
		}
	}()
	for {
		select {
		case b := <-packets:
			n, _ := c.Write(b)
			d.cnt.toTarget.Add(int64(n))
		case <-gone:
			return
		case <-d.ctx.Done():
			return
		}
	}
}

func (d *dialed) Close() error        { d.cancel(); return nil }
func (d *dialed) LocalAddr() net.Addr { return &net.UDPAddr{} }

// SetReadDeadline only ever puts the end off.
func (d *dialed) SetReadDeadline(t time.Time) error {
	if d.ctx.Err() == nil {
		d.idle.Reset(time.Until(t))
	}
	return nil
}
func (d *dialed) SetDeadline(t time.Time) error    { return d.SetReadDeadline(t) }
func (d *dialed) SetWriteDeadline(time.Time) error { return nil }
