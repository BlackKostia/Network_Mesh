package vpn

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
	"network-mesh/internal/netbird"
	"network-mesh/internal/netsetup"
)

// System runs a command. Tests replace it.
var system = func(name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	c.Env = append(os.Environ(), "LC_ALL=C.UTF-8", "LANGUAGE=") // the output is read by this program
	out, err := c.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

var root = "/" // tests use another folder

// units are the services of systemd that hold a connection, with the folder of
// their configurations.
var units = map[string]struct{ kind, unit, dir string }{
	"wg":   {"WireGuard", "wg-quick@", "etc/wireguard"},
	"ovpn": {"OpenVPN", "openvpn-client@", "etc/openvpn/client"},
	"ovp":  {"OpenVPN", "openvpn@", "etc/openvpn"},
}

const (
	ztUnit = "zerotier-one.service"
	tsUnit = "tailscaled.service"
	nbUnit = "netbird.service"
	ztTool = "zerotier-cli"
)

var ztFlags []string

// fields splits a line of nmcli -t, where a backslash protects colons.
func fields(line string) []string {
	var out []string
	var b strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\\' && i+1 < len(line):
			i++
			b.WriteByte(line[i])
		case line[i] == ':':
			out = append(out, b.String())
			b.Reset()
		default:
			b.WriteByte(line[i])
		}
	}
	return append(out, b.String())
}

// foreign reports whether NetworkManager only shows a connection that another
// program has set up. Those exist in memory alone. Ubuntu and Mint also keep
// the user's own connections there, made from files of netplan.
func foreign(file string) bool {
	return strings.HasPrefix(file, "/run/") && !strings.HasPrefix(filepath.Base(file), "netplan-")
}

// networkManager lists the connections that the desktop's network menu has.
func networkManager() (out []VPN, devices map[string]bool) {
	devices = map[string]bool{}
	_, err := exec.LookPath(editor)
	window := err == nil
	text, err := system("nmcli", "-t", "-f", "UUID,TYPE,ACTIVE,DEVICE,FILENAME,AUTOCONNECT,STATE,NAME", "connection", "show")
	if err != nil {
		return nil, devices
	}
	var below []string                                         // active connections of adapters
	addresses, own := map[string]string{}, map[string]string{} // of VPNs that are on; the names of adapters that are set
	for line := range strings.Lines(text) {
		f := fields(strings.TrimRight(line, "\n"))
		if len(f) == 8 && f[2] == "yes" && f[5] == "yes" && f[1] != "vpn" {
			below = append(below, f[0])
		}
		if len(f) != 8 || foreign(f[4]) {
			continue
		}
		v := VPN{ID: "nm:" + f[0], Name: f[7], On: f[2] == "yes", Starting: f[6] == "activating", Kind: "WireGuard", Auto: autoOf(f[5] == "yes"), Edit: true, Open: window}
		switch f[1] {
		case "wireguard":
			devices[f[3]] = true
			if f[3] != "" {
				v.Devs = []string{f[3]}
			}
		case "vpn":
			service, _ := system("nmcli", "-g", "vpn.service-type", "connection", "show", f[0])
			service = strings.TrimSpace(service[strings.LastIndex(service, ".")+1:])
			if v.Kind = "VPN"; service == "openvpn" {
				v.Kind = "OpenVPN"
			}
			// DEVICE is the adapter below, so it has to be found, see below.
			if v.On {
				text, _ := system("nmcli", "-g", "IP4.ADDRESS", "connection", "show", f[0])
				addresses[v.ID] = text
			}
		default:
			continue
		}
		if v.CanOnly = v.Kind != "VPN"; v.CanOnly {
			if _, p, err := load(f[0]); err == nil {
				v.Only = p.only()
				own[v.ID] = p.tunnel()
			}
			if port, ok := moved.Load(v.ID); ok {
				v.Moved = port.(uint32)
			}
		}
		out = append(out, v)
	}
	for id := range addresses {
		if i, err := net.InterfaceByName(own[id]); err != nil {
			own[id] = ""
		} else {
			devices[i.Name] = true
		}
	}
	taken := maps.Clone(devices)
	for i, v := range out {
		text, on := addresses[v.ID]
		if !on {
			continue
		}
		if dev := cmp.Or(own[v.ID], adapterWith(text, taken)); dev != "" {
			out[i].Devs = []string{dev}
			devices[dev] = true
		}
	}
	// NetworkManager starts a VPN by itself only together with another
	// connection, such as Wi-Fi, that names it.
	if slices.ContainsFunc(out, func(v VPN) bool { return v.Kind != "WireGuard" }) {
		named := ""
		for _, id := range below {
			text, _ := system("nmcli", "-g", "connection.secondaries", "connection", "show", id)
			named += text
		}
		for i, v := range out {
			if v.Kind != "WireGuard" {
				out[i].Auto = autoOf(strings.Contains(named, strings.TrimPrefix(v.ID, "nm:")))
			}
		}
	}
	return out, devices
}

