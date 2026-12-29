package netsetup

import (
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// NamesOrder is what the app tells the service that holds the adapter when the
// system does not ask it about names. It travels between the packets.
type NamesOrder struct {
	// Again applies the rules for names once more.
	Again bool `json:"again,omitempty"`
	// Hosts are names with their addresses for the hosts file of the system,
	// where Windows also finds them when another program keeps the questions
	// from arriving, and Linux when it cannot ask. None removes those of before.
	Hosts map[string]string `json:"hosts,omitempty"`
}

// orderMark starts an order. A packet starts with the version of IP, 4 or 6.
const orderMark = 1

// maxOrder is what fits into one message.
const maxOrder = 60000

const (
	hostsBegin = "\r\n# Network_Mesh begin (removed when its mode for all programs is off)\r\n"
	hostsEnd   = "# Network_Mesh end\r\n"
	// The servers of VPNs, while the internet is closed without them.
	serversBegin = "\r\n# Network_Mesh servers begin (removed when its protection is off)\r\n"
	serversEnd   = "# Network_Mesh servers end\r\n"
)

var errHostsEncoding = errors.New("the hosts file is not a plain text file")

// allowedHosts keeps only names and addresses that the administrator has
// agreed to: names in the domains of the plan, and addresses in its networks.
func allowedHosts(p Plan, hosts map[string]string) map[string]string {
	var nets []netip.Prefix
	for _, s := range append([]string{p.Addr}, p.Routes...) {
		if n, err := netip.ParsePrefix(s); err == nil {
			nets = append(nets, n.Masked())
		}
	}
	out := map[string]string{}
	for name, addr := range hosts {
		ip, err := netip.ParseAddr(addr)
		if err != nil || !ip.Is4() || len(name) > 253 || !domainRE.MatchString(name) ||
			!slices.ContainsFunc(nets, func(n netip.Prefix) bool { return n.Contains(ip) }) ||
			!slices.ContainsFunc(p.Domains, func(d string) bool {
				return name == d && strings.Contains(d, ".") || strings.HasSuffix(name, "."+d)
			}) {
			continue
		}
		out[name] = ip.String()
	}
	return out
}

// freeNames turns domains into the names of rules, and leaves out domains that
// others have a rule for.
func freeNames(domains, others []string) (out []string) {
	for _, d := range domains {
		if slices.Contains(others, d) || slices.Contains(others, "."+d) {
			continue
		}
		out = append(out, "."+d)
		if strings.Contains(d, ".") {
			out = append(out, d)
		}
	}
	return out
}

// ruleGroups divides names into rules. Each has a rule of its own, so that
// losing one does not take the others with it, unless there are too many.
func ruleGroups(names []string) (out [][]string) {
	const single = 200
	for _, n := range names[:min(single, len(names))] {
		out = append(out, []string{n})
	}
	return append(out, slices.Collect(slices.Chunk(names[min(single, len(names)):], 50))...)
}

// withHosts replaces our part of the hosts file and leaves every other byte as
// it is. Names that the file already has stay with their owner.
func withHosts(file []byte, hosts map[string]string) ([]byte, error) {
	return withPart(file, hosts, hostsBegin, hostsEnd)
}

// withPart does so for the lines between two marks. A name may have several
// addresses, with spaces between them.
func withPart(file []byte, hosts map[string]string, begin, last string) ([]byte, error) {
	if bytes.HasPrefix(file, []byte{0xff, 0xfe}) || bytes.HasPrefix(file, []byte{0xfe, 0xff}) || bytes.IndexByte(file, 0) >= 0 {
		return nil, errHostsEncoding
	}
	for {
		i := bytes.Index(file, []byte(begin))
		if i < 0 {
			break
		}
		n := bytes.Index(file[i:], []byte(last))
		if n < 0 { // somebody has cut it; only the mark is surely ours
			n = len(begin) - len(last)
		}
		file = slices.Concat(file[:i], file[i+n+len(last):])
	}
	theirs := map[string]bool{}
	for line := range strings.Lines(string(file)) {
		line, _, _ = strings.Cut(line, "#")
		if f := strings.Fields(line); len(f) > 1 {
			for _, name := range f[1:] {
				theirs[strings.ToLower(name)] = true
			}
		}
	}
	eol := last[len(strings.TrimRight(last, "\r\n")):]
	var lines []string
	for name, ips := range hosts {
		if theirs[name] {
			continue
		}
		for ip := range strings.FieldsSeq(ips) {
			lines = append(lines, fmt.Sprintf("%s %s%s", ip, name, eol))
		}
	}
	if len(lines) == 0 {
		return file, nil
	}
	slices.Sort(lines)
	return slices.Concat(file, []byte(begin), []byte(strings.Join(lines, "")), []byte(last)), nil
}
