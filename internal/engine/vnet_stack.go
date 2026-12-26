//go:build linux || windows || darwin

package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"

	"network-mesh/internal/netsetup"
)

const (
	adapterMTU = 1500
	adapterNIC = 1
)

// adapter is the virtual network adapter. The administrator created it for
// this user, so using it needs no rights. A TCP/IP stack in this process ends
// the connections that arrive on it, and bridges carry them on.
type adapter struct {
	self   netip.Addr
	tun    io.ReadWriteCloser
	stack  *stack.Stack
	link   *channel.Endpoint
	ctx    context.Context
	cancel context.CancelFunc
	closed atomic.Bool
	pings  chan struct{} // limits pings in flight

	mu     sync.RWMutex
	routes []*vroute
	// pick replaces routes on the adapter of a program.
	pick func(dst netip.AddrPort) *vroute
}

// order tells the holder of the adapter what to do about names.
func (a *adapter) order(o netsetup.NamesOrder) bool { return netsetup.OrderNames(a.tun, o) }

// adapterLocked opens the adapter on first use.
func (m *Manager) adapterLocked() (*adapter, error) {
	if m.adapter != nil && !m.adapter.dead() {
		return m.adapter, nil
	}
	have := netsetup.Applied()
	p, err := netip.ParsePrefix(have.Addr)
	if err != nil {
		return nil, errors.New("the network adapter is not set up")
	}
	tun, err := openTUN()
	if err != nil {
		return nil, fmt.Errorf("network adapter: %w", err)
	}
	a, err := newAdapter(p.Addr(), tun)
	if err != nil {
		return nil, err
	}
	if ip, err := netip.ParseAddr(have.DNS); err == nil {
		// Also without AllApps, when it passes all questions on.
		a.add(&vroute{dst: netip.PrefixFrom(ip, 32), dns: m.answer, cnt: &counters{}, ctx: m.ctx, ping: func(context.Context, netip.Addr) error { return nil }})
	}
	m.adapter = a
	return a, nil
}

// newAdapter starts a stack on tun, where each Read and Write is one packet.
func newAdapter(self netip.Addr, tun io.ReadWriteCloser) (*adapter, error) {
	a := &adapter{self: self, tun: tun, link: channel.New(1024, adapterMTU, ""), pings: make(chan struct{}, 32)}
	a.stack = stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	sack := tcpip.TCPSACKEnabled(true)
	a.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &sack)
	if e := a.stack.CreateNIC(adapterNIC, a.link); e != nil {
		tun.Close()
		return nil, errors.New(e.String())
	}
	a.stack.SetPromiscuousMode(adapterNIC, true) // it answers for every address
	a.stack.SetSpoofing(adapterNIC, true)
	a.stack.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: adapterNIC}})
	a.stack.SetTransportProtocolHandler(tcp.ProtocolNumber, tcp.NewForwarder(a.stack, 0, 1024, a.serveTCP).HandlePacket)
	a.stack.SetTransportProtocolHandler(udp.ProtocolNumber, udp.NewForwarder(a.stack, a.serveUDP).HandlePacket)
	ctx, cancel := context.WithCancel(context.Background())
	a.ctx, a.cancel = ctx, cancel
	go a.read()
	go a.write(ctx)
	return a, nil
}

// onClose runs f once the adapter is gone.
func (a *adapter) onClose(f func()) { context.AfterFunc(a.ctx, f) }

func (a *adapter) dead() bool { return a.closed.Load() }

func (a *adapter) close() {
	if a.closed.Swap(true) {
		return
	}
	a.cancel()
	a.tun.Close()
	go func() { a.link.Close(); a.stack.Close() }()
}

func (a *adapter) add(r *vroute) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.routes = append(a.routes, r)
}

func (a *adapter) remove(bridge string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.routes = slices.DeleteFunc(a.routes, func(r *vroute) bool { return r.bridge == bridge })
}

// route finds the bridge for a packet, if its sender may use one.
func (a *adapter) route(src netip.Addr, dst netip.AddrPort) *vroute {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.pick != nil {
		return a.pick(dst)
	}
	for _, r := range a.routes {
		if r.dst.Contains(dst.Addr()) && r.allows(src, a.self) {
			return r
		}
	}
	return nil
}

// read moves packets from the system into the stack.
func (a *adapter) read() {
	defer a.close() // for example, the administrator removed the adapter
	buf := make([]byte, 65535)
	for {
		n, err := a.tun.Read(buf)
		if err != nil {
			return
		}
		ip := header.IPv4(buf[:n])
		if n < header.IPv4MinimumSize || buf[0]>>4 != 4 || !ip.IsValid(n) {
			continue
		}
		if ip.TransportProtocol() == header.ICMPv4ProtocolNumber {
			a.echo(slices.Clone(buf[:n]))
			continue
		}
		pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(buf[:n])})
		a.link.InjectInbound(ipv4.ProtocolNumber, pkt)
		pkt.DecRef()
	}
}

