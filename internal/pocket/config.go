// Package pocket is the engine for phones. A phone lets only one program be
// the VPN at a time, so this one takes that place and keeps several networks
// inside: Tailscale and Headscale, WireGuard, OpenVPN and ZeroTier. Every
// connection that the phone sends into the VPN ends here and goes on through
// the network that it is for.
package pocket

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Kinds of networks.
const (
	KindTailscale = "tailscale" // also Headscale
	KindWireGuard = "wireguard"
	KindOpenVPN   = "openvpn"
	KindZeroTier  = "zerotier"
)

// Zone is the made-up domain of "<device>.<alias>.tsm" names, as in the
// program for computers.
const Zone = "tsm"

// Net is one network that the user has added.
type Net struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Alias string `json:"alias"`
	Kind  string `json:"kind"`
	On    bool   `json:"on"`
	// Domains are names that only this network knows, such as "corp.example".
	Domains []string `json:"domains,omitempty"`

	// Tailscale and Headscale.
	Server   string `json:"server,omitempty"` // empty for Tailscale's own
	Hostname string `json:"hostname,omitempty"`
	Subnets  bool   `json:"subnets,omitempty"` // use networks behind other devices
	Exit     string `json:"exit,omitempty"`    // stable ID of the exit node
	Suffix   string `json:"suffix,omitempty"`  // of names, seen on the last connection

	// Conf is the text of a WireGuard or OpenVPN file.
	Conf     string `json:"conf,omitempty"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`

	// NetworkID is ZeroTier's.
	NetworkID string `json:"networkID,omitempty"`
}

// Device is one that the user has added by its address. Most kinds of networks
// cannot say who is in them.
type Device struct {
	ID   string `json:"id"`
	Name string `json:"name"` // also its DNS name in front of the network's alias
	Net  string `json:"net"`
	Host string `json:"host"`
}

// Config is everything that the user has set up.
type Config struct {
	// On is whether the VPN should run at all.
	On      bool     `json:"on"`
	Nets    []Net    `json:"nets"`
	Devices []Device `json:"devices"`
	// Internet is the network that carries everything else, or empty when the
	// rest goes the usual way.
	Internet string `json:"internet"`
	// Skip are programs of the phone that do not use the VPN.
	Skip []string `json:"skip"`
	// Apps are programs of the phone whose internet goes through a network of
	// their own: package to network. While that network is away, they have none.
	Apps map[string]string `json:"apps"`
}

// Error is a problem that the UI explains by its code.
type Error struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

func (e *Error) Error() string { return strings.TrimSpace(e.Code + " " + e.Detail) }

func bad(code string, detail ...string) error { return &Error{code, strings.Join(detail, " ")} }

var (
	labelRE   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	packageRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
	ztRE      = regexp.MustCompile(`^[0-9a-f]{16}$`)
	idRE      = regexp.MustCompile(`^[0-9a-f]{8}$`)
)

func newID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (c *Config) net(id string) *Net {
	for i := range c.Nets {
		if c.Nets[i].ID == id {
			return &c.Nets[i]
		}
	}
	return nil
}

func (c Config) clone() Config {
	c.Nets, c.Devices, c.Skip = slices.Clone(c.Nets), slices.Clone(c.Devices), slices.Clone(c.Skip)
	c.Apps = maps.Clone(c.Apps)
	for i := range c.Nets {
		c.Nets[i].Domains = slices.Clone(c.Nets[i].Domains)
	}
	return c
}

// slug makes a DNS label of a name in any alphabet that Ukrainian uses, or
// returns the fallback.
func slug(name, fallback string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		case latin[r] != "":
			b.WriteString(latin[r])
		case r == '’' || r == '\'' || r == 'ь':
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	s := b.String()
	if len(s) > 30 {
		s = s[:30]
	}
	if s = strings.Trim(s, "-"); s == "" {
		return fallback
	}
	return s
}

var latin = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "h", 'ґ': "g", 'д': "d", 'е': "e", 'є': "ie", 'ж': "zh", 'з': "z", 'и': "y",
	'і': "i", 'ї': "i", 'й': "i", 'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s",
	'т': "t", 'у': "u", 'ф': "f", 'х': "kh", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "shch", 'ю': "iu", 'я': "ia",
}

func validName(s string) bool {
	return s != "" && len(s) <= 100 && !strings.ContainsFunc(s, unicode.IsControl)
}

func validHost(h string) bool {
	if _, err := netip.ParseAddr(h); err == nil {
		return true
	}
	return validDomain(h)
}

