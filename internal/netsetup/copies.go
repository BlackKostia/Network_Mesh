package netsetup

import (
	"encoding/binary"
	"io"
	"net/netip"
	"slices"
)

// Devices that Windows itself passes on to the router never come to the app. So the
// service tells it which ones there are, and gives it copies of the packets
// that can name a site (ports 53 and 443), for as long as the app asks for them.

// copyMark starts what is no packet of the adapter. Such a one starts with the
// version of IP, 4 or 6.
const copyMark = 2

// Seen is told about devices at home that Windows passes on by itself.
type Seen struct {
	// Device says that one is there. answered means that somebody outside
	// answers it.
	Device func(ip netip.Addr, answered bool)
	// Packet takes a copy.
	Packet func(b []byte)
}

// Apart takes those messages out of what comes from the adapter.
func (s Seen) Apart(c io.ReadWriteCloser) io.ReadWriteCloser { return &apart{c, s} }

type apart struct {
	io.ReadWriteCloser
	seen Seen
}

func (a *apart) Read(b []byte) (int, error) {
	for {
		n, err := a.ReadWriteCloser.Read(b)
		if err != nil || n == 0 || b[0] != copyMark {
			return n, err
		}
		switch {
		case n == 6:
			a.seen.Device(netip.AddrFrom4([4]byte(b[1:5])), b[5] != 0)
		case n > 20:
			a.seen.Packet(b[1:n])
		}
	}
}

func deviceMessage(ip netip.Addr, answered bool) []byte {
	b := append([]byte{copyMark}, ip.AsSlice()...)
	if answered {
		return append(b, 1)
	}
	return append(b, 0)
}

var carriers = netip.MustParsePrefix("100.64.0.0/10")

// Outside reports whether an address can only be in the internet. Others may
// belong to a VPN, and a route of ours would take them away from it.
func Outside(a netip.Addr) bool {
	return a.Is4() && a.IsGlobalUnicast() && !a.IsPrivate() && !carriers.Contains(a)
}

// passing looks at a packet of IPv4 that the card has got. src is invalid unless a
// device at home sends it to somewhere else. names means that it can name a site.
func passing(b []byte, home netip.Prefix, self netip.Addr) (src netip.Addr, answered, names bool) {
	if len(b) < 20 || b[0]>>4 != 4 {
		return netip.Addr{}, false, false
	}
	from, to := netip.AddrFrom4([4]byte(b[12:16])), netip.AddrFrom4([4]byte(b[16:20]))
	if from == self || !home.Contains(from) || home.Contains(to) || !to.IsGlobalUnicast() {
		return netip.Addr{}, false, false
	}
	head := int(b[0]&15) * 4
	if head < 20 || len(b) < head+8 || binary.BigEndian.Uint16(b[6:])&0x3fff != 0 { // a part
		return from, false, false
	}
	port := binary.BigEndian.Uint16(b[head+2:])
	switch b[9] {
	case 6:
		if len(b) < head+20 {
			break
		}
		const syn, rst, ack = 2, 4, 16
		// Most of what a device sends are bare answers.
		return from, b[head+13]&(syn|rst|ack) == ack, port == 443 && len(b) > 60
	case 17:
		return from, false, port == 53 || port == 443
	}
	return from, false, false
}

// wanted keeps what may be asked for: devices of this network.
func wantedCopies(l []netip.Addr, home netip.Prefix) (out []netip.Addr) {
	for _, a := range l {
		if home.Contains(a) && !slices.Contains(out, a) && len(out) < 200 {
			out = append(out, a)
		}
	}
	return out
}
