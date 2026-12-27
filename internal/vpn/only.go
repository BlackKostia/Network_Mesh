package vpn

import (
	"net/netip"
	"strings"
)

// A VPN that takes the whole internet leaves nothing to a second one: WireGuard
// for Windows even closes every other way. If it is only for chosen programs,
// it takes nothing by itself. These functions change its settings so and back.

// onlyWireGuard sets or removes Table = off, with which WireGuard changes no
// routes and closes nothing. One that leads only to its own devices takes nothing
// from the others, and without its routes nobody would reach them.
func onlyWireGuard(text string, on bool) string {
	if on && !takesMuch(text) {
		return text
	}
	var out strings.Builder
	in := false // [Interface]
	for line := range strings.Lines(strings.TrimSuffix(text, "\n") + "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") {
			in = strings.EqualFold(t, "[Interface]")
			out.WriteString(line)
			if in && on {
				out.WriteString("Table = off\n")
			}
			continue
		}
		if k, _, ok := strings.Cut(t, "="); ok && in && strings.EqualFold(strings.TrimSpace(k), "Table") {
			continue
		}
		out.WriteString(line)
	}
	return out.String()
}

// takesMuch reports whether a WireGuard connection leads to the whole internet
// or a large part of it, which can also be written as many smaller networks.
func takesMuch(text string) bool {
	for line := range strings.Lines(text) {
		line, _, _ = strings.Cut(line, "#")
		k, v, _ := strings.Cut(line, "=")
		if !strings.EqualFold(strings.TrimSpace(k), "AllowedIPs") {
			continue
		}
		for a := range strings.SplitSeq(v, ",") {
			p, err := netip.ParsePrefix(strings.TrimSpace(a))
			if err == nil && (p.Addr().Is4() && p.Bits() < 8 || p.Addr().Is6() && p.Bits() < 7) {
				return true
			}
		}
	}
	return false
}

const (
	onlyBegin = "# Network_Mesh: only for chosen programs"
	onlyEnd   = "# Network_Mesh end"
	onlyWas   = "# Network_Mesh turned off: "
	// The route is one that nothing takes by itself, but which a program needs
	// that is sent there. Its metric is that of netsetup.lastResort.
	onlyLines = onlyBegin + `
pull-filter ignore "redirect-gateway"
pull-filter ignore "block-outside-dns"
route 0.0.0.0 0.0.0.0 vpn_gateway 9000
` + onlyEnd + "\n"
)

// isOnlyOpenVPN reports whether onlyOpenVPN is in effect.
func isOnlyOpenVPN(text string) bool { return strings.Contains(text, onlyBegin) }

func onlyOpenVPN(text string, on bool) string {
	var out strings.Builder
	skip, inline := false, false
	for line := range strings.Lines(strings.TrimSuffix(text, "\n") + "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == onlyBegin:
			skip = true
			continue
		case t == onlyEnd:
			skip = false
			continue
		case skip:
			continue
		case strings.HasPrefix(t, onlyWas):
			line = strings.Replace(line, onlyWas, "", 1)
		}
		t = strings.TrimSpace(line)
		if strings.HasPrefix(t, "<") { // a key or a certificate
			inline = !strings.HasPrefix(t, "</") && !strings.HasPrefix(t, "<connection>")
		}
		if w := strings.Fields(t); on && !inline && len(w) > 0 && (w[0] == "redirect-gateway" || w[0] == "block-outside-dns" || w[0] == "redirect-private") {
			line = onlyWas + t + "\n"
		}
		out.WriteString(line)
	}
	if on {
		return out.String() + onlyLines
	}
	return out.String()
}
