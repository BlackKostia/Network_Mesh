package pocket

import (
	"net"
	"net/netip"
	"os"
	"testing"
)

func TestProcOwner(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	check := func(proto string, c net.Conn, dst netip.AddrPort) {
		t.Helper()
		src := netip.MustParseAddrPort(c.LocalAddr().String())
		if got := ProcOwner(proto, src, dst); got != os.Getuid() {
			t.Error(proto, got)
		}
	}
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	dst := netip.MustParseAddrPort(ln.Addr().String())
	check("tcp", c, dst)
	if got := ProcOwner("tcp", netip.MustParseAddrPort("127.0.0.1:1"), dst); got != -1 {
		t.Error("found a connection that is not there:", got)
	}
	pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	check("udp", pc, dst)
}
