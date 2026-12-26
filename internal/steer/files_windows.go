package steer

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// Tree returns the folder whose programs all belong to the program at path.
// Many programs are several files: a launcher, an updater, the versions. It is
// empty if the folder has programs of others too.
func Tree(path string) string {
	dir := filepath.Dir(path)
	if filepath.Dir(dir) == dir {
		return ""
	}
	if Under(folder(windows.FOLDERID_Windows), dir) {
		return ""
	}
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX86, windows.FOLDERID_ProgramFilesX64, windows.FOLDERID_ProgramData} {
		if f := folder(id); f != "" && strings.EqualFold(f, dir) {
			return ""
		}
	}
	// Users keep single programs in folders such as Downloads.
	if users := folder(windows.FOLDERID_UserProfiles); Under(users, dir) {
		if rel, err := filepath.Rel(users, dir); err == nil {
			parts := strings.Split(strings.ToLower(rel), `\`)
			if len(parts) < 3 || len(parts) == 3 && parts[1] == "appdata" || slices.Contains([]string{`appdata\local\programs`, `appdata\local\microsoft\windowsapps`, `appdata\local\temp`}, strings.Join(parts[1:], `\`)) {
				return ""
			}
		}
	}
	return dir
}

func folder(id *windows.KNOWNFOLDERID) string {
	f, err := windows.KnownFolderPath(id, 0)
	if err != nil {
		return ""
	}
	return filepath.Clean(f)
}

// Under reports whether path is dir or in it.
func Under(dir, path string) bool {
	if dir == "" {
		return false
	}
	dir, path = strings.ToLower(dir), strings.ToLower(path)
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, `\`)+`\`)
}

// Watch knows the files of a program.
type Watch struct {
	path  string
	dir   windows.Handle
	mu    sync.Mutex
	files []string
	stale bool
	at    time.Time
}

const maxFiles = 2000

// NewWatch looks for the files, and then for changes until Close.
func NewWatch(path string) *Watch {
	w := &Watch{path: path, stale: true, dir: windows.InvalidHandle}
	if t := Tree(path); t != "" {
		p, err := windows.UTF16PtrFromString(t)
		if err != nil {
			return w
		}
		h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err == nil {
			w.dir = h
			go w.follow(h)
		}
	}
	return w
}

func (w *Watch) follow(h windows.Handle) {
	b := make([]byte, 64<<10)
	for {
		var n uint32
		if windows.ReadDirectoryChanges(h, &b[0], uint32(len(b)), true, windows.FILE_NOTIFY_CHANGE_FILE_NAME|windows.FILE_NOTIFY_CHANGE_DIR_NAME, &n, nil, 0) != nil {
			return
		}
		w.mu.Lock()
		w.stale = true
		w.mu.Unlock()
	}
}

// Close ends the watch.
func (w *Watch) Close() {
	if w.dir != windows.InvalidHandle {
		windows.CancelIoEx(w.dir, nil)
		windows.CloseHandle(w.dir)
	}
}

// Files lists the .exe files. A folder that changes all the time is read only
// now and then.
func (w *Watch) Files() []string {
	w.mu.Lock()
	old := w.files
	look := w.stale && time.Since(w.at) > 5*time.Second || w.dir == windows.InvalidHandle && time.Since(w.at) > time.Minute
	if look {
		w.stale, w.at = false, time.Now()
	}
	w.mu.Unlock()
	if !look {
		return old
	}
	out := []string{w.path}
	if t := Tree(w.path); t != "" {
		filepath.WalkDir(t, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.Type().IsRegular() && strings.EqualFold(filepath.Ext(p), ".exe") && !strings.EqualFold(p, w.path) {
				if out = append(out, p); len(out) >= maxFiles {
					return filepath.SkipAll
				}
			}
			return nil
		})
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.files = out
	return out
}
