package sites

import (
	"encoding/binary"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func packet(proto byte, port uint16, seq uint32, data []byte) []byte {
	var p []byte
	if proto == 17 {
		p = binary.BigEndian.AppendUint16([]byte{0x9c, 0x40}, port)
		p = binary.BigEndian.AppendUint16(p, uint16(8+len(data)))
		p = append(p, 0, 0)
	} else {
		p = binary.BigEndian.AppendUint16([]byte{0x9c, 0x40}, port)
		p = binary.BigEndian.AppendUint32(p, seq)
		p = append(p, 0, 0, 0, 0, 0x50, 0x18, 1, 0, 0, 0, 0, 0)
	}
	p = append(p, data...)
	b := binary.BigEndian.AppendUint16([]byte{0x45, 0}, uint16(20+len(p)))
	b = append(b, 0, 0, 0x40, 0, 64, proto, 0, 0, 192, 168, 1, 5, 203, 0, 113, 1)
	return append(b, p...)
}

func TestTap(t *testing.T) {
	var x Tap
	now := time.Now()
	is := func(b []byte, want string) {
		t.Helper()
		if got := x.Packet(b, now); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	is(packet(17, 53, 0, question(t, "roblox.com.", dnsmessage.TypeA, false)), "roblox.com")
	hello := firstBytes(t, "www.youtube.com")
	is(packet(6, 443, 1000, hello[:100]), "")
	is(packet(6, 443, 1000, hello[:100]), "") // sent again
	is(packet(6, 443, 1100, hello[100:]), "youtube.com")
	is(packet(6, 443, 1000, hello), "") // it has been read
	now = now.Add(time.Minute)
	is(packet(6, 443, 9000, hello), "youtube.com")
	is(packet(17, 443, 0, cover([]byte{1, 2, 3, 4, 5, 6, 7, 8}, 0, crypto(0, firstBytes(t, "tiktok.com")[5:]))), "tiktok.com")
	b := packet(6, 443, 1, hello)
	for i := range b {
		new(Tap).Packet(b[:i], now)
	}
	for i := range maxFlows * 2 {
		b := packet(6, 443, 1, hello[:50])
		binary.BigEndian.PutUint16(b[20:], uint16(i))
		b[15] = byte(i >> 16)
		x.Packet(b, now)
	}
	if len(x.flows) > maxFlows {
		t.Error(len(x.flows))
	}
}
