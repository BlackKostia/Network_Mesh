package netsetup

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/net/route"
	"golang.org/x/sys/unix"

	"network-mesh/internal/elevate"
	"network-mesh/internal/launchd"
)

// In macOS an adapter lives only as long as the process that has it open, and
// only root can open one. So a small daemon opens the adapter when the app
// connects to it, sets its routes and names, and hands it over. When the app
// ends, all of that disappears. The daemon decides nothing: it reads its plan
// from a file that only root can write, and it is a copy of the program that
// only root can replace.
const (
	planFile    = "/Library/Application Support/Network_Mesh/net.json"
	helperFile  = "/Library/PrivilegedHelperTools/" + helperLabel
	helperLabel = launchd.BundleID + ".net"
	socketFile  = "/var/run/network-mesh-net.sock"
	resolverDir = "/etc/resolver"
	mark        = "# Network_Mesh\n" // starts each of our files in resolverDir
	mtu         = 1500
)

var ifaceRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,14}$`)

func validIface(name string) bool { return ifaceRE.MatchString(name) }

type applied struct {
	UID  int  `json:"uid"` // who may use the adapter
	Plan Plan `json:"plan"`
}

func readApplied() (a applied, err error) {
	b, err := os.ReadFile(planFile)
	if err == nil {
		err = json.Unmarshal(b, &a)
	}
	return a, err
}

// Supported reports whether this system can carry out plans.
func Supported() bool { return true }

// Applied returns the plan that is in effect for this user.
func Applied() Plan {
	a, err := readApplied()
	if err != nil || a.UID != os.Getuid() {
		return Plan{}
	}
	return a.Plan
}

// NeedsRedirect is about low ports, which anybody may open in macOS.
func NeedsRedirect(uint16) bool { return false }

func planArg(plan Plan) (string, error) {
	b, err := json.Marshal(applied{os.Getuid(), plan})
	return base64.StdEncoding.EncodeToString(b), err
}

// Request asks for the password in a window and applies the plan.
func Request(exe string, plan Plan) error {
	arg, err := planArg(plan)
	if err != nil {
		return err
	}
	_, err = elevate.Run(exe, "helper", "net", arg)
	return err
}

// RequestSudo asks for the password in the terminal and applies the plan.
func RequestSudo(exe string, plan Plan) error {
	arg, err := planArg(plan)
	if err != nil {
		return err
	}
	c := exec.Command("/usr/bin/sudo", exe, "helper", "net", arg)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

// Helper is for systems that pass the plan as input.
func Helper(io.Reader) error { return errors.New("not used on this system") }

// Reapply is not needed: the installer starts the job of the adapter again,
// and that job sets everything up.
func Reapply() error { return errors.New("not used on this system") }

// HelperArg replaces the plan in effect. It runs as root.
func HelperArg(arg string) error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	var a applied
	switch arg {
	case "remove": // which the uninstaller says
	case "update": // which the installer says
		var err error
		if a, err = readApplied(); err != nil {
			return nil // there is nothing to update
		}
	default:
		b, err := base64.StdEncoding.DecodeString(arg)
		if err != nil {
			return err
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&a); err != nil {
			return err
		}
	}
	if err := a.Plan.Check(); err != nil {
		return err
	}
	if err := launchd.Remove(helperLabel); err != nil {
		return err
	}
	if a.Plan.Addr == "" {
		return errors.Join(removeFile(planFile), removeFile(helperFile))
	}
	if arg != "update" {
		if err := freeAddr(a.Plan.Addr); err != nil {
			return err
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	program, err := os.ReadFile(exe)
	if err != nil {
		return err
	}
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err := errors.Join(write(helperFile, program, 0o755), write(planFile, b, 0o644)); err != nil {
		return err
	}
	job := launchd.Job{Label: helperLabel, Args: []string{helperFile, "netservice"}, Home: "/var/root", Keep: "always"}
	if err := job.Install(); err != nil {
		return err
	}
	for range 60 {
		if _, err := os.Stat(socketFile); err == nil {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.Join(errors.New("the helper for the network adapter did not start"), launchd.Remove(helperLabel), removeFile(planFile))
}

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// write puts a new file in place. Changing a program in place would make macOS
// distrust it.
func write(path string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".new"
	os.Remove(tmp)
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	return errors.Join(os.Chmod(tmp, mode), os.Rename(tmp, path))
}

// freeAddr refuses an adapter network that another interface already uses.
func freeAddr(addr string) error {
	want := netip.MustParsePrefix(addr)
	ifs, err := net.Interfaces()
	if err != nil {
		return err
	}
	for _, i := range ifs {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && i.Name != Device && p.Overlaps(want) {
				return fmt.Errorf("%s is already used by %s", addr, i.Name)
			}
		}
	}
	return nil
}

// Routes lists the networks in the routing table, without default routes.
func Routes() []SysRoute {
	return slices.DeleteFunc(table(), func(r SysRoute) bool { return r.Dst.Bits() == 0 })
}

// Defaults lists the adapters that a default route leads to.
func Defaults() (out []string) {
	for _, r := range table() {
		if r.Dst.Bits() == 0 && !slices.Contains(out, r.Iface) {
			out = append(out, r.Iface)
		}
	}
	return out
}

func table() (out []SysRoute) {
	rib, err := route.FetchRIB(unix.AF_INET, route.RIBTypeRoute, 0)
	if err != nil {
		return nil
	}
	msgs, err := route.ParseRIB(route.RIBTypeRoute, rib)
	if err != nil {
		return nil
	}
	names := map[int]string{}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		names[i.Index] = i.Name
	}
	for _, m := range msgs {
		r, ok := m.(*route.RouteMessage)
		// Neighbors and copies of other routes are in the table too.
		if !ok || r.Flags&unix.RTF_UP == 0 || r.Flags&(unix.RTF_LLINFO|unix.RTF_WASCLONED|unix.RTF_REJECT|unix.RTF_BLACKHOLE|unix.RTF_MULTICAST|unix.RTF_BROADCAST|unix.RTF_LOCAL) != 0 {
			continue
		}
		name := names[r.Index]
		if name == "" || name == Device || len(r.Addrs) <= unix.RTAX_NETMASK {
			continue
		}
		dst, ok := r.Addrs[unix.RTAX_DST].(*route.Inet4Addr)
		if !ok {
			continue
		}
		bits := 32
		if mask, ok := r.Addrs[unix.RTAX_NETMASK].(*route.Inet4Addr); ok && r.Flags&unix.RTF_HOST == 0 {
			bits, _ = net.IPMask(mask.IP[:]).Size()
		}
		p := netip.PrefixFrom(netip.AddrFrom4(dst.IP), bits).Masked()
		if p.Addr().IsMulticast() || p.Addr().IsLoopback() || p.Addr().IsLinkLocalUnicast() {
			continue
		}
		out = append(out, SysRoute{name, p})
	}
	return out
}

// Upstreams are the name servers of the computer for all other names.
func Upstreams() (out []netip.Addr) {
	b, _ := os.ReadFile("/etc/resolv.conf") // macOS keeps it up to date
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "nameserver" {
			if ip, err := netip.ParseAddr(f[1]); err == nil {
				out = append(out, ip)
			}
		}
	}
	return out
}

// DNSOf lists the name servers that belong to an adapter.
func DNSOf(iface string) []netip.Addr {
	out, _ := exec.Command("/usr/sbin/scutil", "--dns").Output()
	return parseDNS(string(out), iface)
}

func parseDNS(text, iface string) (out []netip.Addr) {
	for block := range strings.SplitSeq(text, "\nresolver #") {
		if !strings.Contains(block, " ("+iface+")\n") {
			continue
		}
		for line := range strings.Lines(block) {
			k, v, _ := strings.Cut(strings.TrimSpace(line), " : ")
			if ip, err := netip.ParseAddr(v); err == nil && strings.HasPrefix(k, "nameserver[") && !slices.Contains(out, ip) {
				out = append(out, ip)
			}
		}
	}
	return out
}

// The daemon answers a connection with one byte. After given comes the
// adapter, after refused the reason.
const (
	given   = 0
	refused = 1
)

// OpenAdapter gets the adapter from the daemon.
func OpenAdapter() (io.ReadWriteCloser, error) {
	c, err := net.DialTimeout("unix", socketFile, 3*time.Second)
	if err != nil {
		return nil, err
	}
	u := c.(*net.UnixConn)
	f, err := receive(u)
	if err != nil {
		u.Close()
		return nil, err
	}
	t := &tun{File: f, conn: u}
	go func() {
		// The daemon says nothing more. The end of the connection means that it
		// has a new plan, or none.
		io.Copy(io.Discard, u)
		t.Close()
	}()
	return t, nil
}

func receive(u *net.UnixConn) (*os.File, error) {
	u.SetReadDeadline(time.Now().Add(20 * time.Second))
	defer u.SetReadDeadline(time.Time{})
	msg, oob := make([]byte, 1024), make([]byte, unix.CmsgSpace(4))
	n, on, _, _, err := u.ReadMsgUnix(msg, oob)
	if err != nil {
		return nil, err
	}
	if n == 0 || msg[0] != given {
		return nil, errors.New(string(msg[min(n, 1):n]))
	}
	cm, err := unix.ParseSocketControlMessage(oob[:on])
	if err != nil || len(cm) != 1 {
		return nil, errors.New("no adapter received")
	}
	fds, err := unix.ParseUnixRights(&cm[0])
	if err != nil || len(fds) != 1 {
		return nil, errors.New("no adapter received")
	}
	unix.CloseOnExec(fds[0])
	if err := unix.SetNonblock(fds[0], true); err != nil {
		unix.Close(fds[0])
		return nil, err
	}
	return os.NewFile(uintptr(fds[0]), Device), nil
}

// tun is the adapter. The system puts the address family before each packet.
type tun struct {
	*os.File
	conn net.Conn
	once sync.Once
	in   [4 + 65535]byte
	mu   sync.Mutex
	out  []byte
}

func (t *tun) Read(p []byte) (int, error) {
	n, err := t.File.Read(t.in[:])
	if err != nil || n < 4 {
		return 0, err
	}
	return copy(p, t.in[4:n]), nil
}

func (t *tun) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.out = append(binary.BigEndian.AppendUint32(t.out[:0], unix.AF_INET), p...)
	if _, err := t.File.Write(t.out); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (t *tun) Close() (err error) {
	t.once.Do(func() {
		err = t.File.Close()
		t.conn.Close()
	})
	return err
}

// RunService is the daemon. It runs until launchd stops it.
func RunService() error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	a, err := readApplied()
	if err != nil {
		return err
	}
	if err := a.Plan.Check(); err != nil {
		return err
	}
	removeNames() // of a daemon that did not end properly
	os.Remove(socketFile)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketFile, Net: "unix"})
	if err != nil {
		return err
	}
	if err := errors.Join(os.Chmod(socketFile, 0o600), os.Chown(socketFile, a.UID, -1)); err != nil {
		return err
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, os.Interrupt)
	var mu sync.Mutex // held while a client has the adapter
	var current net.Conn
	var guard sync.Mutex
	go func() {
		for {
			c, err := ln.AcceptUnix()
			if err != nil {
				return
			}
			if !from(c, a.UID) {
				c.Close()
				continue
			}
			// The newest client wins. The one before is closing, or hangs.
			guard.Lock()
			if current != nil {
				current.Close()
			}
			current = c
			guard.Unlock()
			go func() {
				mu.Lock()
				defer mu.Unlock()
				defer c.Close()
				if err := serve(c, a.Plan); err != nil {
					log.Print(err)
					c.Write(append([]byte{refused}, err.Error()...))
				}
			}()
		}
	}()
	<-stop
	ln.Close()
	guard.Lock()
	if current != nil {
		current.Close()
	}
	guard.Unlock()
	mu.Lock() // the client's names are gone now
	return nil
}

// from reports whether the other side of c is a process of the user.
func from(c *net.UnixConn, uid int) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return false
	}
	ok := false
	raw.Control(func(fd uintptr) {
		x, err := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		ok = err == nil && int(x.Uid) == uid
	})
	return ok
}

// serve gives the adapter to c and waits until c is done with it.
func serve(c *net.UnixConn, p Plan) error {
	fd, err := openAdapter()
	if err != nil {
		return fmt.Errorf("opening %s: %w", Device, err)
	}
	held := true
	defer func() {
		if held {
			unix.Close(fd)
		}
	}()
	if err := setUp(p); err != nil {
		return err
	}
	defer removeNames()
	if err := addNames(p); err != nil {
		return err
	}
	if _, _, err := c.WriteMsgUnix([]byte{given}, unix.UnixRights(fd), nil); err != nil {
		return nil // the client is gone
	}
	// From now on the adapter ends with the client.
	unix.Close(fd)
	held = false
	io.Copy(io.Discard, c)
	return nil
}

func openAdapter() (int, error) {
	number, err := strconv.Atoi(strings.TrimPrefix(Device, "utun"))
	if err != nil {
		return -1, err
	}
	fd, err := unix.Socket(unix.AF_SYSTEM, unix.SOCK_DGRAM, 2) // SYSPROTO_CONTROL
	if err != nil {
		return -1, err
	}
	unix.CloseOnExec(fd)
	info := &unix.CtlInfo{}
	copy(info.Name[:], "com.apple.net.utun_control")
	if err = unix.IoctlCtlInfo(fd, info); err == nil {
		for range 25 {
			err = unix.Connect(fd, &unix.SockaddrCtl{ID: info.Id, Unit: uint32(number) + 1})
			if !errors.Is(err, unix.EBUSY) {
				break
			}
			time.Sleep(200 * time.Millisecond) // the client before is still closing it
		}
	}
	if err != nil {
		unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", filepath.Base(name), strings.Join(args, " "), err, bytes.TrimSpace(out))
	}
	return nil
}

func setUp(p Plan) error {
	addr, err := netip.ParsePrefix(p.Addr)
	if err != nil {
		return err
	}
	self := addr.Addr().String()
	if err := run("/sbin/ifconfig", Device, "inet", self, self, "netmask", "255.255.255.255", "mtu", strconv.Itoa(mtu), "up"); err != nil {
		return err
	}
	for _, r := range append([]string{addr.Masked().String()}, p.Routes...) {
		if err := run("/sbin/route", "-q", "-n", "add", "-inet", "-net", r, "-interface", Device); err != nil {
			return err
		}
	}
	return nil
}

func resolverText(p Plan) string { return mark + "nameserver " + p.DNS + "\n" }

// addNames sends questions about the plan's domains to the app. Files in
// resolverDir do that for one domain each.
func addNames(p Plan) error {
	if p.DNS == "" {
		return nil
	}
	if err := os.MkdirAll(resolverDir, 0o755); err != nil {
		return err
	}
	files := map[string]string{}
	for _, d := range p.Domains {
		files[d] = resolverText(p)
	}
	if p.Short != "" {
		// The name of this file is a domain without a server.
		files["search.network-mesh"] = mark + "search " + p.Short + "\n"
	}
	for name, text := range files {
		path := filepath.Join(resolverDir, name)
		if b, err := os.ReadFile(path); err == nil && !strings.HasPrefix(string(b), mark) {
			log.Printf("%s belongs to somebody else", path)
			continue
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			return err
		}
	}
	forgetNames()
	return nil
}

func removeNames() {
	files, _ := filepath.Glob(filepath.Join(resolverDir, "*"))
	removed := false
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && strings.HasPrefix(string(b), mark) {
			removed = os.Remove(f) == nil || removed
		}
	}
	if removed {
		forgetNames()
	}
}

// forgetNames empties the system's memory of names.
func forgetNames() {
	exec.Command("/usr/bin/dscacheutil", "-flushcache").Run()
	exec.Command("/usr/bin/killall", "-HUP", "mDNSResponder").Run()
}
