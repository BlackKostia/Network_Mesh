package vpn

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"network-mesh/internal/elevate"
	"network-mesh/internal/launchd"
	"network-mesh/internal/netbird"
	"network-mesh/internal/netsetup"
)

const (
	ztJob = "com.zerotier.one"
	// zerotier-cli is only a link to this. The link is in a folder that
	// Homebrew gives to the user, and this runs as root.
	ztTool = "/Library/Application Support/ZeroTier/One/zerotier-one"
)

var ztFlags = []string{"-q"} // makes it zerotier-cli

// wireguardDirs are where wg-quick looks for configurations. Homebrew has one
// of the first two.
var wireguardDirs = []string{"/opt/homebrew/etc/wireguard", "/usr/local/etc/wireguard", "/etc/wireguard"}

const wireguardRun = "/var/run/wireguard"

func system(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w: %s", filepath.Base(name), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func runs(program string) bool {
	return exec.Command("/usr/bin/pgrep", "-x", program).Run() == nil
}

// A line looks like this, with the program in brackets at the end:
//
//   - (Connected)  <UUID> VPN (com.wireguard.macos) "office"  [VPN:com.wireguard.macos]
var ncRE = regexp.MustCompile(`^\*?\s*\(([^)]+)\)\s+([0-9A-Fa-f-]{36})\s.*?"(.*)"\s+\[(.*)\]`)

type service struct {
	id, name, state string
	program         string // the bundle of the app that owns it, or empty
}

func parseServices(text string) (out []service) {
	for line := range strings.Lines(text) {
		if m := ncRE.FindStringSubmatch(line); m != nil {
			kind, program, _ := strings.Cut(m[4], ":")
			if kind != "VPN" {
				program = ""
			}
			out = append(out, service{m[2], m[3], m[1], program})
		}
	}
	return out
}

// systemServices lists the connections in the VPN page of System Settings. The
// apps of WireGuard and OpenVPN Connect put theirs there too.
func systemServices() []service {
	out, _ := system("/usr/sbin/scutil", "--nc", "list")
	return parseServices(out)
}

var ncDevRE = regexp.MustCompile(`InterfaceName : (\S+)`)

func (s service) vpn() VPN {
	v := VPN{ID: "nc:" + s.id, Kind: "VPN", Name: s.name, On: s.state == "Connected" || s.state == "Connecting", Starting: s.state == "Connecting", Open: true}
	switch p := strings.ToLower(s.program); {
	case strings.Contains(p, "wireguard"):
		v.Kind = "WireGuard"
	case strings.Contains(p, "openvpn"):
		v.Kind = "OpenVPN"
	}
	if v.On {
		text, _ := system("/usr/sbin/scutil", "--nc", "status", s.id)
		if m := ncDevRE.FindStringSubmatch(text); m != nil {
			v.Devs = []string{m[1]}
		}
	}
	return v
}

// wireguardFile returns the path of a configuration of wg-quick.
func wireguardFile(name string) string {
	for _, dir := range wireguardDirs {
		if f := filepath.Join(dir, name+".conf"); nameRE.MatchString(name) && exists(f) {
			return f
		}
	}
	return ""
}

func wireguardNames() (out []string, hidden bool) {
	for _, dir := range wireguardDirs {
		entries, err := os.ReadDir(dir)
		hidden = hidden || errors.Is(err, os.ErrPermission)
		for _, e := range entries {
			if name, ok := strings.CutSuffix(e.Name(), ".conf"); ok && nameRE.MatchString(name) {
				out = append(out, name)
			}
		}
	}
	return out, hidden
}

// Find lists the VPNs. known are the configurations that an earlier Scan has
// found.
func Find(known []string) List {
	out := append(tailscale(), netBird()...)
	for _, s := range systemServices() {
		if !strings.Contains(strings.ToLower(s.program), "tailscale") {
			out = append(out, s.vpn())
		}
	}
	names, hidden := wireguardNames()
	for _, id := range known {
		if m, name := split(id); m == "wg" && nameRE.MatchString(name) {
			names = append(names, name)
		}
	}
	for _, name := range names {
		// wg-quick leaves a file while the tunnel is up. Only root can read
		// which adapter it has.
		v := VPN{ID: "wg:" + name, Kind: "WireGuard", Name: name, On: exists(filepath.Join(wireguardRun, name+".name"))}
		if b, err := os.ReadFile(filepath.Join(wireguardRun, name+".name")); err == nil {
			v.Devs = []string{strings.TrimSpace(string(b))}
		}
		out = append(out, v)
	}
	tunnels, zerotier := adapters()
	if exists(launchd.DaemonFile(ztJob)) {
		v := VPN{ID: "zt:", Kind: "ZeroTier", Name: "ZeroTier", On: runs("zerotier-one"), Edit: true}
		if v.On {
			v.Devs = zerotier
		}
		out = append(out, v)
	}
	out = append(out, others(out, tunnels)...)
	markQuiet(out)
	return List{VPNs: sorted(out), Hidden: hidden && known == nil, Needs: needsHere(out)}
}

