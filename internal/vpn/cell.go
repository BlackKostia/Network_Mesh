package vpn

import (
	"encoding/binary"
	"hash/fnv"
	"net/netip"

	"golang.zx2c4.com/wireguard/tun"
)

// Two VPNs can give this computer the same address, but Windows lets only one
// adapter have it. The second then runs in a cell: its adapter gets a stand-in
// address, and every packet is rewritten on its way, so that the VPN sees the
// address that it has given.

// standIns are where the stand-ins come from. They leave this computer never.
var (
	standIns4 = netip.MustParsePrefix("10.213.98.0/24")
	standIns6 = netip.MustParsePrefix("fd6e:6d63:656c:6c00::/64")
)

// standIn picks an address for the adapter in place of own, always the same one
// for a connection unless something else uses it.
func standIn(name string, own netip.Addr, used func(netip.Addr) bool) netip.Addr {
	h := fnv.New32a()
	h.Write([]byte(name + " " + own.String()))
	n := h.Sum32()
	for range 254 {
		var a netip.Addr
		if own.Is4() {
			b := standIns4.Addr().As4()
			b[3] = byte(1 + n%254)
			a = netip.AddrFrom4(b)
		} else {
			b := standIns6.Addr().As16()
			binary.BigEndian.PutUint32(b[12:], 1+n%254)
			a = netip.AddrFrom16(b)
		}
		if !used(a) {
			return a
		}
		n++
	}
	return netip.Addr{}
}

// celled is a tunnel adapter whose addresses are rewritten.
type celled struct {
	tun.Device
	out, in map[netip.Addr]netip.Addr // stand-in to own, own to stand-in
}

func newCelled(d tun.Device, standInOf map[netip.Addr]netip.Addr) *celled {
	c := &celled{Device: d, in: standInOf, out: map[netip.Addr]netip.Addr{}}
	for own, s := range standInOf {
		c.out[s] = own
	}
	return c
}

func (c *celled) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	n, err := c.Device.Read(bufs, sizes, offset)
	for i := range n {
		rewrite4or6(bufs[i][offset:offset+sizes[i]], c.out, true)
	}
	return n, err
}

func (c *celled) Write(bufs [][]byte, offset int) (int, error) {
	for _, b := range bufs {
		rewrite4or6(b[offset:], c.in, false)
	}
	return c.Device.Write(bufs, offset)
}

// rewrite4or6 replaces the source (or the destination) of a packet by what the
// list says and mends its checksums.
func rewrite4or6(p []byte, list map[netip.Addr]netip.Addr, source bool) {
	h, ok := parseIP(p)
	if !ok {
		return
	}
	at := h.dst
	if source {
		at = h.src
	}
	var sum fix // what changes in the checksum of the part behind the header
	if now, ok := swap(p[at:at+h.size], list); ok {
		sum.add(now)
		if h.size == 4 {
			mend(p[10:12], now)
		}
	}
	if h.first && (h.proto == 1 || h.proto == 58) {
		icmpError(p[h.data:], h.proto == 58, list, source, sum)
		return
	}
	if !h.first || len(sum) == 0 {
		return
	}
	switch b := p[h.data:]; h.proto {
	case 6:
		if len(b) >= 18 {
			mend(b[16:18], sum)
		}
	case 17, 136:
		if len(b) >= 8 && (h.size == 16 || b[6]|b[7] != 0) { // IPv4 may go without
			mend(b[6:8], sum)
			if b[6]|b[7] == 0 {
				b[6], b[7] = 0xff, 0xff
			}
		}
	}
}

// icmpError mends an ICMP packet. An error message has inside the beginning of
// the packet that it is about, whose addresses are the other way round.
func icmpError(b []byte, v6 bool, list map[netip.Addr]netip.Addr, source bool, outer fix) {
	if len(b) < 4 {
		return
	}
	var sum fix
	if v6 {
		sum = outer // only here the addresses count for the checksum
	}
	isError := !v6 && (b[0] == 3 || b[0] == 11 || b[0] == 12) || v6 && b[0] < 128
	if isError && len(b) > 8 {
		in := b[8:]
		if h, ok := parseIP(in); ok && (h.size == 16) == v6 {
			at := h.src
			if source {
				at = h.dst
			}
			if now, ok := swap(in[at:at+h.size], list); ok {
				sum.add(now)
				if !v6 {
					was := [2]byte(in[10:12])
					mend(in[10:12], now)
					sum = append(sum, pair{binary.BigEndian.Uint16(was[:]), binary.BigEndian.Uint16(in[10:12])})
				}
			}
		}
	}
	if len(sum) > 0 {
		mend(b[2:4], sum)
	}
}

type header struct {
	src, dst, size, data int
	proto                byte
	first                bool // the packet is whole or the first part of one
}

func parseIP(p []byte) (h header, ok bool) {
	if len(p) < 20 {
		return h, false
	}
	switch p[0] >> 4 {
	case 4:
		h = header{src: 12, dst: 16, size: 4, data: int(p[0]&15) * 4, proto: p[9], first: binary.BigEndian.Uint16(p[6:])&0x1fff == 0}
		return h, h.data >= 20 && h.data <= len(p)
	case 6:
		if len(p) < 40 {
			return h, false
		}
		h = header{src: 8, dst: 24, size: 16, data: 40, proto: p[6], first: true}
		for {
			b := p[h.data:]
			switch {
			case h.proto != 0 && h.proto != 43 && h.proto != 44 && h.proto != 60:
				return h, true
			case len(b) < 8:
				h.first = false // cut off, the addresses are there all the same
				return h, true
			}
			n := 8
			if h.proto == 44 {
				if binary.BigEndian.Uint16(b[2:])&0xfff8 != 0 {
					h.first = false
					return h, true
				}
			} else {
				n = (int(b[1]) + 1) * 8
			}
			if h.proto = b[0]; n > len(b) {
				h.first = false
				return h, true
			}
			h.data += n
		}
	}
	return h, false
}

type pair struct{ was, now uint16 }

// fix is a list of changed 16-bit words.
type fix []pair

func (f *fix) add(g fix) { *f = append(*f, g...) }

// swap replaces an address if the list has another for it.
func swap(b []byte, list map[netip.Addr]netip.Addr) (fix, bool) {
	was, _ := netip.AddrFromSlice(b)
	now, ok := list[was]
	if !ok {
		return nil, false
	}
	var f fix
	for i, n := 0, now.AsSlice(); i < len(b); i += 2 {
		f = append(f, pair{binary.BigEndian.Uint16(b[i:]), binary.BigEndian.Uint16(n[i:])})
	}
	copy(b, now.AsSlice())
	return f, true
}

// mend changes a checksum by what has changed in the data (RFC 1624).
func mend(sum []byte, f fix) {
	s := uint32(^binary.BigEndian.Uint16(sum))
	for _, x := range f {
		s += uint32(^x.was) + uint32(x.now)
	}
	for s>>16 != 0 {
		s = s&0xffff + s>>16
	}
	binary.BigEndian.PutUint16(sum, ^uint16(s))
}
