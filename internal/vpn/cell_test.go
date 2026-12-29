package vpn

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"net/netip"
	"testing"
)

// check returns the checksum over a packet's part, which is 0 if it is right.
func check(parts ...[]byte) uint16 {
	s := uint32(0)
	for _, b := range parts {
		for i := 0; i+1 < len(b); i += 2 {
			s += uint32(binary.BigEndian.Uint16(b[i:]))
		}
		if len(b)%2 == 1 {
			s += uint32(b[len(b)-1]) << 8
		}
	}
	for s>>16 != 0 {
		s = s&0xffff + s>>16
	}
	return ^uint16(s)
}

func pseudo(src, dst netip.Addr, proto byte, n int) []byte {
	return append(append(src.AsSlice(), dst.AsSlice()...), 0, proto, byte(n>>8), byte(n))
}

func packet(src, dst netip.Addr, proto byte, body []byte) []byte {
	at := map[byte]int{6: 16, 17: 6, 1: 2, 58: 2}[proto]
	body = bytes.Clone(body)
	body[at], body[at+1] = 0, 0
	sum := check(body)
	if proto != 1 {
		sum = check(pseudo(src, dst, proto, len(body)), body)
	}
	if proto == 17 && sum == 0 {
		sum = 0xffff // 0 says that there is no checksum
	}
	binary.BigEndian.PutUint16(body[at:], sum)
	if src.Is4() {
		h := make([]byte, 20)
		h[0], h[8], h[9] = 0x45, 64, proto
		binary.BigEndian.PutUint16(h[2:], uint16(20+len(body)))
		copy(h[12:], src.AsSlice())
		copy(h[16:], dst.AsSlice())
		binary.BigEndian.PutUint16(h[10:], check(h))
		return append(h, body...)
	}
	h := make([]byte, 40)
	h[0], h[6], h[7] = 0x60, proto, 64
	binary.BigEndian.PutUint16(h[4:], uint16(len(body)))
	copy(h[8:], src.AsSlice())
	copy(h[24:], dst.AsSlice())
	return append(h, body...)
}

func TestCell(t *testing.T) {
	for _, x := range [][3]string{{"10.8.0.2", "10.213.98.7", "1.1.1.1"}, {"fd00:8::2", "fd6e:6d63:656c:6c00::7", "2606:4700::1111"}} {
		own, stand, far := netip.MustParseAddr(x[0]), netip.MustParseAddr(x[1]), netip.MustParseAddr(x[2])
		c := newCelled(nil, map[netip.Addr]netip.Addr{own: stand})
		icmp, kind := byte(1), byte(3)
		if own.Is6() {
			icmp, kind = 58, 1
		}
		for range 500 {
			body := make([]byte, 20+rand.IntN(60))
			for i := range body {
				body[i] = byte(rand.Uint32())
			}
			for _, proto := range []byte{6, 17, icmp} {
				if proto == icmp {
					body[0] = 128 // a question, no error
					if own.Is4() {
						body[0] = 8
					}
				}
				p := packet(stand, far, proto, body)
				rewrite4or6(p, c.out, true)
				if want := packet(own, far, proto, body); !same(p, want, proto) {
					t.Fatalf("out %d: %x, want %x", proto, p, want)
				}
				p = packet(far, own, proto, body)
				rewrite4or6(p, c.in, false)
				if want := packet(far, stand, proto, body); !same(p, want, proto) {
					t.Fatalf("in %d: %x, want %x", proto, p, want)
				}
				// An error message about what this computer has sent, and one that
				// it sends itself.
				wrap := func(q []byte) []byte { return append([]byte{kind, 0, 0, 0, 0, 0, 0, 0}, q...) }
				if proto == 17 {
					continue // its checksum inside stays, as routers leave it
				}
				p = packet(far, own, icmp, wrap(packet(own, far, 6, body)))
				rewrite4or6(p, c.in, false)
				inside := packet(own, far, 6, body)
				in, _ := parseIP(inside)
				swapped := packet(stand, far, 6, body)
				copy(swapped[in.data:], inside[in.data:])
				if want := packet(far, stand, icmp, wrap(swapped)); !same(p, want, icmp) {
					t.Fatalf("error in: %x, want %x", p, want)
				}
				inside = packet(far, stand, 6, body)
				p = packet(stand, far, icmp, wrap(inside))
				rewrite4or6(p, c.out, true)
				swapped = packet(far, own, 6, body)
				copy(swapped[in.data:], inside[in.data:])
				if want := packet(own, far, icmp, wrap(swapped)); !same(p, want, icmp) {
					t.Fatalf("error out: %x, want %x", p, want)
				}
			}
		}
		// What is not from or to the own address stays.
		p := packet(far, far, 6, make([]byte, 20))
		q := bytes.Clone(p)
		if rewrite4or6(q, c.in, false); !bytes.Equal(p, q) {
			t.Error("a foreign packet was changed")
		}
	}
}

