// Package lock closes the internet for the whole computer except through
// chosen VPNs. The rules belong to the system, so they hold without the app,
// while a VPN is off, and after a restart.
package lock

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"reflect"
	"regexp"
	"slices"
	"sync"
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
	// Changed are the VPNs whose servers are others than the administrator has
	// agreed to. The new ones stay closed.
	Changed []string `json:"changed,omitempty"`
	// Error says what is wrong although the protection is on: Stopped, Damaged
	// or a message of the system.
	Error string `json:"error,omitempty"`
}

const (
	Stopped = "stopped" // nobody looks after the rules
	Damaged = "damaged" // what the user has chosen cannot be read
)

// OpenTime is for signing in to the Wi-Fi of a hotel.
const OpenTime = 10 * time.Minute

const (
	maxServers = 64 // of one VPN
	maxIPs     = 32 // of one server
	forget     = 24 * time.Hour
)

var (
	errRequest = errors.New("bad request")
	errServer  = errors.New("the server of this VPN is not known")
)

// saved is what the administrator has agreed to.
type saved struct {
	VPNs []string `json:"vpns"`
	// Marks stand for the servers of those VPNs that the user can change, so
	// that the user's own window can tell when they are others.
	Marks map[string]string `json:"marks,omitempty"`
	// Known are the VPNs as they were found last. Only the administrator can
	// read that, as the files of the VPNs.
	Known []known `json:"-"`
}

type known struct {
	Devs    []string `json:"devs"`
	Servers []end    `json:"servers"`
	// Pinned means that the user can change this VPN, so it stays as the
	// administrator has seen it.
	Pinned bool `json:"pinned,omitempty"`
}

// end is a server with its addresses.
type end struct {
	vpn.Server
	IPs []seen `json:"ips"`
}

type seen struct {
	IP netip.Addr `json:"ip"`
	At int64      `json:"at"` // when a name server has said so, within an hour
}

// Set turns the protection on for these VPNs, or off without any. It asks for
// the administrator's confirmation.
func Set(exe string, vpns []string) error {
	args := []string{"helper", "lock", "set"}
	for _, id := range vpns {
		servers, err := vpn.UserServers(id)
		if err != nil {
			return errors.Join(errServer, err)
		}
		text := ""
		if servers != nil {
			b, err := json.Marshal(servers)
			if err != nil {
				return err
			}
			text = string(b)
		}
		args = append(args, id, text)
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
		s, err := request(args[1:])
		if err != nil {
			return err
		}
		return install(s)
	case "open":
		return open(time.Now().Add(OpenTime))
	case "close":
		return open(time.Time{})
	}
	return errRequest
}

// request reads VPNs, each with its servers if only the user knows them.
func request(args []string) (s saved, err error) {
	if len(args)%2 != 0 {
		return s, errRequest
	}
	found := map[string]known{}
	for i := 0; i < len(args); i += 2 {
		id, k := args[i], known{}
		if args[i+1] != "" {
			var l []vpn.Server
			if err := json.Unmarshal([]byte(args[i+1]), &l); err != nil {
				return s, err
			}
			if len(l) == 0 || len(l) > maxServers {
				return s, errServer
			}
			for _, x := range l {
				if !x.Valid() {
					return s, errServer
				}
				k.Servers = append(k.Servers, end{Server: x})
			}
			k.Pinned = true
			if s.Marks == nil {
				s.Marks = map[string]string{}
			}
			s.Marks[id] = mark(l)
		}
		if _, ok := found[id]; !ok {
			s.VPNs = append(s.VPNs, id)
		}
		found[id] = k
	}
	slices.Sort(s.VPNs)
	for _, id := range s.VPNs {
		s.Known = append(s.Known, found[id])
	}
	return s, nil
}