// services lists the units that systemd knows: running, failed or enabled.
func services() (out []VPN, enabled map[string]bool) {
	pattern := []string{ztUnit, tsUnit, nbUnit}
	for _, u := range units {
		pattern = append(pattern, u.unit+"*")
	}
	loaded, _ := system("systemctl", append([]string{"list-units", "--all", "--plain", "--no-legend", "--no-pager"}, pattern...)...)
	files, _ := system("systemctl", append([]string{"list-unit-files", "--no-legend", "--no-pager"}, pattern...)...)
	on, starting := map[string]bool{}, map[string]bool{}
	enabled = map[string]bool{}
	var names []string
	for line := range strings.Lines(loaded) {
		if f := strings.Fields(line); len(f) > 2 {
			names = append(names, f[0])
			starting[f[0]] = f[2] == "activating"
			on[f[0]] = f[2] == "active" || starting[f[0]]
		}
	}
	for line := range strings.Lines(files) {
		if f := strings.Fields(line); len(f) > 0 {
			names = append(names, f[0])
			enabled[f[0]] = len(f) > 1 && f[1] == "enabled"
		}
	}
	for _, n := range names {
		if n == ztUnit {
			out = append(out, VPN{ID: "zt:", Kind: "ZeroTier", Name: "ZeroTier", On: on[n], Starting: starting[n], Edit: true, Auto: autoOf(enabled[n])})
			continue
		}
		for m, u := range units {
			if name, ok := strings.CutPrefix(strings.TrimSuffix(n, ".service"), u.unit); ok && nameRE.MatchString(name) {
				v := VPN{ID: m + ":" + name, Kind: u.kind, Name: name, On: on[n], Starting: starting[n], Auto: autoOf(enabled[n])}
				if m == "ovp" && !enabled[n] {
					v.Auto = "" // Debian also starts these by another file
				}
				out = append(out, v)
			}
		}
	}
	return out, enabled
}

// configs lists the configurations in a folder that this process may read.
func configs() (ids []string, hidden bool) {
	for m, u := range units {
		dir := filepath.Join(root, u.dir)
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrPermission) {
			hidden = true
		}
		for _, e := range entries {
			if name, ok := strings.CutSuffix(e.Name(), ".conf"); ok && nameRE.MatchString(name) {
				ids = append(ids, m+":"+name)
			}
		}
	}
	return ids, hidden
}

// Find lists the VPNs. known are the configurations that an earlier Scan has
// found.
func Find(known []string) List {
	out, devices := networkManager()
	list, enabled := services()
	out = append(out, list...)
	for _, v := range tailscale() {
		if enabled[tsUnit] {
			v.Auto = autoOf(v.On) // it returns to what it was
		}
		out = append(out, v)
	}
	for _, v := range netBird() {
		if on, ok := enabled[nbUnit]; ok && !v.Login {
			v.Auto = autoOf(on)
		}
		out = append(out, v)
	}
	ids, hidden := configs()
	if known != nil {
		hidden = false
	}
	have := map[string]int{}
	for i, v := range out {
		have[v.ID] = i
	}
	for _, id := range append(ids, known...) {
		m, name := split(id)
		u, ok := units[m]
		if _, dup := have[id]; dup || !ok || !nameRE.MatchString(name) {
			continue
		}
		have[id] = len(out)
		v := VPN{ID: id, Kind: u.kind, Name: name}
		if m != "ovp" {
			v.Auto = "no"
		}
		out = append(out, v)
	}
	// wg-quick by hand leaves no trace in systemd, only the adapter.
	for i, v := range out {
		m, name := split(v.ID)
		if m == "wg" {
			if out[i].On = v.On || wireguardUp(name); out[i].On {
				out[i].Devs = []string{name}
			}
		} else if m == "zt" && v.On {
			out[i].Devs = zerotierAdapters()
		}
	}
	out = append(out, others(out, devices)...)
	markQuiet(out)
	_, err := exec.LookPath("nmcli")
	return List{VPNs: sorted(out), Hidden: hidden, CanImport: err == nil, Needs: needsHere(out, enabled)}
}

