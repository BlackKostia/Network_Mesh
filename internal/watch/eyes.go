package watch

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"network-mesh/internal/netsetup"
	"network-mesh/internal/vpn"
)

const (
	askEvery = 20 * time.Second
	misses   = 2 // pings without an answer until a server counts as mute
)

// Eyes finds out what Guard has to know about the VPNs of this computer.
type Eyes struct {
	// Ping asks for a sign of life through an adapter.
	Ping func(ctx context.Context, dev string, ip netip.Addr) error

	mu     sync.Mutex
	echoes map[string]*echo
	alone  time.Time // since when VPNs work although the computer has no way to the internet
}

// echo is what the server of an OpenVPN connection does with pings. Its adapter
// stays there after the server is gone, and OpenVPN tells nobody.
type echo struct {
	dev    string
	in     int64
	good   bool // it has answered once, so that no answer means something
	missed int
	asked  time.Time
	busy   bool
}

// WholeDevs lists the adapters that the whole internet can go through. Many
// VPNs bring it in two halves.
func WholeDevs() []string {
	out := netsetup.Defaults()
	for _, r := range netsetup.Routes() {
		if r.Dst.Bits() == 1 {
			out = append(out, r.Iface)
		}
	}
	return out
}

// See looks at the connections of a list. Those in leave are not to be turned
// on again.
func (e *Eyes) See(l vpn.List, leave []string, now time.Time) (out []Seen, online bool) {
	whole, base := WholeDevs(), netsetup.Defaults()
	var devs []string
	for _, v := range l.VPNs {
		if v.On {
			devs = append(devs, v.Devs...)
		}
	}
	counters := map[string]netsetup.Counter{}
	for _, c := range netsetup.Counters(devs) {
		counters[c.Name] = c
	}
	for _, v := range l.VPNs {
		s := Seen{VPN: v, In: -1, Out: -1, Leave: slices.Contains(leave, v.ID)}
		if v.On && len(v.Devs) > 0 {
			if c, ok := counters[v.Devs[0]]; ok {
				s.In, s.Out = c.In, c.Out
			}
			s.Whole = slices.ContainsFunc(v.Devs, func(d string) bool { return slices.Contains(whole, d) })
		}
		s.Mute = e.mute(s, now)
		out = append(out, s)
	}
	online = slices.ContainsFunc(base, func(d string) bool { return !slices.Contains(devs, d) })
	return out, e.settled(online, len(devs) > 0, now)
}

// settled lets a computer without internet count as online if its VPNs have
// worked like that before, for example to a server in the same building.
func (e *Eyes) settled(online, vpns bool, now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case online:
		e.alone = time.Time{}
	case e.alone.IsZero():
		if vpns {
			e.alone = now
		}
	case now.Sub(e.alone) > 5*time.Minute:
		return true
	case !vpns:
		e.alone = time.Time{}
	}
	return online
}

func (e *Eyes) mute(s Seen, now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s.Kind != "OpenVPN" || !s.On || s.Starting || s.In < 0 || e.Ping == nil {
		delete(e.echoes, s.ID)
		return false
	}
	o := e.echoes[s.ID]
	if o == nil || o.dev != s.Devs[0] || s.In < o.in {
		if e.echoes == nil {
			e.echoes = map[string]*echo{}
		}
		o = &echo{dev: s.Devs[0], in: s.In}
		e.echoes[s.ID] = o
	}
	if s.In > o.in {
		o.in, o.missed = s.In, 0
		if o.good {
			o.asked = now // no need to ask
		}
	}
	if !o.busy && now.Sub(o.asked) >= askEvery {
		if ip, ok := gateway(o.dev); ok {
			o.busy, o.asked = true, now
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				err := e.Ping(ctx, o.dev, ip)
				e.mu.Lock()
				defer e.mu.Unlock()
				o.busy = false
				if err == nil {
					o.good, o.missed = true, 0
				} else {
					o.missed++
				}
			}()
		}
	}
	return o.good && o.missed >= misses
}

// gateway is the first address in the network of an adapter. OpenVPN servers
// take it for themselves.
func gateway(dev string) (netip.Addr, bool) {
	i, err := net.InterfaceByName(dev)
	if err != nil {
		return netip.Addr{}, false
	}
	addrs, _ := i.Addrs()
	for _, a := range addrs {
		p, err := netip.ParsePrefix(a.String())
		if err != nil || !p.Addr().Is4() || p.Bits() > 30 || p.Addr().IsLinkLocalUnicast() {
			continue
		}
		if ip := p.Masked().Addr().Next(); ip != p.Addr() {
			return ip, true
		}
	}
	return netip.Addr{}, false
}
