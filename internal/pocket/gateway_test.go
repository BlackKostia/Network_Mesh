package pocket

import (
	"net"
	"net/netip"
	"testing"
	"time"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
)

// Only routes whose gateway has addresses of their own kind are used.
func TestStrangeGateway(t *testing.T) {
	u, err := newUstack(1500, net.HardwareAddr{2, 0, 0, 0, 0, 1})
	if err != nil {
		t.Fatal(err)
	}
	defer u.shut()
	through := func(dst, via string) route {
		return route{netip.MustParsePrefix(dst), netip.MustParseAddr(via)}
	}
	if err := u.setup([]netip.Prefix{netip.MustParsePrefix("10.0.0.2/24"), netip.MustParsePrefix("fd00::2/64")}, []route{
		through("fd01::/64", "10.0.0.1"), through("10.1.0.0/24", "fd00::1"), through("10.2.0.0/24", "10.0.0.1"), through("fd02::/64", "fd00::1"),
	}); err != nil {
		t.Fatal(err)
	}
	if n := len(u.GetRouteTable()); n != 2 {
		t.Errorf("%d routes, want the two with a gateway of their own kind", n)
	}
	for to, proto := range map[string]tcpip.NetworkProtocolNumber{"fd01::5": ipv6.ProtocolNumber, "10.1.0.5": ipv4.ProtocolNumber, "fd02::5": ipv6.ProtocolNumber, "10.2.0.5": ipv4.ProtocolNumber} {
		c, err := gonet.DialUDP(u.Stack, nil, &tcpip.FullAddress{NIC: nic, Addr: tcpip.AddrFromSlice(netip.MustParseAddr(to).AsSlice()), Port: 9}, proto)
		if err == nil {
			c.Write([]byte("x"))
			defer c.Close()
		}
	}
	time.Sleep(200 * time.Millisecond) // the stack looks for gateways on its own
}
