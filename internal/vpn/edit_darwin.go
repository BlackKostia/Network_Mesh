package vpn

import "os/exec"

// On macOS the settings of WireGuard and OpenVPN stay in their own apps, which
// let nobody else change them.

func Get(string) (Settings, error) { return Settings{}, errUnknown }
func Secrets(string) (Keys, error) { return Keys{}, errUnknown }
func Save(Settings) error          { return errUnknown }
func Trial(string) int             { return 0 }
func Keep(string)                  {}
func Undo(string) error            { return nil }
func UndoAll()                     {}

// Open shows the app that owns a connection, or the VPN page of System
// Settings.
func Open(id string) error {
	_, name := split(id)
	for _, s := range systemServices() {
		if s.id != name {
			continue
		}
		if s.program != "" && exec.Command("/usr/bin/open", "-b", s.program).Run() == nil {
			return nil
		}
		return exec.Command("/usr/bin/open", "x-apple.systempreferences:com.apple.NetworkExtensionSettingsUI.NESettingsUIExtension").Run()
	}
	return errUnknown
}
