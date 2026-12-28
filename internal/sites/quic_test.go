package sites

import (
	"encoding/binary"
	"slices"
	"testing"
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