// write moves packets from the stack to the system.
func (a *adapter) write(ctx context.Context) {
	for {
		pkt := a.link.ReadContext(ctx)
		if pkt == nil {
			return
		}
		v := pkt.ToView()
		a.tun.Write(v.AsSlice())
		v.Release()
		pkt.DecRef()
	}
}

// echo answers a ping if the device behind the address really answers.
func (a *adapter) echo(b []byte) {
	ip := header.IPv4(b)
	icmp := header.ICMPv4(ip.Payload())
	if len(icmp) < header.ICMPv4MinimumSize || icmp.Type() != header.ICMPv4Echo || ip.More() || ip.FragmentOffset() != 0 {
		return
	}
	src, dst := ip.SourceAddress(), ip.DestinationAddress()
	r := a.route(netip.AddrFrom4(src.As4()), netip.AddrPortFrom(netip.AddrFrom4(dst.As4()), 0))
	if r == nil || r.ping == nil {
		return
	}
	select {
	case a.pings <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() { <-a.pings }()
		ctx, cancel := context.WithTimeout(r.ctx, 5*time.Second)
		defer cancel()
		if r.ping(ctx, netip.AddrFrom4(dst.As4())) != nil {
			return
		}
		ip.SetSourceAddress(dst) // swapping keeps the header checksum valid
		ip.SetDestinationAddress(src)
		icmp.SetType(header.ICMPv4EchoReply)
		sum := uint32(binary.BigEndian.Uint16(icmp[2:])) + uint32(header.ICMPv4Echo)<<8
		binary.BigEndian.PutUint16(icmp[2:], uint16(sum+sum>>16))
		a.tun.Write(b)
	}()
}

func addrs(id stack.TransportEndpointID) (src netip.Addr, dst netip.AddrPort) {
	return netip.AddrFrom4(id.RemoteAddress.As4()), netip.AddrPortFrom(netip.AddrFrom4(id.LocalAddress.As4()), id.LocalPort)
}

func (a *adapter) serveTCP(req *tcp.ForwarderRequest) {
	src, dst := addrs(req.ID())
	r := a.route(src, dst)
	if r == nil {
		req.Complete(true)
		return
	}
	if r.dns != nil && dst.Port() != 53 {
		req.Complete(true)
		return
	}
	from := netip.AddrPortFrom(src, req.ID().RemotePort)
	if !r.cnt.gate.permits(from, dst) {
		req.Complete(true)
		return
	}
	// Dial first, so that a closed port looks closed to the client.
	ctx, cancel := context.WithTimeout(r.ctx, dialTimeout)
	var out net.Conn
	var err error
	if r.dns == nil {
		out, err = r.dial(ctx, "tcp", dst)
	}
	cancel()
	if err != nil {
		r.cnt.setErr(err)
		if rec, _ := r.cnt.gate.enter(from, dst); rec != nil {
			r.cnt.gate.leave(rec, err)
		}
		req.Complete(true)
		return
	}
	var wq waiter.Queue
	ep, terr := req.CreateEndpoint(&wq)
	if terr != nil {
		if out != nil {
			out.Close()
		}
		req.Complete(true)
		return
	}
	req.Complete(false)
	ep.SocketOptions().SetKeepAlive(true)
	if r.dns != nil {
		go serveDNS(r.ctx, gonet.NewTCPConn(&wq, ep), r.dns, true)
		return
	}
	go relayTCP(r.ctx, gonet.NewTCPConn(&wq, ep), func(context.Context) (net.Conn, error) { return out, nil }, r.cnt)
}

func (a *adapter) serveUDP(req *udp.ForwarderRequest) bool {
	src, dst := addrs(req.ID())
	r := a.route(src, dst)
	if r == nil || r.dns != nil && dst.Port() != 53 {
		return false
	}
	var wq waiter.Queue
	ep, terr := req.CreateEndpoint(&wq)
	if terr != nil {
		return true
	}
	in := gonet.NewUDPConn(&wq, ep)
	if r.dns != nil {
		go serveDNS(r.ctx, in, r.dns, false)
		return true
	}
	// The connection has one client, so the relay sees a single session.
	ctx, cancel := context.WithCancel(r.ctx)
	pc := &idlePacketConn{PacketConn: in, peer: in.RemoteAddr(), cancel: cancel}
	go func() {
		defer cancel()
		serveUDP(ctx, pc, func(ctx context.Context) (net.Conn, error) { return r.dial(ctx, "udp", dst) }, r.cnt)
	}()
	return true
}

// idlePacketConn ends itself when its only client has been silent for a while.
type idlePacketConn struct {
	net.PacketConn
	peer   net.Addr
	cancel context.CancelFunc
}

func (c *idlePacketConn) ReadFrom(b []byte) (int, net.Addr, error) {
	c.SetReadDeadline(time.Now().Add(udpIdle))
	n, err := c.PacketConn.(net.Conn).Read(b)
	if err != nil {
		c.cancel()
		return 0, nil, net.ErrClosed
	}
	return n, c.peer, nil
}

func (c *idlePacketConn) WriteTo(b []byte, _ net.Addr) (int, error) {
	c.SetReadDeadline(time.Now().Add(udpIdle))
	return c.PacketConn.(net.Conn).Write(b)
}
