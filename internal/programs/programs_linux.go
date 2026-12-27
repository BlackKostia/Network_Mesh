package programs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"network-mesh/internal/command"
	"network-mesh/internal/config"
	"network-mesh/internal/engine"
)

// Full reports whether a rule covers all connections of a program here, and
// not only those that respect a proxy.
const Full = true

const (
	reportFD   = 3
	device     = "mesh0"
	address    = "198.51.100.2" // reserved for documentation, so in nobody's way
	nameServer = "198.51.100.1"
)

// kind is how a program is packaged.
type kind int

const (
	plain kind = iota
	snap
	flatpak
)

// look finds out what a command really starts. Ubuntu's firefox, for example,
// is a script that starts a snap.
func look(words []string) (path string, k kind, name string, err error) {
	path, err = exec.LookPath(words[0])
	if err != nil {
		return "", plain, "", &config.Error{Code: "no_program", Detail: words[0]}
	}
	path, _ = filepath.Abs(path)
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		real = path
	}
	base := filepath.Base(path)
	switch {
	case filepath.Base(real) == "snap" || strings.HasPrefix(path, "/snap/"):
		name, _, _ = strings.Cut(base, ".")
		if base == "snap" && len(words) > 2 && words[1] == "run" {
			name = words[2]
		}
		return path, snap, name, nil
	case base == "flatpak":
		return path, flatpak, "", nil
	}
	if f, err := os.Open(real); err == nil {
		defer f.Close()
		head := make([]byte, 4096)
		n, _ := io.ReadFull(f, head)
		if text := string(head[:n]); strings.HasPrefix(text, "#!") {
			if _, rest, ok := strings.Cut(text, "/snap/bin/"); ok {
				name = strings.FieldsFunc(rest, func(r rune) bool { return !(r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z') })[0]
				return "/snap/bin/" + name, snap, name, nil
			}
		}
	}
	return path, plain, "", nil
}

// Run starts the program of a rule and waits for it to end. ready is called
// once the program itself has started.
func Run(dir, id string, o Options, ready func()) (code int, err error) {
	l, err := connect(dir)
	if err != nil {
		return 0, err
	}
	defer l.c.Close()
	ans, err := l.ask(engine.Ask{Program: id})
	if err != nil {
		return 0, err
	}
	words := o.Args
	if len(words) == 0 {
		if words, err = command.Split(ans.Program.Command); err != nil {
			return 0, err
		}
	}
	path, k, name, err := look(words)
	if err != nil {
		return 0, err
	}
	fam := command.FamilyOf(name, words[0], path)
	if k == snap {
		if fam == command.Other {
			return 0, &config.Error{Code: "snap_program", Detail: name}
		}
		return runProxied(l, ans, path, words, fam, filepath.Join(os.Getenv("HOME"), "snap", name, "common", "network-mesh-"+ans.Program.ID), ready)
	}
	if fam == command.Other && o.Check && runsAlready(path) {
		return 0, &config.Error{Code: "program_runs", Detail: ans.Program.Name}
	}
	args := words[1:]
	if k == plain {
		extra, err := browserArgs(fam, profileDir(dir, ans.Program.ID), "")
		if err != nil {
			return 0, err
		}
		args = append(extra, args...)
	}
	if n := filepath.Base(path); n == "gnome-terminal" || n == "x-terminal-emulator" || n == "ptyxis" {
		// Its windows belong to a server that runs already, so it needs a
		// session bus of its own.
		if bus, err := exec.LookPath("dbus-run-session"); err == nil {
			path, args = bus, append([]string{"--", path}, args...)
			if n != "ptyxis" {
				args = append(args, "--wait")
			}
		}
	}
	code, err = runInside(dir, l, ans.Program.ID, append([]string{path}, args...), ready)
	var ce *config.Error
	if errors.As(err, &ce) && ce.Code == "no_namespace" && fam != command.Other && k == plain {
		return runProxied(l, ans, path, words, fam, profileDir(dir, ans.Program.ID), ready)
	}
	return code, err
}

func runProxied(l *link, ans engine.Answer, path string, words []string, fam command.Family, profile string, ready func()) (int, error) {
	ans, err := l.ask(engine.Ask{Program: ans.Program.ID, Proxy: true})
	if err != nil {
		return 0, err
	}
	extra, err := browserArgs(fam, profile, ans.Proxy)
	if err != nil {
		return 0, err
	}
	c := exec.Command(path, append(extra, words[1:]...)...)
	c.Env = proxyEnv(os.Environ(), ans.Proxy)
	return wait(c, ready)
}

func wait(c *exec.Cmd, ready func()) (int, error) {
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Start(); err != nil {
		return 0, err
	}
	return finish(c, ready)
}

func finish(c *exec.Cmd, ready func()) (int, error) {
	if ready != nil {
		ready()
	}
	// The terminal sends Ctrl+C to the program as well, which decides itself.
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	go func() {
		for s := range signals {
			if s != os.Interrupt {
				c.Process.Signal(s)
			}
		}
	}()
	err := c.Wait()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if st, ok := exit.Sys().(syscall.WaitStatus); ok && st.Signaled() {
			return 128 + int(st.Signal()), nil
		}
		return exit.ExitCode(), nil
	}
	return 0, err
}

// runInside starts the program in a network namespace of its own, where the
// only way out is an adapter that the engine holds. That needs no rights: the
// user is the administrator of the new namespace alone.
func runInside(dir string, l *link, id string, words []string, ready func()) (int, error) {
	conn, err := l.c.File()
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	r, w, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	defer r.Close()
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	c := exec.Command(exe, append([]string{"-dir", dir, "helper", "program", id}, words...)...)
	c.Env = withoutProxy(os.Environ())
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	c.ExtraFiles = []*os.File{w, conn}
	uid, gid := os.Getuid(), os.Getgid()
	c.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: uid, HostID: uid, Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: gid, HostID: gid, Size: 1}},
		AmbientCaps: []uintptr{unix.CAP_NET_ADMIN, unix.CAP_SYS_ADMIN},
	}
	err = c.Start()
	w.Close()
	if err != nil {
		return 0, &config.Error{Code: "no_namespace", Detail: err.Error()}
	}
	// The other end closes by itself when the program takes over.
	if b, _ := io.ReadAll(r); len(b) > 0 {
		c.Wait()
		var rep report
		json.Unmarshal(b, &rep)
		return 0, rep.err()
	}
	return finish(c, ready)
}

