package lock

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"network-mesh/internal/netsetup"
)

const (
	table     = "network_mesh_lock"
	unitName  = "network-mesh-lock.service"
	unitFile  = "/etc/systemd/system/" + unitName
	savedFile = "/etc/network-mesh/lock.json"
	knownFile = "/etc/network-mesh/lock-known.json"
	bootFile  = "/etc/network-mesh/lock.nft" // what is in force before the service runs
	runDir    = "/run/network-mesh-lock"
	openFile  = runDir + "/open"
	errorFile = runDir + "/error"
	otherFile = runDir + "/changed"
	readyFile = runDir + "/ready" // the service holds it locked while it works
)

// Get reads the state. Everybody may.
func Get() State {
	s := State{Supported: true, VPNs: []string{}}
	b, err := os.ReadFile(savedFile)
	if errors.Is(err, os.ErrNotExist) {
		return s
	}
	s.On = true
	var x saved
	if err != nil || json.Unmarshal(b, &x) != nil || len(x.VPNs) == 0 {
		s.Error = Damaged
		return s
	}
	s.VPNs = x.VPNs
	if t := openUntil(); !t.IsZero() {
		s.Open = t.Unix()
	}
	if b, err := os.ReadFile(otherFile); err == nil {
		s.Changed = strings.Fields(string(b))
	}
	if b, err := os.ReadFile(errorFile); err == nil {
		s.Error = strings.TrimSpace(string(b))
	} else if !running() {
		s.Error = Stopped
	}
	return s
}

// running reports whether the service holds its file.
func running() bool {
	f, err := os.Open(readyFile)
	if err != nil {
		return false
	}
	defer f.Close()
	return errors.Is(syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}

// system asks the system. The rules let these names through for everybody.
func system(ctx context.Context, name string) []netip.Addr {
	l, _ := net.DefaultResolver.LookupNetIP(ctx, "ip", name)
	return l
}

func load() (s saved, err error) {
	b, err := os.ReadFile(savedFile)
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, err
	}
	if b, err = os.ReadFile(knownFile); err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s.Known)
}

func openUntil() time.Time {
	b, err := os.ReadFile(openFile)
	if err != nil {
		return time.Time{}
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return within(time.Unix(n, 0), err)
}

// nameServers are those of the computer, or none if any may be asked: a name
// server on this computer asks others that nobody can tell.
func nameServers() []netip.Addr {
	l := netsetup.Upstreams()
	if slices.ContainsFunc(l, netip.Addr.IsLoopback) {
		return nil
	}
	return l
}

// Tunnel reports whether an adapter may be that of a VPN. The name comes from a
// file, and that of the Wi-Fi card would open everything.
func Tunnel(dev string) bool {
	if dev == "tun*" || dev == "tap*" {
		return true
	}
	if !devRE.MatchString(dev) || dev == "." || dev == ".." {
		return false
	}
	dir := "/sys/class/net/" + dev
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return true // it is off
	}
	if _, err := os.Stat(dir + "/tun_flags"); err == nil {
		return true
	}
	b, _ := os.ReadFile(dir + "/uevent")
	return strings.Contains(string(b), "DEVTYPE=wireguard\n")
}

// question matches a question about one name, in capital or small letters.
func question(name string) string {
	var value, mask []byte
	for label := range strings.SplitSeq(name, ".") {
		value, mask = append(value, byte(len(label))), append(mask, 0xff)
		for _, c := range []byte(strings.ToLower(label)) {
			m := byte(0xff)
			if c >= 'a' && c <= 'z' {
				m = 0xdf
			}
			value, mask = append(value, c&m), append(mask, m)
		}
	}
	value, mask = append(value, 0), append(mask, 0xff)
	// Nothing but the question fits: its end and what usual extensions need.
	out := fmt.Sprintf("udp dport 53 udp length <= %d", 8+12+len(value)+4+40)
	for at := 0; at < len(value); at += 16 { // no more fits into one comparison
		end := min(at+16, len(value))
		out += fmt.Sprintf(" @th,%d,%d & 0x%s == 0x%s", (8+12+at)*8, (end-at)*8, hex.EncodeToString(mask[at:end]), hex.EncodeToString(value[at:end]))
	}
	return out
}

