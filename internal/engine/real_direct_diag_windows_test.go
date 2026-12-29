package engine

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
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
	time.Sleep(6 * time.Second)
	all("later")
	t.Log(shell(`Set-Location C:\\; netsh wfp show netevents file=C:\ev.xml | Out-Null; netsh wfp show filters file=C:\fi.xml verbose=on | Out-Null
[xml]$e = Get-Content C:\ev.xml; [xml]$f = Get-Content C:\fi.xml
$hit = $e.netEvents.item | Where-Object { $_.type -eq 'FWPM_NET_EVENT_TYPE_CLASSIFY_DROP' -and ($_.header.localAddrV4 -like '10.74.*' -or $_.header.remoteAddrV4 -like '10.74.*') } | Select-Object -Last 40
foreach ($h in $hit) { "$($h.header.timeStamp) $($h.header.localAddrV4):$($h.header.localPort) $($h.header.remoteAddrV4):$($h.header.remotePort) app=$($h.header.appId.asString) filter=$($h.classifyDrop.filterId) layer=$($h.classifyDrop.layerId) dir=$($h.classifyDrop.msFwpDirection)" }
foreach ($id in ($hit.classifyDrop.filterId | Sort-Object -Unique)) { ($f.SelectNodes("//item[filterId='$id']") | ForEach-Object { $_.OuterXml }) }`))
}
