package netsetup

import (
	"slices"
	"strings"

	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// Counters reads the traffic of the named adapters.
func Counters(names []string) (out []Counter) {
	table, err := winipcfg.GetIfTable2Ex(winipcfg.MibIfEntryNormal)
	if err != nil {
		return nil
	}
	for i := range table {
		row := &table[i]
		// Filters of an adapter have rows with names of their own.
		if !slices.Contains(names, row.Alias()) {
			continue
		}
		kind := strings.ToLower(row.Description())
		tunnel := slices.ContainsFunc([]string{"wireguard", "wintun", "openvpn", "tap-windows", "zerotier", "tailscale", "vpn"}, func(s string) bool { return strings.Contains(kind, s) })
		out = append(out, Counter{row.Alias(), tunnel, int64(row.InOctets), int64(row.OutOctets)})
	}
	return out
}
