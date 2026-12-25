//go:build linux || windows || darwin

package engine

import (
	"context"
	"io"
	"net"
	"net/netip"
)

// startProgram serves the adapter that only one program has. It lasts as long
// as the program and what it has started.
func (m *Manager) startProgram(id string, tun io.ReadWriteCloser) error {
	a, err := newAdapter(netip.Addr{}, tun)
	if err != nil {
		return err
	}
	cnt := m.programs.counters(id)
	ctx, cancel := context.WithCancel(m.ctx)
	names := &vroute{cnt: &counters{}, ctx: ctx, dns: func(ctx context.Context, q []byte, tcp bool) []byte { return m.answerProgram(ctx, id, q, tcp) }}
	rest := &vroute{cnt: cnt, ctx: ctx, dial: func(ctx context.Context, network string, dst netip.AddrPort) (net.Conn, error) {
		c, err := m.dialProgram(ctx, id, network, dst.Addr().String(), dst.Port())
		cnt.setErr(err)
		return c, err
	}, ping: func(ctx context.Context, dst netip.Addr) error {
		p, _ := m.program(id)
		c := m.conn(p.Net)
		if c == nil {
			return ErrOffline
		}
		if _, err := c.resolve(ctx, dst.String()); err != nil {
			return err
		}
		_, err := c.ping(ctx, dst)
		return err
	}}
	a.mu.Lock()
	// Whatever name server the program knows, only ours answers.
	a.pick = func(dst netip.AddrPort) *vroute {
		if dst.Port() == 53 {
			return names
		}
		return rest
	}
	a.mu.Unlock()
	m.programs.mu.Lock()
	if m.programs.running == nil {
		m.programs.running = map[string]int{}
	}
	m.programs.running[id]++
	m.programs.mu.Unlock()
	a.onClose(func() {
		cancel()
		m.programs.mu.Lock()
		m.programs.running[id]--
		m.programs.mu.Unlock()
	})
	context.AfterFunc(ctx, a.close)
	watchProgram(ctx, tun, a.close)
	return nil
}
