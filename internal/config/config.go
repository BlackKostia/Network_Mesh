// Package config stores the user's networks, bridges, local ports and
// settings in one JSON file.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/idna"
	"tailscale.com/net/tsaddr"
)

// Bridge kinds.
const (
	BridgePort   = "port"   // one port of our node in From leads to one address in To
	BridgeDevice = "device" // every TCP port of our node in From leads to the same port of one device in To
	BridgeSubnet = "subnet" // our node in From advertises subnets that are reachable in To
)

// SystemPrefix marks a side of a bridge that is a network of this computer and
// not one of our profiles: "if:eth0", or SystemAny for all of them.
const (
	SystemPrefix = "if:"
	SystemAny    = SystemPrefix + "*"
)

// SystemInterface returns the interface name in a bridge side, or an empty
// name for SystemAny. It is false for a profile.
func SystemInterface(side string) (string, bool) {
	name, ok := strings.CutPrefix(side, SystemPrefix)
	if name == "*" {
		name = ""
	}
	return name, ok && side != SystemPrefix
}

// Profile is one Tailscale (or Headscale) network connection.
type Profile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Alias is the short name used in "<device>.<alias>.tsm" addresses.
	Alias        string `json:"alias"`
	Hostname     string `json:"hostname"`
	ControlURL   string `json:"controlURL,omitempty"`
	AcceptRoutes bool   `json:"acceptRoutes"`
	// ExitNode is the stable ID of the device that opens sites outside the
	// network. Only sites assigned to this network go through it.
	ExitNode string `json:"exitNode,omitempty"`
	Enabled  bool   `json:"enabled"`
	// LastSuffix is the MagicDNS suffix seen on the last connection. It lets
	// the proxy refuse names of a network that is currently offline instead of
	// sending them to the public internet.
	LastSuffix string `json:"lastSuffix,omitempty"`
}

// Bridge carries connections that arrive from network From into network To.
// Each side is a profile ID or a system network, see SystemPrefix.
type Bridge struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	From       string   `json:"from"`
	To         string   `json:"to"`
	Proto      string   `json:"proto,omitempty"`
	ListenPort uint16   `json:"listenPort,omitempty"`
	TargetHost string   `json:"targetHost,omitempty"`
	TargetPort uint16   `json:"targetPort,omitempty"`
	Subnets    []string `json:"subnets,omitempty"`
	// VirtualIP is where this computer finds the device of a BridgeDevice that
	// starts in a system network. The engine assigns it.
	VirtualIP string `json:"virtualIP,omitempty"`
	Enabled   bool   `json:"enabled"`
}

// Forward opens a port on this computer that leads to an address in a network.
type Forward struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Profile    string `json:"profile"`
	Proto      string `json:"proto"`
	ListenHost string `json:"listenHost"`
	ListenPort uint16 `json:"listenPort"`
	TargetHost string `json:"targetHost"`
	TargetPort uint16 `json:"targetPort"`
	Enabled    bool   `json:"enabled"`
}

// Site is a web site, or any other name, that always opens through one network.
// It includes the subdomains of its host.
type Site struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"` // what to open
	Host    string `json:"host"`
	Profile string `json:"profile"`
	Enabled bool   `json:"enabled"`
}

// Match reports whether host belongs to the site.
func (s Site) Match(host string) bool {
	if host == s.Host {
		return true
	}
	_, err := netip.ParseAddr(s.Host)
	return err != nil && strings.HasSuffix(host, "."+s.Host)
}

