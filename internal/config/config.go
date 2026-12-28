// Package config stores the user's networks, bridges, local ports and
// settings in one JSON file.
package config

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"golang.org/x/net/idna"

	"network-mesh/internal/lang"
	"network-mesh/internal/vault"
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

// VPNPrefixes start the ID of a VPN that another program manages. Such an ID
// stays the same, while the adapter of an OpenVPN connection depends on which
// one came first.
var VPNPrefixes = []string{"nm:", "wg:", "ovpn:", "ovp:", "nc:"}

// IsVPN reports whether a side is a VPN of another program.
func IsVPN(side string) bool {
	return len(side) <= 200 && !strings.ContainsFunc(side, unicode.IsControl) &&
		slices.ContainsFunc(VPNPrefixes, func(p string) bool { return len(side) > len(p) && strings.HasPrefix(side, p) })
}

var adapters atomic.Pointer[map[string]string]

// SetAdapters says which adapter each running VPN has now.
func SetAdapters(byVPN map[string]string) { adapters.Store(&byVPN) }

// SystemInterface returns the interface name in a bridge side, or an empty
// name for SystemAny. It is false for a profile. For a VPN that is off, it is a
// name that no interface has.
func SystemInterface(side string) (string, bool) {
	if IsVPN(side) {
		if name, ok := strings.CutPrefix(side, "wg:"); ok {
			return name, true
		}
		if m := adapters.Load(); m != nil && (*m)[side] != "" {
			return (*m)[side], true
		}
		return side, true
	}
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
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	From       string `json:"from"`
	To         string `json:"to"`
	Proto      string `json:"proto,omitempty"`
	ListenPort uint16 `json:"listenPort,omitempty"`
	TargetHost string `json:"targetHost,omitempty"`
	TargetPort uint16 `json:"targetPort,omitempty"`
	// More are further ports of a BridgePort, such as "5001-5010, 27015". Each
	// has the same number on both sides.
	More    string   `json:"more,omitempty"`
	Subnets []string `json:"subnets,omitempty"`
	// VirtualIP is where this computer finds the device of a BridgeDevice that
	// starts in a system network. The engine assigns it.
	VirtualIP string `json:"virtualIP,omitempty"`
	// Allow limits who may use the bridge: devices of From as AllowNode plus
	// their stable ID, and addresses or subnets. Empty means everybody.
	Allow []string `json:"allow,omitempty"`
	// Expires is when a temporary bridge turns itself off.
	Expires *time.Time `json:"expires,omitempty"`
	Enabled bool       `json:"enabled"`
}

// AllowNode marks a device in Bridge.Allow.
const AllowNode = "node:"

// Reserve is one device that can be reached in several ways. When the first way
// fails, connections take the next one.
type Reserve struct {
	ID string `json:"id"`
	// Name is a DNS label. "<name>.tsm" always takes the best way.
	Name    string `json:"name"`
	Ways    []Way  `json:"ways"` // the preferred one first
	Enabled bool   `json:"enabled"`
}

// Way is a device as one network knows it.
type Way struct {
	Net  string `json:"net"` // a profile ID or a system network
	Host string `json:"host"`
	// Known are all names and addresses of the device in Net, and its stable ID
	// as AllowNode. They were seen on the last connection and are needed most
	// when the network is off.
	Known []string `json:"known,omitempty"`
}

// Is reports whether host, in lower case, means the device of the way.
func (w Way) Is(host string) bool {
	return host == strings.ToLower(strings.TrimSuffix(w.Host, ".")) || slices.Contains(w.Known, host)
}

// Mode is a named set of what is turned on together.
type Mode struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Profiles []string `json:"profiles"`
	Bridges  []string `json:"bridges"`
	Forwards []string `json:"forwards"`
	Sites    []string `json:"sites"`
	// VPNs are those that other programs manage. The window turns them on and
	// off. Without a list, a mode leaves them as they are.
	VPNs []string `json:"vpns"`
}

// Device is a device that the user has added by its address. Most kinds of
// networks cannot say who is in them.
type Device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Net  string `json:"net"` // a profile ID or a system network
	Host string `json:"host"`
}

