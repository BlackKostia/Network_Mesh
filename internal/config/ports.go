package config

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// MaxPorts is how many ports one bridge can have. Each needs a listener.
const MaxPorts = 100

// PortPair is a port on which a bridge listens, and the one to which it leads.
type PortPair struct{ Listen, Target uint16 }

// Ports lists all ports of a BridgePort.
func (b Bridge) Ports() []PortPair {
	out := []PortPair{{b.ListenPort, b.TargetPort}}
	more, _ := parsePorts(b.More)
	for _, p := range slices.Sorted(maps.Keys(more)) {
		out = append(out, PortPair{p, p})
	}
	return out
}

// parsePorts reads ports and ranges such as "5001-5010, 27015".
func parsePorts(s string) (map[uint16]bool, error) {
	out := map[uint16]bool{}
	s = strings.NewReplacer("–", "-", "—", "-").Replace(s)
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' }) {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		from, to, isRange := strings.Cut(part, "-")
		if !isRange {
			to = from
		}
		a, err := strconv.ParseUint(strings.TrimSpace(from), 10, 16)
		b, err2 := strconv.ParseUint(strings.TrimSpace(to), 10, 16)
		if err != nil || err2 != nil || a == 0 || b < a {
			return nil, &Error{Code: "bad_ports", Detail: part}
		}
		if b-a >= MaxPorts {
			return nil, &Error{Code: "many_ports", Detail: fmt.Sprint(MaxPorts)}
		}
		for ; a <= b; a++ {
			out[uint16(a)] = true
		}
	}
	if len(out) >= MaxPorts { // with the first one
		return nil, &Error{Code: "many_ports", Detail: fmt.Sprint(MaxPorts)}
	}
	return out, nil
}

func formatPorts(set map[uint16]bool) string {
	var out []string
	l := slices.Sorted(maps.Keys(set))
	for i := 0; i < len(l); i++ {
		from := l[i]
		for i+1 < len(l) && l[i+1] == l[i]+1 {
			i++
		}
		if l[i] == from {
			out = append(out, fmt.Sprint(from))
		} else {
			out = append(out, fmt.Sprintf("%d-%d", from, l[i]))
		}
	}
	return strings.Join(out, ", ")
}
