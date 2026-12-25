// Package netsetup makes the few system changes that need administrator
// rights: a virtual network adapter with routes, and redirects for low ports.
//
// The app describes what it needs in a Plan. A one-off helper process, started
// through the system's password prompt, checks the plan and carries it out.
// The app itself never runs with administrator rights.
package netsetup

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"

	"network-mesh/internal/elevate"
)

// Device is the name of the virtual adapter.
const Device = "tsmany0"

// ErrDeclined means that the user did not confirm the password prompt.
var ErrDeclined = elevate.ErrDeclined

// ErrNotInstalled means that only an installed copy of the program can do this.
var ErrNotInstalled = errors.New("the program has to be installed for this")

// Port redirects a low port, which only the administrator can open, to a port
// on which the app listens.
type Port struct {
	Iface string `json:"iface"` // empty means every interface
	Proto string `json:"proto"`
	Port  uint16 `json:"port"`
	To    uint16 `json:"to"`
}

// Plan is everything that the app needs from the administrator.
type Plan struct {
	// Addr is the adapter's address with its network. Empty means no adapter.
	Addr    string   `json:"addr"`
	Routes  []string `json:"routes"`
	Forward []string `json:"forward"` // interfaces whose devices may use the adapter
	Ports   []Port   `json:"ports"`
}

// Empty reports whether nothing is needed.
func (p Plan) Empty() bool { return p.Addr == "" && len(p.Ports) == 0 }

// Equal reports whether two plans ask for the same.
func (p Plan) Equal(o Plan) bool {
	return p.Addr == o.Addr && slices.Equal(p.Routes, o.Routes) && slices.Equal(p.Forward, o.Forward) && slices.Equal(p.Ports, o.Ports)
}

func validPrefix(s string) error {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return err
	}
	if !p.Addr().Is4() || p.Bits() < 8 || p.Addr().IsLoopback() || p.Addr().IsMulticast() || p.String() != s {
		return fmt.Errorf("prefix %q is not allowed", s)
	}
	return nil
}

// Check makes sure that a plan holds nothing but what this package means to
// do. The helper runs as root, so it does not trust the app that started it.
func (p Plan) Check() error {
	if p.Addr != "" {
		if err := validPrefix(p.Addr); err != nil {
			return err
		}
	} else if len(p.Routes)+len(p.Forward) > 0 {
		return errors.New("routes without an adapter")
	}
	for _, r := range p.Routes {
		if err := validPrefix(r); err != nil {
			return err
		}
		if netip.MustParsePrefix(r).Masked().String() != r {
			return fmt.Errorf("route %q is not a network", r)
		}
	}
	for _, f := range p.Forward {
		if !validIface(f) {
			return fmt.Errorf("bad interface %q", f)
		}
	}
	for _, r := range p.Ports {
		if r.Iface != "" && !validIface(r.Iface) || r.Proto != "tcp" && r.Proto != "udp" || r.Port == 0 || r.Port >= 1024 || r.To < 1024 {
			return fmt.Errorf("bad redirect %+v", r)
		}
	}
	return nil
}
