package vpn

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"runtime"
	"strings"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
	"network-mesh/internal/netbird"
)

// nbID is the network of NetBird. It has only one at a time.
const nbID = "nb:"

// askNetBird is replaced by tests.
var askNetBird = netbird.Ask

func netBird() []VPN {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	s, err := askNetBird(ctx)
	if err != nil {
		return nil
	}
	v := VPN{ID: nbID, Kind: "NetBird", Name: s.Label(), System: true, On: s.On(), Login: s.Login()}
	ips := map[string]bool{}
	for _, ip := range s.IPs() {
		ips[ip] = true
	}
	usual := map[string]string{"darwin": "utun100"}[runtime.GOOS]
	if usual == "" {
		usual = "wt0"
	}
	// NetBird does not tell the address if another user has turned it on.
	v.Devs = adapterOf(v.On && len(ips) > 0, ips, usual)
	return []VPN{v}
}

// setNetBird turns NetBird on or off, like its own switch.
func setNetBird(exe string, on bool) error {
	if on {
		return noNetBird(netbird.Up("", ""))
	}
	err := netbird.Down()
	if err != nil && !errors.Is(err, netbird.ErrNone) {
		// Only the administrator can end what another user has begun. The other
		// way around, the network would belong to the administrator.
		_, err = elevate.Run(exe, "helper", "vpn", "down", nbID)
	}
	return noNetBird(err)
}

// JoinNetBird connects for the first time, to NetBird's cloud if there is no
// server. Without a key, NetBird opens the browser for a sign-in.
func JoinNetBird(server, key string) error {
	server, err := checkNetBird(server, key)
	if err != nil {
		return err
	}
	return noNetBird(netbird.Up(server, key))
}

var setupKeyRE = regexp.MustCompile(`^[\w-]{0,100}$`)

func checkNetBird(server, key string) (string, error) {
	if !setupKeyRE.MatchString(key) {
		return "", &config.Error{Code: "netbird_key"}
	}
	if server == "" {
		return "", nil
	}
	if !strings.Contains(server, "://") {
		server = "https://" + server
	}
	u, err := url.Parse(server)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" {
		return "", &config.Error{Code: "bad_control_url", Detail: server}
	}
	return strings.TrimRight(server, "/"), nil
}

func noNetBird(err error) error {
	if errors.Is(err, netbird.ErrNone) {
		return &config.Error{Code: "vpn_no_app", Detail: "NetBird"}
	}
	return err
}
