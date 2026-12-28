package netsetup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	// Names from the first name of the program, so that an update finds them.
	runFile  = "/run/tailscale-many/net.json" // what is in effect; gone after a reboot
	bootFile = "/etc/tailscale-many/net.json"
	unitFile = "/etc/systemd/system/tailscale-many-net.service"
	unitName = "tailscale-many-net.service"
	tag      = "tailscale-many"

	// systemd applies the settings in runForward to each new interface. A VPN
	// makes a new one every time it connects.
	runForward  = "/run/sysctl.d/90-tailscale-many.conf"
	bootForward = "/etc/tailscale-many/forward.conf"
)

// Interface names become part of commands.
var ifaceRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,14}$`)

// "all" and "default" are not interfaces, but settings for every one of them.
func validIface(name string) bool {
	return ifaceRE.MatchString(name) && name != "all" && name != "default"
}

type applied struct {
	UID  int  `json:"uid"`
	Plan Plan `json:"plan"`
}

func readApplied() (a applied, err error) {
	b, err := os.ReadFile(runFile)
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

// NeedsRedirect reports whether this process is not allowed to open port.
func NeedsRedirect(port uint16) bool {
	if os.Geteuid() == 0 {
		return false
	}
	first := 1024
	if b, err := os.ReadFile("/proc/sys/net/ipv4/ip_unprivileged_port_start"); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			first = n
		}
	}
	return int(port) < min(first, 1024)
}

func request(plan Plan, name string, args ...string) error {
	b, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	c := exec.Command(name, args...)
	var out bytes.Buffer
	c.Stdin, c.Stdout, c.Stderr = bytes.NewReader(b), &out, &out
	err = c.Run()
	var ee *exec.ExitError
	if name == "pkexec" && errors.As(err, &ee) && (ee.ExitCode() == 126 || ee.ExitCode() == 127) {
		if strings.Contains(out.String(), "agent") {
			return errors.New("this desktop has no password prompt; run in a terminal: network-mesh permit")
		}
		return ErrDeclined
	}
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(out.String()))
	}
	return nil
}

// Request asks for the password in a window and applies the plan.
func Request(exe string, plan Plan) error {
	if _, err := exec.LookPath("pkexec"); err != nil {
		return errors.New("pkexec is not installed; run in a terminal: network-mesh permit")
	}
	return request(plan, "pkexec", exe, "helper")
}

// RequestSudo asks for the password in the terminal and applies the plan.
func RequestSudo(exe string, plan Plan) error {
	if os.Geteuid() == 0 {
		return request(plan, exe, "helper")
	}
	return request(plan, "sudo", exe, "helper")
}

// command is one step. Steps with ok may fail, such as removing what is not
// there.
type command struct {
	ok   bool
	args []string
}

func cmd(line string, args ...any) command {
	return command{args: strings.Fields(fmt.Sprintf(line, args...))}
}

func (c command) tolerant() command { c.ok = true; return c }

// rules returns the firewall rules of a plan without the action, so that the
// same text adds and deletes them.
func rules(p Plan) (out []struct{ table, chain, rule string }) {
	add := func(table, chain, format string, args ...any) {
		out = append(out, struct{ table, chain, rule string }{table, chain, fmt.Sprintf(format, args...)})
	}
	for _, f := range p.Forward {
		add("filter", "FORWARD", "-i %s -o %s -m comment --comment %s -j ACCEPT", f, Device, tag)
		add("filter", "FORWARD", "-i %s -o %s -m comment --comment %s -j ACCEPT", Device, f, tag)
	}
	for _, r := range p.Ports {
		// Only packets for this computer, not those that pass through it.
		tail := fmt.Sprintf("-p %s --dport %d -m addrtype --dst-type LOCAL -m comment --comment %s -j REDIRECT --to-ports %d", r.Proto, r.Port, tag, r.To)
		if r.Iface != "" {
			add("nat", "PREROUTING", "-i %s %s", r.Iface, tail)
		} else {
			add("nat", "PREROUTING", "%s", tail)
			add("nat", "OUTPUT", "-o lo %s", tail)
		}
	}
	return out
}

// guards are for a computer that does not route between its networks. Letting
// an interface forward packets to the adapter would also let its devices reach
// the computer's other networks, so these rules refuse that. They come last,
// after what other programs such as Docker allow.
func guards(p Plan) (out []string) {
	for _, f := range p.Forward {
		out = append(out, fmt.Sprintf("FORWARD -i %s ! -o %s -m conntrack --ctstate NEW -m comment --comment %s -j DROP", f, Device, tag))
	}
	return out
}

// routes reports whether the computer passes packets on between all its
// networks. The settings of single interfaces do not change this value.
func routes() bool { return Passes() && !onlyForWiFi() }

// homeFile is the choice of internal/home.
var homeFile = "/etc/network-mesh/home.json"

// onlyForWiFi reports whether NetworkManager has turned that on for a Wi-Fi
// network of this computer. Its other networks then stay apart as before.
func onlyForWiFi() bool {
	var s struct {
		WiFi   bool `json:"wifi"`
		Routed bool `json:"routed"`
	}
	b, err := os.ReadFile(homeFile)
	return err == nil && json.Unmarshal(b, &s) == nil && s.WiFi && !s.Routed
}

// Passes reports whether Linux passes packets on between all networks now,
// whatever the reason.
func Passes() bool {
	b, err := os.ReadFile("/proc/sys/net/ipv4/ip_forward")
	return err != nil || strings.TrimSpace(string(b)) != "0"
}

// Forwards reports whether a bridge needs an interface to pass packets on.
func Forwards(iface string) bool {
	a, err := readApplied()
	return err == nil && slices.Contains(a.Plan.Forward, iface)
}

// Routing reports whether the computer passes packets on between all its
// networks, for example because of Docker.
func Routing() bool { return routes() }

// rulePriority is before the rules of other VPNs. Tailscale's own client, for
// example, looks into its table at 5270, and with an exit node that table
// takes everything.
const rulePriority = 5200

// own are the networks that exist only on the adapter.
func own(p Plan) (out []string) {
	if p.DNS == "" {
		return nil
	}
	out = append(out, netip.MustParsePrefix(p.Addr).Masked().String())
	return append(out, p.Routes...)
}

func up(p Plan, uid int, guard bool) (out []command) {
	if guard { // before anything can be forwarded
		for _, r := range guards(p) {
			out = append(out, cmd("iptables -w -D %s", r).tolerant(), cmd("iptables -w -A %s", r))
		}
	}
	if p.Addr != "" {
		// The adapter belongs to the user, so the app can use it without
		// further rights.
		out = append(out,
			cmd("ip tuntap add dev %s mode tun user %d", Device, uid),
			cmd("ip addr add %s dev %s", p.Addr, Device),
			// While the app is not running, its routes do not count.
			cmd("sysctl -qw net/ipv4/conf/%s/ignore_routes_with_linkdown=1", Device).tolerant(),
			cmd("ip link set %s up", Device))
	}
	for _, r := range p.Routes {
		out = append(out, cmd("ip route add %s dev %s", r, Device))
	}
	for _, r := range own(p) {
		out = append(out, cmd("ip rule add pref %d to %s lookup main suppress_prefixlength 0", rulePriority, r))
	}
	if p.DNS != "" {
		// Only the listed domains go to the app. They stop doing so while the
		// app is not running, because the adapter then has no carrier.
		domains := ""
		for _, d := range p.Domains {
			if d != p.Short {
				d = "~" + d
			}
			domains += " " + d
		}
		out = append(out,
			cmd("resolvectl dns %s %s", Device, p.DNS).tolerant(),
			cmd("resolvectl domain %s%s", Device, domains).tolerant(),
			cmd("resolvectl default-route %s false", Device).tolerant(),
			cmd("resolvectl llmnr %s no", Device).tolerant(),
			cmd("resolvectl mdns %s no", Device).tolerant())
	}
	if len(p.Forward) > 0 {
		out = append(out, cmd("sysctl -qw net/ipv4/conf/%s/forwarding=1", Device))
	}
	for _, f := range p.Forward {
		out = append(out, cmd("sysctl -qw net/ipv4/conf/%s/forwarding=1", f).tolerant()) // may be down now
	}
	for _, r := range rules(p) {
		out = append(out, cmd("iptables -w -t %s -I %s %s", r.table, r.chain, r.rule))
	}
	return out
}

func down(p Plan) (out []command) {
	for _, r := range rules(p) {
		out = append(out, cmd("iptables -w -t %s -D %s %s", r.table, r.chain, r.rule).tolerant())
	}
	for _, r := range guards(p) {
		out = append(out, cmd("iptables -w -D %s", r).tolerant())
	}
	for _, r := range own(p) {
		out = append(out, cmd("ip rule del pref %d to %s lookup main suppress_prefixlength 0", rulePriority, r).tolerant())
	}
	if p.Addr != "" {
		out = append(out, cmd("ip link del %s", Device).tolerant()) // takes its routes along
	}
	return out
}

// undo is down for a running system. down alone leaves the interfaces as they
// are, because the system may be routing for others too.
func undo(p Plan) {
	os.Remove(runForward)
	if !routes() {
		for _, f := range p.Forward {
			run([]command{cmd("sysctl -qw net/ipv4/conf/%s/forwarding=0", f).tolerant()})
		}
	}
	run(down(p))
}

func run(cmds []command) error {
	for _, c := range cmds {
		if out, err := exec.Command(c.args[0], c.args[1:]...).CombinedOutput(); err != nil && !c.ok {
			return fmt.Errorf("%s: %w: %s", strings.Join(c.args, " "), err, bytes.TrimSpace(out))
		}
	}
	return nil
}

// unit repeats the plan at every start of the system. It runs only system
// tools: a file of the user must never be run as root unasked.
func unit(p Plan, uid int, guard bool) (string, error) {
	var b strings.Builder
	b.WriteString("[Unit]\nDescription=Network setup for Network_Mesh\nAfter=network-pre.target docker.service systemd-resolved.service\n\n" +
		"[Service]\nType=oneshot\nRemainAfterExit=yes\nRuntimeDirectory=tailscale-many\n")
	lines := func(key string, cmds []command) error {
		for _, c := range cmds {
			path, err := exec.LookPath(c.args[0])
			if err != nil && c.ok {
				continue
			}
			if err != nil {
				return err
			}
			dash := ""
			if c.ok {
				dash = "-"
			}
			fmt.Fprintf(&b, "%s=%s%s %s\n", key, dash, path, strings.Join(c.args[1:], " "))
		}
		return nil
	}
	start := append(up(p, uid, guard), cmd("cp %s %s", bootFile, runFile))
	stop := down(p)
	if guard && len(p.Forward) > 0 { // after the guards
		start = append(start, cmd("mkdir -p %s", filepath.Dir(runForward)), cmd("cp %s %s", bootForward, runForward))
	}
	if guard {
		// The interfaces keep forwarding until the next start of the system.
		stop = slices.DeleteFunc(stop, func(c command) bool { return slices.Contains(c.args, "DROP") })
	}
	if err := errors.Join(lines("ExecStart", start), lines("ExecStop", stop)); err != nil {
		return "", err
	}
	b.WriteString("\n[Install]\nWantedBy=multi-user.target\n")
	return b.String(), nil
}

func write(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// Helper replaces the plan in effect with the one that it reads. It runs as
// root.
func Helper(r io.Reader) error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	// The caller's environment must not choose the tools.
	os.Setenv("PATH", "/usr/sbin:/usr/bin:/sbin:/bin")
	uid := 0
	for _, v := range []string{"PKEXEC_UID", "SUDO_UID"} {
		if s := os.Getenv(v); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil {
				return err
			}
			uid = n
			break
		}
	}
	var p Plan
	dec := json.NewDecoder(io.LimitReader(r, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return err
	}
	return apply(p, uid)
}

// Reapply sets up the plan in effect once more, the way this version does it.
// The package calls it after an update.
func Reapply() error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	os.Setenv("PATH", "/usr/sbin:/usr/bin:/sbin:/bin")
	a, err := readApplied()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return apply(a.Plan, a.UID)
}

func apply(p Plan, uid int) error {
	if err := p.Check(); err != nil {
		return err
	}
	if p.Addr != "" {
		if err := freeAddr(p.Addr); err != nil {
			return err
		}
	}

	if old, err := readApplied(); err == nil {
		undo(old.Plan)
		os.Remove(runFile)
	}
	forgetNames() // without a plan the service allows none
	systemd := hasSystemd()
	if p.DNS == "" {
		if err := dropNames(); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
	if p.Empty() {
		if systemd {
			exec.Command("systemctl", "disable", unitName).Run()
		}
		os.Remove(unitFile)
		os.Remove(bootFile)
		os.Remove(bootForward)
		if systemd {
			exec.Command("systemctl", "daemon-reload").Run()
		}
		return nil
	}
	guard := !routes()
	if err := run(up(p, uid, guard)); err != nil {
		undo(p)
		return err
	}
	os.Remove(bootForward)
	if guard && len(p.Forward) > 0 {
		// A computer that routes turns this on for new interfaces itself.
		text := ""
		for _, f := range p.Forward {
			text += fmt.Sprintf("net/ipv4/conf/%s/forwarding = 1\n", f)
		}
		if err := write(runForward, []byte(text)); err != nil {
			return err
		}
		if systemd {
			if err := write(bootForward, []byte(text)); err != nil {
				return err
			}
		}
	}
	b, err := json.Marshal(applied{uid, p})
	if err != nil {
		return err
	}
	if err := write(runFile, b); err != nil {
		return err
	}
	if p.DNS != "" {
		// Everything else works without it, and the app says so.
		if err := holdNames(uid); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
	if !systemd {
		return nil
	}
	text, err := unit(p, uid, guard)
	if err != nil {
		return err
	}
	if err := errors.Join(write(bootFile, b), write(unitFile, []byte(text))); err != nil {
		return err
	}
	return run([]command{cmd("systemctl daemon-reload"), cmd("systemctl enable %s", unitName)})
}

// freeAddr refuses an adapter network that another interface already uses.
func freeAddr(addr string) error {
	out, err := exec.Command("ip", "-o", "-4", "addr").Output()
	if err != nil {
		return err
	}
	want := netip.MustParsePrefix(addr)
	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)
		if len(f) < 4 || f[1] == Device {
			continue
		}
		if p, err := netip.ParsePrefix(f[3]); err == nil && p.Overlaps(want) {
			return fmt.Errorf("%s is already used by %s", addr, f[1])
		}
	}
	return nil
}

// Routes lists the networks in all routing tables, without default routes.
func Routes() []SysRoute {
	out, _ := exec.Command("ip", "-o", "-4", "route", "show", "table", "all").Output()
	return parseRoutes(string(out))
}

func parseRoutes(text string) (out []SysRoute) {
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] == "default" {
			continue
		}
		switch f[0] {
		case "local", "broadcast", "multicast", "throw", "unreachable", "blackhole", "prohibit":
			continue // no way anywhere
		}
		p, err := netip.ParsePrefix(f[0])
		if ip, e := netip.ParseAddr(f[0]); e == nil {
			p, err = netip.PrefixFrom(ip, 32), nil
		}
		dev := slices.Index(f, "dev")
		if err != nil || dev < 0 || dev+1 >= len(f) || f[dev+1] == Device {
			continue
		}
		out = append(out, SysRoute{f[dev+1], p.Masked()})
	}
	return out
}

// Defaults lists the adapters that a default route leads to.
func Defaults() (out []string) {
	text, _ := exec.Command("ip", "-o", "-4", "route", "show", "table", "all", "type", "unicast", "exact", "default").Output()
	for line := range strings.Lines(string(text)) {
		f := strings.Fields(line)
		if dev := slices.Index(f, "dev"); dev >= 0 && dev+1 < len(f) && f[dev+1] != Device {
			out = append(out, f[dev+1])
		}
	}
	return out
}

// Upstreams are the name servers of the computer for all other names.
func Upstreams() (out []netip.Addr) {
	for _, file := range []string{"/run/systemd/resolve/resolv.conf", "/etc/resolv.conf"} {
		b, _ := os.ReadFile(file)
		for line := range strings.Lines(string(b)) {
			f := strings.Fields(line)
			if len(f) < 2 || f[0] != "nameserver" {
				continue
			}
			if ip, err := netip.ParseAddr(f[1]); err == nil && ip.String() != "127.0.0.53" {
				out = append(out, ip)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

// DNSOf lists the name servers that belong to an adapter.
func DNSOf(iface string) (out []netip.Addr) {
	text, _ := exec.Command("resolvectl", "dns", iface).Output() // "Link 5 (wg0): 10.9.0.1"
	_, list, _ := strings.Cut(string(text), "): ")
	for _, s := range strings.Fields(list) {
		s, _, _ = strings.Cut(s, "#") // the server's name for DNS over TLS
		if ip, err := netip.ParseAddr(s); err == nil {
			out = append(out, ip)
		}
	}
	return out
}

// HelperArg is for systems that cannot pass the plan as input.
func HelperArg(string) error { return errors.New("not used on this system") }

// RunService is only for Windows.
func RunService() error { return errors.New("not used on this system") }
