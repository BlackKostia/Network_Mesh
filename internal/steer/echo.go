package steer

import (
	"net/netip"
	"slices"

	"gvisor.dev/gvisor/pkg/tcpip/checksum"
	"gvisor.dev/gvisor/pkg/tcpip/header"
)

// echo answers a ping if somebody behind the address really answers. It takes
// everything of ICMP, which nothing else here handles.
func (s *Steer) echo(b []byte) bool {
	v4 := b[0]>>4 == 4
	var src, dst netip.Addr
	var head int
	var hops uint8
	switch {
	case v4 && header.IPv4(b).IsValid(len(b)):
		ip := header.IPv4(b)
		if ip.Protocol() != uint8(header.ICMPv4ProtocolNumber) {
			return false
		}
		if ip.More() || ip.FragmentOffset() != 0 {
			return true
		}
		b = b[:ip.TotalLength()]
		src, dst, head, hops = netip.AddrFrom4(ip.SourceAddress().As4()), netip.AddrFrom4(ip.DestinationAddress().As4()), int(ip.HeaderLength()), ip.TTL()
	case !v4 && header.IPv6(b).IsValid(len(b)):
		ip := header.IPv6(b)
		if ip.NextHeader() != uint8(header.ICMPv6ProtocolNumber) {
			return false
		}
		b = b[:header.IPv6MinimumSize+int(ip.PayloadLength())]
		src, dst, head, hops = netip.AddrFrom16(ip.SourceAddress().As16()), netip.AddrFrom16(ip.DestinationAddress().As16()), header.IPv6MinimumSize, ip.HopLimit()
	default:
		return false
	}
	icmp := b[head:]
	if len(icmp) < 8 || v4 && icmp[0] != byte(header.ICMPv4Echo) || !v4 && icmp[0] != byte(header.ICMPv6EchoRequest) || s.ping == nil {
		return true
	}
	select {
	case s.pings <- struct{}{}:
	default:
		return true
	}
	b = slices.Clone(b)
	go func() {
		defer func() { <-s.pings }()
		from, passed, err := s.ping(src, dst, b[head+8:], hops)
		if err != nil {
			return
		}
		if passed {
			if v4 {
				s.tun.Write(expired(from, src, b[:min(len(b), head+8)]))
			}
			return
		}
		s.tun.Write(reply(b, head, v4))
	}()
	return true
}

func reply(b []byte, head int, v4 bool) []byte {
	icmp := b[head:]
	icmp[2], icmp[3] = 0, 0
	if v4 {
		ip := header.IPv4(b)
		src, dst := ip.SourceAddress(), ip.DestinationAddress()
		ip.SetSourceAddress(dst) // swapping keeps the header checksum valid
		ip.SetDestinationAddress(src)
		icmp[0] = byte(header.ICMPv4EchoReply)
		header.ICMPv4(icmp).SetChecksum(^checksum.Checksum(icmp, 0))
		return b
	}
	ip := header.IPv6(b)
	src, dst := ip.SourceAddress(), ip.DestinationAddress()
	ip.SetSourceAddress(dst)
	ip.SetDestinationAddress(src)
	icmp[0] = byte(header.ICMPv6EchoReply)
	header.ICMPv6(icmp).SetChecksum(^checksum.Checksum(icmp, header.PseudoHeaderChecksum(header.ICMPv6ProtocolNumber, dst, src, uint16(len(icmp)))))
	return b
}

// expired is what a router says when a packet has no hops left.
func expired(from, to netip.Addr, about []byte) []byte {
	b := make([]byte, header.IPv4MinimumSize+8+len(about))
	ip := header.IPv4(b)
	ip.Encode(&header.IPv4Fields{TotalLength: uint16(len(b)), TTL: 64, Protocol: uint8(header.ICMPv4ProtocolNumber), SrcAddr: address(from), DstAddr: address(to)})
	ip.SetChecksum(^ip.CalculateChecksum())
	icmp := b[header.IPv4MinimumSize:]
	icmp[0] = byte(header.ICMPv4TimeExceeded)
	copy(icmp[8:], about)
	header.ICMPv4(icmp).SetChecksum(^checksum.Checksum(icmp, 0))
	return b
}
