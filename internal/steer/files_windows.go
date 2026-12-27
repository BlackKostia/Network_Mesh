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

// zone tells which part of the computer a path is in. Different people may
// change different parts: the folder of one user, that of a program in
// ProgramData, those of installed programs, Windows, and the rest.
func zone(path string) string {
	parts := strings.Split(path, `\`)
	for n := min(len(parts), 4); n > 2; n-- { // the names may be short ones
		p, err := windows.UTF16PtrFromString(strings.Join(parts[:n], `\`))
		if err != nil {
			break
		}
		b := make([]uint16, 1<<15)
		if got, err := windows.GetLongPathName(p, &b[0], uint32(len(b))); err == nil && got > 0 && got < uint32(len(b)) {
			path = strings.Join(append([]string{windows.UTF16ToString(b[:got])}, parts[n:]...), `\`)
			break
		}
	}
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Windows, windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX86, windows.FOLDERID_ProgramFilesX64} {
		if f := folder(id); Under(f, path) {
			return strings.ToLower(f)
		}
	}
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_UserProfiles, windows.FOLDERID_ProgramData} {
		if f := folder(id); Under(f, path) {
			rest, _, _ := strings.Cut(strings.TrimPrefix(path[len(f):], `\`), `\`)
			return strings.ToLower(filepath.Join(f, rest))
		}
	}
	return ""
}

// Stays reports whether a path leads to a place in its own part of the
// computer. Whoever can turn a link in one part must not decide about
// programs in another.
func Stays(path string) bool { return staysAt(path, Real(path)) }

func staysAt(path, real string) bool { return zone(path) == zone(real) }

// Real returns the path under which Windows knows a running program: without
// links and without short names such as RUNNER~1.
func Real(path string) string {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	h, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		if dir := filepath.Dir(path); dir != path { // it may come again
			return filepath.Join(Real(dir), filepath.Base(path))
		}
		return path
	}
	defer windows.CloseHandle(h)
	b := make([]uint16, 1<<15)
	n, err := windows.GetFinalPathNameByHandle(h, &b[0], uint32(len(b)), 0)
	if err != nil || n >= uint32(len(b)) {
		return path
	}
	real, ok := strings.CutPrefix(windows.UTF16ToString(b[:n]), `\\?\`)
	if !ok || strings.HasPrefix(real, `UNC\`) {
		return path
	}
	return real
}

// spellings lists the ways to write an existing path with short names in it.
// The filter of Windows compares a program's path as it was started.
func spellings(path string) []string {
	parts := strings.Split(path, `\`)
	out, long := []string{parts[0]}, parts[0]
	for _, part := range parts[1:] {
		long += `\` + part
		names := []string{part}
		if p, err := windows.UTF16PtrFromString(long); err == nil {
			b := make([]uint16, 1<<15)
			if n, err := windows.GetShortPathName(p, &b[0], uint32(len(b))); err == nil && n > 0 && n < uint32(len(b)) {
				if s := filepath.Base(windows.UTF16ToString(b[:n])); !strings.EqualFold(s, part) {
					names = append(names, s)
				}
			}
		}
		var next []string
		for _, o := range out {
			for _, n := range names {
				if len(next) < maxSpellings {
					next = append(next, o+`\`+n)
				}
			}
		}
		out = next
	}
	return out
}

const maxSpellings = 32

// Watch knows the files of a program.
type Watch struct {
	path  string // as in the rule, may be a link
	mu    sync.Mutex
	real  string
	end   func() // of the look at the folder
	files []string
	stale bool
	at    time.Time
}

const maxFiles = 4000

// NewWatch looks for the files, and then for changes until Close.
func NewWatch(path string) *Watch { return &Watch{path: path} }

// turn follows the path when it leads to another place than before.
func (w *Watch) turn(real string) {
	w.leave()
	w.real, w.stale, w.at = real, true, time.Time{}
	t := Tree(real)
	if t == "" {
		return
	}
	p, err := windows.UTF16PtrFromString(t)
	if err != nil {
		return
	}
	h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err == nil {
		gone := make(chan struct{})
		w.end = func() {
			// Closing waits for a call that still runs, and that could be forever.
			for {
				windows.CancelIoEx(h, nil)
				select {
				case <-gone:
					windows.CloseHandle(h)
					return
				case <-time.After(100 * time.Millisecond):
				}
			}
		}
		go func() {
			defer close(gone)
			w.follow(h)
		}()
	}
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

func (w *Watch) leave() {
	if w.end != nil {
		go w.end()
		w.end = nil
	}
}

// Close ends the watch.
func (w *Watch) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.leave()
}

// Files lists the .exe files in all spellings. A folder that changes all the time is read only
// now and then.
func (w *Watch) Files() []string {
	real := Real(w.path)
	stays := staysAt(w.path, real)
	w.mu.Lock()
	if !stays { // a link was turned to programs of others
		defer w.mu.Unlock()
		return w.files
	}
	if real != w.real {
		w.turn(real)
	}
	old := w.files
	look := w.stale && time.Since(w.at) > 5*time.Second || w.end == nil && time.Since(w.at) > time.Minute
	if look {
		w.stale, w.at = false, time.Now()
	}
	w.mu.Unlock()
	if !look {
		return old
	}
	out := spellings(real)
	if t := Tree(real); t != "" {
		folders := spellings(t)
		filepath.WalkDir(t, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.Type().IsRegular() && strings.EqualFold(filepath.Ext(p), ".exe") && !strings.EqualFold(p, real) {
				for _, f := range folders {
					out = append(out, f+p[len(t):])
				}
				if len(out) >= maxFiles {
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
