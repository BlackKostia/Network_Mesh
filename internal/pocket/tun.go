package pocket

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"slices"
	"sync/atomic"
	"time"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

const (
	tunMTU      = 1500
	dialTimeout = 20 * time.Second
	tcpIdle     = 2 * time.Hour
	udpIdle     = 2 * time.Minute
	maxFlows    = 2048
	refusedFor  = 3 * time.Second
)

// gateway ends the connections that the phone sends into the VPN. The system
// gives a new TUN device whenever the routes change; the connections stay,
// because the stack behind the device is always the same.
type gateway struct {
	m     *Manager
	u     *ustack
	tun   atomic.Pointer[tunDevice]
	pings chan struct{}
	flows atomic.Int64
}

type tunDevice struct{ io.ReadWriteCloser }

func newGateway(m *Manager) (*gateway, error) {
	u, err := newUstack(tunMTU, nil)
	if err != nil {
		return nil, err
	}
	g := &gateway{m: m, u: u, pings: make(chan struct{}, 32)}
	u.SetPromiscuousMode(nic, true) // it answers for every address
	u.SetSpoofing(nic, true)
	u.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: nic}, {Destination: header.IPv6EmptySubnet, NIC: nic}})
	u.SetTransportProtocolHandler(tcp.ProtocolNumber, tcp.NewForwarder(u.Stack, 0, 1024, g.serveTCP).HandlePacket)
	u.SetTransportProtocolHandler(udp.ProtocolNumber, udp.NewForwarder(u.Stack, g.serveUDP).HandlePacket)
	go g.write()
	return g, nil
}

// use switches to a new device, or to none.
func (g *gateway) use(rw io.ReadWriteCloser) {
	var t *tunDevice
	if rw != nil {
		t = &tunDevice{rw}
	}
	old := g.tun.Swap(t)
	if t != nil {
		go g.read(t)
	}
	if old != nil {
		old.Close()
	}
}

func (g *gateway) read(t *tunDevice) {
	buf := make([]byte, 65535)
	for {
		n, err := t.Read(buf)
		if err != nil {
			lost := g.tun.CompareAndSwap(t, nil)
			t.Close()
			if lost {
				g.m.lostTUN()
			}
			return
		}
		if n < header.IPv4MinimumSize {
			continue
		}
		b := slices.Clone(buf[:n])
		if b[0]>>4 == 4 {
			if ip := header.IPv4(b); !ip.IsValid(n) {
				continue
			} else if ip.TransportProtocol() == header.ICMPv4ProtocolNumber {
				g.echo(b)
				continue
			}
		} else if n < header.IPv6MinimumSize || header.IPv6(b).TransportProtocol() == header.ICMPv6ProtocolNumber {
			continue // the stack would answer a ping for devices that are not there
		}
		g.u.injectIP(b)
	}
}

func (g *gateway) write() {
	for {
		b := g.u.next()
		if b == nil {
			return
		}
		if t := g.tun.Load(); t != nil {
			t.Write(b)
		}
	}
}

func (g *gateway) close() {
	g.use(nil)
	g.u.shut()
}

// echo answers a ping if the device behind the address really answers.
func (g *gateway) echo(b []byte) {
	ip := header.IPv4(b)
	icmp := header.ICMPv4(ip.Payload())
	if len(icmp) < header.ICMPv4MinimumSize || icmp.Type() != header.ICMPv4Echo || ip.More() || ip.FragmentOffset() != 0 {
		return
	}
	src, dst := ip.SourceAddress(), ip.DestinationAddress()
	select {
	case g.pings <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() { <-g.pings }()
		ctx, cancel := context.WithTimeout(g.u.ctx, 5*time.Second)
		defer cancel()
		to := netip.AddrFrom4(dst.As4())
		if to != dnsAddr {
			w, err := g.m.pick(owner{}, to)
			if err != nil || w.ping == nil || w.ping(ctx) != nil {
				return
			}
		}
		ip.SetSourceAddress(dst) // swapping keeps the header checksum valid
		ip.SetDestinationAddress(src)
		icmp.SetType(header.ICMPv4EchoReply)
		sum := uint32(binary.BigEndian.Uint16(icmp[2:])) + uint32(header.ICMPv4Echo)<<8
		binary.BigEndian.PutUint16(icmp[2:], uint16(sum+sum>>16))
		if t := g.tun.Load(); t != nil {
			t.Write(b)
		}
	}()
}

func ends(id stack.TransportEndpointID) (src, dst netip.AddrPort) {
	from, _ := netip.AddrFromSlice(id.RemoteAddress.AsSlice())
	to, _ := netip.AddrFromSlice(id.LocalAddress.AsSlice())
	return netip.AddrPortFrom(from.Unmap(), id.RemotePort), netip.AddrPortFrom(to.Unmap(), id.LocalPort)
}