func validDomain(d string) bool {
	return d != "" && len(d) <= 253 && !slices.ContainsFunc(strings.Split(d, "."), func(l string) bool { return !labelRE.MatchString(l) })
}

func normalize(h string) string {
	return strings.ToLower(strings.TrimSuffix(strings.Trim(strings.TrimSpace(h), "[]"), "."))
}

// check tidies the entries and says what is wrong with them.
func (c *Config) check() error {
	if c.Nets == nil {
		c.Nets = []Net{}
	}
	if c.Devices == nil {
		c.Devices = []Device{}
	}
	if c.Skip == nil {
		c.Skip = []string{}
	}
	if c.Apps == nil {
		c.Apps = map[string]string{}
	}
	ids, aliases := map[string]bool{}, map[string]bool{}
	for i := range c.Nets {
		n := &c.Nets[i]
		n.Name = strings.TrimSpace(n.Name)
		if !idRE.MatchString(n.ID) || ids[n.ID] { // it is also the name of a folder
			return bad("bad_id")
		}
		ids[n.ID] = true
		if !validName(n.Name) {
			return bad("bad_name")
		}
		if n.Alias == "" {
			n.Alias = slug(n.Name, "net")
		}
		base := n.Alias
		if !labelRE.MatchString(base) {
			return bad("bad_alias", base)
		}
		for k := 2; aliases[n.Alias]; k++ {
			n.Alias = base + "-" + string(rune('0'+k%10))
			if k > 9 {
				return bad("bad_alias", base)
			}
		}
		aliases[n.Alias] = true
		for j, d := range n.Domains {
			if n.Domains[j] = normalize(strings.TrimPrefix(d, "*.")); !validDomain(n.Domains[j]) || within(n.Domains[j], Zone) {
				return bad("bad_domain", d)
			}
		}
		switch n.Kind {
		case KindTailscale:
			if n.Server != "" {
				u, err := url.Parse(n.Server)
				if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
					return bad("bad_server", n.Server)
				}
			}
			if n.Hostname != "" && !labelRE.MatchString(n.Hostname) {
				return bad("bad_hostname", n.Hostname)
			}
		case KindWireGuard:
			if _, err := parseWireGuard(n.Conf); err != nil {
				return err
			}
		case KindOpenVPN:
			if _, err := parseOpenVPN(n.Conf); err != nil {
				return err
			}
		case KindZeroTier:
			if n.NetworkID = strings.ToLower(strings.TrimSpace(n.NetworkID)); !ztRE.MatchString(n.NetworkID) {
				return bad("bad_zerotier")
			}
			for j := range i {
				if c.Nets[j].Kind == KindZeroTier && c.Nets[j].NetworkID == n.NetworkID {
					return bad("twice", c.Nets[j].Name)
				}
			}
		default:
			return bad("bad_kind", n.Kind)
		}
	}
	names := map[[2]string]bool{}
	for i := range c.Devices {
		d := &c.Devices[i]
		d.Name, d.Host = strings.TrimSpace(d.Name), normalize(d.Host)
		if d.ID == "" || ids[d.ID] {
			return bad("bad_id")
		}
		ids[d.ID] = true
		if !validName(d.Name) {
			return bad("bad_name")
		}
		if c.net(d.Net) == nil {
			return bad("unknown_network")
		}
		if !validHost(d.Host) {
			return bad("bad_host", d.Host)
		}
		key := [2]string{d.Net, slug(d.Name, "device")}
		if names[key] {
			return bad("twice", d.Name)
		}
		names[key] = true
	}
	if c.Internet != "" && c.net(c.Internet) == nil {
		return bad("unknown_network")
	}
	for _, s := range c.Skip {
		if !packageRE.MatchString(s) {
			return bad("bad_app", s)
		}
		if c.Apps[s] != "" {
			return bad("twice", s)
		}
	}
	for app, id := range c.Apps {
		if !packageRE.MatchString(app) {
			return bad("bad_app", app)
		}
		if c.net(id) == nil {
			return bad("unknown_network")
		}
	}
	return nil
}

func load(dir string) (c Config, err error) {
	text, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err == nil {
		err = json.Unmarshal(text, &c)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return c, err
	}
	return c, c.check()
}

func save(dir string, c Config) error {
	text, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, "config.json"), text)
}

// writeFile replaces a file as a whole, also if the phone turns off meanwhile.
func writeFile(path string, text []byte) error {
	f, err := os.OpenFile(path+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(text)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}
