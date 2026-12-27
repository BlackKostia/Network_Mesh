package engine

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// seenFile holds the last version whose news the user has seen. It is not in the
// settings, because a backup of them may come from another version.
func seenFile(dir string) string { return filepath.Join(dir, "seen-version") }

// updatedFrom returns the version that ran here before this one, or "" if there
// is no news: nothing has changed, or the program is new here. It has to run
// before anything is saved in dir.
func updatedFrom(dir string) string {
	b, err := os.ReadFile(seenFile(dir))
	if err == nil {
		if old := strings.TrimSpace(string(b)); old != Version {
			return old
		}
		return ""
	}
	if !errors.Is(err, fs.ErrNotExist) {
		log.Printf("the last version: %v", err)
		return ""
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err == nil {
		return "?" // versions up to 0.25 left no number
	}
	if err := saveSeen(dir); err != nil {
		log.Printf("the last version: %v", err)
	}
	return ""
}

func saveSeen(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(seenFile(dir), []byte(Version+"\n"), 0o600)
}

// NewsSeen says that the user knows what is new in this version.
func (m *Manager) NewsSeen() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.news = ""
	return saveSeen(m.dir)
}