// Watch is something in a network that has to open. The program looks every few
// minutes whether it does.
type Watch struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Net  string `json:"net"` // a profile ID or a system network
	Host string `json:"host"`
	// Port is 0 for a device that only has to answer.
	Port uint16 `json:"port,omitempty"`
}

// maxWatches keeps the program from looking all the time.
const maxWatches = 100

// target is what has to open, whatever its name.
func (w Watch) target() Watch { return Watch{Net: w.Net, Host: w.Host, Port: w.Port} }

// normalize takes the address of a site or "host:port" as the host.
func (w *Watch) normalize() error {
	raw, name := strings.TrimSpace(w.Host), strings.TrimSpace(w.Name)
	host, port := raw, ""
	if scheme, _, ok := strings.Cut(raw, "://"); ok {
		u, err := url.Parse(raw)
		if err != nil || u.User != nil {
			return bad("bad_target", raw)
		}
		host, port = u.Hostname(), cmp.Or(u.Port(), map[string]string{"http": "80", "https": "443", "ftp": "21", "ssh": "22", "rdp": "3389", "smb": "445"}[strings.ToLower(scheme)])
	} else {
		host, _, _ = strings.Cut(raw, "/")
		if h, p, err := net.SplitHostPort(host); err == nil {
			host, port = h, p
		}
	}
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return bad("bad_port")
		}
		w.Port = uint16(n)
	}
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if ip := parseAddr(host); ip.IsValid() {
		if ip = ip.Unmap(); ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
			return bad("bad_target", raw)
		}
		host = ip.String()
	} else if !validHost(host) {
		ascii, err := idna.Lookup.ToASCII(host)
		if err != nil || !validHost(ascii) {
			return bad("bad_target", raw)
		}
		host = ascii
	}
	w.Host, w.Name = host, cmp.Or(name, host)
	return nil
}

// Pin is a device that the user wants at hand.
type Pin struct {
	Net  string `json:"net"` // a profile ID or a system network
	Host string `json:"host"`
	Name string `json:"name"`
}

// Apply turns on what the mode lists and turns off everything else.
func (c *Config) Apply(m Mode) {
	for i := range c.Profiles {
		c.Profiles[i].Enabled = slices.Contains(m.Profiles, c.Profiles[i].ID)
	}
	for i := range c.Bridges {
		c.Bridges[i].Enabled = slices.Contains(m.Bridges, c.Bridges[i].ID)
	}
	for i := range c.Forwards {
		c.Forwards[i].Enabled = slices.Contains(m.Forwards, c.Forwards[i].ID)
	}
	for i := range c.Sites {
		c.Sites[i].Enabled = slices.Contains(m.Sites, c.Sites[i].ID)
	}
}

// Merge adds the entries of a backup. Entries with the same ID are replaced,
// others stay. Unless open is set, what would let other devices in stays off if
// it is not on already: a bridge that is new here, or not the same as here.
func (c *Config) Merge(from Config, open bool) {
	if !open {
		from.Bridges, from.Forwards = slices.Clone(from.Bridges), slices.Clone(from.Forwards)
		for i, b := range from.Bridges {
			from.Bridges[i].Enabled = b.Enabled && slices.ContainsFunc(c.Bridges, func(o Bridge) bool { return reflect.DeepEqual(o, b) })
		}
		for i, f := range from.Forwards {
			ip, err := netip.ParseAddr(f.ListenHost)
			from.Forwards[i].Enabled = f.Enabled && (err == nil && ip.IsLoopback() || slices.Contains(c.Forwards, f))
		}
	}
	for _, p := range from.Profiles {
		if old := c.Profile(p.ID); old != nil {
			*old = p
			continue
		}
		base := p.Alias
		for n := 2; slices.ContainsFunc(c.Profiles, func(o Profile) bool { return o.Alias == p.Alias }); n++ {
			p.Alias = fmt.Sprintf("%s-%d", base, n)
		}
		c.Profiles = append(c.Profiles, p)
	}
	merge(&c.Bridges, from.Bridges, func(b Bridge) string { return b.ID })
	merge(&c.Forwards, from.Forwards, func(f Forward) string { return f.ID })
	merge(&c.Sites, from.Sites, func(s Site) string { return s.ID })
	merge(&c.Reserves, from.Reserves, func(r Reserve) string { return r.ID })
	merge(&c.Programs, from.Programs, func(p Program) string { return p.ID })
	merge(&c.Devices, from.Devices, func(d Device) string { return d.ID })
	for _, w := range from.Watches {
		// The same thing may be here under another ID.
		c.Watches = slices.DeleteFunc(c.Watches, func(o Watch) bool { return o.ID != w.ID && o.target() == w.target() })
	}
	merge(&c.Watches, from.Watches, func(w Watch) string { return w.ID })
	merge(&c.Modes, from.Modes, func(m Mode) string { return m.ID })
	for k, v := range from.Users {
		c.Users[k] = v
	}
	// These depend on the computer.
	from.Settings.VirtualNet = c.Settings.VirtualNet
	from.Settings.AllApps, from.Settings.PoolNet = c.Settings.AllApps, c.Settings.PoolNet
	c.Settings = from.Settings
}

