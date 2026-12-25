package owner

import (
	"encoding/binary"
	"net/netip"
	"os"

	"golang.org/x/sys/unix"
)

const (
	firstUser = 500 // the accounts below belong to the system
	guest     = 201 // except this one
)

// mine reports whether the socket from, which is connected to to, belongs to
// this account or to the system, which gets the proxy settings for programs.
func mine(from, to netip.AddrPort) bool {
	own := os.Getuid()
	if own == 0 {
		return true // for whom root runs the program is unknown
	}
	b, err := unix.SysctlRaw("net.inet.tcp.pcblist_n")
	if err != nil {
		return true
	}
	uid, ok := find(b, from, to)
	return ok && (uid == own || uid < firstUser && uid != guest)
}

// find looks through what netstat reads too: a header, and for each connection
// several records that start with their length and kind. See struct xinpcb_n and
// struct xsocket_n in Apple's bsd/netinet/in_pcb.h and bsd/sys/socketvar.h.
func find(b []byte, from, to netip.AddrPort) (uid int, ok bool) {
	const kindSocket, kindPCB = 0x01, 0x10
	le := binary.LittleEndian
	if len(b) < 4 {
		return 0, false
	}
	found := false
	for i := uint64(le.Uint32(b)); i+8 <= uint64(len(b)); {
		n := uint64(le.Uint32(b[i:]))
		if n < 8 || i+n > uint64(len(b)) {
			break
		}
		r := b[i : i+n]
		switch kind := le.Uint32(r[4:]); {
		case kind == kindPCB && n >= 80:
			port := func(at int) uint16 { return binary.BigEndian.Uint16(r[at:]) }
			ip := func(at int) netip.Addr { return netip.AddrFrom4([4]byte(r[at+12:])) }
			found = netip.AddrPortFrom(ip(64), port(18)) == from && netip.AddrPortFrom(ip(48), port(16)) == to
		case kind == kindSocket && n >= 68 && found:
			return int(le.Uint32(r[64:])), true
		}
		i += (n + 7) &^ 7
	}
	return 0, false
}