// rules is the whole table for nft. It replaces the one before in one step, so
// that there is no gap.
func rules(s saved, open time.Duration, dns []netip.Addr) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("table inet %s", table)
	line("delete table inet %s", table)
	line("table inet %s {", table)
	timed := ""
	if n := int(open.Seconds()); n > 0 {
		var l []string
		for _, p := range []string{"tcp", "udp", "icmp", "ipv6-icmp"} {
			l = append(l, fmt.Sprintf("%s timeout %ds", p, n))
		}
		timed = " elements = { " + strings.Join(l, ", ") + " };"
	}
	// The system itself ends the time, whatever happens to the service.
	line("set open { type inet_proto; flags timeout;%s }", timed)
	line("chain way {")
	devs := []string{`"lo"`}
	for _, d := range append(slices.Clone(ownDevs), s.devs()...) {
		if Tunnel(d) {
			devs = append(devs, `"`+d+`"`)
		}
	}
	for _, d := range devs { // a set cannot hold a name with a star everywhere
		line("oifname %s accept", d)
	}
	line("meta l4proto @open accept")
	family := func(v6 bool) string { return map[bool]string{false: "ip", true: "ip6"}[v6] }
	for _, d := range s.doors() {
		line("%s daddr { %s } %s dport %d accept", family(d.v6), list(d.ips), d.proto, d.port)
	}
	for _, n := range s.names() {
		if len(dns) == 0 {
			line("%s accept", question(n))
		}
		for _, ip := range dns {
			line("%s daddr %s %s accept", family(ip.Is6()), ip.WithZone(""), question(n))
		}
	}
	// The names of sites tell a lot, so the router must not hear them either.
	line("meta l4proto { tcp, udp } th dport { 53, 853 } goto closed")
	line("ip daddr { %s } accept", strings.Join(homeV4, ", "))
	line("ip6 daddr { %s } accept", strings.Join(homeV6, ", "))
	line("icmpv6 type { nd-router-solicit, nd-neighbor-solicit, nd-neighbor-advert } accept")
	line("goto closed\n}")
	// An answer at once, so that programs do not wait.
	line("chain closed {\nmeta l4proto tcp reject with tcp reset\nreject with icmpx admin-prohibited\n}")
	line("chain output {\ntype filter hook output priority 0; policy drop;\ngoto way\n}")
	line("chain forward {\ntype filter hook forward priority 0; policy drop;\ngoto way\n}")
	line("}")
	return b.String()
}

func list(ips []netip.Addr) string {
	var l []string
	for _, ip := range ips {
		l = append(l, ip.String())
	}
	return strings.Join(l, ", ")
}

func nft(text string) error {
	c := exec.Command("nft", "-f", "-")
	c.Stdin = strings.NewReader(text)
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("nft: %w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

func inForce() bool {
	return exec.Command("nft", "list", "chain", "inet", table, "output").Run() == nil
}

func write(path string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path+".new", b, mode); err != nil {
		return err
	}
	return os.Rename(path+".new", path) // never half of it
}

func store(s saved) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	k, err := json.Marshal(s.Known)
	if err != nil {
		return err
	}
	return errors.Join(write(bootFile, []byte(rules(s, 0, nameServers())), 0o600), write(knownFile, k, 0o600), write(savedFile, b, 0o644))
}

// unit starts before the network does. Stopping it leaves the rules in force.
func unit(exe, nft string) string {
	return fmt.Sprintf(`[Unit]
Description=Network_Mesh: no internet without a VPN
DefaultDependencies=no
After=local-fs.target nftables.service
Before=network-pre.target shutdown.target
Wants=network-pre.target
Conflicts=shutdown.target
StartLimitIntervalSec=0

[Service]
Environment=HOME=/root
ExecStartPre=%s -f %s
ExecStart=%s lockservice
Restart=always
RestartSec=2
RuntimeDirectory=%s
RuntimeDirectoryPreserve=yes
ProtectSystem=strict
ReadWritePaths=%s
PrivateTmp=yes
NoNewPrivileges=yes

[Install]
WantedBy=sysinit.target
`, nft, bootFile, exe, filepath.Base(runDir), filepath.Dir(savedFile))
}

// Protected reports whether only root can replace a file, and the folders above.
func Protected(path string) bool {
	for {
		fi, err := os.Lstat(path)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			return false
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); !ok || st.Uid != 0 || fi.Mode().Perm()&0o022 != 0 {
			return false
		}
		if path == "/" {
			return true
		}
		path = filepath.Dir(path)
	}
}

func prepare() error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	return os.Setenv("PATH", "/usr/sbin:/usr/bin:/sbin:/bin")
}