func merge[T any](to *[]T, from []T, id func(T) string) {
	for _, v := range from {
		if i := slices.IndexFunc(*to, func(o T) bool { return id(o) == id(v) }); i >= 0 {
			(*to)[i] = v
		} else {
			*to = append(*to, v)
		}
	}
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
	// Backup is another network to use while the first one does not work.
	Backup string `json:"backup,omitempty"`
	// AllApps opens it that way in all programs and not only in browsers. It
	// works together with the setting of the same name.
	AllApps bool `json:"allApps,omitempty"`
	Enabled bool `json:"enabled"`
}

// Invite lets somebody use one service for a while. The guest needs no program,
// only the link.
type Invite struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Token is the secret in the link.
	Token string `json:"token"`
	// Kind is web for a site, which this computer passes on, or tcp for any
	// other service, which opens to the guest's address. A file is kept here for
	// the guest to download.
	Kind string `json:"kind"`
	Net  string `json:"net"` // where the service is: a profile ID or a system network
	Host string `json:"host"`
	Port uint16 `json:"port"`
	TLS  bool   `json:"tls,omitempty"`  // the site itself uses HTTPS
	Path string `json:"path,omitempty"` // the page to open first
	File string `json:"file,omitempty"` // of a file: the name of the copy
	// Via is where the guest comes from: a profile ID, a system network, or
	// PublicPrefix and a profile ID for anybody on the internet.
	Via        string `json:"via"`
	ListenPort uint16 `json:"listenPort"` // for tcp, the service is on the next one
	// Once means that only the first guest gets in.
	Once    bool      `json:"once,omitempty"`
	Expires time.Time `json:"expires"`
	// Guests are the devices that a tcp invitation is open to, and who has used
	// one that is for a single guest.
	Guests []string `json:"guests,omitempty"`
}

// The kinds of Invite, and the prefix of Via for the whole internet.
const (
	InviteWeb    = "web"
	InviteTCP    = "tcp"
	InviteFile   = "file"
	PublicPrefix = "public:"
)

// PublicPorts are what Tailscale Funnel can use.
var PublicPorts = []uint16{443, 8443, 10000}

// MaxInvite is how long an invitation can last.
const MaxInvite = 31 * 24 * time.Hour

