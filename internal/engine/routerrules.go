package engine

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/router"
)

// RouterRule keeps one device without internet for as long as the rule is on.
// Experienced users type the device themselves, also before it has ever been
// in the network. The router always blocks by the hardware address; a rule with
// an IP address holds for whichever device has it.
type RouterRule struct {
	Device string `json:"device"` // a hardware address, or an IPv4 address
	Name   string `json:"name"`
	On     bool   `json:"on"`
	// Held is the hardware address that last had the IP address. The device
	// stays blocked while it is away and nobody else has its address.
	Held string `json:"held,omitempty"`
	// State is on, wait (the router does not know the device yet) or off. It
	// is not saved.
	State string `json:"state,omitempty"`
}

const (
	maxRules    = 200
	ruleNameLen = 60
	// How often the program looks whether a device with a rule has come: soon
	// after a change of the rules, and later. Many routers sign their owner out
	// each time.
	seekSoon, seekLater = 5 * time.Minute, time.Hour
)

// macs lists the devices for which rule x holds now.
func (x RouterRule) macs(clients []router.Client) (out []string) {
	if !x.On {
		return nil
	}
	if router.MAC(x.Device) != "" {
		return []string{x.Device}
	}
	for _, c := range clients {
		if c.IP == x.Device && c.MAC != "" {
			out = append(out, c.MAC)
		}
	}
	if len(out) == 0 && x.Held != "" {
		return []string{x.Held}
	}
	return out
}

// hold remembers which devices have the addresses of the rules.
func (s *savedRouter) hold(clients []router.Client) (changed bool) {
	for i := range s.Rules {
		x := &s.Rules[i]
		if now := x.macs(clients); router.MAC(x.Device) == "" && len(now) > 0 && now[0] != x.Held {
			x.Held, changed = now[0], true
		}
	}
	return changed
}

// absent reports whether only a rule wants a device to be blocked that the
// router has not named. Not every router can block such a one, so the program
// waits until it comes.
func (s *savedRouter) absent(mac string, clients []router.Client, now time.Time) bool {
	if until, paused := s.Pauses[mac]; paused && (until.IsZero() || now.Before(until)) || slices.Contains(s.Group.Devices, mac) {
		return false
	}
	return !slices.ContainsFunc(clients, func(c router.Client) bool { return c.MAC == mac })
}

// seeks reports whether the devices of the router have to be read from time to
// time: a device has not come yet, or another one may get the address.
func (s *savedRouter) seeks() bool {
	return slices.ContainsFunc(s.Rules, func(x RouterRule) bool {
		if !x.On {
			return false
		}
		_, done := s.Applied[x.Device]
		return !done
	})
}

// seekEvery is how long to wait before looking again. The first hour begins
// with a change of the rules or the start of the program.
func (l *liveRouter) seekEvery(now time.Time) time.Duration {
	if l.sought.IsZero() {
		l.sought = now
	}
	if now.Sub(l.sought) < time.Hour {
		return seekSoon
	}
	return seekLater
}

func (s *savedRouter) rules(clients []router.Client) []RouterRule {
	out := []RouterRule{}
	for _, x := range s.Rules {
		x.State = "off"
		if x.On {
			x.State = "wait"
			for _, mac := range x.macs(clients) {
				if _, done := s.Applied[mac]; done {
					x.State = "on"
				}
			}
		}
		out = append(out, x)
	}
	return out
}

// SetRouterRules replaces the rules of a router. If the router does not do it,
// the old ones stay.
func (m *Manager) SetRouterRules(ctx context.Context, id string, rules []RouterRule) error {
	r, own := &m.routers, ownMACs()
	r.mu.Lock()
	s, l, err := r.getLocked(id)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	list, err := cleanRules(rules, func(ip netip.Addr, mac string) bool {
		host, _ := hostIP(s.Login.Host)
		at := slices.IndexFunc(l.clients, func(c router.Client) bool { return c.IP == ip.String() })
		return mac != "" && (own[mac] || mac == s.MAC) || ip.IsValid() && (ip == host || ownIP(ip) || at >= 0 && own[l.clients[at].MAC])
	})
	if err != nil {
		r.mu.Unlock()
		return err
	}
	old := slices.Clone(s.Rules)
	for i := range list { // a device that is away stays blocked
		if at := slices.IndexFunc(old, func(o RouterRule) bool { return o.Device == list[i].Device }); at >= 0 && old[at].On && list[i].On {
			list[i].Held = old[at].Held
		}
	}
	s.Rules, l.sought = list, time.Time{}
	s.hold(l.clients)
	err = m.saveRoutersLocked()
	if err != nil {
		s.Rules = old
	}
	r.mu.Unlock()
	if err != nil {
		return err
	}
	if err = m.tend(ctx, id, true, true); err == nil {
		return nil
	}
	r.mu.Lock()
	s.Rules = old
	m.saveRoutersLocked()
	r.mu.Unlock()
	return err
}

func ownIP(ip netip.Addr) bool {
	return slices.ContainsFunc(systemAddrs(), func(a sysAddr) bool { return a.prefix.Addr() == ip })
}

// cleanRules checks rules as the user typed them. protected says which devices
// must keep their internet: this computer and the router.
func cleanRules(rules []RouterRule, protected func(ip netip.Addr, mac string) bool) ([]RouterRule, error) {
	if len(rules) > maxRules {
		return nil, &config.Error{Code: "rt_rules_many", Detail: fmt.Sprint(maxRules)}
	}
	out := []RouterRule{}
	for _, x := range rules {
		x.State, x.Held, x.Name = "", "", clean(strings.TrimSpace(x.Name))
		if n := []rune(x.Name); len(n) > ruleNameLen {
			x.Name = string(n[:ruleNameLen])
		}
		typed := strings.TrimSpace(x.Device)
		mac := router.MAC(typed)
		ip, err := netip.ParseAddr(typed)
		switch {
		case mac != "" && !strings.ContainsRune("13579bdf", rune(mac[1])): // not a group of devices
			x.Device = mac
		case err == nil && ip.Is4() && ip.IsPrivate():
			mac, x.Device = "", ip.String()
		default:
			return nil, &config.Error{Code: "rt_rule", Detail: typed}
		}
		if protected(ip, mac) {
			return nil, &config.Error{Code: "rt_own"}
		}
		if !slices.ContainsFunc(out, func(o RouterRule) bool { return o.Device == x.Device }) {
			out = append(out, x)
		}
	}
	return out, nil
}
