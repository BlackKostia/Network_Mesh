// Package sites finds the names of the sites that devices at home open, and
// keeps the list of them. It reads only what is not encrypted: the question for
// the address of a site, and the name at the beginning of a connection.
package sites

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"slices"
	"strings"
)

// Clean brings a name to the form of the list. It returns "" for what is no
// site, such as an address or a device at home.
func Clean(name string) string {
	name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	if len(name) > 253 || !strings.Contains(name, ".") {
		return ""
	}
	if _, err := netip.ParseAddr(name); err == nil {
		return ""
	}
	labels := strings.Split(name, ".")
	for _, l := range labels {
		if l == "" || len(l) > 63 || strings.ContainsFunc(l, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_')
		}) {
			return ""
		}
	}
	switch labels[len(labels)-1] {
	case "arpa", "local", "lan", "home", "internal", "localdomain", "test", "invalid", "localhost":
		return ""
	}
	// Services are asked for with names such as _dns.resolver.arpa. The other
	// two are not opened by anybody: a sign for Firefox, and what a hidden name
	// is covered with.
	if labels[0][0] == '_' || name == "use-application-dns.net" || name == "cloudflare-ech.com" {
		return ""
	}
	return strings.TrimPrefix(name, "www.")
}

// Question returns the site that a question of DNS is about.
func Question(b []byte) string {
	if len(b) < 17 || b[2]&0xf8 != 0 || binary.BigEndian.Uint16(b[4:]) != 1 {
		return "" // an answer, or not DNS
	}
	var labels []string
	b = b[12:]
	for len(b) > 0 && b[0] != 0 {
		n := int(b[0])
		if n > 63 || len(b) < n+1 {
			return ""
		}
		labels = append(labels, string(b[1:n+1]))
		b = b[n+1:]
	}
	if len(b) < 5 {
		return ""
	}
	if t := binary.BigEndian.Uint16(b[1:]); t != 1 && t != 28 && t != 65 { // A, AAAA, HTTPS
		return ""
	}
	return Clean(strings.Join(labels, "."))
}

// maxHello is more than any browser sends before the name.
const maxHello = 16 << 10

// maxParts is into how many pieces one may be cut.
const maxParts = 64

// Hello reads the beginning of one connection until it has the name.
type Hello struct {
	buf   []byte
	parts []part // of QUIC, which may come in any order
	size  int    // of parts
	conn  []byte // the first name of the QUIC connection
	keys  *quicKeys
	tries int
}

type part struct {
	at uint64
	b  []byte
}

// TCP takes the next bytes that the device sends. done means that no more are
// needed.
func (h *Hello) TCP(b []byte) (name string, done bool) {
	h.buf = append(h.buf, b[:min(len(b), maxHello-len(h.buf))]...)
	var hello []byte
	rest := h.buf
	for len(rest) >= 5 {
		if rest[0] != 22 || rest[1] != 3 {
			return "", true
		}
		n := int(binary.BigEndian.Uint16(rest[3:]))
		hello = append(hello, rest[5:min(5+n, len(rest))]...)
		rest = rest[min(5+n, len(rest)):]
	}
	if len(h.buf) > 0 && h.buf[0] != 22 {
		return "", true
	}
	name, done = serverName(hello)
	return name, done || len(h.buf) >= maxHello
}

// serverName finds the name in the first message of TLS. done is false while
// some of it is missing.
func serverName(b []byte) (string, bool) {
	if len(b) < 4 {
		return "", false
	}
	if b[0] != 1 {
		return "", true
	}
	size := int(b[1])<<16 | int(b[2])<<8 | int(b[3])
	whole := len(b) >= 4+size
	b = b[4:min(len(b), 4+size)]
	skip := func(width int) bool { // a field with its length before it
		if len(b) < width {
			return false
		}
		n := 0
		for _, x := range b[:width] {
			n = n<<8 | int(x)
		}
		if len(b) < width+n {
			return false
		}
		b = b[width+n:]
		return true
	}
	if len(b) < 34 {
		return "", whole
	}
	b = b[34:]
	if !skip(1) || !skip(2) || !skip(1) || len(b) < 2 {
		return "", whole
	}
	b = b[2:]
	for len(b) >= 4 {
		kind, n := binary.BigEndian.Uint16(b), int(binary.BigEndian.Uint16(b[2:]))
		if len(b) < 4+n {
			return "", whole
		}
		if x := b[4 : 4+n]; kind == 0 {
			if len(x) < 5 || x[2] != 0 {
				return "", true
			}
			l := int(binary.BigEndian.Uint16(x[3:]))
			if len(x) < 5+l {
				return "", true
			}
			return Clean(string(x[5 : 5+l])), true
		}
		b = b[4+n:]
	}
	return "", whole
}

// The first packets of QUIC are only covered with a key that everybody can
// compute (RFC 9001, section 5.2).
var quicSalt, _ = hex.DecodeString("38762cf7f55934b34d179ae6a4c80cadccbb7f0a")