// others lists running tunnels that none of the known managers holds, such as
// an OpenVPN that was started in a terminal. devices are those already known.
func others(known []VPN, devices map[string]bool) (out []VPN) {
	tunnels := 0 // of connections whose adapter is not known
	var owner *VPN
	for i, v := range known {
		m, name := split(v.ID)
		if m == "wg" {
			devices[name] = true
		} else if m == "nb" {
			for _, d := range v.Devs {
				devices[d] = true
			}
		} else if v.On && m != "zt" && m != "ts" && v.Kind != "WireGuard" && len(v.Devs) == 0 {
			tunnels++
			owner = &known[i]
		}
	}
	single := tunnels == 1
	var free []string // tunnels that could be the owner's
	dir := filepath.Join(root, "sys/class/net")
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		name := e.Name()
		if devices[name] || name == netsetup.Device || strings.HasPrefix(name, "tailscale") || strings.HasPrefix(name, "zt") {
			continue
		}
		v := VPN{ID: "if:" + name, Kind: "VPN", Name: name, On: true, Fixed: true, Devs: []string{name}}
		flags, err := os.ReadFile(filepath.Join(dir, name, "tun_flags"))
		n, _ := strconv.ParseUint(strings.TrimSpace(string(flags)), 0, 32)
		switch {
		case wireguardUp(name):
			v.Kind = "WireGuard"
		case err == nil && (n&1 != 0 || strings.HasPrefix(name, "tap")): // other taps belong to virtual machines
			free = append(free, name)
			if tunnels > 0 {
				tunnels--
				continue
			}
			if openvpnRuns() {
				v.Kind = "OpenVPN"
			}
		default:
			continue
		}
		out = append(out, v)
	}
	if single && len(free) == 1 {
		owner.Devs = free
	}
	return out
}

// adapterWith finds the adapter that has one of the addresses in the output of
// nmcli, such as "10.8.0.2/24 | 10.9.0.2/24", and that belongs to no other VPN.
// If two VPNs have the same address, it rather says nothing than guesses.
func adapterWith(text string, taken map[string]bool) string {
	have := map[string][]string{}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if taken[i.Name] || wireguardUp(i.Name) {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil {
				have[p.Addr().String()] = append(have[p.Addr().String()], i.Name)
			}
		}
	}
	for _, f := range strings.FieldsFunc(text, func(r rune) bool { return r == '|' || r == ' ' || r == '\n' }) {
		if ip, _, _ := strings.Cut(f, "/"); len(have[ip]) == 1 {
			return have[ip][0]
		}
	}
	return ""
}

func zerotierAdapters() (out []string) {
	entries, _ := os.ReadDir(filepath.Join(root, "sys/class/net"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "zt") {
			out = append(out, e.Name())
		}
	}
	return out
}

func openvpnRuns() bool {
	names, _ := filepath.Glob(filepath.Join(root, "proc/[0-9]*/comm"))
	for _, f := range names {
		if b, _ := os.ReadFile(f); strings.HasPrefix(string(b), "openvpn") {
			return true
		}
	}
	return false
}

// Import adds a configuration file to the desktop's network menu, from where
// it can be turned on and off. It returns the connection's ID.
func Import(path string) (string, error) {
	kind := "openvpn"
	if b, err := os.ReadFile(path); err != nil {
		return "", err
	} else if strings.Contains(string(b), "[Interface]") {
		kind = "wireguard"
	}
	out, err := system("nmcli", "connection", "import", "type", kind, "file", path)
	if err != nil {
		if strings.Contains(out, "plugin") {
			return "", &config.Error{Code: "vpn_plugin"}
		}
		return "", err
	}
	// It must wait for its switch. NetworkManager starts WireGuard right away.
	id := uuidRE.FindString(out)
	if id == "" {
		return "", nil
	}
	if _, err := system("nmcli", "connection", "modify", "uuid", id, "connection.autoconnect", "no"); err != nil {
		system("nmcli", "connection", "delete", "uuid", id) // or it would start by itself
		return "", err
	}
	if kind == "wireguard" {
		system("nmcli", "connection", "down", "uuid", id)
	}
	return "nm:" + id, nil
}

// Remove deletes a connection of the desktop's network menu.
func Remove(id string) error {
	m, uuid := split(id)
	if m != "nm" || !uuidRE.MatchString(uuid) {
		return errUnknown
	}
	files := keyFiles(uuid)
	_, err := system("nmcli", "connection", "delete", "uuid", uuid)
	if err == nil {
		for _, f := range files {
			os.Remove(f)
		}
	}
	return err
}

