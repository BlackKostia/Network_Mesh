package pocket

import (
	"bufio"
	"encoding/hex"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
)

// ProcOwner finds the user of a connection in the lists of the kernel, or -1.
// Android up to 9 lets programs read them, and has no other way.
func ProcOwner(proto string, src, dst netip.AddrPort) int {
	uid := -1
	for _, file := range []string{proto, proto + "6"} {
		f, err := os.Open("/proc/net/" + file)
		if err != nil {
			continue
		}
		s := bufio.NewScanner(f)
		for s.Scan() {
			w := strings.Fields(s.Text())
			if len(w) < 8 {
				continue
			}
			local, ok1 := procAddr(w[1])
			remote, ok2 := procAddr(w[2])
			id, err := strconv.Atoi(w[7])
			if !ok1 || !ok2 || err != nil || local.Port() != src.Port() {
				continue
			}
			mine := local.Addr() == src.Addr()
			if mine && remote == dst {
				f.Close()
				return id
			}
			// A UDP program may talk to many without saying so before.
			if proto == "udp" && (mine || local.Addr().IsUnspecified()) && remote.Port() == 0 {
				uid = id
			}
		}
		f.Close()
	}
	return uid
}

// procAddr reads "0100007F:0050": words of four bytes in the order of the
// processor, which is little-endian on every Android.
func procAddr(s string) (netip.AddrPort, bool) {
	host, port, _ := strings.Cut(s, ":")
	b, err := hex.DecodeString(host)
	p, err2 := strconv.ParseUint(port, 16, 16)
	if err != nil || err2 != nil || len(b)%4 != 0 {
		return netip.AddrPort{}, false
	}
	for i := 0; i < len(b); i += 4 {
		slices.Reverse(b[i : i+4])
	}
	ip, ok := netip.AddrFromSlice(b)
	return netip.AddrPortFrom(ip.Unmap(), uint16(p)), ok
}