type quicKeys struct {
	aead cipher.AEAD
	iv   []byte
	head cipher.Block
}

func expand(secret []byte, label string, n int) []byte {
	info := append([]byte{byte(n >> 8), byte(n), byte(len("tls13 " + label))}, "tls13 "+label+"\x00"...)
	out, _ := hkdf.Expand(sha256.New, secret, string(info), n)
	return out
}

func newQUICKeys(conn []byte) *quicKeys {
	first, err := hkdf.Extract(sha256.New, conn, quicSalt)
	if err != nil {
		return nil
	}
	client := expand(first, "client in", 32)
	block, err := aes.NewCipher(expand(client, "quic key", 16))
	if err != nil {
		return nil
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil
	}
	head, err := aes.NewCipher(expand(client, "quic hp", 16))
	if err != nil {
		return nil
	}
	return &quicKeys{aead, expand(client, "quic iv", 12), head}
}

func varint(b []byte) (uint64, []byte, bool) {
	if len(b) == 0 {
		return 0, nil, false
	}
	n := 1 << (b[0] >> 6)
	if len(b) < n {
		return 0, nil, false
	}
	v := uint64(b[0] & 0x3f)
	for _, x := range b[1:n] {
		v = v<<8 | uint64(x)
	}
	return v, b[n:], true
}

// QUIC takes the next packet that the device sends.
func (h *Hello) QUIC(b []byte) (name string, done bool) {
	if h.tries++; h.tries > 12 {
		return "", true
	}
	for len(b) > 0 {
		text, rest, ok := h.open(b)
		if !ok {
			return "", h.keys == nil // not the beginning of a connection
		}
		h.frames(text)
		b = rest
	}
	slices.SortFunc(h.parts, func(a, b part) int { return int(int64(a.at) - int64(b.at)) })
	var hello []byte
	for _, p := range h.parts {
		if end := uint64(len(hello)); p.at <= end && p.at+uint64(len(p.b)) > end {
			hello = append(hello, p.b[end-p.at:]...)
		}
	}
	name, done = serverName(hello)
	return name, done || h.size >= maxHello
}

// open uncovers one packet, and returns those that follow it.
func (h *Hello) open(b []byte) (text, rest []byte, ok bool) {
	if len(b) < 7 || b[0]&0xf0 != 0xc0 || binary.BigEndian.Uint32(b[1:]) != 1 {
		return nil, nil, false
	}
	p := b[5:]
	n := int(p[0])
	if n > 20 || len(p) < n+2 {
		return nil, nil, false
	}
	conn := p[1 : 1+n]
	p = p[1+n:]
	if n = int(p[0]); len(p) < n+1 {
		return nil, nil, false
	}
	token, p, ok := varint(p[1+n:])
	if !ok || uint64(len(p)) < token {
		return nil, nil, false
	}
	size, p, ok := varint(p[token:])
	if !ok || uint64(len(p)) < size || size < 20 {
		return nil, nil, false
	}
	if h.keys == nil || !slices.Equal(h.conn, conn) {
		keys := newQUICKeys(conn)
		if keys == nil {
			return nil, nil, false
		}
		// After the first answer the server's name of the connection takes the
		// place of this one, but the keys stay.
		if h.keys == nil {
			h.keys, h.conn = keys, slices.Clone(conn)
		}
	}
	at := len(b) - len(p)
	packet := slices.Clone(b[:at+int(size)])
	var mask [16]byte
	h.keys.head.Encrypt(mask[:], packet[at+4:at+20])
	packet[0] ^= mask[0] & 0x0f
	width := int(packet[0]&3) + 1
	nonce, number := slices.Clone(h.keys.iv), uint32(0)
	for i := range width {
		packet[at+i] ^= mask[1+i]
		number = number<<8 | uint32(packet[at+i])
	}
	for i := range 4 {
		nonce[8+i] ^= byte(number >> (24 - 8*i))
	}
	text, err := h.keys.aead.Open(nil, nonce, packet[at+width:], packet[:at+width])
	return text, p[size:], err == nil
}

func (h *Hello) frames(b []byte) {
	for len(b) > 0 {
		kind := b[0]
		b = b[1:]
		if kind == 0 || kind == 1 { // filling, or a sign of life
			continue
		}
		if kind != 6 {
			return // the name comes in no other kind
		}
		at, p, ok := varint(b)
		if !ok {
			return
		}
		n, p, ok := varint(p)
		if !ok || uint64(len(p)) < n || at+n > maxHello || h.size+int(n) > maxHello {
			return
		}
		b = p[n:]
		if n == 0 || slices.ContainsFunc(h.parts, func(x part) bool { return x.at <= at && x.at+uint64(len(x.b)) >= at+n }) {
			continue // empty, or sent again
		}
		if len(h.parts) >= maxParts {
			return
		}
		h.parts, h.size = append(h.parts, part{at, slices.Clone(p[:n])}), h.size+int(n)
	}
}
