package sites

import (
	"encoding/binary"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func vint(n int) []byte { return binary.BigEndian.AppendUint16(nil, uint16(n)|0x4000) }

// cover builds a first packet of QUIC the way a browser does.
func cover(conn []byte, number uint32, frames []byte) []byte {
	k := newQUICKeys(conn)
	if len(frames) < 1100 {
		frames = append(frames, make([]byte, 1100-len(frames))...)
	}
	head := append([]byte{0xc3, 0, 0, 0, 1, byte(len(conn))}, conn...)
	head = append(head, 0, 0) // no name of the device's side, no token
	head = append(head, vint(4+len(frames)+16)...)
	at := len(head)
	head = binary.BigEndian.AppendUint32(head, number)
	nonce := slices.Clone(k.iv)
	for i := range 4 {
		nonce[8+i] ^= byte(number >> (24 - 8*i))
	}
	b := append(slices.Clone(head), k.aead.Seal(nil, nonce, frames, head)...)
	var mask [16]byte
	k.head.Encrypt(mask[:], b[at+4:at+20])
	b[0] ^= mask[0] & 0x0f
	for i := range 4 {
		b[at+i] ^= mask[1+i]
	}
	return b
}

func crypto(at int, b []byte) []byte {
	return append(append(append([]byte{6}, vint(at)...), vint(len(b))...), b...)
}

func TestQUIC(t *testing.T) {
	hello := firstBytes(t, "www.tiktok.com")[5:]
	conn := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	var h Hello
	if got, done := h.QUIC(cover(conn, 0, crypto(0, hello))); got != "tiktok.com" || !done {
		t.Errorf("%q %v", got, done)
	}
	// Chrome sends the pieces in a mixed order, in two packets.
	h = Hello{}
	cut := len(hello) / 3
	first := cover(conn, 0, append(crypto(2*cut, hello[2*cut:]), 1))
	second := cover(conn, 1, append(crypto(cut, hello[cut:2*cut]), crypto(0, hello[:cut])...))
	if got, done := h.QUIC(first); got != "" || done {
		t.Errorf("%q %v", got, done)
	}
	if got, done := h.QUIC(second); got != "tiktok.com" || !done {
		t.Errorf("%q %v", got, done)
	}
	if got, done := new(Hello).QUIC([]byte("something else")); got != "" || !done {
		t.Errorf("%q %v", got, done)
	}
	for i := range first {
		new(Hello).QUIC(first[:i])
	}
}

type sink struct {
	net.Conn
	n int
}

func (s *sink) Write(b []byte) (int, error) { s.n += len(b); return len(b), nil }

type packetSink struct{ net.PacketConn }

func (packetSink) WriteTo(b []byte, _ net.Addr) (int, error) { return len(b), nil }

func TestConns(t *testing.T) {
	var got []string
	found := func(s string) { got = append(got, s) }
	out := &sink{}
	c := Conn(out, found)
	hello := firstBytes(t, "films.example")
	c.Write(hello[:100])
	c.Write(hello[100:])
	c.Write(hello) // later data is not looked at
	if out.n != 2*len(hello) {
		t.Errorf("%d bytes went on", out.n)
	}
	p := PacketConn(packetSink{}, found)
	to := func(port int) net.Addr { return &net.UDPAddr{IP: net.IPv4(203, 0, 113, 1), Port: port} }
	first := cover([]byte{1, 2, 3, 4, 5, 6, 7, 8}, 0, crypto(0, firstBytes(t, "video.example")[5:]))
	p.WriteTo(first, to(443))
	p.WriteTo(first, to(443))
	p.WriteTo(first, to(5000))
	p.WriteTo(question(t, "asked.example.", dnsmessage.TypeA, false), to(53))
	if want := []string{"films.example", "video.example", "asked.example"}; !slices.Equal(got, want) {
		t.Errorf("%q, not %q", got, want)
	}
}

// TestTapMemory has one device begin more connections than it may.
func TestTapMemory(t *testing.T) {
	var tap Tap
	now := time.Now()
	packet := func(src byte, port int, data []byte) []byte {
		b := make([]byte, 40, 40+len(data))
		b[0], b[9], b[32] = 0x45, 6, 5<<4
		copy(b[12:], []byte{192, 168, 1, src, 1, 1, 1, 1})
		binary.BigEndian.PutUint16(b[20:], uint16(port))
		binary.BigEndian.PutUint16(b[22:], 443)
		b = append(b, data...)
		binary.BigEndian.PutUint16(b[2:], uint16(len(b)))
		return b
	}
	for port := range 5000 {
		tap.Packet(packet(5, port, []byte{22, 3, 1, 64, 0}), now)
	}
	if len(tap.flows) != maxOpenOf || tap.all != maxOpenOf {
		t.Errorf("%d flows, %d open", len(tap.flows), tap.all)
	}
	tap.Packet(packet(6, 1, []byte{22, 3, 1, 64, 0}), now)
	if tap.open[netip.MustParseAddr("192.168.1.6")] != 1 {
		t.Error("another device has no place")
	}
	now = now.Add(time.Minute)
	tap.Packet(packet(5, 1, []byte{22, 3, 1, 64, 0}), now)
	tap.Packet(packet(5, 6000, []byte{22, 3, 1, 64, 0}), now)
	if tap.all > maxOpenOf+1 || tap.open[netip.MustParseAddr("192.168.1.5")] < 1 {
		t.Errorf("%d open", tap.all)
	}

	var h Hello
	many := []byte{}
	for range 1000 {
		many = append(many, 6, 0, 0) // empty
	}
	for i := range 200 {
		many = append(many, 6, 0x40|byte(i>>8), byte(i), 1, 'x') // sent again below
	}
	h.frames(many)
	h.frames(many)
	if len(h.parts) > maxParts || h.size > maxParts {
		t.Errorf("%d parts, %d bytes", len(h.parts), h.size)
	}
}
