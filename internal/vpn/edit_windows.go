package vpn

import (
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Program is the installed program, which does the administrator's part. Tests
// are another one.
var Program = os.Executable

func ask(id string, o order) (answer, error) {
	m, name := split(id)
	if _, ours := findOwnOpenVPN(name); m != "wg" && !(m == "ovpn" && ours) {
		return answer{}, errUnknown
	}
	key := id
	if o.Do == "keys" {
		if s := sessionOf(id); s == nil || !s.all {
			key += onlyKeys
		}
	}
	s, err := begun(key)
	if err != nil {
		return answer{}, err
	}
	a, err := s.ask(key, o)
	if err == errGone {
		if s, err = begun(key); err == nil {
			a, err = s.ask(key, o)
		}
	}
	return a, err
}

// Get reads the settings of a connection. If the installed program may not do it
// by itself, the administrator has to allow it, once for as long as the user
// works on them.
func Get(id string) (Settings, error) {
	a, err := ask(id, order{Do: "get"})
	if err != nil || a.Settings == nil {
		return Settings{}, err
	}
	return *a.Settings, nil
}

// Secrets reads its keys. The administrator has to allow it.
func Secrets(id string) (Keys, error) {
	a, err := ask(id, order{Do: "keys"})
	if err != nil || a.Keys == nil {
		return Keys{}, err
	}
	return *a.Keys, nil
}

// Save changes a connection. If it is running, it starts again, and the change
// becomes a trial.
func Save(s Settings) error {
	_, err := ask(s.ID, order{Do: "save", Settings: &s})
	return err
}

// Trial returns the seconds that are left to confirm a change, or 0.
func Trial(id string) int {
	s := sessionOf(id)
	if s == nil {
		return 0
	}
	if ends := s.ends.Load(); ends != 0 {
		return max(0, int(time.Until(time.Unix(0, ends)).Seconds()))
	}
	return 0
}

// Keep confirms a change.
func Keep(id string) {
	if s := sessionOf(id); s != nil {
		s.ask(id, order{Do: "keep"})
	}
}

// Undo brings back the settings from before a change that is not confirmed.
func Undo(id string) error {
	s := sessionOf(id)
	if s == nil {
		return nil // the service has done it
	}
	_, err := s.ask(id, order{Do: "undo"})
	return err
}

// UndoAll is for the end of the program. The service undoes what is on trial as
// soon as nobody is there.
func UndoAll() {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	for _, s := range sessions {
		s.conn.Close()
	}
}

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
