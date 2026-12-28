package vpn

import (
	"slices"

	"network-mesh/internal/netsetup"
)

var counters = netsetup.Counters // tests replace it

// markQuiet finds the WireGuard connections through which nothing has come back.
// WireGuard counts as on even if its server is gone.
func markQuiet(l []VPN) {
	var devs []string
	for _, v := range l {
		if v.Kind == "WireGuard" {
			devs = append(devs, v.Devs...)
		}
	}
	if devs == nil {
		return
	}
	for _, c := range counters(devs) {
		if c.In == 0 && c.Out > 0 {
			for i := range l {
				l[i].Quiet = l[i].Quiet || l[i].Kind == "WireGuard" && slices.Contains(l[i].Devs, c.Name)
			}
		}
	}
}