func install(s saved) error {
	if err := prepare(); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if !Protected(exe) {
		return netsetup.ErrNotInstalled
	}
	tool, err := exec.LookPath("nft")
	if err != nil {
		return errors.New("nftables is not installed")
	}
	if fi, err := os.Stat("/run/systemd/system"); err != nil || !fi.IsDir() {
		return errors.New("systemd is needed for this")
	}
	// A mistake here would leave the computer without internet, so each VPN has
	// to be known.
	if s, _, err = look(context.Background(), s, system); err != nil {
		return err
	}
	was, had := load()
	os.Remove(openFile)
	os.Remove(errorFile)
	os.Remove(otherFile)
	if err := errors.Join(store(s), write(unitFile, []byte(unit(exe, tool)), 0o644)); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", unitName}, {"restart", unitName}} {
		if out, oerr := exec.Command("systemctl", args...).CombinedOutput(); oerr != nil {
			err = fmt.Errorf("systemctl %s: %w: %s", args[0], oerr, bytes.TrimSpace(out))
			break
		}
	}
	if err == nil {
		err = ready()
	}
	if err != nil {
		if had == nil {
			return errors.Join(err, store(was))
		}
		return errors.Join(err, remove())
	}
	return nil
}

// ready waits until the service has done its work for the first time.
func ready() error {
	for range 100 {
		if running() {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	out, _ := exec.Command("journalctl", "--no-pager", "-o", "cat", "-n", "3", "-u", unitName).Output()
	return fmt.Errorf("%s does not run: %s", unitName, bytes.TrimSpace(out))
}

// remove frees the computer. The choice goes last: while anything of it may
// still be in force, the window has to say so.
func remove() error {
	if err := prepare(); err != nil {
		return err
	}
	if _, err := os.Stat(unitFile); err == nil {
		if out, err := exec.Command("systemctl", "disable", "--now", unitName).CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl disable: %w: %s", err, bytes.TrimSpace(out))
		}
	}
	if _, err := exec.LookPath("nft"); err == nil {
		if err := nft(fmt.Sprintf("table inet %s\ndelete table inet %s\n", table, table)); err != nil {
			return err
		}
	}
	if err := os.Remove(unitFile); err == nil {
		exec.Command("systemctl", "daemon-reload").Run()
	}
	for _, f := range []string{bootFile, knownFile, openFile, errorFile, otherFile, readyFile, savedFile} {
		os.Remove(f)
	}
	os.Remove(runDir)
	return nil
}

// open writes the time down. The rules change here at once, and the service
// keeps them so.
func open(until time.Time) error {
	if err := prepare(); err != nil {
		return err
	}
	s, err := load()
	if err != nil {
		return err
	}
	if until.IsZero() {
		os.Remove(openFile)
	} else if err := write(openFile, fmt.Appendf(nil, "%d\n", until.Unix()), 0o644); err != nil {
		return err
	}
	return nft(rules(s, time.Until(until), nameServers()))
}

// RunService keeps the rules up to date: a server may get another address, and
// other programs may delete all rules of the system.
func RunService() error {
	if err := prepare(); err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer cancel()
	held, err := os.OpenFile(readyFile, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer held.Close()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	var (
		looked time.Time
		last   string
	)
	for {
		s, err := load()
		if err != nil {
			return err
		}
		dns := nameServers()
		if text := rules(s, 0, dns); text != last || !inForce() {
			// The time of being open may still run.
			if err = nft(rules(s, time.Until(openUntil()), dns)); err == nil {
				last = text
			}
		}
		if err != nil {
			write(errorFile, []byte(err.Error()), 0o644)
		} else {
			os.Remove(errorFile)
			syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		}
		if time.Since(looked) > 20*time.Second {
			now, changed, _ := look(ctx, s, system)
			if ctx.Err() != nil {
				return nil
			}
			looked = time.Now()
			if len(changed) > 0 {
				write(otherFile, []byte(strings.Join(changed, "\n")), 0o644)
			} else {
				os.Remove(otherFile)
			}
			// Not over a choice that was made meanwhile.
			if again, err := load(); err == nil && again.equal(s) && !now.equal(s) {
				if err := store(now); err != nil {
					write(errorFile, []byte(err.Error()), 0o644)
				}
				continue
			}
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return nil
		}
	}
}

// Reapply sets everything up once more, the way this version does it. The
// package calls it after an update.
func Reapply() error {
	s, err := load()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return install(s)
}
