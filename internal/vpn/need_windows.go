package vpn

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"

	"network-mesh/internal/elevate"
	"network-mesh/internal/netbird"
)

// wingetIDs are the programs in the catalog of WinGet, which is a part of
// Windows. It takes them from their makers and compares their checksums.
var wingetIDs = map[string]string{
	"openvpn": "OpenVPNTechnologies.OpenVPN", "wireguard": "WireGuard.WireGuard",
	"zerotier": "ZeroTier.ZeroTierOne", "netbird": "Netbird.Netbird",
}

func needsHere(vpns []VPN) map[string]Need {
	return needs(vpns, []string{"openvpn", "wireguard", "zerotier", "netbird"}, func(kind string) bool {
		switch kind {
		case "openvpn":
			return exists(openvpnGUI())
		case "wireguard":
			return exists(programFiles("WireGuard", "wireguard.exe"))
		case "zerotier":
			there, _ := state(ztService)
			return there
		}
		return netbird.Installed()
	})
}

func startNetBird() error { return switchService("Netbird", true) }

func winget() string {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return ""
	}
	p := filepath.Join(dir, "Microsoft", "WindowsApps", "winget.exe")
	if _, err := os.Lstat(p); err != nil { // a special link that Stat cannot follow
		return ""
	}
	return p
}

func source(kind string) string {
	if wingetIDs[kind] == "" || winget() == "" {
		return ""
	}
	return fromWinget
}

// install runs as the user: the installer itself asks for the administrator.
// So it must not be told to be silent, or it could not ask.
func install(_, kind string) error {
	c := exec.Command(winget(), "install", "--id", wingetIDs[kind], "--exact", "--source", "winget",
		"--accept-source-agreements", "--accept-package-agreements", "--disable-interactivity")
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := c.CombinedOutput()
	if _, missing := Find(nil).Needs[kind]; !missing {
		return nil // it may only want a restart, or was there already
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		switch uint32(ee.ExitCode()) {
		case 0x8A15010C, 1602, 1223: // the user has closed the question
			return elevate.ErrDeclined
		}
		return fmt.Errorf("%s (0x%X)", lastLine(string(out)), uint32(ee.ExitCode()))
	}
	return err
}
