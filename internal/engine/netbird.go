package engine

import (
	"cmp"
	"context"
	"net/netip"
	"strings"

	"network-mesh/internal/netbird"
)

func askNetBird(ctx context.Context) *Official {
	s, err := netbird.Ask(ctx)
	if err != nil {
		return nil
	}
	return netBirdOf(s)
}

func netBirdOf(s *netbird.Status) *Official {
	if s.State != "Connected" || len(s.IPs()) == 0 {
		return nil
	}
	out := &Official{
		Kind: "NetBird", ControlURL: s.Management.URL, Tailnet: s.Label(), Self: normalizeHost(s.Name),
		KeyEnds: s.SessionEnds, Peers: []Peer{}, ips: s.IPs(),
	}
	for _, d := range s.Peers.Details {
		ips := d.IPs()
		if len(ips) == 0 {
			continue
		}
		dns := normalizeHost(d.Name)
		name, _, _ := strings.Cut(dns, ".")
		p := Peer{
			Name: cmp.Or(name, ips[0]), DNS: dns, IPs: ips, Routes: []string{}, ID: d.Key,
			Online: d.State == "Connected", Direct: d.Type == "P2P", Idle: s.Lazy && d.State == "Idle",
		}
		if d.Candidate.Remote == "host" { // otherwise it is of a router in between
			p.at = lanAddr(d.Endpoint.Remote)
		}
		for _, n := range d.Networks { // also names, which are not a subnet
			if r, err := netip.ParsePrefix(n); err != nil {
				continue
			} else if r.Bits() == 0 {
				p.Exit = true
			} else {
				p.Routes = append(p.Routes, r.String())
			}
		}
		out.Peers = append(out.Peers, p)
	}
	sortPeers(out.Peers)
	return out
}