// Inside prepares the new namespace and becomes the program. It only returns
// if that fails, and has reported why.
func Inside(dir, id string, words []string) error {
	runtime.LockOSThread() // capabilities belong to a thread
	unix.CloseOnExec(reportFD)
	err := inside(dir, id, words)
	b, _ := json.Marshal(reportOf(err))
	unix.Write(reportFD, b)
	return err
}

func inside(dir, id string, words []string) error {
	denied := func(what string, err error) error {
		return &config.Error{Code: "no_namespace", Detail: what + ": " + err.Error()}
	}
	conn, err := net.FileConn(os.NewFile(reportFD+1, "engine"))
	if err != nil {
		return err
	}
	unix.CloseOnExec(reportFD + 1)
	tun, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return denied("/dev/net/tun", err)
	}
	req, err := unix.NewIfreq(device)
	if err != nil {
		return err
	}
	req.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI)
	if err := unix.IoctlIfreq(tun, unix.TUNSETIFF, req); err != nil {
		return denied(device, err)
	}
	for _, args := range []string{
		"link set lo up", "addr add " + address + "/24 dev " + device, "link set " + device + " up", "route add default dev " + device,
		// Sandboxes such as Flatpak's keep the system's own list of name
		// servers, which is systemd-resolved on this address.
		"route add 127.0.0.53 dev " + device + " src " + address + " table local", "route add 127.0.0.54 dev " + device + " src " + address + " table local",
	} {
		if out, err := exec.Command("ip", strings.Fields(args)...).CombinedOutput(); err != nil {
			return denied("ip "+args, fmt.Errorf("%w %s", err, out))
		}
	}
	os.WriteFile("/proc/sys/net/ipv4/conf/"+device+"/route_localnet", []byte("1"), 0)
	os.WriteFile("/proc/sys/net/ipv4/ping_group_range", fmt.Appendf(nil, "%d %d", os.Getgid(), os.Getgid()), 0)
	if err := names(dir); err != nil {
		return denied("name servers", err)
	}
	l := &link{conn.(*net.UnixConn), nil}
	if err := l.hand(id, tun); err != nil {
		return err
	}
	conn.Close()
	unix.Close(tun)
	// The rights in the namespace were only for us.
	if err := unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0); err != nil {
		return err
	}
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var caps [2]unix.CapUserData
	if err := unix.Capset(&hdr, &caps[0]); err != nil {
		return err
	}
	return syscall.Exec(words[0], words, os.Environ())
}

