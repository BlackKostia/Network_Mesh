package engine

import (
	"fmt"
	"testing"
)

func TestNearby(t *testing.T) {
	arp := `IP address       HW type     Flags       HW address            Mask     Device
192.168.1.1      0x1         0x2         aa:bb:cc:00:00:01     *        wlan0
192.168.1.9      0x1         0x0         00:00:00:00:00:00     *        wlan0
`
	if got := parseARP(arp); len(got) != 1 || got[0].iface != "wlan0" || got[0].ip.String() != "192.168.1.1" {
		t.Error(got)
	}
	route := "Iface\tDestination\tGateway \tFlags\nwlan0\t00000000\t0101A8C0\t0003\nwlan0\t0001A8C0\t00000000\t0001\n"
	if got := fmt.Sprint(parseGateways(route)); got != "[192.168.1.1]" {
		t.Error(got)
	}
}
