package engine

import (
	"context"
	"crypto/sha256"
	"net"
	"net/netip"
	"runtime"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/owner"
)

const sessionIdle = 2 * time.Minute

// sessionAddr is an address of this computer that always stands for the same
// device. Programs remember passwords and certificates by address, and must not
// use those of one device for another.
func sessionAddr(profile, host string) netip.Addr {
	if runtime.GOOS == "darwin" { // which has only 127.0.0.1
		return netip.AddrFrom4([4]byte{127, 0, 0, 1})
	}
	h := sha256.Sum256([]byte(profile + "\n" + normalizeHost(host)))
	return netip.AddrFrom4([4]byte{127, 64 + h[0]%64, h[1], 1 + h[2]%254})
}

// OpenSession opens a temporary local port that leads to a port of a device,
// for a remote access program. It closes once nobody has used it for a while.
func (m *Manager) OpenSession(profile, host string, port uint16) (string, error) {
	cfg := m.Config()
	c, to := m.conn(profile), side{m: m, net: profile}
	sys, isSystem := systemSide(profile, 0)
	if isSystem {
		to.direct = through{m, profile}
	} else if c != nil {
		to.direct = c
	}
	if _, _, ok := reserveIn(&cfg, profile, host); !ok {
		if isSystem {
			if !sys.ready() {
				return "", &config.Error{Code: "site_offline", Detail: m.nameOfNet(profile)}
			}
		} else if c == nil {
			return "", &config.Error{Code: "unknown_network"}
		}
		if c != nil {
			if _, ok := c.running(); !ok {
				return "", &config.Error{Code: "site_offline", Detail: c.profile.Name}
			}
		}
	}
	ln, err := net.Listen("tcp", netip.AddrPortFrom(sessionAddr(profile, host), 0).String())
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithCancel(m.ctx)
	cnt := &counters{}
	go serveTCP(ctx, owner.Only(ln), func(ctx context.Context) (net.Conn, error) { return to.dial(ctx, "tcp", host, port) }, cnt)
	go func() {
		defer cancel()
		tick := time.NewTicker(sessionIdle / 8)
		defer tick.Stop()
		used, total := time.Now(), int64(0)
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if n := cnt.total.Load(); cnt.active.Load() > 0 || n != total {
				used, total = time.Now(), n
			}
			if time.Since(used) > sessionIdle {
				return
			}
		}
	}()
	return ln.Addr().String(), nil
}
