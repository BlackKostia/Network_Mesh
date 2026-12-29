// Package steer sends the connections of single programs their own way on
// systems that only know one way for all of them. Everything that leaves the
// computer arrives on a virtual adapter. For each connection the package asks
// who it belongs to, and carries it on where the rule for that program says.
package steer

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/checksum"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

// Way is where connections go on.
type Way struct {
	// Dial opens a TCP connection.
	Dial func(ctx context.Context, dst netip.AddrPort) (net.Conn, error)
	// Listen opens a UDP socket for one port of a program. It serves all that
	// the program sends from there, because games and calls expect that
	// everybody they talk to sees the same address.
	Listen func(dst netip.AddrPort) (net.PacketConn, error)
	// Valid reports whether the way is still right for what goes there. It is
	// asked for every UDP packet, and after Recheck. Nil means always.
	Valid func() bool
}

func (w *Way) valid() bool { return w.Valid == nil || w.Valid() }

// Later is a way for what will not come here again: the routes change, and the
// next try of the program goes past the adapter. Until then nothing answers.
var Later = &Way{}

// Pick chooses the way of a new connection. Without one it is refused.
type Pick func(network string, src, dst netip.AddrPort) *Way

// Ping sends an echo request and returns who answered. That is another than dst
// if the packet had too few hops left, and then passed is true.
type Ping func(src, dst netip.Addr, data []byte, hops uint8) (from netip.Addr, passed bool, err error)

const (
	nic      = 1
	dialTime = 15 * time.Second
	udpIdle  = 2 * time.Minute
)

// Steer ends connections that arrive on the adapter and carries them on.
type Steer struct {
	pick   Pick
	ping   Ping
	pings  chan struct{} // limits those on the way
	stack  *stack.Stack
	link   *channel.Endpoint
	tun    io.ReadWriteCloser
	ctx    context.Context
	cancel context.CancelFunc

	mu  sync.Mutex
	udp map[netip.AddrPort]*session
	tcp map[*flow]bool
}

// flow is one TCP connection.
type flow struct {
	way     *Way
	in, out net.Conn
}

// New serves tun, where each Read and Write is one packet, until Close.
func New(tun io.ReadWriteCloser, mtu uint32, pick Pick, ping Ping) (*Steer, error) {
	s := &Steer{pick: pick, ping: ping, pings: make(chan struct{}, 32), tun: tun, link: channel.New(4096, mtu, ""), udp: map[netip.AddrPort]*session{}, tcp: map[*flow]bool{}}
	s.stack = stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol, ipv6.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	sack := tcpip.TCPSACKEnabled(true)
	s.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &sack)
	rcv := tcpip.TCPReceiveBufferSizeRangeOption{Min: 4 << 10, Default: 1 << 20, Max: 8 << 20}
	s.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &rcv)
	snd := tcpip.TCPSendBufferSizeRangeOption{Min: 4 << 10, Default: 1 << 20, Max: 8 << 20}
	s.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &snd)
	if e := s.stack.CreateNIC(nic, s.link); e != nil {
		return nil, errors.New(e.String())
	}
	s.stack.SetPromiscuousMode(nic, true)
	s.stack.SetSpoofing(nic, true)
	s.stack.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: nic}, {Destination: header.IPv6EmptySubnet, NIC: nic}})
	s.stack.SetTransportProtocolHandler(tcp.ProtocolNumber, tcp.NewForwarder(s.stack, 0, 4096, s.serveTCP).HandlePacket)
	s.stack.SetTransportProtocolHandler(udp.ProtocolNumber, s.serveUDP)
	s.ctx, s.cancel = context.WithCancel(context.Background())
	go func() {
		for s.ctx.Err() == nil {
			time.Sleep(3 * time.Second)
			s.mu.Lock()
			log.Printf("temporary: read %d, written %d of %d, queued %d, tcp %d, udp %d", tmpRead.Load(), tmpDone.Load(), tmpWritten.Load(), s.link.NumQueued(), len(s.tcp), len(s.udp))
			s.mu.Unlock()
		}
	}()
	go s.read()
	go s.write()
	return s, nil
}

// Close ends all connections. The adapter is closed too.
func (s *Steer) Close() {
	s.cancel()
	s.tun.Close()
	s.mu.Lock()
	for _, u := range s.udp {
		u.out.Close()
	}
	s.mu.Unlock()
	s.link.Close()
	s.stack.Close()
}

// Done is closed when the adapter is gone.
func (s *Steer) Done() <-chan struct{} { return s.ctx.Done() }

// Recheck ends the connections whose way is not right any more.
func (s *Steer) Recheck() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for f := range s.tcp {
		if !f.way.valid() {
			f.in.Close()
			f.out.Close()
		}
	}
	for src, u := range s.udp {
		if !u.way.valid() {
			u.out.Close()
			delete(s.udp, src)
		}
	}
}

var tmpRead, tmpWritten, tmpDone atomic.Int64

func (s *Steer) read() {
	defer s.cancel()
	buf := make([]byte, 1<<16)
	for {
		n, err := s.tun.Read(buf)
		if err != nil {
			return
		}
		if n == 0 {
			continue
		}
		proto := ipv4.ProtocolNumber
		if buf[0]>>4 == 6 {
			proto = ipv6.ProtocolNumber
		}
		tmpRead.Add(1)
		if s.echo(buf[:n]) {
			continue
		}
		pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(buf[:n])})
		s.link.InjectInbound(proto, pkt)
		pkt.DecRef()
	}
}

func (s *Steer) write() {
	for {
		pkt := s.link.ReadContext(s.ctx)
		if pkt == nil {
			return
		}
		v := pkt.ToView()
		tmpWritten.Add(1)
		s.tun.Write(v.AsSlice())
		tmpDone.Add(1)
		v.Release()
		pkt.DecRef()
	}
}

