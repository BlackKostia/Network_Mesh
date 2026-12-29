package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/link/ethernet"
	"gvisor.dev/gvisor/pkg/tcpip/network/arp"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
)

// wire is an Ethernet network at home. A virtual card of the system can be one
// of its members, so the system has to do all that it does with a real one.
type wire struct {
	mu    sync.Mutex
	ports []*wirePort
}

type wirePort struct {
	mac tcpip.LinkAddress // empty for one that gets everything
	in  func(frame []byte)
}

func (w *wire) join(p *wirePort) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ports = append(w.ports, p)
}

// send brings a frame to everybody it is for.
func (w *wire) send(from *wirePort, frame []byte) {
	if len(frame) < header.EthernetMinimumSize {
		return
	}
	dst := header.Ethernet(frame).DestinationAddress()
	w.mu.Lock()
	ports := w.ports
	w.mu.Unlock()
	for _, p := range ports {
		if p != from && (p.mac == "" || p.mac == dst || header.IsMulticastEthernetAddress(dst) || dst == header.EthernetBroadcastAddress) {
			p.in(frame)
		}
	}
}

// wireHost is a computer in that network, with a way to everywhere.
type wireHost struct{ stack *stack.Stack }

const wireMTU = 1500

// newWireHost adds one. The first address is its own in the network at home, the
// others stand for the internet behind it.
func newWireHost(t *testing.T, w *wire, mac string, gateway string, addrs ...string) *wireHost {
	t.Helper()
	hw, err := net.ParseMAC(mac)
	if err != nil {
		t.Fatal(err)
	}
	fail := func(e tcpip.Error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	link := channel.New(4096, wireMTU+header.EthernetMinimumSize, tcpip.LinkAddress(hw))
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol, arp.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	t.Cleanup(s.Close)
	sack := tcpip.TCPSACKEnabled(true)
	s.SetTransportProtocolOption(tcp.ProtocolNumber, &sack)
	fail(s.CreateNIC(1, ethernet.New(link)))
	for i, a := range addrs {
		p, err := netip.ParsePrefix(a)
		if err != nil {
			t.Fatal(err)
		}
		at := tcpip.AddrFromSlice(p.Addr().AsSlice())
		fail(s.AddProtocolAddress(1, tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: tcpip.AddressWithPrefix{Address: at, PrefixLen: p.Bits()}}, stack.AddressProperties{}))
		if i == 0 {
			near := tcpip.AddressWithPrefix{Address: at, PrefixLen: p.Bits()}.Subnet()
			s.AddRoute(tcpip.Route{Destination: near, NIC: 1})
		}
	}
	if gateway != "" {
		s.AddRoute(tcpip.Route{Destination: header.IPv4EmptySubnet, Gateway: tcpip.AddrFromSlice(netip.MustParseAddr(gateway).AsSlice()), NIC: 1})
	}
	me := &wirePort{mac: tcpip.LinkAddress(hw), in: func(frame []byte) {
		pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(frame)})
		link.InjectInbound(0, pkt)
		pkt.DecRef()
	}}
	w.join(me)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		for {
			pkt := link.ReadContext(ctx)
			if pkt == nil {
				return
			}
			v := pkt.ToView()
			w.send(me, append([]byte(nil), v.AsSlice()...))
			v.Release()
			pkt.DecRef()
		}
	}()
	return &wireHost{s}
}

func fullAddress(a netip.AddrPort) tcpip.FullAddress {
	if !a.IsValid() {
		return tcpip.FullAddress{NIC: 1}
	}
	return tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFromSlice(a.Addr().AsSlice()), Port: a.Port()}
}

func (h *wireHost) ListenTCPAddrPort(a netip.AddrPort) (*gonet.TCPListener, error) {
	return gonet.ListenTCP(h.stack, fullAddress(a), ipv4.ProtocolNumber)
}

func (h *wireHost) ListenUDPAddrPort(a netip.AddrPort) (*gonet.UDPConn, error) {
	return h.DialUDPAddrPort(a, netip.AddrPort{})
}

func (h *wireHost) DialContextTCPAddrPort(ctx context.Context, a netip.AddrPort) (*gonet.TCPConn, error) {
	return gonet.DialContextTCP(ctx, h.stack, fullAddress(a), ipv4.ProtocolNumber)
}

func (h *wireHost) DialUDPAddrPort(from, to netip.AddrPort) (*gonet.UDPConn, error) {
	var l, r *tcpip.FullAddress
	if from.IsValid() {
		a := fullAddress(from)
		l = &a
	}
	if to.IsValid() {
		a := fullAddress(to)
		r = &a
	}
	return gonet.DialUDP(h.stack, l, r, ipv4.ProtocolNumber)
}