func (g *gateway) serveTCP(req *tcp.ForwarderRequest) {
	src, dst := ends(req.ID())
	accept := func() (*gonet.TCPConn, tcpip.Endpoint) {
		var wq waiter.Queue
		ep, e := req.CreateEndpoint(&wq)
		req.Complete(e != nil)
		if e != nil {
			return nil, nil
		}
		ep.SocketOptions().SetKeepAlive(true)
		return gonet.NewTCPConn(&wq, ep), ep
	}
	if dst.Addr() == dnsAddr {
		if dst.Port() != 53 { // Android tries encrypted DNS first
			req.Complete(true)
		} else if in, _ := accept(); in != nil {
			go g.m.serveDNS(g.u.ctx, g.m.whose("tcp", src, dst), in, true)
		}
		return
	}
	if g.flows.Add(1) > maxFlows {
		g.flows.Add(-1)
		req.Complete(true)
		return
	}
	// Dial first, so that a closed port looks closed, and a program that knows
	// two addresses tries the other one.
	ctx, cancel := context.WithTimeout(g.u.ctx, dialTimeout)
	defer cancel()
	w, err := g.m.pick(g.m.whose("tcp", src, dst), dst.Addr())
	var out net.Conn
	if err == nil {
		out, err = w.dial(ctx, "tcp", dst.Port())
	}
	if err != nil {
		g.flows.Add(-1)
		req.Complete(true)
		return
	}
	in, ep := accept()
	if in == nil {
		out.Close()
		g.flows.Add(-1)
		return
	}
	go func() {
		defer g.flows.Add(-1)
		// Abort sends a reset. A program that waits for an answer over a line
		// that is gone learns about it at once and connects again.
		g.relay(w, in, out, tcpIdle, ep.Abort)
	}()
}

func (g *gateway) serveUDP(req *udp.ForwarderRequest) bool {
	src, dst := ends(req.ID())
	if dst.Addr() != dnsAddr && g.flows.Load() > maxFlows {
		return true
	}
	if dst.Addr() == dnsAddr && dst.Port() != 53 {
		return false // the sender gets "port unreachable"
	}
	if dst.Addr() != dnsAddr && !g.m.hasRules() { // asking for the owner would hold up all the others
		if _, err := g.m.pick(owner{src: src}, dst.Addr()); err != nil {
			return false
		}
	}
	var wq waiter.Queue
	ep, e := req.CreateEndpoint(&wq)
	if e != nil {
		return true
	}
	in := gonet.NewUDPConn(&wq, ep)
	if dst.Addr() == dnsAddr {
		go func() { g.m.serveDNS(g.u.ctx, g.m.whose("udp", src, dst), in, false) }()
		return true
	}
	g.flows.Add(1)
	go func() {
		defer g.flows.Add(-1)
		ctx, cancel := context.WithTimeout(g.u.ctx, dialTimeout)
		w, err := g.m.pick(g.m.whose("udp", src, dst), dst.Addr())
		var out net.Conn
		if err == nil {
			out, err = w.dial(ctx, "udp", dst.Port())
		}
		cancel()
		if err != nil {
			// A program that goes on sending is not asked about each time.
			in.SetReadDeadline(time.Now().Add(refusedFor))
			io.Copy(io.Discard, in)
			in.Close()
			return
		}
		g.relay(w, in, out, udpIdle, nil)
	}()
	return true
}

// relay copies both directions until both are done, the network stops, or
// nothing moves for a long time.
func (g *gateway) relay(w way, in, out net.Conn, idle time.Duration, abort func()) {
	defer in.Close()
	defer out.Close()
	kill := func() {
		if abort != nil {
			abort()
		}
		in.Close()
		out.Close()
	}
	defer context.AfterFunc(w.ctx, kill)()
	defer context.AfterFunc(w.app, kill)()
	defer context.AfterFunc(g.u.ctx, kill)()
	var last atomic.Int64
	last.Store(time.Now().Unix())
	tick := time.NewTicker(max(idle/4, time.Second))
	defer tick.Stop()
	done := make(chan bool, 2)
	pipe := func(to, from net.Conn, n *atomic.Int64) {
		b := make([]byte, 32<<10)
		var err error
		for err == nil {
			var k int
			k, err = from.Read(b)
			if k > 0 {
				last.Store(time.Now().Unix())
				n.Add(int64(k))
				if _, werr := to.Write(b[:k]); werr != nil {
					err = werr
				}
			}
		}
		if err == io.EOF {
			if c, ok := to.(interface{ CloseWrite() error }); ok && c.CloseWrite() == nil {
				done <- true
				return
			}
		}
		done <- false
	}
	go pipe(out, in, w.out)
	go pipe(in, out, w.in)
	for left := 2; left > 0; {
		select {
		case clean := <-done:
			left--
			if !clean {
				kill()
			}
		case <-tick.C:
			if time.Since(time.Unix(last.Load(), 0)) > idle {
				kill()
			}
		}
	}
}
