package netsetup

import (
	"bytes"
	"io"
	"net/netip"
	"slices"
	"testing"
)

func TestPassing(t *testing.T) {
	home, self := netip.MustParsePrefix("10.74.0.0/24"), netip.MustParseAddr("10.74.0.1")
	packet := func(proto byte, src, dst string, port uint16, flags byte, size int) []byte {
		b := make([]byte, size)
		b[0], b[9] = 0x45, proto
		copy(b[12:], netip.MustParseAddr(src).AsSlice())
		copy(b[16:], netip.MustParseAddr(dst).AsSlice())
		b[22], b[23], b[33] = byte(port>>8), byte(port), flags
		return b
	}
	const tv, site = "10.74.0.2", "1.1.1.1"
	for _, c := range []struct {
		name                   string
		b                      []byte
		there, answered, name2 bool
	}{
		{"begins", packet(6, tv, site, 443, 2, 60), true, false, false},
		{"says hello", packet(6, tv, site, 443, 24, 300), true, true, true},
		{"only confirms", packet(6, tv, site, 443, 16, 40), true, true, false},
		{"without encryption", packet(6, tv, site, 80, 24, 300), true, true, false},
		{"asks for a name", packet(17, tv, site, 53, 0, 60), true, false, true},
		{"QUIC", packet(17, tv, site, 443, 0, 1200), true, false, true},
		{"a game", packet(17, tv, site, 3074, 0, 100), true, false, false},
		{"to a neighbor", packet(6, tv, "10.74.0.9", 443, 24, 300), false, false, false},
		{"this computer", packet(6, "10.74.0.1", site, 443, 24, 300), false, false, false},
		{"an answer", packet(6, site, tv, 443, 24, 300), false, false, false},
		{"to everybody", packet(17, tv, "255.255.255.255", 53, 0, 60), false, false, false},
		{"to a group", packet(17, tv, "239.255.255.250", 443, 0, 60), false, false, false},
		{"short", packet(6, tv, site, 443, 24, 300)[:19], false, false, false},
		{"cut off", packet(6, tv, site, 443, 24, 300)[:30], true, false, false},
	} {
		src, answered, names := passing(c.b, home, self)
		if src.IsValid() != c.there || answered != c.answered || names != c.name2 {
			t.Errorf("%s: %v %v %v", c.name, src, answered, names)
		}
	}
	part := packet(17, tv, site, 443, 0, 1200)
	part[6] = 0x20
	if src, _, names := passing(part, home, self); !src.IsValid() || names {
		t.Error("a part of a packet")
	}
}

type rwc struct{ io.Reader }

func (rwc) Write(b []byte) (int, error) { return len(b), nil }
func (rwc) Close() error                { return nil }

func TestApart(t *testing.T) {
	var all bytes.Buffer
	f := newFrames(struct {
		io.Reader
		io.Writer
		io.Closer
	}{&all, &all, io.NopCloser(nil)})
	tv := netip.MustParseAddr("10.74.0.2")
	copied := append([]byte{0x45}, make([]byte, 30)...)
	f.Write(deviceMessage(tv, true))
	f.Write([]byte{0x45, 1})
	f.Write(append([]byte{copyMark}, copied...))
	f.Write([]byte{copyMark})
	f.Write([]byte{0x60, 2})
	var devices []netip.Addr
	var packets int
	r := Seen{
		Device: func(ip netip.Addr, answered bool) {
			if answered {
				devices = append(devices, ip)
			}
		},
		Packet: func(b []byte) {
			if bytes.Equal(b, copied) {
				packets++
			}
		},
	}.Apart(newFrames(rwc{&all}))
	b := make([]byte, 100)
	for _, want := range []byte{1, 2} {
		if n, err := r.Read(b); err != nil || n != 2 || b[1] != want {
			t.Fatal(n, err, b[:2])
		}
	}
	if !slices.Equal(devices, []netip.Addr{tv}) || packets != 1 {
		t.Error(devices, packets)
	}
}

func TestOutside(t *testing.T) {
	for a, want := range map[string]bool{"1.1.1.1": true, "198.51.100.9": true, "10.8.0.5": false, "172.16.0.1": false, "192.168.1.1": false,
		"100.64.0.5": false, "169.254.1.1": false, "224.0.0.1": false, "127.0.0.1": false, "2001:db8::1": false} {
		if got := Outside(netip.MustParseAddr(a)); got != want {
			t.Errorf("%s: %v", a, got)
		}
	}
}
