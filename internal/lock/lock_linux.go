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
	bootFile  = "/etc/network-mesh/lock.nft" // what is in force before the service runs
	runDir    = "/run/network-mesh-lock"
	openFile  = runDir + "/open"
	errorFile = runDir + "/error"
	readyFile = runDir + "/ready" // the service has looked after the rules once
)

// Get reads the state. Everybody may.
func Get() State {
	s := State{Supported: true, VPNs: []string{}}
	x, err := load()
	if err != nil {
		return s
	}
	s.On, s.VPNs = true, x.VPNs
	if t := openUntil(); !t.IsZero() {
		s.Open = t.Unix()
	}
	if b, err := os.ReadFile(errorFile); err == nil {
		s.Error = strings.TrimSpace(string(b))
	}
	return s
}

// system asks the system. The rules let these names through for everybody.
func system(ctx context.Context, name string) []netip.Addr {
	l, _ := net.DefaultResolver.LookupNetIP(ctx, "ip", name)
	return l
}

func load() (s saved, err error) {
	b, err := os.ReadFile(savedFile)
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	return s, err
}

func openUntil() time.Time {
	b, err := os.ReadFile(openFile)
	if err != nil {
		return time.Time{}
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return within(time.Unix(n, 0), err)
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
	out := "udp dport 53"
	for at := 0; at < len(value); at += 16 { // no more fits into one comparison
		end := min(at+16, len(value))
		out += fmt.Sprintf(" @th,%d,%d & 0x%s == 0x%s", (8+12+at)*8, (end-at)*8, hex.EncodeToString(mask[at:end]), hex.EncodeToString(value[at:end]))
	}
	return out
}

// rules is the whole table for nft. It replaces the one before in one step, so
// that there is no gap.
func rules(s saved, open time.Duration) string {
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
		if devRE.MatchString(d) {
			devs = append(devs, `"`+d+`"`)
		}
	}
	for _, d := range devs { // a set cannot hold a name with a star everywhere
		line("oifname %s accept", d)
	}
	line("meta l4proto @open accept")
	seen := map[string]bool{}
	for _, k := range s.Known {
		for _, e := range k.Servers {
			for _, ip := range e.IPs {
				family := "ip"
				if ip.Is6() {
					family = "ip6"
				}
				if r := fmt.Sprintf("%s daddr %s %s dport %d accept", family, ip, e.Proto, e.Port); !seen[r] {
					seen[r] = true
					line("%s", r)
				}
			}
		}
	}
	for _, n := range s.names() {
		line("%s accept", question(n))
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

func write(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path+".new", b, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".new", path) // never half of it
}

func store(s saved) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return errors.Join(write(bootFile, []byte(rules(s, 0))), write(savedFile, b))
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

// protected reports whether only root can replace a file, and the folders above.
func protected(path string) bool {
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
	if !protected(exe) {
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
	if s, err = look(s, system); err != nil {
		return err
	}
	was, had := load()
	os.Remove(openFile)
	os.Remove(readyFile)
	if err := errors.Join(store(s), write(unitFile, []byte(unit(exe, tool)))); err != nil {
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
		if _, err := os.Stat(readyFile); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	out, _ := exec.Command("journalctl", "--no-pager", "-o", "cat", "-n", "3", "-u", unitName).Output()
	return fmt.Errorf("%s does not run: %s", unitName, bytes.TrimSpace(out))
}

func remove() error {
	if err := prepare(); err != nil {
		return err
	}
	if _, err := os.Stat(unitFile); err == nil {
		exec.Command("systemctl", "disable", "--now", unitName).Run()
		os.Remove(unitFile)
		exec.Command("systemctl", "daemon-reload").Run()
	}
	for _, f := range []string{savedFile, bootFile, openFile, errorFile, readyFile} {
		os.Remove(f)
	}
	os.Remove(runDir)
	if _, err := exec.LookPath("nft"); err != nil {
		return nil
	}
	return nft(fmt.Sprintf("table inet %s\ndelete table inet %s\n", table, table))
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
	} else if err := write(openFile, fmt.Appendf(nil, "%d\n", until.Unix())); err != nil {
		return err
	}
	return nft(rules(s, time.Until(until)))
}

// RunService keeps the rules up to date: a server may get another address, and
// other programs may delete all rules of the system.
func RunService() error {
	if err := prepare(); err != nil {
		return err
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, os.Interrupt)
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	var looked time.Time
	for first := true; ; first = false {
		s, err := load()
		if err != nil {
			return err
		}
		if first { // the time of being open may still run
			report(nft(rules(s, time.Until(openUntil()))))
			write(readyFile, nil)
		}
		if time.Since(looked) > 20*time.Second {
			if now, _ := look(s, system); !now.equal(s) {
				// Not over a choice that was made meanwhile.
				if again, err := load(); err == nil && again.equal(s) {
					if err = store(now); err == nil {
						err = nft(rules(now, time.Until(openUntil())))
					}
					report(err)
				}
			}
			looked = time.Now()
		} else if !inForce() {
			report(nft(rules(s, time.Until(openUntil()))))
		}
		select {
		case <-tick.C:
		case <-stop:
			return nil
		}
	}
}

func report(err error) {
	if err == nil {
		os.Remove(errorFile)
		return
	}
	write(errorFile, []byte(err.Error()))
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