func ends(id stack.TransportEndpointID) (src, dst netip.AddrPort) {
	from, _ := netip.AddrFromSlice(id.RemoteAddress.AsSlice())
	to, _ := netip.AddrFromSlice(id.LocalAddress.AsSlice())
	return netip.AddrPortFrom(from, id.RemotePort), netip.AddrPortFrom(to, id.LocalPort)
}

func (s *Steer) serveTCP(req *tcp.ForwarderRequest) {
	src, dst := ends(req.ID())
	way := s.pick("tcp", src, dst)
	if way == nil {
		req.Complete(true)
		return
	}
	if way == Later {
		req.Complete(false)
		return
	}
	// Dial first, so that a closed port looks closed to the program.
	ctx, cancel := context.WithTimeout(s.ctx, dialTime)
	out, err := way.Dial(ctx, dst)
	cancel()
	if err != nil {
		req.Complete(true)
		return
	}
	var wq waiter.Queue
	ep, terr := req.CreateEndpoint(&wq)
	if terr != nil {
		out.Close()
		req.Complete(true)
		return
	}
	req.Complete(false)
	in := gonet.NewTCPConn(&wq, ep)
	stop := context.AfterFunc(s.ctx, func() { in.Close(); out.Close() })
	f := &flow{way, in, out}
	s.mu.Lock()
	s.tcp[f] = true
	s.mu.Unlock()
	if !way.valid() { // it has changed while dialing
		in.Close()
		out.Close()
	}
	go func() {
		defer stop()
		join(in, out)
		s.mu.Lock()
		delete(s.tcp, f)
		s.mu.Unlock()
	}()
}

func join(a, b net.Conn) {
	var wg sync.WaitGroup
	one := func(to, from net.Conn) {
		_, err := io.CopyBuffer(struct{ io.Writer }{to}, struct{ io.Reader }{from}, make([]byte, 128<<10))
		if c, ok := to.(interface{ CloseWrite() error }); ok && err == nil {
			c.CloseWrite()
			return
		}
		a.Close()
		b.Close()
	}
	wg.Go(func() { one(a, b) })
	wg.Go(func() { one(b, a) })
	wg.Wait()
	a.Close()
	b.Close()
}

// session is one UDP port of a program.
type session struct {
	way *Way
	out net.PacketConn
}

func (s *Steer) serveUDP(id stack.TransportEndpointID, pkt *stack.PacketBuffer) bool {
	src, dst := ends(id)
	data := pkt.Data().AsRange().ToSlice()
	s.mu.Lock()
	u := s.udp[src]
	if u != nil && !u.way.valid() {
		u.out.Close()
		delete(s.udp, src)
		u = nil
	}
	s.mu.Unlock()
	if u == nil {
		way := s.pick("udp", src, dst)
		if way == nil {
			return false // the program learns that the port is closed
		}
		if way == Later {
			return true
		}
		out, err := way.Listen(dst)
		if err != nil {
			return false
		}
		u = &session{way, out}
		s.mu.Lock()
		s.udp[src] = u
		s.mu.Unlock()
		go s.answers(src, u)
	}
	u.out.SetReadDeadline(time.Now().Add(udpIdle))
	u.out.WriteTo(data, net.UDPAddrFromAddrPort(dst))
	return true
}

// answers brings back what comes for a port.
func (s *Steer) answers(src netip.AddrPort, u *session) {
	defer func() {
		u.out.Close()
		s.mu.Lock()
		if s.udp[src] == u {
			delete(s.udp, src)
		}
		s.mu.Unlock()
	}()
	buf := make([]byte, 1<<16)
	for {
		n, from, err := u.out.ReadFrom(buf)
		if err != nil {
			if t, ok := err.(net.Error); s.ctx.Err() == nil && !errors.Is(err, net.ErrClosed) && !(ok && t.Timeout()) {
				continue // Windows reports closed ports of others here
			}
			return
		}
		a, ok := from.(*net.UDPAddr)
		if !ok {
			continue
		}
		at := a.AddrPort()
		s.toProgram(netip.AddrPortFrom(at.Addr().Unmap().WithZone(""), at.Port()), src, buf[:n])
	}
}

func (s *Steer) toProgram(from, to netip.AddrPort, data []byte) {
	if from.Addr().Is4() != to.Addr().Is4() {
		return
	}
	proto := ipv4.ProtocolNumber
	if from.Addr().Is6() {
		proto = ipv6.ProtocolNumber
	}
	local, remote := address(from.Addr()), address(to.Addr())
	r, terr := s.stack.FindRoute(nic, local, remote, proto, false)
	if terr != nil {
		return
	}
	defer r.Release()
	pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{ReserveHeaderBytes: int(r.MaxHeaderLength()) + header.UDPMinimumSize, Payload: buffer.MakeWithData(data)})
	defer pkt.DecRef()
	pkt.TransportProtocolNumber = udp.ProtocolNumber
	h := header.UDP(pkt.TransportHeader().Push(header.UDPMinimumSize))
	size := uint16(header.UDPMinimumSize + len(data))
	h.Encode(&header.UDPFields{SrcPort: from.Port(), DstPort: to.Port(), Length: size})
	sum := h.CalculateChecksum(checksum.Combine(r.PseudoHeaderChecksum(udp.ProtocolNumber, size), pkt.Data().Checksum()))
	if sum = ^sum; sum == 0 {
		sum = 0xffff
	}
	h.SetChecksum(sum)
	r.WritePacket(stack.NetworkHeaderParams{Protocol: udp.ProtocolNumber, TTL: 64}, pkt)
}

func address(a netip.Addr) tcpip.Address { return tcpip.AddrFromSlice(a.AsSlice()) }