// names makes the C library ask the engine. It would otherwise ask
// systemd-resolved over a socket, which works across namespaces.
func names(dir string) error {
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return err
	}
	for _, s := range []string{"/run/systemd/resolve/io.systemd.Resolve", "/run/nscd/socket", "/var/run/nscd/socket"} {
		if _, err := os.Lstat(s); err == nil {
			if err := unix.Mount("/dev/null", s, "", unix.MS_BIND, ""); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	file := filepath.Join(dir, "programs", "resolv.conf")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(file, []byte("nameserver "+nameServer+"\noptions edns0\n"), 0o644); err != nil {
		return err
	}
	target, err := filepath.EvalSymlinks("/etc/resolv.conf")
	if err != nil {
		return nil // without the file, the C library asks 127.0.0.1
	}
	return unix.Mount(file, target, "", unix.MS_BIND, "")
}

// hand passes the adapter to the engine.
func (l *link) hand(id string, tun int) error {
	r := newLineReader(l.c)
	_, err := engine.AskLauncher(l.c, r, engine.Ask{Program: id, Adapter: true}, func(b []byte) error {
		_, _, err := l.c.WriteMsgUnix(b, unix.UnixRights(tun), nil)
		return err
	})
	return err
}

// runsAlready reports whether a copy of the program runs without a rule.
func runsAlready(path string) bool {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	own, _ := os.Readlink("/proc/self/ns/net")
	procs, _ := filepath.Glob("/proc/[0-9]*/exe")
	return slices.ContainsFunc(procs, func(p string) bool {
		exe, err := os.Readlink(p)
		if err != nil || exe != real {
			return false
		}
		ns, _ := os.Readlink(filepath.Join(filepath.Dir(p), "ns", "net"))
		return ns == own
	})
}

// Start starts the program of a rule from the window and does not wait for it.
func Start(exe, dir, id string, force bool) error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	args := []string{"-dir", dir, "run", "-report"}
	if force {
		args = append(args, "-force")
	}
	c := exec.Command(exe, append(args, id)...)
	c.ExtraFiles = []*os.File{w}
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // it outlives the window
	err = c.Start()
	w.Close()
	if err != nil {
		return err
	}
	go c.Wait()
	if b, _ := io.ReadAll(r); len(b) > 0 {
		var rep report
		json.Unmarshal(b, &rep)
		return rep.err()
	}
	return nil
}

// Reporter returns the functions that tell Start how it went.
func Reporter() (ready func(), failed func(error)) {
	f := os.NewFile(reportFD, "report")
	unix.CloseOnExec(reportFD)
	return func() { f.Close() }, func(err error) {
		b, _ := json.Marshal(reportOf(err))
		f.Write(b)
		f.Close()
	}
}
