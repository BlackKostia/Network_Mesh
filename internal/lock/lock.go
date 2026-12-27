// Package lock closes the internet for the whole computer except through
// chosen VPNs. The rules belong to the system, so they hold without the app,
// while a VPN is off, and after a restart.
package lock

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"time"

	"network-mesh/internal/elevate"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/vpn"
)

// State is what the window shows.
type State struct {
	Supported bool     `json:"supported"`
	On        bool     `json:"on"`
	VPNs      []string `json:"vpns"` // IDs of the chosen ones
	// Open is until when everything is let through, in Unix seconds, or 0.
	Open int64 `json:"open,omitempty"`
	// Error says why the rules are not in force although they should be.
	Error string `json:"error,omitempty"`
}

// OpenTime is for signing in to the Wi-Fi of a hotel.
const OpenTime = 10 * time.Minute

var (
	errRequest = errors.New("bad request")
	errServer  = errors.New("the server of this VPN is not known")
)

// saved is the file that only the administrator can change.
type saved struct {
	VPNs []string `json:"vpns"`
	// Files are the configurations that only the user knows, by VPN.
	Files map[string]string `json:"files,omitempty"`
	// Known are the VPNs as they were found last, for a start of the computer
	// when nobody can be asked yet.
	Known []known `json:"known"`
}

type known struct {
	Devs    []string `json:"devs"`
	Servers []end    `json:"servers"`
}

// end is a server with its addresses.
type end struct {
	vpn.Server
	IPs []netip.Addr `json:"ips"`
}

// Set turns the protection on for these VPNs, or off without any. It asks for
// the administrator's confirmation.
func Set(exe string, vpns []string) error {
	args := []string{"helper", "lock", "set"}
	for _, id := range vpns {
		args = append(args, id, vpn.FileOf(id))
	}
	_, err := elevate.Run(exe, args...)
	return err
}

// Open lets everything through for a while.
func Open(exe string, on bool) error {
	_, err := elevate.Run(exe, "helper", "lock", map[bool]string{true: "open", false: "close"}[on])
	return err
}

// Helper does the administrator's part.
func Helper(args []string) error {
	if len(args) == 0 {
		return errRequest
	}
	switch args[0] {
	case "set":
		if len(args) == 1 {
			return remove()
		}
		if len(args)%2 == 0 {
			return errRequest
		}
		s := saved{Files: map[string]string{}}
		for i := 1; i < len(args); i += 2 {
			if id, file := args[i], args[i+1]; !slices.Contains(s.VPNs, id) {
				s.VPNs = append(s.VPNs, id)
				if file != "" {
					s.Files[id] = file
				}
			}
		}
		slices.Sort(s.VPNs)
		return install(s)
	case "open":
		return open(time.Now().Add(OpenTime))
	case "close":
		return open(time.Time{})
	}
	return errRequest
}

const maxIPs = 32

// resolver asks for the addresses of a name.
type resolver func(ctx context.Context, name string) []netip.Addr

func (r resolver) look(host string) []netip.Addr {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	l := r(ctx, host+".")
	for i := range l {
		l[i] = l[i].Unmap()
	}
	slices.SortFunc(l, netip.Addr.Compare)
	return slices.Compact(l)
}

// look finds the VPNs once more. What cannot be found now stays as it was.
func look(s saved, r resolver) (saved, error) {
	out := saved{VPNs: s.VPNs, Files: s.Files, Known: make([]known, len(s.VPNs))}
	var errs error
	for i, id := range s.VPNs {
		var old known
		if i < len(s.Known) {
			old = s.Known[i]
		}
		w, err := vpn.WayOf(id, s.Files[id])
		if err == nil && len(w.Servers) == 0 {
			err = errServer
		}
		if err != nil {
			errs, out.Known[i] = errors.Join(errs, err), old
			continue
		}
		k := known{Devs: w.Devs}
		for _, x := range w.Servers {
			e := end{Server: x, IPs: r.look(x.Host)}
			// A name may stand for many servers, and each answer brings some.
			// The newest come first.
			for _, o := range old.Servers {
				if o.Host != x.Host {
					continue
				}
				for _, ip := range o.IPs {
					if !slices.Contains(e.IPs, ip) && len(e.IPs) < maxIPs {
						e.IPs = append(e.IPs, ip)
					}
				}
			}
			k.Servers = append(k.Servers, e)
		}
		out.Known[i] = k
	}
	return out, errs
}

func (s saved) equal(o saved) bool {
	a, _ := json.Marshal(s)
	b, _ := json.Marshal(o)
	return string(a) == string(b)
}

// The home network stays open: printers, televisions, the router.
var (
	homeV4 = []string{"10.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16", "224.0.0.0/4", "255.255.255.255/32"}
	homeV6 = []string{"fc00::/7", "fe80::/10", "ff00::/8"}
)

// ownDevs are the adapters of this program. What comes in there goes out again
// through the app, and then these rules see it.
var ownDevs = []string{netsetup.Device, netsetup.ProgramsDevice}

// names lists the servers that have to be asked for by name.
func (s saved) names() (out []string) {
	for _, k := range s.Known {
		for _, e := range k.Servers {
			if _, err := netip.ParseAddr(e.Host); err != nil && !slices.Contains(out, e.Host) {
				out = append(out, e.Host)
			}
		}
	}
	return out
}

func (s saved) devs() (out []string) {
	for _, k := range s.Known {
		for _, d := range k.Devs {
			if d != "" && !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
	}
	return out
}

// within accepts only a time that Open could have chosen.
func within(t time.Time, err error) time.Time {
	if left := time.Until(t); err != nil || left <= 0 || left > OpenTime {
		return time.Time{}
	}
	return t
}

// Interface names become part of a rule.
var devRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.=+-]{0,14}\*?$`)