// cgnat are the addresses of Tailscale's own client, which is not listed.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// adapters returns the virtual adapters that have an IPv4 address. macOS keeps
// several tunnels without one for itself.
func adapters() (tunnels, zerotier []string) {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err != nil || !p.Addr().Is4() || i.Name == netsetup.Device {
				continue
			}
			if strings.HasPrefix(i.Name, "feth") {
				zerotier = append(zerotier, i.Name)
			} else if netsetup.Kind(i.Name) == "VPN" && !cgnat.Contains(p.Addr()) {
				tunnels = append(tunnels, i.Name)
			}
			break
		}
	}
	return tunnels, zerotier
}

// others lists running tunnels that none of the known managers holds, such as
// an OpenVPN that was started in a terminal or by Tunnelblick.
func others(known []VPN, tunnels []string) (out []VPN) {
	have := map[string]bool{}
	unknown := 0 // running connections whose adapter is not known
	for _, v := range known {
		for _, d := range v.Devs {
			have[d] = true
		}
		if v.On && len(v.Devs) == 0 && v.Kind != "ZeroTier" && v.ID != tsID && v.ID != nbID {
			unknown++
		}
	}
	for _, name := range tunnels {
		if have[name] {
			continue
		}
		if unknown > 0 {
			unknown--
			continue
		}
		v := VPN{ID: "if:" + name, Kind: "VPN", Name: name, On: true, Fixed: true, Devs: []string{name}}
		if runs("openvpn") {
			v.Kind = "OpenVPN"
		}
		out = append(out, v)
	}
	return out
}

// Import is not possible: only the app that makes a connection can add it.
func Import(string) (string, error) { return "", errUnknown }

// Remove is not possible either, for the same reason.
func Remove(string) error { return errUnknown }

// Log is kept by the app of a connection, not by the system.
func Log(string) ([]string, error) { return nil, errUnknown }

// Scan asks for the administrator's password to find configurations in
// protected folders. It returns them for Find.
func Scan(exe string) ([]string, error) {
	out, err := elevate.Run(exe, "helper", "vpn", "scan")
	return append([]string{}, strings.Fields(out)...), err
}

// Set turns a VPN on or off.
func Set(exe, id string, on bool) error {
	m, name := split(id)
	if m == "nc" {
		for _, s := range systemServices() {
			if s.id == name {
				_, err := system("/usr/sbin/scutil", "--nc", map[bool]string{true: "start", false: "stop"}[on], name)
				return err
			}
		}
		return errUnknown
	}
	if id == tsID {
		return setTailscale(exe, on)
	}
	if id == nbID {
		return setNetBird(exe, on)
	}
	_, err := elevate.Run(exe, "helper", "vpn", map[bool]string{true: "up", false: "down"}[on], id)
	return err
}

// Helper does the administrator's part.
func Helper(args []string, out io.Writer) error {
	// wg-quick needs its neighbors from Homebrew. This is what sudo would do.
	os.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin:/usr/local/bin")
	if len(args) == 1 && args[0] == "scan" {
		names, _ := wireguardNames()
		for _, n := range names {
			fmt.Fprintln(out, "wg:"+n)
		}
		return nil
	}
	if len(args) > 0 && args[0] == "zt" {
		return ztHelper(args[1:], out)
	}
	if len(args) == 2 && args[0] == "start" {
		return startHelper(args[1])
	}
	if len(args) != 2 || args[0] != "up" && args[0] != "down" {
		return errors.New("bad request")
	}
	up := args[0] == "up"
	switch m, name := split(args[1]); {
	case m == "ts":
		return wantTailscale(up)
	case m == "nb" && !up:
		return netbird.Down()
	case m == "zt" && up:
		return launchd.Start(ztJob)
	case m == "zt":
		return launchd.Stop(ztJob)
	case m == "wg":
		file := wireguardFile(name)
		if file == "" {
			return errUnknown
		}
		for _, tool := range []string{"/opt/homebrew/bin/wg-quick", "/usr/local/bin/wg-quick"} {
			if exists(tool) {
				// Homebrew's bash first: the one of macOS is too old for wg-quick.
				os.Setenv("PATH", filepath.Dir(tool)+":"+os.Getenv("PATH"))
				_, err := system(tool, args[0], file)
				return err
			}
		}
		return errors.New("wg-quick is not installed")
	}
	return errUnknown
}
