package vpn

import "strings"

// A VPN that takes the whole internet leaves nothing to a second one: WireGuard
// for Windows even closes every other way. If it is only for chosen programs,
// it takes nothing by itself. These functions change its settings so and back.

// onlyWireGuard sets or removes Table = off, with which WireGuard changes no
// routes and closes nothing.
func onlyWireGuard(text string, on bool) string {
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

// besides writes the whole internet as two halves. WireGuard for Windows closes
// all other adapters only if it is written as one. alone takes that back.
func besides(text string) string {
	var out strings.Builder
	for line := range strings.Lines(strings.TrimSuffix(text, "\n") + "\n") {
		if k, v, ok := strings.Cut(line, "="); ok && strings.EqualFold(strings.TrimSpace(k), "AllowedIPs") {
			v, comment, commented := strings.Cut(strings.TrimSuffix(v, "\n"), "#")
			var l []string
			halves := false
			for _, p := range strings.Split(v, ",") {
				p = strings.TrimSpace(p)
				halves = halves || p == "0.0.0.0/0" || p == "::/0"
				switch p {
				case "":
				case "0.0.0.0/0":
					l = append(l, "0.0.0.0/1", "128.0.0.0/1")
				case "::/0":
					l = append(l, "::/1", "8000::/1")
				default:
					l = append(l, p)
				}
			}
			if commented {
				comment = " #" + comment
			}
			if halves {
				line = k + "= " + strings.Join(l, ", ") + comment + besidesMark + "\n"
			}
		}
		out.WriteString(line)
	}
	return out.String()
}

// besidesMark is at the end of the lines that besides has changed.
const besidesMark = " # Network_Mesh: shared"

func alone(text string) string {
	var out strings.Builder
	for line := range strings.Lines(text) {
		if l, ok := strings.CutSuffix(strings.TrimRight(line, "\r\n"), besidesMark); ok {
			line = strings.NewReplacer("0.0.0.0/1, 128.0.0.0/1", "0.0.0.0/0", "::/1, 8000::/1", "::/0").Replace(l) + "\n"
		}
		out.WriteString(line)
	}
	return out.String()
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
