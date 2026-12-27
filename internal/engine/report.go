package engine

import (
	"cmp"
	"fmt"
	"net/netip"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"network-mesh/internal/journal"
)

// Report describes the program for the one who is asked to help. It has no
// names, addresses or keys, because it may end up in a public place.
func (m *Manager) Report() string {
	s := m.State()
	b := &strings.Builder{}
	line := func(format string, a ...any) { fmt.Fprintf(b, format+"\n", a...) }
	line("Network_Mesh %s, %s/%s, %s", Version, runtime.GOOS, runtime.GOARCH, systemName())
	line("%s", time.Now().Format(time.RFC3339))
	line("")
	line("Networks")
	for _, p := range s.Profiles {
		online := 0
		for _, d := range p.Peers {
			if d.Online {
				online++
			}
		}
		line("- %s (%s): %s, own server %v, devices %d of %d, addresses %d, exit node %v, routes %v", p.Name, p.ID, p.State, p.ControlURL != "", online, len(p.Peers), len(p.IPs), p.ExitNode != "", p.AcceptRoutes)
		for _, h := range append(slices.Clone(p.Health), p.Error) {
			if h != "" {
				line("  %s", h)
			}
		}
	}
	line("Networks of the computer")
	for _, n := range s.System {
		// Some names have the number of a private network in them.
		line("- %s, addresses %d, subnets %d", cmp.Or(adapterKind.FindString(n.Name), "other"), len(n.IPs), len(n.Subnets))
	}
	line("Bridges")
	for _, x := range s.Bridges {
		line("- %s %s: %s %s %s", x.Kind, x.Proto, x.State, x.Error, x.LastErr)
	}
	line("Ports")
	for _, x := range s.Forwards {
		line("- %s: %s %s %s", x.Proto, x.State, x.Error, x.LastErr)
	}
	line("For all programs: %s, names %s, proxy %v %s", s.AllApps.State, cmp.Or(s.AllApps.Names, "-"), s.Settings.ProxyEnabled, s.ProxyErr)
	line("Sites %d, spare ways %d, programs %d, invitations %d, conflicts %d", len(s.Sites), len(s.Reserves), len(s.Programs), len(s.Invites), len(s.Conflicts))
	line("")
	line("Log")
	for _, l := range journal.Tail(200) {
		line("%s", l)
	}
	return hide(s).Replace(b.String())
}

var adapterKind = regexp.MustCompile(`^(eth|en|wl|tun|tap|wg|wt|zt|docker|br-|tailscale|tsmany|utun|ppp|veth|virbr|vEthernet|Wi-Fi|Ethernet|ZeroTier|WireGuard|OpenVPN)`)

type hider struct {
	known *strings.Replacer
	seen  map[string]string
	count map[string]int
}

// hide knows the names in the settings and in the networks.
func hide(s State) *hider {
	names := map[string]string{} // to what is written instead
	add := func(what string, i int, l ...string) {
		for _, n := range l {
			if n = strings.TrimSpace(n); len(n) > 2 && names[n] == "" {
				names[n] = fmt.Sprintf("<%s %d>", what, i+1)
			}
		}
	}
	for i, p := range s.Profiles {
		add("network", i, p.Name, p.Alias, p.Tailnet, p.LastSuffix)
		add("account", i, p.User)
		add("this computer", 0, p.Self, p.Hostname)
		add("server", i, p.ControlURL)
		for j, d := range p.Peers {
			add("device", j, d.DNS, d.Name)
		}
	}
	i := 0
	for _, n := range s.VPNNames {
		add("vpn", i, n)
		i++
	}
	for i, d := range s.Devices {
		add("own device", i, d.Name, d.Host)
	}
	for i, d := range s.Nearby {
		add("nearby", i, d.Name)
	}
	for i, x := range s.Bridges {
		add("bridge", i, x.Name, x.TargetHost)
	}
	for i, x := range s.Forwards {
		add("port", i, x.Name, x.TargetHost)
	}
	for i, x := range s.Sites {
		add("site", i, x.Name, x.URL, x.Host)
	}
	for i, x := range s.Reserves {
		add("spare", i, x.Name)
	}
	for i, x := range s.Programs {
		add("program", i, x.Name)
	}
	for i, x := range s.Invites {
		add("invitation", i, x.Name)
	}
	// Longer names first: one may be a part of another.
	list := make([]string, 0, len(names))
	for n := range names {
		list = append(list, n)
	}
	slices.SortFunc(list, func(a, b string) int { return cmp.Or(len(b)-len(a), cmp.Compare(a, b)) })
	var pairs []string
	for _, n := range list {
		pairs = append(pairs, n, names[n])
	}
	return &hider{strings.NewReplacer(pairs...), map[string]string{}, map[string]int{}}
}

var secrets = []struct {
	is   *regexp.Regexp
	what string
}{
	{regexp.MustCompile(`https?://[^\s"'<>)]+`), "url"},
	{regexp.MustCompile(`\b(ts[a-z]*key|nodekey|mkey|discokey|nlpub|privkey|token)[-:=][\w:+/=-]+`), "key"},
	{regexp.MustCompile(`[\w.+-]+@[\w-]+(\.[\w-]+)+`), "mail"},
	{regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}\b`), "ip"},
	{regexp.MustCompile(`(?i)\b[0-9a-f]{0,4}(:[0-9a-f]{0,4}){2,7}\b`), "ip"},
	{regexp.MustCompile(`(?i)\b[a-z0-9-]+(\.[a-z0-9-]+)*\.(net|com|org|io|dev|local|lan|home|internal|tsm|ua|eu|me|app|cloud|xyz|info|co)\b`), "name"},
	{regexp.MustCompile(`hostname "[^"]*"`), "name of this computer"},
	{regexp.MustCompile(`(/home/|/Users/|\\Users\\)[^/\\\s"]+`), "home folder"},
}

func (h *hider) Replace(s string) string {
	s = h.known.Replace(s)
	for _, x := range secrets {
		s = x.is.ReplaceAllStringFunc(s, func(found string) string {
			if x.what == "ip" {
				ip, err := netip.ParseAddr(found)
				if err != nil || ip.IsLoopback() || ip.IsUnspecified() {
					return found // also a time such as 21:15:03
				}
			}
			if h.seen[found] == "" {
				h.count[x.what]++
				h.seen[found] = fmt.Sprintf("<%s %d>", x.what, h.count[x.what])
			}
			return h.seen[found]
		})
	}
	return s
}
