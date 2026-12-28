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
	"regexp"
	"slices"

	"network-mesh/internal/elevate"
)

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

// ProgramsDevice is the adapter on which everything arrives that leaves the
// computer, while a program has a way of its own and the app is running. Only
// Windows needs it.
const ProgramsDevice = "tsmany1"

// Ours reports whether an adapter belongs to this program.
func Ours(name string) bool { return name == Device || name == ProgramsDevice }

// Plan is everything that the app needs from the administrator.
type Plan struct {
	// Addr is the adapter's address with its network. Empty means no adapter.
	Addr    string   `json:"addr"`
	Routes  []string `json:"routes"`
	Forward []string `json:"forward"` // interfaces whose devices may use the adapter
	Ports   []Port   `json:"ports"`
	// DNS is an address in the adapter's network where the app answers
	// questions about names in Domains. Empty means that names stay as they are.
	DNS string `json:"dns,omitempty"`
	// Domains are sent to DNS. Short is one of them that is also tried for
	// names without a dot.
	Domains []string `json:"domains,omitempty"`
	Short   string   `json:"short,omitempty"`
	// Programs go their own way through an adapter of their own. Only Windows
	// needs that.
	Programs []Program `json:"programs,omitempty"`
	// Home are devices around that go through a VPN of this computer. Only
	// Windows needs that here, see the package home.
	Home *Home `json:"home,omitempty"`
	// Owner is the configuration that Programs and Home belong to. Another one of the
	// same user must not carry them on, because it does not know their rules.
	Owner string `json:"owner,omitempty"`
}

// ProgramsOf returns the programs of the plan as far as they belong to owner.
// Plans of older versions do not say whose they are.
func (p Plan) ProgramsOf(owner string) []Program {
	if p.Owner != "" && p.Owner != owner {
		return nil
	}
	return p.Programs
}

// HomeOf returns the home network of the plan if it belongs to owner.
func (p Plan) HomeOf(owner string) *Home {
	if p.Owner != owner {
		return nil
	}
	return p.Home
}

// Home is the network at home.
type Home struct {
	Iface  string `json:"iface"`  // the computer's adapter in it
	Prefix string `json:"prefix"` // its addresses
}

// Program is one whose connections the app carries on.
type Program struct {
	Path string `json:"path"` // its .exe file
	// Guard keeps the system from sending anything of the program past the app.
	Guard bool `json:"guard,omitempty"`
	// Devices lets a guarded program use the other adapter too, where the
	// devices of the networks have addresses.
	Devices bool `json:"devices,omitempty"`
}

// Empty reports whether nothing is needed.
func (p Plan) Empty() bool {
	return p.Addr == "" && len(p.Ports) == 0 && len(p.Programs) == 0 && p.Home == nil
}

// Equal reports whether two plans ask for the same.
func (p Plan) Equal(o Plan) bool {
	return p.Addr == o.Addr && slices.Equal(p.Routes, o.Routes) && slices.Equal(p.Forward, o.Forward) && slices.Equal(p.Ports, o.Ports) &&
		p.DNS == o.DNS && slices.Equal(p.Domains, o.Domains) && p.Short == o.Short && slices.Equal(p.Programs, o.Programs) &&
		(p.Home == nil) == (o.Home == nil) && (p.Home == nil || *p.Home == *o.Home) &&
		(len(p.Programs) == 0 && p.Home == nil || p.Owner == "" || o.Owner == "" || p.Owner == o.Owner)
}

var domainRE = regexp.MustCompile(`^([a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?\.)*[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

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
	} else if len(p.Routes)+len(p.Forward)+len(p.Domains) > 0 || p.DNS != "" {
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
	if p.DNS != "" {
		ip, err := netip.ParseAddr(p.DNS)
		if a := netip.MustParsePrefix(p.Addr); err != nil || !a.Contains(ip) || a.Addr() == ip {
			return fmt.Errorf("bad name server %q", p.DNS)
		}
	} else if len(p.Domains) > 0 {
		return errors.New("domains without a name server")
	}
	for _, d := range p.Domains {
		if len(d) > 253 || !domainRE.MatchString(d) {
			return fmt.Errorf("bad domain %q", d)
		}
	}
	if p.Short != "" && !slices.Contains(p.Domains, p.Short) {
		return fmt.Errorf("bad domain %q", p.Short)
	}
	if len(p.Programs) > 0 && !CanSteer {
		return errors.New("this system does not need programs in the plan")
	}
	if p.Home != nil {
		if !CanSteer {
			return errors.New("this system does not need the home network in the plan")
		}
		n, err := netip.ParsePrefix(p.Home.Prefix)
		if err != nil || validPrefix(p.Home.Prefix) != nil || n.Masked() != n || !n.Addr().IsPrivate() || n.Bits() < 16 || !validIface(p.Home.Iface) || Ours(p.Home.Iface) {
			return fmt.Errorf("bad home network %+v", *p.Home)
		}
	}
	if len(p.Owner) > 64 {
		return errors.New("bad owner")
	}
	for _, x := range p.Programs {
		if !validProgram(x.Path) {
			return fmt.Errorf("bad program %q", x.Path)
		}
	}
	return nil
}

// SysRoute is a network that the system reaches through an interface.
type SysRoute struct {
	Iface string
	Dst   netip.Prefix
}
