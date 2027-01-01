package pocket

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/link/ethernet"
	"gvisor.dev/gvisor/pkg/tcpip/network/arp"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/icmp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

const nic = 1

// ustack is the phone's place in one network: a TCP/IP stack in this process.
// It has the addresses there, and its packets go to the network's tunnel. No
// other network sees them, so the same address may exist in several.
type ustack struct {
	*stack.Stack
	link *channel.Endpoint
	ctx  context.Context
	stop context.CancelFunc
	once sync.Once
}

var errStack = errors.New("network stack")

func failed(e tcpip.Error) error {
	if e == nil {
		return nil
	}
	return fmt.Errorf("%w: %s", errStack, e)
}

// newUstack makes a stack for IP packets, or for Ethernet frames if it gets a
// MAC address.
func newUstack(mtu int, mac net.HardwareAddr) (*ustack, error) {
	opts := stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol, ipv6.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol, icmp.NewProtocol4, icmp.NewProtocol6},
	}
	u := &ustack{}
	u.ctx, u.stop = context.WithCancel(context.Background())
	var ep stack.LinkEndpoint
	if mac != nil {
		opts.NetworkProtocols = append(opts.NetworkProtocols, arp.NewProtocol)
		u.link = channel.New(1024, uint32(mtu+header.EthernetMinimumSize), tcpip.LinkAddress(mac))
		ep = ethernet.New(u.link)
	} else {
		u.link = channel.New(1024, uint32(mtu), "")
		ep = u.link
	}
	u.Stack = stack.New(opts)
	sack := tcpip.TCPSACKEnabled(true)
	u.SetTransportProtocolOption(tcp.ProtocolNumber, &sack)
	if e := u.CreateNIC(nic, ep); e != nil {
		return nil, failed(e)
	}
	return u, nil
}

func protoOf(ip netip.Addr) tcpip.NetworkProtocolNumber {
	if ip.Is4() {
		return ipv4.ProtocolNumber
	}
	return ipv6.ProtocolNumber
}

// setup replaces addresses and routes.
func (u *ustack) setup(addrs []netip.Prefix, routes []route) error {
	have := map[netip.Addr]bool{}
	for _, a := range u.AllAddresses()[nic] {
		ip, _ := netip.AddrFromSlice(a.AddressWithPrefix.Address.AsSlice())
		have[ip] = true
	}
	for _, p := range addrs {
		if have[p.Addr()] {
			delete(have, p.Addr())
			continue
		}
		a := tcpip.ProtocolAddress{Protocol: protoOf(p.Addr()), AddressWithPrefix: tcpip.AddressWithPrefix{Address: tcpip.AddrFromSlice(p.Addr().AsSlice()), PrefixLen: p.Bits()}}
		if e := u.AddProtocolAddress(nic, a, stack.AddressProperties{}); e != nil {
			return failed(e)
		}
	}
	for ip := range have {
		if !ip.IsLinkLocalUnicast() {
			u.RemoveAddress(nic, tcpip.AddrFromSlice(ip.AsSlice()))
		}
	}
	var table []tcpip.Route
	for _, r := range routes {
		if !reachable(r.dst, r.via) {
			continue
		}
		s, err := tcpip.NewSubnet(tcpip.AddrFromSlice(r.dst.Masked().Addr().AsSlice()), tcpip.MaskFromBytes(net.CIDRMask(r.dst.Bits(), r.dst.Addr().BitLen())))
		if err != nil {
			return err
		}
		t := tcpip.Route{Destination: s, NIC: nic}
		if r.via.IsValid() {
			t.Gateway = tcpip.AddrFromSlice(r.via.AsSlice())
		}
		table = append(table, t)
	}
	u.SetRouteTable(table) // it sorts by the length of the prefix itself
	return nil
}

// route is where packets go inside a network. via is empty when the
// destination is on the link itself.
type route struct {
	dst netip.Prefix
	via netip.Addr
}

// reachable reports whether a network can be reached through via. The stack only
// looks for gateways with addresses of the same kind as the destination.
func reachable(dst netip.Prefix, via netip.Addr) bool {
	return !via.IsValid() || via.Is4() == dst.Addr().Is4()
}

// inject takes a packet or a frame that has come from the network.
func (u *ustack) inject(b []byte, proto tcpip.NetworkProtocolNumber) {
	pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(b)})
	u.link.InjectInbound(proto, pkt)
	pkt.DecRef()
}

// injectIP is inject for a packet whose first byte says what it is.
func (u *ustack) injectIP(b []byte) {
	if len(b) == 0 {
		return
	}
	switch b[0] >> 4 {
	case 4:
		u.inject(b, ipv4.ProtocolNumber)
	case 6:
		u.inject(b, ipv6.ProtocolNumber)
	}
}

// next returns what the stack wants to send, or nil once it is closed.
func (u *ustack) next() []byte {
	pkt := u.link.ReadContext(u.ctx)
	if pkt == nil {
		return nil
	}
	defer pkt.DecRef()
	v := pkt.ToView()
	defer v.Release()
	return bytes.Clone(v.AsSlice())
}

func (u *ustack) shut() {
	u.once.Do(func() {
		u.stop()
		go func() { u.link.Close(); u.Stack.Close() }()
	})
}

func (u *ustack) dial(ctx context.Context, network string, dst netip.AddrPort) (net.Conn, error) {
	to := tcpip.FullAddress{NIC: nic, Addr: tcpip.AddrFromSlice(dst.Addr().AsSlice()), Port: dst.Port()}
	if network == "udp" {
		return gonet.DialUDP(u.Stack, nil, &to, protoOf(dst.Addr()))
	}
	c, err := gonet.DialContextTCP(ctx, u.Stack, to, protoOf(dst.Addr()))
	if err != nil {
		return nil, err
	}
	return c, nil
}

// ping asks ip for an echo and waits for it.
func (u *ustack) ping(ctx context.Context, ip netip.Addr) error {
	proto := tcpip.TransportProtocolNumber(header.ICMPv4ProtocolNumber)
	msg := make([]byte, 40)
	msg[0] = byte(header.ICMPv4Echo)
	if ip.Is6() {
		proto = header.ICMPv6ProtocolNumber
		msg[0] = byte(header.ICMPv6EchoRequest)
	}
	rand.Read(msg[8:])
	msg[7] = 1 // the number in the sequence
	var wq waiter.Queue
	entry, ready := waiter.NewChannelEntry(waiter.ReadableEvents)
	wq.EventRegister(&entry)
	defer wq.EventUnregister(&entry)
	ep, e := u.NewEndpoint(proto, protoOf(ip), &wq)
	if e != nil {
		return failed(e)
	}
	defer ep.Close()
	to := tcpip.FullAddress{NIC: nic, Addr: tcpip.AddrFromSlice(ip.AsSlice())}
	if e := ep.Connect(to); e != nil {
		return failed(e)
	}
	for deadline := time.Now().Add(time.Second); ; {
		if _, e = ep.Write(bytes.NewReader(msg), tcpip.WriteOptions{}); e == nil {
			break
		}
		// The first packet to a neighbor waits for its address.
		if time.Now().After(deadline) || ctx.Err() != nil {
			return failed(e)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for {
		var got bytes.Buffer
		_, e := ep.Read(&got, tcpip.ReadOptions{})
		switch e.(type) {
		case nil:
			if b := got.Bytes(); len(b) >= len(msg) && bytes.Equal(b[8:len(msg)], msg[8:]) {
				return nil
			}
		case *tcpip.ErrWouldBlock:
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-u.ctx.Done():
				return errOffline
			case <-ready:
			}
		default:
			return failed(e)
		}
	}
}
