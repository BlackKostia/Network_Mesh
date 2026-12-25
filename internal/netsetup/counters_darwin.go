package netsetup

import (
	"encoding/binary"
	"net"
	"strings"
	"unsafe"

	"golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

// Counters reads the traffic of the named adapters.
func Counters(names []string) (out []Counter) {
	rib, err := route.FetchRIB(unix.AF_UNSPEC, unix.NET_RT_IFLIST2, 0)
	if err != nil {
		return nil
	}
	found := map[int]unix.IfData64{}
	for len(rib) >= 4 {
		size := int(binary.NativeEndian.Uint16(rib))
		if size < 4 || size > len(rib) {
			break
		}
		if rib[3] == unix.RTM_IFINFO2 && size >= unix.SizeofIfMsghdr2 {
			var m unix.IfMsghdr2
			copy(unsafe.Slice((*byte)(unsafe.Pointer(&m)), unix.SizeofIfMsghdr2), rib)
			found[int(m.Index)] = m.Data
		}
		rib = rib[size:]
	}
	for _, name := range names {
		i, err := net.InterfaceByName(name)
		if err != nil {
			continue
		}
		if d, ok := found[i.Index]; ok {
			out = append(out, Counter{name, tunnel(name), int64(d.Ibytes), int64(d.Obytes)})
		}
	}
	return out
}

// tunnel reports whether an adapter belongs to a VPN. ZeroTier uses feth.
func tunnel(name string) bool {
	for _, p := range []string{"utun", "ipsec", "ppp", "tun", "tap", "feth"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}
