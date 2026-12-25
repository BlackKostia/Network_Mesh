package vpn

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"network-mesh/internal/elevate"
)

// System runs a command. Tests replace it.
var system = func(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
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

const ztUnit = "zerotier-one.service"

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

// networkManager lists the connections that the desktop's network menu has.
func networkManager() (out []VPN) {
	text, err := system("nmcli", "-t", "-f", "UUID,TYPE,ACTIVE,FILENAME,NAME", "connection", "show")
	if err != nil {
		return nil
	}
	for line := range strings.Lines(text) {
		f := fields(strings.TrimRight(line, "\n"))
		// What another program has set up appears here too, but only in memory.
		if len(f) != 5 || strings.HasPrefix(f[3], "/run/") {
			continue
		}
		v := VPN{ID: "nm:" + f[0], Name: f[4], On: f[2] == "yes", Kind: "WireGuard"}
		switch f[1] {
		case "wireguard":
		case "vpn":
			service, _ := system("nmcli", "-g", "vpn.service-type", "connection", "show", f[0])
			service = strings.TrimSpace(service[strings.LastIndex(service, ".")+1:])
			if v.Kind = "VPN"; service == "openvpn" {
				v.Kind = "OpenVPN"
			}
		default:
			continue
		}
		out = append(out, v)
	}
	return out
}

// services lists the units that systemd knows: running, failed or enabled.
func services() (out []VPN) {
	pattern := []string{ztUnit}
	for _, u := range units {
		pattern = append(pattern, u.unit+"*")
	}
	loaded, _ := system("systemctl", append([]string{"list-units", "--all", "--plain", "--no-legend", "--no-pager"}, pattern...)...)
	files, _ := system("systemctl", append([]string{"list-unit-files", "--no-legend", "--no-pager"}, pattern...)...)
	on := map[string]bool{}
	var names []string
	for line := range strings.Lines(loaded) {
		if f := strings.Fields(line); len(f) > 2 {
			names = append(names, f[0])
			on[f[0]] = f[2] == "active" || f[2] == "activating"
		}
	}
	for line := range strings.Lines(files) {
		if f := strings.Fields(line); len(f) > 0 {
			names = append(names, f[0])
		}
	}
	for _, n := range names {
		if n == ztUnit {
			out = append(out, VPN{ID: "zt:", Kind: "ZeroTier", Name: "ZeroTier", On: on[n]})
			continue
		}
		for m, u := range units {
			if name, ok := strings.CutPrefix(strings.TrimSuffix(n, ".service"), u.unit); ok && nameRE.MatchString(name) {
				out = append(out, VPN{ID: m + ":" + name, Kind: u.kind, Name: name, On: on[n]})
			}
		}
	}
	return out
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
	out := append(networkManager(), services()...)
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
		out = append(out, VPN{ID: id, Kind: u.kind, Name: name})
	}
	// wg-quick by hand leaves no trace in systemd, only the adapter.
	for i, v := range out {
		if m, name := split(v.ID); m == "wg" && !v.On {
			out[i].On = wireguardUp(name)
		}
	}
	return List{sorted(out), hidden}
}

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
		_, err := system("nmcli", "--wait", "40", "connection", word, "uuid", name)
		return err
	}
	_, err := elevate.Run(exe, "helper", "vpn", word, id)
	return err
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
	u, ok := units[m]
	if !ok || !nameRE.MatchString(name) {
		return errUnknown
	}
	_, err := system("systemctl", verb, u.unit+name+".service")
	if m == "wg" && !up && wireguardUp(name) {
		_, err = system("wg-quick", "down", name) // it was started by hand
	}
	return err
}