// normalize fills Host from URL. An address without a scheme is fine too.
func (s *Site) normalize() error {
	raw := strings.TrimSpace(s.URL)
	if !strings.Contains(raw, "://") {
		scheme := "https://"
		host, _, _ := strings.Cut(raw, "/")
		if _, err := netip.ParseAddrPort(host); err == nil || !strings.Contains(host, ".") || parseAddr(host).IsValid() {
			scheme = "http://" // devices rarely have a certificate for these
		}
		raw = scheme + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.User != nil {
		return bad("bad_site", s.URL)
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip := parseAddr(host); ip.IsValid() {
		host = ip.Unmap().String()
	} else if host, err = idna.Lookup.ToASCII(host); err != nil || !validHost(host) {
		return bad("bad_site", s.URL)
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || parseAddr(host).IsLoopback() || parseAddr(host).IsUnspecified() {
		return bad("bad_site", s.URL)
	}
	s.URL, s.Host = raw, host
	return nil
}

func parseAddr(s string) netip.Addr { a, _ := netip.ParseAddr(s); return a }

// Settings holds application-wide options.
type Settings struct {
	ProxyEnabled bool   `json:"proxyEnabled"`
	ProxyPort    uint16 `json:"proxyPort"`
	// AllowDirect lets the proxy open addresses outside every network directly.
	AllowDirect bool `json:"allowDirect"`
	// KeepRunning hides the window in the tray when it is closed.
	KeepRunning bool   `json:"keepRunning"`
	Language    string `json:"language"`
	// VirtualNet is the network of the virtual adapter, chosen on first use.
	VirtualNet string `json:"virtualNet,omitempty"`
}

// Config is the whole file.
type Config struct {
	Profiles []Profile `json:"profiles"`
	Bridges  []Bridge  `json:"bridges"`
	Forwards []Forward `json:"forwards"`
	Sites    []Site    `json:"sites"`
	Settings Settings  `json:"settings"`
}

// Default returns the configuration of a fresh install.
func Default() Config {
	return Config{
		Profiles: []Profile{},
		Bridges:  []Bridge{},
		Forwards: []Forward{},
		Sites:    []Site{},
		Settings: Settings{ProxyEnabled: true, ProxyPort: 11055, AllowDirect: true, KeepRunning: true, Language: "uk"},
	}
}

// Clone returns a deep copy.
func (c Config) Clone() Config {
	c.Profiles = append([]Profile{}, c.Profiles...)
	c.Forwards = append([]Forward{}, c.Forwards...)
	c.Sites = append([]Site{}, c.Sites...)
	c.Bridges = append([]Bridge{}, c.Bridges...)
	for i := range c.Bridges {
		c.Bridges[i].Subnets = slices.Clone(c.Bridges[i].Subnets)
	}
	return c
}

// Profile finds a profile by ID.
func (c *Config) Profile(id string) *Profile {
	for i := range c.Profiles {
		if c.Profiles[i].ID == id {
			return &c.Profiles[i]
		}
	}
	return nil
}

// NewID returns a random identifier.
func NewID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// DefaultDir is the per-user data directory.
func DefaultDir() (string, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	// The program used to be called Tailscale Many. A folder from that time
	// stays where it is, because a running service may use it.
	if old := filepath.Join(d, "tailscale-many"); exists(old) {
		return old, nil
	}
	return filepath.Join(d, "network-mesh"), nil
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func path(dir string) string { return filepath.Join(dir, "config.json") }

// Load reads the configuration, or returns the default if there is none yet.
func Load(dir string) (Config, error) {
	c := Default()
	b, err := os.ReadFile(path(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path(dir), err)
	}
	return c, c.Validate()
}

// Save writes the configuration atomically.
func Save(dir string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "config-*.tmp") // created with mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path(dir))
}

// Error is a validation error with a stable code that the UI translates.
type Error struct{ Code, Detail string }

func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + ": " + e.Detail
}

func bad(code string, detail ...string) error {
	return &Error{Code: code, Detail: strings.Join(detail, " ")}
}

var labelRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidLabel reports whether s can be used as a DNS label.
func ValidLabel(s string) bool { return labelRE.MatchString(s) }

func validHost(h string) bool {
	if _, err := netip.ParseAddr(h); err == nil {
		return true
	}
	if h == "" || len(h) > 253 {
		return false
	}
	for _, l := range strings.Split(strings.TrimSuffix(strings.ToLower(h), "."), ".") {
		if !ValidLabel(l) {
			return false
		}
	}
	return true
}

// Validate normalizes the configuration and checks it as a whole, so that no
// two entries claim the same address.
func (c *Config) Validate() error {
	aliases := map[string]bool{}
	ids := map[string]bool{}
	for i := range c.Profiles {
		p := &c.Profiles[i]
		p.Name = strings.TrimSpace(p.Name)
		p.Alias = strings.ToLower(strings.TrimSpace(p.Alias))
		p.Hostname = strings.ToLower(strings.TrimSpace(p.Hostname))
		p.ControlURL = strings.TrimRight(strings.TrimSpace(p.ControlURL), "/")
		// The ID becomes a directory name that is removed with the profile.
		if !ValidLabel(p.ID) || ids[p.ID] {
			return bad("bad_id", p.ID)
		}
		ids[p.ID] = true
		if p.Name == "" {
			return bad("name_required")
		}
		if !ValidLabel(p.Alias) {
			return bad("bad_alias", p.Alias)
		}
		if aliases[p.Alias] {
			return bad("alias_taken", p.Alias)
		}
		aliases[p.Alias] = true
		if !ValidLabel(p.Hostname) {
			return bad("bad_hostname", p.Hostname)
		}
		if p.ControlURL != "" {
			u, err := url.Parse(p.ControlURL)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return bad("bad_control_url", p.ControlURL)
			}
		}
	}

	type listen struct {
		where, proto string
		port         uint16
	}
	used := map[listen]bool{}
	devices := map[string]bool{}
	type route struct {
		from   string
		system bool // all system networks share one routing table
		p      netip.Prefix
	}
	var routes []route
	for i := range c.Bridges {
		b := &c.Bridges[i]
		b.Name = strings.TrimSpace(b.Name)
		b.TargetHost = strings.TrimSpace(b.TargetHost)
		_, fromSystem := SystemInterface(b.From)
		_, toSystem := SystemInterface(b.To)
		if !fromSystem && c.Profile(b.From) == nil || !toSystem && c.Profile(b.To) == nil {
			return bad("unknown_network")
		}
		if fromSystem && toSystem && b.Kind == BridgeSubnet {
			return bad("bridge_subnet_system") // that is ordinary routing
		}
		if b.From == b.To {
			return bad("bridge_same_network")
		}
		switch b.Kind {
		case BridgePort:
			if b.Proto != "tcp" && b.Proto != "udp" {
				return bad("bad_proto", b.Proto)
			}
			if b.ListenPort == 0 || b.TargetPort == 0 {
				return bad("bad_port")
			}
			if !validHost(b.TargetHost) {
				return bad("bad_target", b.TargetHost)
			}
			k := listen{b.From, b.Proto, b.ListenPort}
			if used[k] {
				return bad("port_taken", fmt.Sprint(b.ListenPort))
			}
			used[k] = true
			b.Subnets = nil
		case BridgeDevice:
			if !validHost(b.TargetHost) {
				return bad("bad_target", b.TargetHost)
			}
			// From a system network each device gets an address of its own.
			if devices[b.From] && !fromSystem {
				return bad("device_bridge_taken")
			}
			devices[b.From] = true
			b.Proto, b.ListenPort, b.TargetPort, b.Subnets = "tcp", 0, 0, nil
		case BridgeSubnet:
			if len(b.Subnets) == 0 {
				return bad("subnet_required")
			}
			for j, s := range b.Subnets {
				p, err := netip.ParsePrefix(strings.TrimSpace(s))
				if err != nil || p.Bits() == 0 {
					return bad("bad_subnet", s)
				}
				p = p.Masked()
				if p.Overlaps(tsaddr.CGNATRange()) || p.Overlaps(tsaddr.TailscaleULARange()) ||
					p.Addr().IsLoopback() || p.Addr().IsMulticast() || p.Addr().IsLinkLocalUnicast() {
					return bad("bad_subnet", s)
				}
				if fromSystem && (!p.Addr().Is4() || p.Bits() < 8) {
					return bad("bad_subnet", s)
				}
				b.Subnets[j] = p.String()
				for _, r := range routes {
					if (r.from == b.From || r.system && fromSystem) && r.p.Overlaps(p) {
						return bad("subnet_taken", s)
					}
				}
				routes = append(routes, route{b.From, fromSystem, p})
			}
			b.Proto, b.ListenPort, b.TargetPort, b.TargetHost = "tcp", 0, 0, ""
		default:
			return bad("bad_kind", b.Kind)
		}
	}

	for i := range c.Forwards {
		f := &c.Forwards[i]
		f.Name = strings.TrimSpace(f.Name)
		f.TargetHost = strings.TrimSpace(f.TargetHost)
		f.ListenHost = strings.TrimSpace(f.ListenHost)
		if f.ListenHost == "" {
			f.ListenHost = "127.0.0.1"
		}
		if c.Profile(f.Profile) == nil {
			return bad("unknown_network")
		}
		if f.Proto != "tcp" && f.Proto != "udp" {
			return bad("bad_proto", f.Proto)
		}
		if f.ListenPort == 0 || f.TargetPort == 0 {
			return bad("bad_port")
		}
		if net.ParseIP(f.ListenHost) == nil {
			return bad("bad_listen_host", f.ListenHost)
		}
		if !validHost(f.TargetHost) {
			return bad("bad_target", f.TargetHost)
		}
		k := listen{"local " + f.ListenHost, f.Proto, f.ListenPort}
		if used[k] || (f.Proto == "tcp" && c.Settings.ProxyEnabled && f.ListenPort == c.Settings.ProxyPort) {
			return bad("port_taken", fmt.Sprint(f.ListenPort))
		}
		used[k] = true
	}

	sites := map[string]bool{}
	for i := range c.Sites {
		s := &c.Sites[i]
		s.Name = strings.TrimSpace(s.Name)
		if err := s.normalize(); err != nil {
			return err
		}
		if c.Profile(s.Profile) == nil {
			return bad("unknown_network")
		}
		if sites[s.Host] {
			return bad("site_taken", s.Host)
		}
		sites[s.Host] = true
	}

	if c.Settings.ProxyPort == 0 {
		return bad("bad_port")
	}
	if c.Settings.Language != "en" {
		c.Settings.Language = "uk"
	}
	return nil
}
