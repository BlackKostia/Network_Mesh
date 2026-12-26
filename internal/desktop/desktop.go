// Package desktop looks whether other devices can open the Windows desktop of
// this computer, and sets that up when the user asks for it.
package desktop

import (
	"errors"
	"strings"
)

// State is what other devices need to open the desktop of this computer.
type State struct {
	// Can is false in the Home edition, which has no server for it.
	Can bool `json:"can"`
	// On is the switch in the settings of Windows. Managed means that an
	// organization has set it.
	On      bool `json:"on"`
	Managed bool `json:"managed"`
	// Service accepts the connections, and Firewall lets them in.
	Service  bool   `json:"service"`
	Firewall bool   `json:"firewall"`
	Port     uint16 `json:"port"`
	// User is the name to sign in with. Member says that this account may.
	User   string `json:"user"`
	Member bool   `json:"member"`
}

// Ready reports whether nothing is missing.
func (s State) Ready() bool { return s.Can && s.On && s.Service && s.Firewall && s.Member }

var errUsage = errors.New("usage: helper desktop on|off [SID]")

// rule is one rule of the Windows firewall, as the registry has it:
// "v2.33|Action=Allow|Active=TRUE|Dir=In|Protocol=6|LPort=3389|Name=...|".
type rule map[string][]string

func parseRule(text string) rule {
	r := rule{}
	for _, part := range strings.Split(text, "|") {
		if k, v, ok := strings.Cut(part, "="); ok {
			r[strings.ToLower(k)] = append(r[strings.ToLower(k)], strings.ToLower(v))
		}
	}
	return r
}

func (r rule) is(key, value string) bool { return len(r[key]) == 1 && r[key][0] == value }

// about reports whether an active rule names the TCP port for incoming
// connections. Rules for all ports belong to other programs.
func (r rule) about(port string) bool {
	if !r.is("active", "true") || !r.is("dir", "in") || !r.is("protocol", "6") {
		return false
	}
	for _, p := range append(r["lport"], r["lport2_10"]...) {
		if p == port {
			return true
		}
	}
	return false
}

// passes reports whether the rules let connections to the port in. A rule that
// blocks wins over all others.
func passes(rules []string, port string) bool {
	allowed := false
	for _, text := range rules {
		if r := parseRule(text); r.about(port) {
			if r.is("action", "block") {
				return false
			}
			allowed = allowed || r.is("action", "allow")
		}
	}
	return allowed
}