func (c *Config) validateInvites() error {
	type place struct {
		via  string
		port uint16
	}
	places := map[place]bool{}
	for i := range c.Invites {
		v := &c.Invites[i]
		v.Name, v.Host = strings.TrimSpace(v.Name), strings.ToLower(strings.TrimSuffix(strings.TrimSpace(v.Host), "."))
		if v.Kind != InviteWeb && v.Kind != InviteTCP && (v.Kind != InviteFile || !ValidLabel(v.File)) {
			return bad("bad_kind")
		}
		if !validHost(v.Host) {
			return bad("bad_target", v.Host)
		}
		if v.Port == 0 {
			return bad("bad_port")
		}
		if len(v.Token) < 20 || !ValidLabel(v.ID) {
			return bad("bad_id", v.ID)
		}
		if v.Path != "" && !strings.HasPrefix(v.Path, "/") {
			v.Path = "/" + v.Path
		}
		if _, sys := SystemInterface(v.Net); !sys && c.Profile(v.Net) == nil {
			return bad("unknown_network")
		}
		via, public := strings.CutPrefix(v.Via, PublicPrefix)
		if name, sys := SystemInterface(via); sys && (public || name == "") || !sys && c.Profile(via) == nil {
			return bad("unknown_network")
		}
		if public && v.Kind == InviteTCP {
			return bad("public_web_only")
		}
		if public != (v.ListenPort < 1024 || slices.Contains(PublicPorts, v.ListenPort)) || v.ListenPort == 65535 {
			return bad("bad_port")
		}
		for _, p := range []uint16{v.ListenPort, v.ListenPort + 1} {
			if places[place{v.Via, p}] {
				return bad("bad_port")
			}
			places[place{v.Via, p}] = true
			if public {
				break
			}
		}
	}
	return nil
}

// Program is a program of this computer whose connections go into one network,
// whatever the others do.
type Program struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Command is what to start, with arguments in quotes if they need them.
	Command string `json:"command"`
	Net     string `json:"net"` // a profile ID or a system network
	// Direct lets connections that the network does not know leave the usual
	// way. Otherwise they are refused. It only matters for a profile: a system
	// network gets everything.
	Direct bool `json:"direct"`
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
	KeepRunning bool `json:"keepRunning"`
	// QuietQuit ends the program without asking first.
	QuietQuit bool   `json:"quietQuit"`
	Language  string `json:"language"`
	// Theme is "light", "dark", or empty for that of the system.
	Theme string `json:"theme,omitempty"`
	// Expert shows at once what is folded away for most users.
	Expert bool `json:"expert,omitempty"`
	// Notify shows desktop notifications about problems.
	Notify bool `json:"notify"`
	// NoFiles refuses files from other devices.
	NoFiles bool `json:"noFiles"`
	// FilesDir is where they are saved, or empty for the usual folder.
	FilesDir string `json:"filesDir,omitempty"`
	// Updates lets the window look for new versions of the program.
	Updates bool `json:"updates"`
	// VirtualNet is the network of the virtual adapter, chosen on first use.
	VirtualNet string `json:"virtualNet,omitempty"`
	// AllApps gives every device an address on the virtual adapter, so that all
	// programs of this computer reach it.
	AllApps bool `json:"allApps"`
	// PoolNet holds those addresses. It stays when AllApps is turned off, so
	// that turning it on again does not ask for the password.
	PoolNet string `json:"poolNet,omitempty"`
}

// Home is a VPN that other devices at home use through this computer. It is
// never changed, only replaced.
type Home struct {
	VPN string `json:"vpn"`           // its ID, or HomeDirect
	Net string `json:"net,omitempty"` // its adapter
	// The home network: the computer's adapter and address in it, and its
	// router.
	Iface  string `json:"iface"`
	Prefix string `json:"prefix"`
	Router string `json:"router"`
	MAC    string `json:"mac,omitempty"`
	// Shared means that the settings of the VPN were changed for this, see
	// vpn.Share, and have to be changed back.
	Shared bool `json:"shared,omitempty"`
}

// HomeDirect in the place of a VPN means that the devices go on without one.
const HomeDirect = "direct"

// Config is the whole file.
type Config struct {
	Profiles []Profile `json:"profiles"`
	Bridges  []Bridge  `json:"bridges"`
	Forwards []Forward `json:"forwards"`
	Sites    []Site    `json:"sites"`
	Reserves []Reserve `json:"reserves"`
	Programs []Program `json:"programs"`
	Invites  []Invite  `json:"invites"`
	// Ignored are the conflicts of addresses that the user has seen.
	Ignored []string `json:"ignored,omitempty"`
	Modes   []Mode   `json:"modes"`
	Devices []Device `json:"devices"`
	Pins    []Pin    `json:"pins"`
	// Home shares a VPN with devices at home, on Windows.
	Home    *Home   `json:"home,omitempty"`
	Watches []Watch `json:"watches"`
	// Users remembers the user name for remote access, by "<profile>/<device>".
	Users    map[string]string `json:"users,omitempty"`
	Settings Settings          `json:"settings"`
}