// Log returns recent lines about a VPN from the journal of the system.
func Log(id string) ([]string, error) {
	args := []string{"--no-pager", "-o", "short-iso", "-n", "2000", "-b"}
	m, name := split(id)
	if u, ok := units[m]; ok {
		args = append(args, "-u", u.unit+name)
	} else if m == "zt" {
		args = append(args, "-u", ztUnit)
	} else if m == "ts" {
		args = append(args, "-u", tsUnit)
	} else if m == "nb" {
		args = append(args, "-u", nbUnit)
	} else if m == "nm" {
		args = append(args, "_SYSTEMD_UNIT=NetworkManager.service", "+", "SYSLOG_IDENTIFIER=nm-openvpn")
	} else {
		return nil, nil
	}
	out, err := system("journalctl", args...)
	if err != nil {
		return nil, err
	}
	words := []string{"nm-openvpn["}
	if m == "nm" {
		words = append(words, name)
		all, _ := networkManager()
		for _, v := range all {
			if v.ID == id {
				words = append(words, "'"+v.Name+"'", "\""+v.Name+"\"")
				for _, d := range v.Devs {
					words = append(words, "("+d+")")
				}
				if v.Kind != "OpenVPN" {
					words = words[1:]
				}
			}
		}
	}
	var lines []string
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		if strings.HasPrefix(line, "-- ") || m == "nm" && !slices.ContainsFunc(words, func(w string) bool { return strings.Contains(line, w) }) {
			continue
		}
		lines = append(lines, line)
	}
	return lines[max(0, len(lines)-300):], nil
}

var uuidRE = regexp.MustCompile(`[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`)

func wireguardUp(name string) bool {
	b, _ := os.ReadFile(filepath.Join(root, "sys/class/net", name, "uevent"))
	return strings.Contains(string(b), "DEVTYPE=wireguard")
}

// Scan asks for the administrator's password to find configurations in
// protected folders. It returns them for Find.
func Scan(exe string) ([]string, error) {
	out, err := elevate.Run(exe, "helper", "vpn", "scan")
	return append([]string{}, strings.Fields(out)...), err
}

// Set turns a VPN on or off.
func Set(exe, id string, on bool) error {
	word := map[bool]string{true: "up", false: "down"}[on]
	m, name := split(id)
	if m == "nm" {
		// The network menu's own service checks the rights and asks for secrets.
		switched(id, on)
		if on {
			if err := makeRoom(name); err != nil {
				return err
			}
		}
		_, err := system("nmcli", "--wait", "40", "connection", word, "uuid", name)
		return err
	}
	if id == tsID {
		return setTailscale(exe, on)
	}
	if id == nbID {
		return setNetBird(exe, on)
	}
	_, err := elevate.Run(exe, "helper", "vpn", word, id)
	return refused(err)
}

// Helper does the administrator's part. It starts only what is in folders that
// belong to the administrator.
func Helper(args []string, out io.Writer) error {
	if len(args) == 1 && args[0] == "scan" {
		ids, _ := configs()
		for _, id := range ids {
			fmt.Fprintln(out, id)
		}
		return nil
	}
	if len(args) > 0 && args[0] == "zt" {
		return ztHelper(args[1:], out)
	}
	if len(args) == 2 && args[0] == "install" {
		return installHelper(args[1])
	}
	if len(args) == 2 && args[0] == "start" {
		return startHelper(args[1])
	}
	if len(args) != 2 || args[0] != "up" && args[0] != "down" {
		return errors.New("bad request")
	}
	up := args[0] == "up"
	verb := map[bool]string{true: "start", false: "stop"}[up]
	m, name := split(args[1])
	if m == "zt" {
		_, err := system("systemctl", verb, ztUnit)
		return err
	}
	if m == "ts" {
		return wantTailscale(up)
	}
	if m == "nb" && !up {
		return netbird.Down()
	}
	u, ok := units[m]
	if !ok || !nameRE.MatchString(name) {
		return errUnknown
	}
	if m == "wg" && up {
		if err := checkFile(name); err != nil {
			return err
		}
	}
	_, err := system("systemctl", verb, u.unit+name+".service")
	if m == "wg" && !up && wireguardUp(name) {
		_, err = system("wg-quick", "down", name) // it was started by hand
	}
	return err
}