func mark(l []vpn.Server) string {
	b, _ := json.Marshal(l)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// others lists the VPNs whose servers the user has changed since.
func (s saved) others() (out []string) {
	for id, m := range s.Marks {
		if l, err := vpn.UserServers(id); err == nil && l != nil && mark(l) != m {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// resolver asks for the addresses of a name.
type resolver func(ctx context.Context, name string) []netip.Addr

// addresses asks for all names of the servers.
func (r resolver) addresses(ctx context.Context, names []string) map[string][]netip.Addr {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		out  = map[string][]netip.Addr{}
		turn = make(chan struct{}, 4)
	)
	for _, n := range names {
		wg.Go(func() {
			turn <- struct{}{}
			defer func() { <-turn }()
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			l := r(ctx, n+".")
			mu.Lock()
			defer mu.Unlock()
			for _, ip := range l {
				out[n] = append(out[n], ip.Unmap())
			}
		})
	}
	wg.Wait()
	return out
}

// merge adds a new answer. A name may stand for many servers, and each answer
// brings some, so the others stay for a day.
func merge(old []seen, answer []netip.Addr, now time.Time) (out []seen) {
	if len(answer) == 0 {
		return old
	}
	for _, ip := range answer {
		x := seen{ip, now.Unix()}
		for _, o := range old {
			if o.IP == ip && now.Sub(time.Unix(o.At, 0)).Abs() < time.Hour {
				x = o
			}
		}
		if !slices.ContainsFunc(out, func(o seen) bool { return o.IP == ip }) {
			out = append(out, x)
		}
	}
	for _, o := range old {
		if !slices.ContainsFunc(out, func(x seen) bool { return x.IP == o.IP }) && now.Sub(time.Unix(o.At, 0)).Abs() < forget {
			out = append(out, o)
		}
	}
	out = out[:min(len(out), maxIPs)]
	slices.SortFunc(out, func(a, b seen) int { return a.IP.Compare(b.IP) })
	return out
}

// look finds the VPNs once more. What cannot be found now stays as it was.
// changed are those that the user has changed.
func look(ctx context.Context, s saved, r resolver) (out saved, changed []string, errs error) {
	out = saved{VPNs: s.VPNs, Marks: s.Marks, Known: make([]known, len(s.VPNs))}
	for i, id := range s.VPNs {
		k := known{}
		if i < len(s.Known) {
			k = s.Known[i]
		}
		w, err := vpn.WayOf(id)
		if err == nil && (len(w.Servers) == 0 || len(w.Servers) > maxServers) {
			err = errServer
		}
		switch {
		case k.Pinned && err == nil:
			if !slices.Equal(k.Devs, w.Devs) || !slices.EqualFunc(k.Servers, w.Servers, func(e end, x vpn.Server) bool { return e.Server == x }) {
				changed = append(changed, id)
			}
		case k.Pinned:
		case err != nil:
			errs = errors.Join(errs, err)
		default:
			old := k.Servers
			k = known{Devs: w.Devs, Pinned: w.ByUser}
			for _, x := range w.Servers {
				e := end{Server: x}
				for _, o := range old {
					if o.Host == x.Host {
						e.IPs = o.IPs
					}
				}
				k.Servers = append(k.Servers, e)
			}
		}
		out.Known[i] = k
	}
	found := r.addresses(ctx, out.names())
	for i, k := range out.Known {
		k.Servers = slices.Clone(k.Servers)
		for j, e := range k.Servers {
			if ip, err := netip.ParseAddr(e.Host); err == nil {
				k.Servers[j].IPs = []seen{{IP: ip}}
			} else {
				k.Servers[j].IPs = merge(e.IPs, found[e.Host], time.Now())
			}
		}
		out.Known[i] = k
	}
	return out, changed, errs
}

func (s saved) equal(o saved) bool { return reflect.DeepEqual(s, o) }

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

// door is one port of the servers with all addresses that have it.
type door struct {
	proto string
	port  uint16
	v6    bool
	ips   []netip.Addr
}

func (s saved) doors() (out []door) {
	for _, k := range s.Known {
		for _, e := range k.Servers {
			for _, x := range e.IPs {
				i := slices.IndexFunc(out, func(d door) bool { return d.proto == e.Proto && d.port == e.Port && d.v6 == x.IP.Is6() })
				if i < 0 {
					i = len(out)
					out = append(out, door{proto: e.Proto, port: e.Port, v6: x.IP.Is6()})
				}
				if !slices.Contains(out[i].ips, x.IP) {
					out[i].ips = append(out[i].ips, x.IP)
				}
			}
		}
	}
	for _, d := range out {
		slices.SortFunc(d.ips, netip.Addr.Compare)
	}
	slices.SortFunc(out, func(a, b door) int {
		return cmp.Or(cmp.Compare(a.proto, b.proto), cmp.Compare(a.port, b.port), a.ips[0].Compare(b.ips[0]))
	})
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
var devRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.=+-]{0,14}$`)
