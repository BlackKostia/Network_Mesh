package vpn

import (
	"context"
	"errors"
	"net"
	"runtime"
	"strings"
	"sync"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"

	"network-mesh/internal/elevate"
)

// tsID is the network of Tailscale's own program. It has only one at a time.
const tsID = "ts:"

var tsName struct { // the last known, because the program forgets it when it is off
	sync.Mutex
	name string
}

// tailscale finds the network of Tailscale's own program, on or off. Without a
// sign-in there is nothing to turn on.
func tailscale() []VPN {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var c local.Client
	st, err := c.StatusWithoutPeers(ctx)
	if err != nil {
		return nil
	}
	v, ok := tailscaleOf(st)
	if !ok {
		return nil
	}
	if p, err := c.GetPrefs(ctx); err == nil && !tailscaleServer(p.ControlURL) {
		v.Kind = "Headscale"
	}
	tsName.Lock()
	defer tsName.Unlock()
	if v.Name != "" {
		tsName.name = v.Name
	} else if v.Name = tsName.name; v.Name == "" {
		v.Name = v.Kind
	}
	return []VPN{v}
}

func tailscaleOf(st *ipnstate.Status) (VPN, bool) {
	v := VPN{ID: tsID, Kind: "Tailscale", System: true}
	switch st.BackendState {
	case ipn.Running.String(), ipn.Starting.String():
		v.On = true
	case ipn.Stopped.String():
	default:
		return v, false
	}
	if st.CurrentTailnet != nil {
		v.Name = st.CurrentTailnet.Name
	}
	ips := map[string]bool{}
	for _, ip := range st.TailscaleIPs {
		ips[ip.String()] = true
	}
	// What leads through this network is saved with its adapter, so that is
	// needed also while the network is off.
	v.Devs = adapterOf(v.On, ips, map[string]string{"linux": "tailscale0", "windows": "Tailscale"}[runtime.GOOS])
	return v, true
}

// adapterOf finds the adapter with one of the addresses, or the usual one of a
// network that is off.
func adapterOf(on bool, ips map[string]bool, usual string) (devs []string) {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if on && holds(i, ips) || !on && i.Name == usual {
			devs = []string{i.Name}
		}
	}
	if len(devs) == 0 && !on && usual != "" {
		devs = []string{usual}
	}
	return devs
}

func holds(i net.Interface, ips map[string]bool) bool {
	addrs, _ := i.Addrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && ips[n.IP.String()] {
			return true
		}
	}
	return false
}

func tailscaleServer(url string) bool {
	host, _, _ := strings.Cut(strings.TrimPrefix(url, "https://"), "/")
	return url == "" || host == "tailscale.com" || strings.HasSuffix(host, ".tailscale.com")
}

// setTailscale turns Tailscale's own program on or off, like its own switch. On
// Linux it obeys only the administrator, or the user that "tailscale set
// --operator" names.
func setTailscale(exe string, on bool) error {
	err := wantTailscale(on)
	if local.IsAccessDeniedError(err) {
		_, err = elevate.Run(exe, "helper", "vpn", map[bool]string{true: "up", false: "down"}[on], tsID)
	}
	if err != nil {
		return err
	}
	// It answers before it has done so.
	for range 40 {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		st, err := (&local.Client{}).StatusWithoutPeers(ctx)
		cancel()
		if err != nil {
			return err
		}
		switch st.BackendState {
		case ipn.Running.String():
			if on {
				return nil
			}
		case ipn.NeedsLogin.String():
			return errors.New("Tailscale: " + st.BackendState)
		case ipn.Stopped.String():
			if !on {
				return nil
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	return nil // the page shows how it goes on
}

func wantTailscale(on bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := (&local.Client{}).EditPrefs(ctx, &ipn.MaskedPrefs{Prefs: ipn.Prefs{WantRunning: on}, WantRunningSet: true})
	return err
}
