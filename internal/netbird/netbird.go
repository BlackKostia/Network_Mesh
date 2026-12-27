// Package netbird talks to NetBird's own program on this computer: it reads the
// state of its network and turns it on and off. It does so with the program's
// command line, which stays the same while the protocol of its service changes.
package netbird

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Status is what "netbird status --json" tells.
type Status struct {
	State      string `json:"daemonStatus"`
	IP         string `json:"netbirdIp"` // with its mask
	IPv6       string `json:"netbirdIpv6"`
	Name       string `json:"fqdn"`
	Profile    string `json:"profileName"`
	Lazy       bool   `json:"lazyConnectionEnabled"` // devices connect only when needed
	Management struct {
		URL       string `json:"url"`
		Connected bool   `json:"connected"`
	} `json:"management"`
	Peers struct {
		Details []Peer `json:"details"`
	} `json:"peers"`
	SessionEnds time.Time `json:"sessionExpiresAt"`
}

// Peer is another device.
type Peer struct {
	Name     string   `json:"fqdn"`
	IP       string   `json:"netbirdIp"`
	IPv6     string   `json:"netbirdIpv6"`
	Key      string   `json:"publicKey"`
	State    string   `json:"status"`
	Type     string   `json:"connectionType"` // "P2P" or "Relayed"
	Networks []string `json:"networks"`       // subnets behind it that are in use, or names
}

// On reports whether the network is meant to be there, also while it connects.
func (s *Status) On() bool { return s.State == "Connected" || s.State == "Connecting" }

// Login reports whether somebody has to sign in first.
func (s *Status) Login() bool {
	return s.State == "NeedsLogin" || s.State == "LoginFailed" || s.State == "SessionExpired"
}

// IPs are the addresses of this computer in the network.
func (s *Status) IPs() []string { return addresses(s.IP, s.IPv6) }

// IPs are the addresses of the device.
func (p Peer) IPs() []string { return addresses(p.IP, p.IPv6) }

func addresses(list ...string) (out []string) {
	for _, a := range list {
		a, _, _ = strings.Cut(a, "/")
		if ip, err := netip.ParseAddr(a); err == nil {
			out = append(out, ip.String())
		}
	}
	return out
}

// Label is what to call the network: the user's name for it, or the name of an
// own server. The program tells both also while the network is off.
func (s *Status) Label() string {
	if s.Profile != "" && s.Profile != "default" {
		return s.Profile
	}
	u, err := url.Parse(s.Management.URL)
	if err != nil {
		return "NetBird"
	}
	host := u.Hostname()
	if _, err := netip.ParseAddr(host); err == nil || host == "" || host == "netbird.io" || strings.HasSuffix(host, ".netbird.io") {
		return "NetBird"
	}
	return host
}

// program finds NetBird's command. The administrator does not run what
// $PATH of a user leads to. On a Mac, members of the group admin can change
// /Applications without a password.
func program() string {
	for _, p := range places() {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if os.Geteuid() > 0 { // -1 on Windows
		if p, err := exec.LookPath("netbird"); err == nil {
			return p
		}
	}
	return ""
}

// Installed reports whether NetBird is on this computer, even if its service
// does not run.
func Installed() bool { return program() != "" }

// Start starts the service of NetBird. Only the administrator can do it.
func Start() error {
	p := program()
	if p == "" {
		return ErrNone
	}
	c := exec.Command(p, "service", "start")
	hide(c)
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("NetBird: %s", cmp.Or(reason(string(out)), err.Error()))
	}
	return nil
}

// ErrNone means that NetBird is not installed or its service does not run.
var ErrNone = errors.New("NetBird is not there")

// run returns what the command prints, and passes it on to live if that is not
// nil. Its warnings go elsewhere.
var run = func(ctx context.Context, live io.Writer, env []string, args ...string) (string, error) {
	p := program()
	if p == "" || !listens() {
		return "", ErrNone
	}
	c := exec.CommandContext(ctx, p, args...)
	c.Env = append(os.Environ(), env...)
	c.WaitDelay = time.Second
	hide(c)
	var out, bad bytes.Buffer
	c.Stdout, c.Stderr = &out, &bad
	if live != nil {
		c.Stdout = io.MultiWriter(&out, live)
	}
	if err := c.Run(); err != nil {
		return out.String(), fmt.Errorf("NetBird: %s", cmp.Or(reason(bad.String()), err.Error()))
	}
	return out.String(), nil
}

// reason picks the error out of what the command prints next to its log.
func reason(text string) string {
	if _, after, ok := strings.Cut("\n"+text, "\nError: "); ok {
		text = after
	}
	return strings.TrimSpace(text)
}

// Ask reads the state.
func Ask(ctx context.Context) (*Status, error) {
	out, err := run(ctx, nil, nil, "status", "--json")
	if err != nil {
		return nil, err
	}
	return parse(out)
}

func parse(out string) (*Status, error) {
	s := &Status{}
	if i := strings.Index(out, "{"); i >= 0 {
		if err := json.Unmarshal([]byte(out[i:]), s); err != nil {
			return nil, fmt.Errorf("NetBird: %w", err)
		}
	} else if _, after, ok := strings.Cut(out, "Daemon status: "); ok {
		// Without a sign-in, older versions answer in words.
		s.State, _, _ = strings.Cut(after, "\n")
		s.State = strings.TrimSpace(s.State)
	}
	if s.State == "" { // older versions do not say it
		s.State = "Idle"
		if s.Management.Connected {
			s.State = "Connected"
		}
	}
	return s, nil
}

var signing struct {
	sync.Mutex
	stop context.CancelFunc
}

// Up connects. A server and a setup key are for the first time, both may be
// empty. Without a key, NetBird may open the browser for a sign-in and wait for
// it. Up does not: it returns, and the state tells how it goes on.
func Up(server, key string) error {
	args, env := []string{"up"}, []string{}
	if server != "" {
		args = append(args, "--management-url", server)
	}
	if key != "" {
		env = append(env, "NB_SETUP_KEY="+key) // other users can read arguments
	}
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Minute)
	signing.Lock()
	if signing.stop != nil {
		signing.stop() // it waits for a browser window that may be closed
	}
	signing.stop = stop
	signing.Unlock()
	done, browser := make(chan error, 1), make(link, 1)
	go func() {
		defer stop()
		_, err := run(ctx, browser, env, args...)
		done <- err
	}()
	deadline := time.After(patience)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			return err
		case <-browser:
			return nil
		case <-deadline:
			return nil
		case <-tick.C:
			actx, cancel := context.WithTimeout(ctx, 3*time.Second)
			s, err := Ask(actx)
			cancel()
			if err == nil && s.State == "Connected" {
				return nil
			}
		}
	}
}

// patience is how long Up waits for a slow server. NetBird itself gives up a
// server that does not answer after half a minute, and says why.
var patience = 45 * time.Second

// link gets a signal when the command prints the address of the sign-in page.
type link chan struct{}

func (l link) Write(b []byte) (int, error) {
	if bytes.Contains(b, []byte("://")) {
		select {
		case l <- struct{}{}:
		default:
		}
	}
	return len(b), nil
}

// Down disconnects until the next Up or restart of the computer.
func Down() error {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	_, err := run(ctx, nil, nil, "down")
	return err
}
