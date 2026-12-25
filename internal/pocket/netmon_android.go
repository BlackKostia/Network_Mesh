package pocket

import (
	"net"
	"net/netip"

	"tailscale.com/net/netmon"
)

// Android does not let an app ask the kernel about interfaces. The app's Kotlin
// side tells about them, and Tailscale asks here.
func init() {
	netmon.RegisterInterfaceGetter(func() (out []netmon.Interface, err error) {
		for _, i := range phone.get().Interfaces {
			addrs := []net.Addr{}
			for _, a := range i.Addrs {
				if p, err := netip.ParsePrefix(a); err == nil {
					addrs = append(addrs, &net.IPNet{IP: p.Addr().WithZone("").AsSlice(), Mask: net.CIDRMask(p.Bits(), p.Addr().BitLen())})
				}
			}
			out = append(out, netmon.Interface{
				Interface: &net.Interface{Index: i.Index, MTU: i.MTU, Name: i.Name, Flags: net.Flags(i.Flags)},
				AltAddrs:  addrs,
			})
		}
		return out, nil
	})
}

func adopt(s System) { netmon.UpdateLastKnownDefaultRouteInterface(s.Default) }
