package router

import (
	"context"
	"net/netip"
	"slices"
	"time"
)

// Through says which devices a router sends through this computer.
type Through struct {
	MAC string     // of the computer
	IP  netip.Addr // of the computer, their gateway
	DNS netip.Addr // their name server
	// Devices are hardware addresses. Without any, all devices at home go that
	// way.
	Devices []string
	// Except are devices that keep the way of the router. It cannot hold back
	// those that go through the computer.
	Except []string `json:",omitempty"`
}

// Gateway is a Router that can tell devices at home to use this computer as
// their gateway. Devices learn that only when they connect anew, and until then
// the router keeps the chosen ones off the internet, so that they never go past
// the VPN.
type Gateway interface {
	Router
	// Send makes t the only such setting. Unless Keep follows in time, the
	// router goes back to how it was.
	Send(ctx context.Context, t Through, trial time.Duration) error
	Keep(ctx context.Context) error
	// Sent returns nil if nothing is set.
	Sent(ctx context.Context) (*Through, error)
	// Back undoes it.
	Back(ctx context.Context) error
}

var errThrough = &Error{Code: "rt_through"}

func (t Through) ok() bool {
	return t.MAC != "" && MAC(t.MAC) == t.MAC && t.IP.Is4() && t.DNS.Is4() && len(t.Devices)+len(t.Except) < 200 &&
		!slices.ContainsFunc(slices.Concat(t.Devices, t.Except), func(m string) bool { return m == "" || MAC(m) != m || m == t.MAC })
}
