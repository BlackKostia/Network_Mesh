package engine

import (
	"context"
	"net/netip"
	"slices"
	"time"

	"tailscale.com/net/packet"
	"tailscale.com/net/tstun"
	"tailscale.com/tailcfg"
	"tailscale.com/wgengine/filter"
)

// A node answers pings to the subnets it announces by itself: it pings from
// this computer, by its own routes and for everybody. These do it as the bridge
// says instead: for its guests only, and in its other network.

// echoRule is the part of a subnet bridge that answers pings.
type echoRule struct {
	nets []netip.Prefix
	gate *gate
	ctx  context.Context
	ping func(ctx context.Context, ip netip.Addr) error
}

const maxEchoes = 20 // at once

// addEcho adds the rule of a bridge from this network.
func (c *conn) addEcho(r *echoRule) (remove func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.echoes = append(c.echoes, r)
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.echoes = slices.DeleteFunc(slices.Clone(c.echoes), func(x *echoRule) bool { return x == r })
	}
}

// guardEcho takes over the pings to addresses behind this node.
func (c *conn) guardEcho() {
	hook := &c.srv.Sys().Tun.Get().PostFilterPacketInboundFromWireGuardAppConnector
	before := hook.Load()
	busy := make(chan struct{}, maxEchoes)
	hook.Store(func(p *packet.Parsed, tun *tstun.Wrapper) filter.Response {
		if p.IsEchoRequest() && !c.isSelf(p.Dst.Addr()) {
			c.echo(p, tun, busy)
			return filter.DropSilently
		}
		if before != nil {
			return before(p, tun)
		}
		return filter.Accept
	})
}

func (c *conn) isSelf(ip netip.Addr) bool {
	st, _ := c.snapshot()
	return st != nil && slices.Contains(st.TailscaleIPs, ip)
}

func (c *conn) echo(p *packet.Parsed, tun *tstun.Wrapper, busy chan struct{}) {
	src, dst := p.Src.Addr(), p.Dst.Addr()
	c.mu.Lock()
	rules := c.echoes
	c.mu.Unlock()
	i := slices.IndexFunc(rules, func(r *echoRule) bool {
		return r.ping != nil && slices.ContainsFunc(r.nets, func(n netip.Prefix) bool { return n.Contains(dst) })
	})
	if i < 0 || !dst.Is4() || !rules[i].gate.permits(netip.AddrPortFrom(src, 0), netip.AddrPortFrom(dst, 0)) {
		return
	}
	select {
	case busy <- struct{}{}:
	default:
		return
	}
	h := p.ICMP4Header()
	h.ToResponse()
	pong := packet.Generate(&h, p.Payload()) // p is used again after this
	go func() {
		defer func() { <-busy }()
		ctx, cancel := context.WithTimeout(rules[i].ctx, 4*time.Second)
		defer cancel()
		if rules[i].ping(ctx, dst) == nil {
			tun.InjectOutbound(pong)
		}
	}()
}

// pinger returns how to ping an address in the network to.
func pinger(to dialer) func(ctx context.Context, ip netip.Addr) error {
	switch to := to.(type) {
	case side:
		return pinger(to.direct)
	case system:
		return func(ctx context.Context, ip netip.Addr) error { _, err := to.ping(ctx, ip); return err }
	case *conn:
		return func(ctx context.Context, ip netip.Addr) error {
			if _, err := to.resolve(ctx, ip.String()); err != nil {
				return err
			}
			// Unlike c.ping, this one reaches what is behind a router.
			return to.pingWith(ctx, ip, tailcfg.PingICMP)
		}
	}
	return nil
}
