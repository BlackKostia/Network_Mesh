package engine

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tailscale/wireguard-go/tun/netstack"

	"network-mesh/internal/home"
	"network-mesh/internal/netsetup"
)

func diagnose(t *testing.T, a *app, tv *netstack.Net, index int) {
	try := func(bind bool, from string) string {
		d := net.Dialer{Timeout: 4 * time.Second}
		if bind {
			d.Control = func(network, _ string, rc syscall.RawConn) (err error) {
				rc.Control(func(fd uintptr) { err = netsetup.Bind(fd, true, uint32(index)) })
				return err
			}
		}
		if from != "" {
			d.LocalAddr = net.TCPAddrFromAddrPort(netip.AddrPortFrom(netip.MustParseAddr(from), 0))
		}
		c, err := d.DialContext(context.Background(), "tcp4", "1.1.1.1:80")
		if err != nil {
			return err.Error()
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		io.WriteString(c, "GET")
		b := make([]byte, 20)
		n, err := c.Read(b)
		return fmt.Sprintf("%s: %q %v", c.LocalAddr(), b[:n], err)
	}
	all := func(when string) {
		var s home.State
		err := a.call("home", nil, &s)
		t.Logf("%s: state %+v %v\n device: %s\n bound: %s\n bound, source: %s\n source: %s\n plain: %s", when, s, err, asDevice(tv), try(true, ""), try(true, "10.74.0.1"), try(false, "10.74.0.1"), try(false, ""))
	}
	all("now")
	t.Log(shell("Get-NetIPInterface -AddressFamily IPv4 | Format-Table ifIndex,InterfaceAlias,Forwarding,WeakHostSend,WeakHostReceive,InterfaceMetric,ConnectionState -AutoSize | Out-String -Width 200; Get-NetRoute -AddressFamily IPv4 | Where-Object { $_.InterfaceAlias -in 'nm-lan','tsmany1' -or $_.DestinationPrefix -like '*/0' } | Format-Table ifIndex,InterfaceAlias,DestinationPrefix,NextHop,RouteMetric -AutoSize | Out-String -Width 200"))
	t.Log(shell("pktmon stop; pktmon filter remove; Remove-Item C:\\d.etl -ErrorAction SilentlyContinue; pktmon start --capture --comp all --pkt-size 128 --file-name C:\\d.etl"))
	device, bound := asDevice(tv), try(true, "")
	shell("pktmon stop; pktmon etl2txt C:\\d.etl --out C:\\d.txt")
	t.Log(device, "|", bound)
	lines := strings.Split(shell("Select-String -Path C:\\d.txt -Pattern '10\\.74\\.0\\.|1\\.1\\.1\\.1[^0-9]' -Context 1,0 | Select-Object -First 150 | ForEach-Object { $_.Context.PreContext + $_.Line }"), "\n")
	for _, l := range lines {
		t.Log(strings.TrimSpace(l))
	}
	t.Log(shell("Get-Content C:\\d.txt | Select-String -Pattern 'drop' | Select-Object -First 40 | Out-String -Width 300"))
	t.Log("weak off: ", shell("Set-NetIPInterface -InterfaceAlias nm-lan -AddressFamily IPv4 -WeakHostSend Disabled -WeakHostReceive Disabled; Get-NetIPInterface -AddressFamily IPv4 -InterfaceAlias nm-lan | Format-List Forwarding,WeakHostSend,WeakHostReceive"))
	all("weak host off")
	t.Log(shell("wg show nm-lan; & 'C:\\Program Files\\WireGuard\\wg.exe' show nm-lan transfer"))
}