// Default returns the configuration of a fresh install.
func Default() Config {
	return Config{
		Profiles: []Profile{},
		Bridges:  []Bridge{},
		Forwards: []Forward{},
		Sites:    []Site{},
		Reserves: []Reserve{},
		Programs: []Program{},
		Invites:  []Invite{},
		Modes:    []Mode{},
		Devices:  []Device{},
		Pins:     []Pin{},
		Watches:  []Watch{},
		Users:    map[string]string{},
		Settings: Settings{ProxyEnabled: true, ProxyPort: 11055, AllowDirect: true, KeepRunning: true, Notify: true, Updates: true, Language: lang.System()},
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
		c.Bridges[i].Allow = slices.Clone(c.Bridges[i].Allow)
	}
	c.Modes = append([]Mode{}, c.Modes...)
	c.Devices = append([]Device{}, c.Devices...)
	c.Pins = append([]Pin{}, c.Pins...)
	c.Watches = append([]Watch{}, c.Watches...)
	c.Ignored = slices.Clone(c.Ignored)
	c.Programs = append([]Program{}, c.Programs...)
	c.Invites = append([]Invite{}, c.Invites...)
	for i := range c.Invites {
		c.Invites[i].Guests = slices.Clone(c.Invites[i].Guests)
	}
	c.Reserves = append([]Reserve{}, c.Reserves...)
	for i := range c.Reserves {
		c.Reserves[i].Ways = slices.Clone(c.Reserves[i].Ways)
	}
	c.Users = maps.Clone(c.Users)
	if c.Users == nil {
		c.Users = map[string]string{}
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
	c, err := read(path(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return Default(), nil
	}
	return c, err
}

func read(name string) (Config, error) {
	c := Default()
	b, err := os.ReadFile(name)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", name, err)
	}
	return c, c.Validate()
}

// Recovery says that the configuration could not be read at the start.
type Recovery struct {
	// Kind is "restored" if the copy of the last good configuration took its
	// place, or "reset" if there was none.
	Kind string `json:"kind"`
	// File is where the unreadable one is now. It is empty if it was missing.
	File string `json:"file,omitempty"`
}

// LoadSafe is Load for the program itself, which has to start in any case. A
// file that cannot be understood is put aside and the last good one is used.
func LoadSafe(dir string) (Config, *Recovery, error) {
	c, err := Load(dir)
	missing := false
	if err == nil {
		_, serr := os.Stat(path(dir))
		_, berr := os.Stat(spare(dir))
		if missing = errors.Is(serr, fs.ErrNotExist) && berr == nil; !missing {
			return c, nil, nil
		}
	}
	var pe *fs.PathError
	if errors.As(err, &pe) { // for example no permission: the file may be fine
		return c, nil, err
	}
	r := &Recovery{Kind: "reset"}
	if !missing {
		r.File = filepath.Join(dir, "config.broken-"+time.Now().Format("2006-01-02-150405")+".json")
		if err := os.Rename(path(dir), r.File); err != nil {
			return c, nil, err
		}
	}
	c = Default()
	if old, err := read(spare(dir)); err == nil {
		c, r.Kind = old, "restored"
	}
	return c, r, Save(dir, c)
}

func spare(dir string) string { return filepath.Join(dir, "config.last-good.json") }

// Save writes the configuration atomically, and then a copy of it.
func Save(dir string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := WriteFile(path(dir), b); err != nil {
		return err
	}
	WriteFile(spare(dir), b) // the program works without it
	return nil
}

// WriteFile replaces a file as a whole, so that it is never half written. Only
// the user can read it.
func WriteFile(name string, b []byte) error { return vault.WriteFile(name, b) }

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
	if h := c.Home; h != nil {
		p, err := netip.ParsePrefix(h.Prefix)
		if err != nil || !p.Addr().Is4() || !p.Addr().IsPrivate() || p.Bits() < 16 || h.VPN == "" || (h.Net == "") != (h.VPN == HomeDirect) || h.Iface == "" || h.Net == h.Iface {
			return bad("home_lan", h.Prefix)
		}
		if r, err := netip.ParseAddr(h.Router); err != nil || !r.Is4() || !p.Contains(r) {
			return bad("home_lan", h.Router)
		}
	}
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
		if IsVPN(b.From) {
			// The administrator permits a bridge for one adapter.
			return bad("bridge_from_adapter")
		}
		if fromSystem && toSystem && b.Kind == BridgeSubnet {
			return bad("bridge_subnet_system") // that is ordinary routing
		}
		if !b.Enabled {
			b.Expires = nil
		}
		for j, a := range b.Allow {
			if id, ok := strings.CutPrefix(a, AllowNode); ok {
				if id == "" || fromSystem {
					return bad("bad_allow", a)
				}
				continue
			}
			p, err := netip.ParsePrefix(strings.TrimSpace(a))
			if ip := parseAddr(strings.TrimSpace(a)); ip.IsValid() {
				ip = ip.Unmap().WithZone("")
				p, err = netip.PrefixFrom(ip, ip.BitLen()), nil
			}
			if err != nil {
				return bad("bad_allow", a)
			}
			b.Allow[j] = p.Masked().String()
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
			more, err := parsePorts(b.More)
			if err != nil {
				return err
			}
			if b.ListenPort == b.TargetPort { // it may be a part of the range
				delete(more, b.ListenPort)
			}
			b.More = formatPorts(more)
			for _, p := range b.Ports() {
				k := listen{b.From, b.Proto, p.Listen}
				if used[k] {
					return bad("port_taken", fmt.Sprint(p.Listen))
				}
				used[k] = true
			}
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
			b.Proto, b.ListenPort, b.TargetPort, b.More, b.Subnets = "tcp", 0, 0, "", nil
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
			b.Proto, b.ListenPort, b.TargetPort, b.More, b.TargetHost = "tcp", 0, 0, "", ""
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
		if !c.oneNetwork(f.Profile) {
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

	if err := c.validateReserves(); err != nil {
		return err
	}
	if err := c.validateInvites(); err != nil {
		return err
	}
	for i := range c.Programs {
		p := &c.Programs[i]
		p.Name, p.Command = strings.TrimSpace(p.Name), strings.TrimSpace(p.Command)
		if p.Name == "" {
			return bad("name_required")
		}
		if p.Command == "" || strings.ContainsAny(p.Command, "\n\r\x00") {
			return bad("bad_command")
		}
		if !c.oneNetwork(p.Net) {
			return bad("unknown_network")
		}
	}
	if len(c.Watches) > maxWatches {
		return bad("watch_many", strconv.Itoa(maxWatches))
	}
	seen := map[Watch]bool{}
	for i := range c.Watches {
		w := &c.Watches[i]
		if err := w.normalize(); err != nil {
			return err
		}
		if !c.oneNetwork(w.Net) {
			return bad("unknown_network")
		}
		same := w.target()
		if seen[same] {
			return bad("watch_taken", w.Name)
		}
		seen[same] = true
	}
	for i := range c.Devices {
		d := &c.Devices[i]
		d.Name, d.Host = strings.TrimSpace(d.Name), strings.ToLower(strings.TrimSuffix(strings.TrimSpace(d.Host), "."))
		if !c.oneNetwork(d.Net) {
			return bad("unknown_network")
		}
		if !validHost(d.Host) {
			return bad("bad_target", d.Host)
		}
		if d.Name == "" {
			d.Name = d.Host
		}
		if slices.ContainsFunc(c.Devices[:i], func(o Device) bool { return o.Net == d.Net && o.Host == d.Host }) {
			return bad("device_taken", d.Host)
		}
	}

	have := map[string]bool{}
	for _, p := range c.Profiles {
		have[p.ID] = true
	}
	for _, b := range c.Bridges {
		have[b.ID] = true
	}
	for _, f := range c.Forwards {
		have[f.ID] = true
	}
	for _, s := range c.Sites {
		have[s.ID] = true
	}
	for i := range c.Modes {
		m := &c.Modes[i]
		if m.Name = strings.TrimSpace(m.Name); m.Name == "" {
			return bad("name_required")
		}
		for _, ids := range []*[]string{&m.Profiles, &m.Bridges, &m.Forwards, &m.Sites} {
			kept := []string{} // without entries that have been removed
			for _, id := range *ids {
				if have[id] {
					kept = append(kept, id)
				}
			}
			*ids = kept
		}
	}

	sites := map[string]bool{}
	for i := range c.Sites {
		s := &c.Sites[i]
		s.Name = strings.TrimSpace(s.Name)
		if err := s.normalize(); err != nil {
			return err
		}
		if !c.oneNetwork(s.Profile) {
			return bad("unknown_network")
		}
		if s.Backup != "" && (s.Backup == s.Profile || !c.oneNetwork(s.Backup)) {
			return bad("bad_spare")
		}
		if sites[s.Host] {
			return bad("site_taken", s.Host)
		}
		sites[s.Host] = true
	}

	if c.Settings.ProxyPort == 0 {
		return bad("bad_port")
	}
	if p, err := netip.ParsePrefix(c.Settings.PoolNet); err != nil || !p.Addr().Is4() || p.Bits() != 16 {
		c.Settings.PoolNet = "" // chosen again when it is needed
	}
	if !slices.Contains(lang.All, c.Settings.Language) {
		c.Settings.Language = lang.System()
	}
	if t := c.Settings.Theme; t != "light" && t != "dark" {
		c.Settings.Theme = ""
	}
	return nil
}

// oneNetwork reports whether id is one certain network: a profile, or one of
// the computer's.
func (c *Config) oneNetwork(id string) bool {
	name, sys := SystemInterface(id)
	return sys && name != "" || c.Profile(id) != nil
}

// DropNetwork removes the ways and sites through a network. One way alone is no
// reserve, but a site moves to its spare network.
func (c *Config) DropNetwork(id string) {
	for i := range c.Sites {
		s := &c.Sites[i]
		if s.Profile == id {
			s.Profile, s.Backup = s.Backup, ""
		} else if s.Backup == id {
			s.Backup = ""
		}
	}
	c.Sites = slices.DeleteFunc(c.Sites, func(s Site) bool { return s.Profile == "" })
	for i := range c.Reserves {
		r := &c.Reserves[i]
		r.Ways = slices.DeleteFunc(r.Ways, func(w Way) bool { return w.Net == id })
	}
	c.Reserves = slices.DeleteFunc(c.Reserves, func(r Reserve) bool { return len(r.Ways) < 2 })
	c.Programs = slices.DeleteFunc(c.Programs, func(p Program) bool { return p.Net == id })
	c.Devices = slices.DeleteFunc(c.Devices, func(d Device) bool { return d.Net == id })
	c.Pins = slices.DeleteFunc(c.Pins, func(p Pin) bool { return p.Net == id })
	c.Watches = slices.DeleteFunc(c.Watches, func(w Watch) bool { return w.Net == id })
	c.Invites = slices.DeleteFunc(c.Invites, func(v Invite) bool { return v.Net == id || strings.TrimPrefix(v.Via, PublicPrefix) == id })
}

func (c *Config) validateReserves() error {
	names := map[string]bool{}
	type place struct{ net, host string }
	places := map[place]bool{}
	for i := range c.Reserves {
		r := &c.Reserves[i]
		r.Name = strings.ToLower(strings.TrimSpace(r.Name))
		if !ValidLabel(r.Name) {
			return bad("bad_reserve_name", r.Name)
		}
		if names[r.Name] {
			return bad("reserve_taken", r.Name)
		}
		names[r.Name] = true
		if len(r.Ways) < 2 {
			return bad("reserve_ways")
		}
		for j := range r.Ways {
			w := &r.Ways[j]
			w.Host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(w.Host), "."))
			if _, sys := SystemInterface(w.Net); !sys && c.Profile(w.Net) == nil {
				return bad("unknown_network")
			}
			if !validHost(w.Host) || strings.HasSuffix(w.Host, ".tsm") {
				return bad("bad_target", w.Host)
			}
			if places[place{w.Net, w.Host}] {
				return bad("way_taken", w.Host)
			}
			places[place{w.Net, w.Host}] = true
		}
	}
	return nil
}
