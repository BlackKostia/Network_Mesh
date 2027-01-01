package programs

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"network-mesh/internal/command"
	"network-mesh/internal/config"
)

// CanShortcut reports whether Shortcut works on this system.
const CanShortcut = true

// menuDir is the folder of the shortcuts in the Start menu of this user. The
// uninstaller deletes it.
func menuDir() (string, error) {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Programs, 0)
	return filepath.Join(dir, "Network_Mesh"), err
}

// Shortcut puts a rule into the Start menu or takes it out.
func Shortcut(exe, dir, id, name string, on bool) error {
	menu, err := menuDir()
	if err != nil {
		return err
	}
	for file, of := range shortcuts() {
		if of == id {
			if err := os.Remove(file); err != nil {
				return err
			}
		}
	}
	if !on {
		os.Remove(menu) // only if it is empty
		return nil
	}
	if err := os.MkdirAll(menu, 0o755); err != nil {
		return err
	}
	name = strings.Trim(strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name), " .")
	file := filepath.Join(menu, name+".lnk")
	if _, err := os.Stat(file); err == nil || name == "" { // another rule has this name
		file = filepath.Join(menu, name+" "+id+".lnk")
	}
	return withLink(func(l *link32) error {
		return errors.Join(
			l.set(linkSetPath, exe),
			l.set(linkSetArguments, windows.ComposeCommandLine([]string{"-dir", dir, "run", "-menu", id})),
			l.setIcon(iconOf(dir, id, exe)),
			l.save(file),
		)
	})
}

// iconOf returns the program of a rule, whose icon the shortcut gets.
func iconOf(dir, id, other string) string {
	cfg, err := config.Load(dir)
	if err != nil {
		return other
	}
	for _, p := range cfg.Programs {
		if p.ID == id {
			if words, err := command.Split(p.Command); err == nil {
				if path, err := executable(words[0]); err == nil {
					return path
				}
			}
		}
	}
	return other
}

// Shortcuts lists the rules that are in the Start menu.
func Shortcuts() []string {
	out := []string{}
	for _, id := range shortcuts() {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// The window asks often, and reading the files takes a while.
var known struct {
	sync.Mutex
	ids map[string]string // by file and time
}

// shortcuts returns the rule of each file.
func shortcuts() map[string]string {
	out := map[string]string{}
	menu, err := menuDir()
	if err != nil {
		return out
	}
	files, _ := filepath.Glob(filepath.Join(menu, "*.lnk"))
	known.Lock()
	defer known.Unlock()
	now := map[string]string{}
	for _, f := range files {
		i, err := os.Stat(f)
		if err != nil {
			continue
		}
		key := f + "|" + i.ModTime().String()
		id, ok := known.ids[key]
		if !ok {
			withLink(func(l *link32) error {
				args, err := l.arguments(f)
				if words, werr := windows.DecomposeCommandLine("x " + args); err == nil && werr == nil && len(words) == 6 && words[3] == "run" {
					id = words[5]
				}
				return err
			})
		}
		now[key] = id
		if id != "" {
			out[f] = id
		}
	}
	known.ids = now
	return out
}

// link32 is the shell's IShellLinkW together with its IPersistFile.
type link32 struct{ link, file *ole.IUnknown }

// Places of the methods in the tables of the two interfaces.
const (
	linkGetPath      = 3
	linkGetArguments = 10
	linkSetArguments = 11
	linkGetIcon      = 16
	linkSetIcon      = 17
	linkSetPath      = 20
	fileLoad         = 5
	fileSave         = 6
)

var (
	clsidLink = ole.NewGUID("{00021401-0000-0000-C000-000000000046}")
	iidLink   = ole.NewGUID("{000214F9-0000-0000-C000-000000000046}")
	iidFile   = ole.NewGUID("{0000010B-0000-0000-C000-000000000046}")
)

func withLink(f func(*link32) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// An error means that the thread is set up already, which is fine too.
	if ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED) == nil {
		defer ole.CoUninitialize()
	}
	l, err := ole.CreateInstance(clsidLink, iidLink)
	if err != nil {
		return err
	}
	defer l.Release()
	var file *ole.IUnknown
	if hr, _, _ := syscall.SyscallN(method(l, 0), uintptr(unsafe.Pointer(l)), uintptr(unsafe.Pointer(iidFile)), uintptr(unsafe.Pointer(&file))); hr != 0 {
		return ole.NewError(hr)
	}
	defer file.Release()
	return f(&link32{l, file})
}

func method(u *ole.IUnknown, i int) uintptr {
	return unsafe.Slice((*uintptr)(unsafe.Pointer(u.RawVTable)), i+1)[i]
}

// invoke calls a method of a COM object. Go moves the stack of a goroutine at any
// time, so what the addresses in args point to has to be on the heap: the
// directive does that for conversions within the call, and go vet does not notice
// when it is missing.
//
//go:uintptrescapes
func invoke(u *ole.IUnknown, i int, args ...uintptr) error {
	if hr, _, _ := syscall.SyscallN(method(u, i), append([]uintptr{uintptr(unsafe.Pointer(u))}, args...)...); hr != 0 {
		return ole.NewError(hr)
	}
	return nil
}

func (l *link32) set(what int, s string) error {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return err
	}
	defer runtime.KeepAlive(p)
	return invoke(l.link, what, uintptr(unsafe.Pointer(p)))
}

func (l *link32) setIcon(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	defer runtime.KeepAlive(p)
	return invoke(l.link, linkSetIcon, uintptr(unsafe.Pointer(p)), 0)
}

func (l *link32) save(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	defer runtime.KeepAlive(p)
	return invoke(l.file, fileSave, uintptr(unsafe.Pointer(p)), 1)
}

func (l *link32) load(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	defer runtime.KeepAlive(p)
	return invoke(l.file, fileLoad, uintptr(unsafe.Pointer(p)), 0)
}

//go:uintptrescapes
func (l *link32) get(what int, more ...uintptr) (string, error) {
	buf := make([]uint16, 4096)
	var pin runtime.Pinner // the address below is not converted within the call itself
	defer pin.Unpin()
	pin.Pin(&buf[0])
	err := invoke(l.link, what, append([]uintptr{uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))}, more...)...)
	return windows.UTF16ToString(buf), err
}

func (l *link32) arguments(path string) (string, error) {
	if err := l.load(path); err != nil {
		return "", err
	}
	return l.get(linkGetArguments)
}

// target is what a shortcut starts. Its icon is a file and a number in it.
type target struct{ path, args, icon string }

func (l *link32) read(file string) (t target, err error) {
	if err = l.load(file); err != nil {
		return t, err
	}
	if t.path, err = l.get(linkGetPath, 0, 0); err != nil {
		return t, err
	}
	if t.args, err = l.get(linkGetArguments); err != nil {
		return t, err
	}
	t.icon = t.path + ",0"
	n := new(int32)
	if icon, err := l.get(linkGetIcon, uintptr(unsafe.Pointer(n))); err == nil && icon != "" {
		if full, err := registry.ExpandString(icon); err == nil {
			icon = full
		}
		if _, err := os.Stat(icon); err == nil {
			t.icon = icon + "," + strconv.Itoa(int(*n))
		}
	}
	return t, nil
}