func (h *wireHost) DialContext(ctx context.Context, _, addr string) (net.Conn, error) {
	return h.DialContextTCPAddrPort(ctx, netip.MustParseAddrPort(addr))
}

type dialer4 interface {
	DialContextTCPAddrPort(context.Context, netip.AddrPort) (*gonet.TCPConn, error)
	DialUDPAddrPort(from, to netip.AddrPort) (*gonet.UDPConn, error)
}

type listener4 interface {
	ListenTCPAddrPort(netip.AddrPort) (*gonet.TCPListener, error)
	ListenUDPAddrPort(netip.AddrPort) (*gonet.UDPConn, error)
}

// asDevice asks 1.1.1.1 with TCP and UDP from a device that has this computer
// as its gateway.
func asDevice(tv dialer4) string {
	ask := func(c net.Conn, err error, q string) string {
		if err != nil {
			return "nothing"
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		io.WriteString(c, q)
		b := make([]byte, 1500)
		n, err := c.Read(b)
		if err != nil {
			return "nothing"
		}
		return strings.TrimSpace(string(b[:min(n, 20)]))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	c, err := tv.DialContextTCPAddrPort(ctx, netip.MustParseAddrPort("1.1.1.1:80"))
	one := "nothing"
	if err == nil {
		one = ask(c, nil, "GET / HTTP/1.0\r\n\r\n")
	}
	u, err := tv.DialUDPAddrPort(netip.AddrPort{}, netip.MustParseAddrPort("1.1.1.1:53"))
	if err != nil {
		return one + " nothing"
	}
	return one + " " + ask(u, nil, dnsQuery)
}

// relay passes the UDP packets of one computer on to a program of this machine,
// such as the other end of a VPN. There they come from the address from.
func (h *wireHost) relay(t *testing.T, at netip.AddrPort, from, to string) {
	t.Helper()
	in, err := h.ListenUDPAddrPort(at)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close() })
	out, err := net.DialUDP("udp4", net.UDPAddrFromAddrPort(netip.MustParseAddrPort(from)), net.UDPAddrFromAddrPort(netip.MustParseAddrPort(to)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { out.Close() })
	// Or most of a download gets lost here.
	out.SetReadBuffer(8 << 20)
	out.SetWriteBuffer(8 << 20)
	var client atomic.Pointer[net.Addr]
	var a, b2, c, d, bad atomic.Int64
	relayed = func() string {
		return fmt.Sprintf("to the program %d of %d, back %d of %d, errors %d", b2.Load(), a.Load(), d.Load(), c.Load(), bad.Load())
	}
	go func() {
		b := make([]byte, 2000)
		for {
			n, from, err := in.ReadFrom(b)
			if err != nil {
				return
			}
			client.Store(&from)
			a.Add(1)
			if _, err := out.Write(b[:n]); err == nil {
				b2.Add(1)
			}
		}
	}()
	go func() {
		b := make([]byte, 2000)
		for {
			n, err := out.Read(b)
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err != nil {
				bad.Add(1)
			}
			if to := client.Load(); err == nil && to != nil {
				c.Add(1)
				if _, err := in.WriteTo(b[:n], *to); err == nil {
					d.Add(1)
				}
			}
		}
	}()
}

var relayed = func() string { return "" }

// TestWire makes sure that this network itself works.
func TestWire(t *testing.T) {
	w := &wire{}
	router := newWireHost(t, w, "02:00:00:00:00:fe", "", "10.74.0.254/24", "1.1.1.1/32")
	tv := newWireHost(t, w, "02:00:00:00:00:02", "10.74.0.254", "10.74.0.2/24")
	peerAnswers(t, router, netip.MustParseAddr("1.1.1.1"), "router")
	if got := asDevice(tv); got != "router router" {
		t.Errorf("%q", got)
	}
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	go func() {
		b := make([]byte, 100)
		for {
			n, from, err := pc.ReadFrom(b)
			if err != nil {
				return
			}
			pc.WriteTo(append(b[:n:n], " back"...), from)
		}
	}()
	router.relay(t, netip.MustParseAddrPort("1.1.1.1:51820"), "127.0.0.1:0", pc.LocalAddr().String())
	c, err := tv.DialUDPAddrPort(netip.AddrPort{}, netip.MustParseAddrPort("1.1.1.1:51820"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Write([]byte("hello"))
	b := make([]byte, 100)
	if n, err := c.Read(b); string(b[:n]) != "hello back" {
		t.Errorf("%q, %v", b[:n], err)
	}
}
