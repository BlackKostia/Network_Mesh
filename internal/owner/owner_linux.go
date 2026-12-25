package owner

import (
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// mine reports whether the socket from, which is connected to to, belongs to
// this account or to root.
func mine(from, to netip.AddrPort) bool {
	own := os.Getuid()
	if own == 0 {
		return true // for whom root runs the program is unknown
	}
	read := false
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		read = true
		if uid, ok := find(string(b), from, to); ok {
			return uid == own || uid == 0
		}
	}
	return !read
}

func find(table string, from, to netip.AddrPort) (uid int, ok bool) {
	for line := range strings.Lines(table) {
		f := strings.Fields(line)
		// A socket without an inode has no owner any more, and shows root.
		if len(f) < 10 || f[9] == "0" || parse(f[1]) != from || parse(f[2]) != to {
			continue
		}
		if uid, err := strconv.Atoi(f[7]); err == nil {
			return uid, true
		}
	}
	return 0, false
}

// parse reads an address of the table. Its words have the byte order of the
// processor, the port is an ordinary number.
func parse(s string) netip.AddrPort {
	host, port, _ := strings.Cut(s, ":")
	b, err := hex.DecodeString(host)
	p, perr := strconv.ParseUint(port, 16, 16)
	if err != nil || perr != nil || len(b)%4 != 0 {
		return netip.AddrPort{}
	}
	for i := 0; i < len(b); i += 4 {
		binary.NativeEndian.PutUint32(b[i:], binary.BigEndian.Uint32(b[i:]))
	}
	ip, _ := netip.AddrFromSlice(b)
	return netip.AddrPortFrom(ip.Unmap(), uint16(p))
}
