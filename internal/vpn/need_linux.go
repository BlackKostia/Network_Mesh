package vpn

import (
	"embed"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"network-mesh/internal/elevate"
	"network-mesh/internal/netbird"
)

// The makers sign their packages with these keys, so nothing that somebody
// puts in the way of the download gets installed.
//
//go:embed keys
var keys embed.FS

// repository is where a maker has packages for Debian, Ubuntu and Mint.
type repository struct{ host, line, file, packages string }

var repositories = map[string]repository{
	"zerotier": {"download.zerotier.com", "https://download.zerotier.com/debian/{release} {release} main", "zerotier.list", "zerotier-one"},
	"netbird":  {"pkgs.netbird.io", "https://pkgs.netbird.io/debian stable main", "netbird.list", "netbird netbird-ui"},
}

// packages are the names that the programs have in each family of systems.
var packages = map[string]map[string]string{
	"apt-get": {"openvpn": "network-manager-openvpn-gnome", "zerotier": "zerotier-one", "netbird": "netbird"},
	"dnf":     {"openvpn": "NetworkManager-openvpn-gnome"},
	"pacman":  {"openvpn": "networkmanager-openvpn", "zerotier": "zerotier-one"},
}

func needsHere(vpns []VPN, enabled map[string]bool) map[string]Need {
	kinds := []string{"zerotier", "netbird"}
	if _, err := exec.LookPath("nmcli"); err == nil {
		kinds = append(kinds, "openvpn") // WireGuard is a part of the system
	}
	return needs(vpns, kinds, func(kind string) bool {
		switch kind {
		case "openvpn":
			files, _ := filepath.Glob(filepath.Join(root, "usr/lib*/NetworkManager/VPN/nm-openvpn-service.name"))
			return len(files) > 0 || exists("etc/NetworkManager/VPN/nm-openvpn-service.name")
		case "zerotier":
			return slices.ContainsFunc(vpns, func(v VPN) bool { return v.ID == "zt:" })
		}
		_, unit := enabled[nbUnit]
		return unit || netbird.Installed()
	})
}

func exists(path string) bool { _, err := os.Stat(filepath.Join(root, path)); return err == nil }

func startNetBird() error {
	_, err := system("systemctl", "start", nbUnit)
	return err
}

// manager finds the program that installs packages here.
func manager() string {
	if exists("run/ostree-booted") {
		return "" // its system is read-only
	}
	for _, m := range []string{"apt-get", "dnf", "pacman"} {
		if exists("usr/bin/" + m) {
			return m
		}
	}
	return ""
}

func source(kind string) string {
	m := manager()
	if packages[m][kind] == "" {
		return ""
	}
	if r, ok := repositories[kind]; ok && m == "apt-get" {
		if strings.Contains(r.line, "{release}") && release() == "" {
			return ""
		}
		return fromMaker
	}
	return fromSystem
}

var releaseRE = regexp.MustCompile(`(?m)^(UBUNTU|VERSION)_CODENAME="?([a-z]+)"?$`)

// release is the code name of the Debian or Ubuntu that this system is made of.
func release() (name string) {
	b, _ := os.ReadFile(filepath.Join(root, "etc/os-release"))
	for _, m := range releaseRE.FindAllStringSubmatch(string(b), -1) {
		if name == "" || m[1] == "UBUNTU" { // Mint has both
			name = m[2]
		}
	}
	return name
}

func install(exe, kind string) error {
	_, err := elevate.Run(exe, "helper", "vpn", "install", kind)
	return err
}

// installHelper is the administrator's part of install.
func installHelper(kind string) error {
	m := manager()
	name := packages[m][kind]
	if name == "" || source(kind) == "" {
		return errors.New("bad request")
	}
	os.Setenv("PATH", "/usr/sbin:/usr/bin:/sbin:/bin")
	os.Setenv("DEBIAN_FRONTEND", "noninteractive")
	switch m {
	case "dnf":
		_, err := system("dnf", "install", "-y", name)
		return err
	case "pacman":
		if _, err := system("pacman", "-S", "--noconfirm", "--needed", name); err != nil || kind != "zerotier" {
			return err
		}
		_, err := system("systemctl", "enable", "--now", ztUnit)
		return err
	}
	undo := func() {}
	if r, ok := repositories[kind]; ok && !known(r.host) {
		var err error
		if undo, err = addRepository(kind, r); err != nil {
			return err
		}
	}
	// Another repository of the user may be out of order, which does not matter
	// as long as the package can be found.
	system("apt-get", "-o", "DPkg::Lock::Timeout=120", "update")
	_, err := system("apt-get", "-o", "DPkg::Lock::Timeout=120", "install", "-y", "--no-remove", name)
	if err != nil {
		undo() // or every later update of the system could complain
	}
	return err
}

// known reports whether apt has a repository on this host already. A second
// entry with another key would stop apt altogether.
func known(host string) bool {
	files, _ := filepath.Glob(filepath.Join(root, "etc/apt/sources.list.d/*"))
	for _, f := range append(files, filepath.Join(root, "etc/apt/sources.list")) {
		if !strings.HasSuffix(f, ".list") && !strings.HasSuffix(f, ".sources") {
			continue
		}
		b, _ := os.ReadFile(f)
		if strings.HasSuffix(f, ".sources") && strings.Contains(strings.ToLower(string(b)), "enabled: no") {
			continue
		}
		for line := range strings.Lines(string(b)) {
			if !strings.HasPrefix(strings.TrimSpace(line), "#") && strings.Contains(line, host) {
				return true
			}
		}
	}
	return false
}

// pin lets a repository provide its own packages and nothing else, so that it
// cannot replace those of the system.
func (r repository) pin() string {
	return "Package: *\nPin: origin \"" + r.host + "\"\nPin-Priority: -1\n\n" +
		"Package: " + r.packages + "\nPin: origin \"" + r.host + "\"\nPin-Priority: 500\n"
}

// addRepository tells apt about the packages of a maker. undo brings back what
// was there.
func addRepository(kind string, r repository) (undo func(), err error) {
	key, err := keys.ReadFile("keys/" + kind + ".asc")
	if err != nil {
		return nil, err
	}
	keyFile := "/usr/share/keyrings/network-mesh-" + kind + ".asc"
	line := "deb [signed-by=" + keyFile + "] " + strings.ReplaceAll(r.line, "{release}", release()) + "\n"
	list := filepath.Join(root, "etc/apt/sources.list.d", r.file)
	pin := filepath.Join(root, "etc/apt/preferences.d/network-mesh-"+kind)
	old, oldErr := os.ReadFile(list)
	undo = func() {
		os.Remove(filepath.Join(root, keyFile))
		os.Remove(pin)
		if oldErr == nil {
			os.WriteFile(list, old, 0o644)
		} else {
			os.Remove(list)
		}
	}
	for path, b := range map[string][]byte{filepath.Join(root, keyFile): key, pin: []byte(r.pin()), list: []byte(line)} {
		err = errors.Join(err, os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, b, 0o644), os.Chmod(path, 0o644))
	}
	if err != nil {
		undo()
		return nil, err
	}
	return undo, nil
}
