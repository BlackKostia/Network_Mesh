package vpn

import (
	"os"
	"os/exec"
	"path/filepath"
)

// On Windows the settings stay in the programs' own windows: WireGuard encrypts
// its files, and OpenVPN has only text files.

func Get(string) (Settings, error)                    { return Settings{}, errUnknown }
func Secrets(string) (Keys, error)                    { return Keys{}, errUnknown }
func Save(Settings) error                             { return errUnknown }
func Trial(string) int                                { return 0 }
func Keep(string)                                     {}
func Undo(string) error                               { return nil }
func UndoAll()                                        {}
func ZeroTier(string, ...string) ([]ZTNetwork, error) { return nil, errUnknown }

// Open shows the settings of a connection in another window.
func Open(id string) error {
	m, name := split(id)
	var c *exec.Cmd
	switch m {
	case "wg":
		c = exec.Command(programFiles("WireGuard", "wireguard.exe"))
	case "ovpn":
		file, ok := openvpnFiles()[name]
		if !ok {
			return errUnknown
		}
		c = exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "notepad.exe"), file)
	default:
		return errUnknown
	}
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}