// same allows both ways to write the checksum 0.
func same(a, b []byte, proto byte) bool {
	if bytes.Equal(a, b) {
		return true
	}
	h, ok := parseIP(a)
	at := h.data + map[byte]int{6: 16, 17: 6, 1: 2, 58: 2}[proto]
	x, y := bytes.Clone(a), bytes.Clone(b)
	for _, p := range [][]byte{x, y} {
		if ok && (p[at] == 0xff && p[at+1] == 0xff) {
			p[at], p[at+1] = 0, 0
		}
	}
	return bytes.Equal(x, y)
}

func TestCellFragments(t *testing.T) {
	own, stand, far := netip.MustParseAddr("10.8.0.2"), netip.MustParseAddr("10.213.98.7"), netip.MustParseAddr("1.1.1.1")
	c := newCelled(nil, map[netip.Addr]netip.Addr{own: stand})
	p := packet(far, own, 17, []byte("a later part of a packet, no header here"))
	p[7] = 100 // its place in the whole
	p[10], p[11] = 0, 0
	binary.BigEndian.PutUint16(p[10:], check(p[:20]))
	body := bytes.Clone(p[20:])
	rewrite4or6(p, c.in, false)
	if !bytes.Equal(p[20:], body) || check(p[:20]) != 0 || netip.AddrFrom4([4]byte(p[16:20])) != stand {
		t.Errorf("%x", p)
	}
	// IPv4 UDP without a checksum keeps going without.
	p = packet(far, own, 17, make([]byte, 12))
	p[26], p[27] = 0, 0
	if rewrite4or6(p, c.in, false); p[26]|p[27] != 0 {
		t.Error("a checksum appeared")
	}
}

// Nothing that a server sends may stop the program.
func FuzzCell(f *testing.F) {
	own, stand := netip.MustParseAddr("10.8.0.2"), netip.MustParseAddr("10.213.98.7")
	own6, stand6 := netip.MustParseAddr("fd00:8::2"), netip.MustParseAddr("fd6e::7")
	c := newCelled(nil, map[netip.Addr]netip.Addr{own: stand, own6: stand6})
	f.Add(packet(own, own, 1, append([]byte{3, 0, 0, 0, 0, 0, 0, 0}, packet(own, own, 6, make([]byte, 20))...)))
	f.Add(packet(own6, own6, 58, append([]byte{1, 0, 0, 0, 0, 0, 0, 0}, packet(own6, own6, 6, make([]byte, 20))...)))
	for _, next := range []byte{0, 43, 44, 60} {
		p := packet(own6, own6, 6, make([]byte, 40))
		p[6], p[40], p[41] = next, 6, 0
		f.Add(p)
	}
	f.Fuzz(func(t *testing.T, p []byte) {
		n := len(p)
		rewrite4or6(p, c.in, false)
		rewrite4or6(p, c.out, true)
		if len(p) != n {
			t.Fail()
		}
	})
}

func TestStandIn(t *testing.T) {
	own := netip.MustParseAddr("10.8.0.2")
	a := standIn("home", own, func(netip.Addr) bool { return false })
	if !standIns4.Contains(a) || a != standIn("home", own, func(netip.Addr) bool { return false }) {
		t.Error(a)
	}
	if b := standIn("home", own, func(x netip.Addr) bool { return x == a }); b == a || !standIns4.Contains(b) {
		t.Error(b)
	}
	if b := standIn("home", own, func(netip.Addr) bool { return true }); b.IsValid() {
		t.Error(b)
	}
}
