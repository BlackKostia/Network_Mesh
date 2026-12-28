package home

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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
	"syscall"
	"time"

	"network-mesh/internal/lock"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/vpn"

	"github.com/godbus/dbus/v5"
)

const (
	table     = "network_mesh_home"
	unitName  = "network-mesh-home.service"
	unitFile  = "/etc/systemd/system/" + unitName
	savedFile = "/etc/network-mesh/home.json"
	bootFile  = "/etc/network-mesh/home.nft" // closes the way before the service runs
	runDir    = "/run/network-mesh-home"
	openFile  = runDir + "/open"
	stateFile = runDir + "/state.json"
	readyFile = runDir + "/ready" // the service holds it locked while it works

	// The rules of routing come after those of the app's own adapter and before
	// those of other VPNs.
	prefRule   = 5205 // and the next one, if nobody else is before them
	bridgeRule = 5200 // netsetup's, only for the networks of a bridge
	routing    = 5205 // the table with the way of the devices

	private = "10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16, 100.64.0.0/10, 224.0.0.0/4, 255.255.255.255"
)

// saved is what the administrator has agreed to.
type saved struct {
	VPN string `json:"vpn"`
	LAN lan    `json:"lan"`
	// DNS is what is typed into the devices: this computer, or a public server
	// if another program answers questions here.
	DNS netip.Addr `json:"dns"`
	// WiFi means that LAN is a Wi-Fi network that this computer makes itself.
	WiFi bool `json:"wifi,omitempty"`
	// Routed means that the computer passed packets on before NetworkManager
	// turned that on for the Wi-Fi network.
	Routed bool `json:"routed,omitempty"`
}

// now is the network as it is at the moment.
type now struct {
	lan    lan
	out    lan    // where the way without the VPN leads, the same as lan if a router is there
	ok     bool   // the computer is at home
	dev    string // the adapter of the VPN, empty while it is off
	via    string // the other end of dev, if it needs one
	dns    netip.Addr
	open   time.Duration
	direct bool // without a VPN, for as long as the user wants
	routes bool // the computer passes packets on without us too
	wifi   bool // lan is a Wi-Fi network of the computer
	// others are adapters that pass packets on for somebody else.
	others []string
}

// free means that the devices may go without a VPN now.
func (n now) free() bool { return n.direct || n.open > 0 }

// deviceRE is stricter than Linux, because the names become part of rules.
var deviceRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,14}$`)

// tunnel is for the tests to replace.
var tunnel = lock.Tunnel

// ip4 is one entry of "ip -j".
type ip4 struct {
	Dst     string `json:"dst"`
	Gateway string `json:"gateway"`
	Dev     string `json:"dev"`
	Metric  int    `json:"metric"`
	LLAddr  string `json:"lladdr"`
	Name    string `json:"ifname"`
	Addrs   []struct {
		Family string `json:"family"`
		Local  string `json:"local"`
		Bits   int    `json:"prefixlen"`
		Scope  string `json:"scope"`
	} `json:"addr_info"`
}

func ip(args ...string) (out []ip4) {
	b, _ := exec.Command("ip", append([]string{"-j"}, args...)...).Output()
	json.Unmarshal(b, &out)
	return out
}

// lans lists the networks with a router that the computer is in, the one that
// it uses first.
func lans() (out []lan) {
	routes := ip("-4", "route", "show", "table", "main", "default")
	slices.SortStableFunc(routes, func(a, b ip4) int { return a.Metric - b.Metric })
	addrs := ip("-4", "addr", "show", "up")
	for _, r := range routes {
		router, err := netip.ParseAddr(r.Gateway)
		if err != nil || !deviceRE.MatchString(r.Dev) || tunnel(r.Dev) {
			continue
		}
		for _, a := range addrs {
			for _, x := range a.Addrs {
				own, err := netip.ParseAddr(x.Local)
				if err != nil || a.Name != r.Dev {
					continue
				}
				if p := netip.PrefixFrom(own, x.Bits); usable(p) && p.Contains(router) {
					out = append(out, lan{r.Dev, p, router, macOf(router, r.Dev)})
				}
			}
		}
	}
	return out
}

func macOf(ip4 netip.Addr, dev string) string {
	for i := range 6 {
		for _, n := range ip("-4", "neigh", "show", ip4.String(), "dev", dev) {
			if n.LLAddr != "" {
				return n.LLAddr
			}
		}
		if i == 0 { // Linux asks for it before it sends anything
			if c, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip4, 9))); err == nil {
				c.Write([]byte{0})
				c.Close()
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return ""
}

// atHome finds the chosen network among those of the computer.
func atHome(was lan, l []lan) (lan, bool) {
	l = slices.DeleteFunc(slices.Clone(l), func(x lan) bool { return !x.Same(was) })
	if len(l) == 0 {
		return lan{}, false
	}
	for _, x := range l { // a computer can be there by cable and by Wi-Fi
		if x.Prefix.Addr() == was.Prefix.Addr() {
			return x, true
		}
	}
	return l[0], true
}

// adapters finds those of a running VPN. Tests replace it.
var adapters = func(id string) []string {
	for _, v := range vpn.Find(nil).VPNs {
		if v.ID == id && v.On {
			return v.Devs
		}
	}
	return nil
}

func up(dev string) bool {
	i, err := net.InterfaceByName(dev)
	return err == nil && i.Flags&net.FlagUp != 0 && deviceRE.MatchString(dev) && tunnel(dev)
}

// gateway is the other end that an adapter needs which works like a cable.
func gateway(dev string) string {
	for _, r := range ip("-4", "route", "show", "table", "all", "dev", dev) {
		if (r.Dst == "default" || r.Dst == "0.0.0.0/1") && r.Gateway != "" {
			return r.Gateway
		}
	}
	return ""
}

func namesOf(dev string, home netip.Prefix) netip.Addr {
	for _, a := range netsetup.DNSOf(dev) {
		if a.Is4() && !home.Contains(a) && !a.IsLoopback() {
			return a
		}
	}
	return PublicDNS
}

// bridged reports whether a bridge leads from an adapter. Tests replace it.
var bridged = netsetup.Forwards

// rules is the whole table for nft. Without a VPN it closes the way of the
// devices.
func rules(n now, dns bool) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	home, dev, card := n.lan.Prefix.Masked(), n.dev, n.lan.Iface
	allowed := "meta l4proto @open"
	if n.direct {
		allowed = "meta l4proto { tcp, udp, icmp }"
	}
	line("table ip %s", table)
	line("delete table ip %s", table)
	line("table ip %s {", table)
	timed := ""
	if s := int(n.open.Seconds()); s > 0 {
		timed = fmt.Sprintf(" elements = { tcp timeout %ds, udp timeout %ds, icmp timeout %ds };", s, s, s)
	}
	// The system itself ends the time, whatever happens to the service.
	line("set open { type inet_proto; flags timeout;%s }", timed)
	line("set seen { type ipv4_addr; flags dynamic,timeout; timeout 3m; size 1024; }")
	line("set works { type ipv4_addr; flags dynamic,timeout; timeout 3m; size 1024; }")

	line("chain names {\ntype nat hook prerouting priority dstnat - 5;")
	server := n.dns
	if dev == "" {
		if server = n.out.Router; !server.IsValid() { // open without the VPN, or closed below
			server = PublicDNS
		}
	}
	if dns {
		line(`iifname "%s" ip saddr %s ip daddr %s meta l4proto { tcp, udp } th dport 53 dnat to %s`, card, home, n.lan.Prefix.Addr(), server)
	}
	line("}")

	if n.wifi {
		// NetworkManager's own name server would ask the internet provider.
		line("chain input {\ntype filter hook input priority filter - 5; policy accept;")
		line(`iifname "%s" meta l4proto { tcp, udp } th dport 53 drop`, card)
		line("}")
	}

	line("chain forward {\ntype filter hook forward priority filter - 5; policy accept;")
	line(`iifname "%s" ip saddr %s goto out`, card, home)
	if dev != "" {
		line(`iifname "%s" ip daddr %s ct state established,related update @works { ip daddr } accept`, dev, home)
	}
	if n.direct && n.out.Iface != "" {
		line(`iifname "%s" ip saddr != %s ip daddr %s ct state established,related update @works { ip daddr } accept`, n.out.Iface, home, home)
	}
	// Ports of containers are not new.
	line("ct status dnat accept")
	if dev != "" {
		// Nobody behind the VPN comes to the devices.
		line(`iifname "%s" ip daddr %s ct state new drop`, dev, home)
	}
	if !n.routes {
		// Passing packets on is new here, so nothing else may use it but bridges.
		for i, d := range []string{card, dev, n.out.Iface} {
			switch {
			case d == "" || i == 2 && d == card:
			case bridged(d):
				line(`iifname "%s" oifname != "%s" ct state new drop`, d, netsetup.Device)
			default:
				line(`iifname "%s" ct state new drop`, d)
			}
		}
		if n.wifi {
			// NetworkManager turns it on for all adapters, also for those that
			// come later.
			own := []string{card, netsetup.Device}
			for _, d := range append([]string{dev, n.out.Iface}, n.others...) {
				if d != "" && !slices.Contains(own, d) {
					own = append(own, d)
				}
			}
			line(`iifname != { "%s" } ct state new drop`, strings.Join(own, `", "`))
		}
	}
	line("}")

	line("chain out {")
	if bridged(card) {
		line(`oifname "%s" accept`, netsetup.Device)
	}
	line("ct status dnat meta l4proto { tcp, udp } ct original proto-dst != 53 accept")
	line("ct direction original update @seen { ip saddr }")
	if dev != "" {
		line(`oifname "%s" tcp flags syn tcp option maxseg size set rt mtu`, dev)
		line(`oifname "%s" accept`, dev)
	}
	if n.wifi && n.out.Iface != "" {
		// These devices are apart from the home network. Only questions for names
		// go to its router.
		line(`oifname "%s" ip daddr { %s } ct status dnat meta l4proto { tcp, udp } ct original proto-dst 53 accept`, n.out.Iface, private)
		line(`oifname "%s" ip daddr { %s } reject with icmp type admin-prohibited`, n.out.Iface, private)
	}
	if n.out.Iface != "" {
		line(`oifname "%s" %s accept`, n.out.Iface, allowed)
	}
	if n.routes && !n.wifi {
		// The other networks of the computer stay as they are, but names must
		// not get past the VPN. Devices in a new Wi-Fi network never had them.
		line("ip daddr { %s } meta l4proto { tcp, udp } th dport != 53 accept", private)
	}
	line("meta l4proto tcp reject with tcp reset")
	line("reject with icmp type admin-prohibited\n}")

	// Linux tells a device about a shorter way when both are on the same card. The
	// device could go on with it when it is closed here.
	line("chain own {\ntype filter hook output priority filter - 5; policy accept;")
	line(`oifname "%s" ip daddr %s icmp type redirect drop`, card, home)
	line("}")

	line("chain leave {\ntype nat hook postrouting priority srcnat - 5;")
	if dev != "" {
		line(`ip saddr %s oifname "%s" masquerade`, home, dev)
	}
	// Answers have to come back this way too.
	if n.out.Iface != "" {
		line(`ip saddr %s ip saddr != %s oifname "%s" ct state new %s masquerade`, home, n.lan.Prefix.Addr(), n.out.Iface, allowed)
	}
	line("}\n}")
	return b.String()
}

func nft(text string) error {
	c := exec.Command("nft", "-f", "-")
	c.Stdin = strings.NewReader(text)
	return output(c)
}

func output(c *exec.Cmd) error {
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", strings.Join(c.Args, " "), err, bytes.TrimSpace(out))
	}
	return nil
}

func run(line string, args ...any) error {
	f := strings.Fields(fmt.Sprintf(line, args...))
	return output(exec.Command(f[0], f[1:]...))
}

// lead sends the devices to the VPN. An end that is always there keeps them
// from taking the way of the computer.
func lead(n now) error {
	home, card := n.lan.Prefix.Masked(), n.lan.Iface
	if err := run("ip route replace unreachable default table %d metric 4000", routing); err != nil {
		return err
	}
	var failed error
	want := map[string]string{} // by metric
	if n.dev != "" {
		want["1"] = "dev " + n.dev
		if n.via != "" {
			want["1"] = "via " + n.via + " dev " + n.dev + " onlink"
		}
	}
	if n.free() && n.out.Iface != "" {
		want["100"] = fmt.Sprintf("via %s dev %s", n.out.Router, n.out.Iface)
	}
	for _, metric := range []string{"1", "100"} {
		if way := want[metric]; way != "" {
			failed = errors.Join(failed, run("ip route replace default %s table %d metric %s", way, routing, metric))
		} else {
			run("ip route del default table %d metric %s", routing, metric)
		}
	}
	return errors.Join(failed, first(home, card))
}

// wayRule is a rule of "ip -j rule".
type wayRule struct {
	Pref  int    `json:"priority"`
	From  string `json:"src"`
	Bits  int    `json:"srclen"`
	Card  string `json:"iif"`
	Table string `json:"table"`
	Short *int   `json:"suppress_prefixlen"`
}

func wayRules() (ours, others []wayRule) {
	var l []wayRule
	b, _ := exec.Command("ip", "-4", "-j", "rule", "show").Output()
	json.Unmarshal(b, &l)
	for _, r := range l {
		if r.Table == strconv.Itoa(routing) || r.Card != "" && r.Table == "main" && r.Short != nil && *r.Short == 1 {
			ours = append(ours, r)
		} else {
			others = append(others, r)
		}
	}
	return ours, others
}

// first keeps the rules for the devices before those of other VPNs. One that
// starts later puts its own before all that are there, and would take the
// devices along.
func first(home netip.Prefix, card string) error {
	ours, others := wayRules()
	pref := prefRule
	for _, r := range others {
		if r.Pref > 0 && r.Pref < pref+2 && r.Pref != bridgeRule {
			pref = r.Pref - 2
		}
	}
	if pref = max(pref, 1); pref == bridgeRule || pref+1 == bridgeRule {
		pref = bridgeRule - 2
	}
	right := func(r wayRule) bool {
		return (r.Pref == pref) == (r.Table == "main") && (r.Pref == pref || r.Pref == pref+1) && r.Card == card && r.From == home.Addr().String() && r.Bits == home.Bits()
	}
	if len(ours) == 2 && right(ours[0]) && right(ours[1]) && ours[0].Pref != ours[1].Pref {
		return nil
	}
	// The end of the way first, and the old ones last, so that there is never
	// only half of it.
	var failed error
	for i, rule := range []string{fmt.Sprintf("lookup %d", routing), "lookup main suppress_prefixlength 1"} {
		if !slices.ContainsFunc(ours, func(r wayRule) bool { return right(r) && r.Pref == pref+1-i }) {
			failed = errors.Join(failed, run("ip -4 rule add pref %d from %s iif %s %s", pref+1-i, home, card, rule))
		}
	}
	kept := map[int]bool{}
	for _, r := range ours {
		if right(r) && !kept[r.Pref] {
			kept[r.Pref] = true
			continue
		}
		r.drop()
	}
	return failed
}

func (r wayRule) drop() {
	line := fmt.Sprintf("ip -4 rule del pref %d from %s/%d table %s", r.Pref, r.From, r.Bits, r.Table)
	if r.Card != "" {
		line += " iif " + r.Card
	}
	run("%s", line)
}

func sysctl(dev, key, value string) error {
	path := "/proc/sys/net/ipv4/conf/" + dev + "/" + key
	if b, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(b)) == value {
		return nil
	}
	return os.WriteFile(path, []byte(value), 0o644)
}

// permits are for firewalls such as ufw and Docker's, which refuse everything
// that nobody has allowed.
func permits(n now) (out []string) {
	home, card := n.lan.Prefix.Masked(), n.lan.Iface
	tail := "-m comment --comment " + table + " -j ACCEPT"
	for _, d := range []string{n.dev, n.out.Iface} {
		if d == "" || d == n.out.Iface && !n.free() {
			continue
		}
		out = append(out, fmt.Sprintf("FORWARD -i %s -o %s -s %s %s", card, d, home, tail),
			fmt.Sprintf("FORWARD -i %s -o %s -d %s -m conntrack --ctstate ESTABLISHED,RELATED %s", d, card, home, tail))
	}
	return out
}

func permit(want []string, have map[string]bool) {
	for r := range have {
		if !slices.Contains(want, r) {
			run("iptables -w -D %s", r)
			delete(have, r)
		}
	}
	for _, r := range want {
		if run("iptables -w -C %s", r) != nil {
			run("iptables -w -I %s", r)
		}
		have[r] = true
	}
}

// forbid takes away what permit has added, also by a service that was killed.
func forbid() {
	text, _ := exec.Command("iptables", "-w", "-S", "FORWARD").Output()
	for line := range strings.Lines(string(text)) {
		if r, ok := strings.CutPrefix(strings.TrimSpace(line), "-A "); ok && strings.Contains(r, table) {
			run("iptables -w -D %s", strings.ReplaceAll(r, `"`, ""))
		}
	}
}

// quiet stops passing packets on, unless somebody else needs that.
func quiet(devs ...string) {
	for _, d := range devs {
		if d != "" && !netsetup.Routing() && !netsetup.Forwards(d) {
			sysctl(d, "forwarding", "0")
		}
	}
}

func write(path string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path+".new", b, mode); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

func load() (s saved, err error) {
	b, err := os.ReadFile(savedFile)
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	return s, err
}

func openUntil() time.Time {
	b, _ := os.ReadFile(openFile)
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	t := time.Unix(n, 0)
	if err != nil || !t.After(time.Now()) || time.Until(t) > OpenTime {
		return time.Time{} // the clock may have been changed
	}
	return t
}

// Get reads the state. Everybody may.
func Get() State {
	out := State{Supported: true, Devices: []Device{}}
	s, err := load()
	if errors.Is(err, os.ErrNotExist) {
		return out
	}
	out.On, out.VPN = true, s.VPN
	if err != nil {
		out.Status, out.Error = Failed, err.Error()
		return out
	}
	if !running() {
		out.Status = Stopped
		return out
	}
	b, err := os.ReadFile(stateFile)
	if err == nil {
		err = json.Unmarshal(b, &out)
	}
	if err != nil {
		out.Status, out.Error = Failed, err.Error()
	}
	return out
}

// running reports whether the service holds its file. Only root can open that,
// or anybody could hold it, so everybody else looks into the list of locks.
func running() bool {
	i, err := os.Stat(readyFile)
	if err != nil || i.Mode().Perm() != 0o600 {
		return false
	}
	st, ok := i.Sys().(*syscall.Stat_t)
	b, err := os.ReadFile("/proc/locks")
	return ok && err == nil && st.Uid == 0 && locked(string(b), st.Ino)
}

func locked(list string, inode uint64) bool {
	for line := range strings.Lines(list) {
		// 1: FLOCK  ADVISORY  WRITE 812 00:1a:1234 0 EOF
		if f := strings.Fields(line); len(f) == 8 && f[1] == "FLOCK" && f[3] == "WRITE" && strings.HasSuffix(f[5], ":"+strconv.FormatUint(inode, 10)) {
			return true
		}
	}
	return false
}

// Look finds the numbers for a device before anything is changed.
func Look() (*Numbers, error) {
	l := lans()
	if len(l) == 0 {
		return nil, ErrNoLAN
	}
	home := l[0]
	n := home.Numbers(dnsFor(home))
	n.V6 = sixth(home.Iface)
	list := home.spare()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: home.Prefix.Addr().AsSlice()})
	if err != nil {
		return nil, err
	}
	defer c.Close()
	for range 2 {
		for _, ip := range list { // the system has to ask who is there
			c.WriteToUDPAddrPort(nil, netip.AddrPortFrom(ip, 9))
		}
		time.Sleep(700 * time.Millisecond)
	}
	taken := map[string]bool{}
	for _, x := range ip("-4", "neigh", "show", "dev", home.Iface) {
		taken[x.Dst] = x.LLAddr != ""
	}
	for _, ip := range list {
		if !taken[ip.String()] {
			n.IP = ip.String()
			break
		}
	}
	return n, nil
}

// sixth reports whether the home network gives out addresses of IPv6.
func sixth(iface string) bool {
	for _, r := range ip("-6", "route", "show", "default") {
		if r.Dev == iface {
			return true
		}
	}
	return false
}

// dnsFor is this computer, unless another program answers questions there.
func dnsFor(l lan) netip.Addr {
	for _, file := range []string{"/proc/net/udp", "/proc/net/tcp"} {
		b, _ := os.ReadFile(file)
		if busy(string(b), l.Prefix.Addr()) {
			return PublicDNS
		}
	}
	return l.Prefix.Addr()
}

// busy looks for port 53 at an address in lines such as
// "0: 3500007F:0035 00000000:0000 07 ...".
func busy(text string, ip netip.Addr) bool {
	a := ip.As4()
	own := fmt.Sprintf("%02X%02X%02X%02X:0035", a[3], a[2], a[1], a[0])
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) > 3 && (f[1] == own || f[1] == "00000000:0035") && (f[3] == "07" || f[3] == "0A") {
			return true
		}
	}
	return false
}

func prepare() error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	return os.Setenv("PATH", "/usr/sbin:/usr/bin:/sbin:/bin")
}

// unit starts before the network does. Stopping it leaves the way closed as it
// is, and remove opens it.
func unit(exe, nft string) string {
	return fmt.Sprintf(`[Unit]
Description=Network_Mesh: a VPN for devices at home
DefaultDependencies=no
After=local-fs.target nftables.service
Before=network-pre.target shutdown.target
Wants=network-pre.target
Conflicts=shutdown.target
StartLimitIntervalSec=0

[Service]
Environment=HOME=/root
ExecStartPre=%s -f %s
ExecStart=%s homeservice
Restart=always
RestartSec=2
RuntimeDirectory=%s
RuntimeDirectoryPreserve=yes
MemoryMax=256M

[Install]
WantedBy=sysinit.target
`, nft, bootFile, exe, filepath.Base(runDir))
}

func (s saved) routes() bool {
	if s.WiFi {
		return s.Routed
	}
	return netsetup.Routing()
}

// closed is the table before the service runs.
func (s saved) closed() string {
	return rules(now{lan: s.LAN, out: s.LAN, dns: PublicDNS, routes: s.routes(), wifi: s.WiFi}, false)
}

func store(s saved) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return errors.Join(write(bootFile, []byte(s.closed()), 0o600), write(savedFile, b, 0o644))
}

// made finds the network that this computer makes itself on an adapter.
func made(iface string) (lan, bool) {
	for _, a := range ip("-4", "addr", "show", "up", "dev", iface) {
		for _, x := range a.Addrs {
			own, err := netip.ParseAddr(x.Local)
			if p := netip.PrefixFrom(own, x.Bits); err == nil && usable(p) {
				return lan{Iface: iface, Prefix: p}, true
			}
		}
	}
	return lan{}, false
}

// install shares a VPN with the home network, or with the Wi-Fi network that
// this computer makes on an adapter.
func install(id, wifi string) error {
	if err := prepare(); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if !lock.Protected(exe) {
		return netsetup.ErrNotInstalled
	}
	tool, err := exec.LookPath("nft")
	if err != nil {
		return errors.New("nftables is not installed")
	}
	if fi, err := os.Stat("/run/systemd/system"); err != nil || !fi.IsDir() {
		return errors.New("systemd is needed for this")
	}
	if id != Direct && !slices.ContainsFunc(adapters(id), up) {
		return ErrOff
	}
	was, had := load()
	s := saved{VPN: id, WiFi: wifi != ""}
	var n nm
	if s.WiFi {
		if n.bus, err = dbus.SystemBus(); err != nil {
			return ErrNoWiFi
		}
		if s.LAN, err = n.prepared(wifi); err != nil {
			return err
		}
		if s.Routed = netsetup.Routing(); had == nil && was.WiFi {
			s.Routed = was.Routed
		}
		s.DNS = s.LAN.Prefix.Addr() // its DHCP server names it
	} else {
		l := lans()
		if len(l) == 0 {
			return ErrNoLAN
		}
		s.LAN, s.DNS = l[0], dnsFor(l[0])
	}
	if had == nil && !s.WiFi {
		if err := endWiFi(was); err != nil {
			return err
		}
	}
	os.Remove(openFile)
	if err := errors.Join(store(s), write(unitFile, []byte(unit(exe, tool)), 0o644)); err != nil {
		return err
	}
	for _, args := range []string{"daemon-reload", "enable " + unitName, "restart " + unitName} {
		if err = run("systemctl %s", args); err != nil {
			break
		}
	}
	for i := 0; err == nil && !running(); i++ {
		if time.Sleep(100 * time.Millisecond); i == 100 {
			out, _ := exec.Command("journalctl", "--no-pager", "-o", "cat", "-n", "3", "-u", unitName).Output()
			err = fmt.Errorf("%s does not run: %s", unitName, bytes.TrimSpace(out))
		}
	}
	if err == nil && s.WiFi { // only now, as its devices have no other way
		err = n.raise(s.LAN)
	}
	if err == nil {
		return nil
	}
	if s.WiFi && had == nil && !was.WiFi {
		err = errors.Join(err, endWiFi(s))
	}
	if had == nil && !was.WiFi {
		return errors.Join(err, store(was), run("systemctl restart %s", unitName))
	}
	return errors.Join(err, remove())
}

// remove takes everything back. The choice goes last: while anything of it may
// still be in force, the window has to say so.
func remove() error {
	if err := prepare(); err != nil {
		return err
	}
	// First, or its devices would go on without the VPN.
	s, err := load()
	if err == nil {
		if err := endWiFi(s); err != nil {
			return err
		}
	}
	if _, err := os.Stat(unitFile); err == nil {
		if err := run("systemctl disable --now %s", unitName); err != nil {
			return err
		}
	}
	if err == nil {
		quiet(s.LAN.Iface)
	}
	forget()
	if _, err := exec.LookPath("nft"); err == nil {
		if err := nft(fmt.Sprintf("table ip %s\ndelete table ip %s\n", table, table)); err != nil {
			return err
		}
	}
	if err := os.Remove(unitFile); err == nil {
		run("systemctl daemon-reload")
	}
	for _, f := range []string{bootFile, openFile, stateFile, readyFile, namesFile, aliveFile, readFile, savedFile} {
		os.Remove(f)
	}
	os.Remove(runDir)
	return nil
}

// forget takes back all but the table for nft.
func forget() {
	forbid()
	ours, _ := wayRules()
	for _, r := range ours {
		r.drop()
	}
	run("ip route flush table %d", routing)
}

func open(until time.Time) error {
	if err := prepare(); err != nil {
		return err
	}
	if _, err := load(); err != nil {
		return err
	}
	if until.IsZero() {
		// The service would need a moment.
		nft(fmt.Sprintf("flush set ip %s open\n", table))
		if err := os.Remove(openFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return write(openFile, fmt.Appendf(nil, "%d\n", until.Unix()), 0o644)
}

// members reads the addresses in a set.
func members(set string) (out []string) {
	b, _ := exec.Command("nft", "-j", "list", "set", "ip", table, set).Output()
	var x struct {
		Nftables []struct {
			Set struct {
				Elem []struct {
					Elem struct {
						Val string `json:"val"`
					} `json:"elem"`
				} `json:"elem"`
			} `json:"set"`
		} `json:"nftables"`
	}
	json.Unmarshal(b, &x)
	for _, n := range x.Nftables {
		for _, e := range n.Set.Elem {
			out = append(out, e.Elem.Val)
		}
	}
	return out
}

// passing lists the adapters of bridges, both ours and those of programs such
// as Docker.
func passing() (out []string) {
	for _, x := range ip("link", "show", "type", "bridge") {
		if deviceRE.MatchString(x.Name) {
			out = append(out, x.Name)
		}
	}
	l, _ := net.Interfaces()
	for _, i := range l {
		if bridged(i.Name) && deviceRE.MatchString(i.Name) && !slices.Contains(out, i.Name) {
			out = append(out, i.Name)
		}
	}
	slices.Sort(out)
	return out
}

// keeper holds the rules up to date while adapters come and go.
type keeper struct {
	s       saved
	last    string          // the table in force
	shut    string          // the same while the Wi-Fi network is off
	devs    []string        // of the VPN
	seenAt  time.Time       // when they were asked for
	ifaces  string          // the adapters at that time
	permits map[string]bool // in iptables
	permAt  time.Time
	touched map[string]bool // adapters that pass packets on because of us
}

// round looks once, and returns the state for the window.
func (k *keeper) round() State {
	st := State{Supported: true, On: true, VPN: k.s.VPN, Devices: []Device{}}
	n := now{routes: k.s.routes(), wifi: k.s.WiFi, direct: k.s.VPN == Direct}
	until := openUntil()
	if k.s.WiFi {
		st.WiFi = true
		n.others = passing()
		if n.lan, n.ok = made(k.s.LAN.Iface); !n.ok || n.lan.Prefix != k.s.LAN.Prefix {
			k.stop()
			n.lan, n.out, n.direct = k.s.LAN, k.s.LAN, false
			if text := rules(n, false); text != k.shut && nft(text) == nil {
				k.shut = text
			}
			st.Status = NoWiFi
			return st
		}
		k.shut = ""
		if l := lans(); len(l) > 0 {
			n.out = l[0]
		}
	} else if n.lan, n.ok = atHome(k.s.LAN, lans()); !n.ok {
		// Nobody there may use the VPN.
		k.stop()
		st.Status = Away
		return st
	} else {
		n.out = n.lan
	}
	if !k.s.WiFi && k.s.LAN.MAC == "" && n.lan.MAC != "" { // it was not known at once
		k.s.LAN.MAC = n.lan.MAC
		store(k.s)
	}
	if text := interfaces(); !n.direct && (text != k.ifaces || time.Since(k.seenAt) > 15*time.Second) {
		k.devs, k.ifaces, k.seenAt = adapters(k.s.VPN), text, time.Now()
	}
	if i := slices.IndexFunc(k.devs, up); i >= 0 {
		n.dev = k.devs[i]
		n.via = gateway(n.dev)
		n.dns = namesOf(n.dev, n.lan.Prefix.Masked())
	}
	st.Status = Works
	if n.dev == "" && !n.direct {
		if st.Status = Down; !until.IsZero() {
			st.Status, st.Open, n.open = Open, until.Unix(), time.Until(until)
		}
	}
	dns := k.s.DNS != PublicDNS
	timeless := n
	timeless.open = 0
	// The time only runs down, so that alone changes nothing.
	text := rules(timeless, dns) + strconv.FormatInt(st.Open, 10)
	err := error(nil)
	if text != k.last || run("nft list chain ip %s out", table) != nil {
		if err = nft(rules(n, dns)); err == nil {
			k.last = text
		}
	}
	if err == nil {
		err = lead(n)
	}
	if err == nil {
		for _, d := range []string{n.lan.Iface, n.dev, n.out.Iface} {
			if d != "" && (d != n.out.Iface || d == n.lan.Iface || n.free()) {
				k.touched[d] = true
				err = errors.Join(err, sysctl(d, "forwarding", "1"))
			}
		}
		if n.dev != "" { // answers come from everywhere
			sysctl(n.dev, "rp_filter", "2")
		}
	}
	if want := permits(n); time.Since(k.permAt) > 10*time.Second || len(want) != len(k.permits) || slices.ContainsFunc(want, func(r string) bool { return !k.permits[r] }) {
		permit(want, k.permits)
		k.permAt = time.Now()
	}
	if !k.s.WiFi {
		st.Numbers = n.lan.Numbers(k.s.DNS)
		if dns {
			st.Numbers.DNS = st.Numbers.Gateway
		}
		st.Numbers.V6 = sixth(n.lan.Iface)
	}
	if own := n.lan.Prefix.Addr(); own != k.s.LAN.Prefix.Addr() {
		st.Moved, st.Was = true, k.s.LAN.Prefix.Addr().String()
	}
	works := members("works")
	for _, ip := range members("seen") {
		st.Devices = append(st.Devices, Device{ip, slices.Contains(works, ip)})
	}
	slices.SortFunc(st.Devices, func(a, b Device) int { return strings.Compare(a.IP, b.IP) })
	if err != nil {
		st.Status, st.Error = Failed, err.Error()
	}
	return st
}

// stop closes everything, but keeps the table for a computer that comes home.
func (k *keeper) stop() {
	if len(k.touched) == 0 && k.last == "" {
		return
	}
	quiet(slices.Collect(maps.Keys(k.touched))...)
	forget()
	clear(k.touched)
	clear(k.permits)
	k.last = ""
}

// interfaces changes when an adapter or an address does.
func interfaces() string {
	var b strings.Builder
	l, _ := net.Interfaces()
	for _, i := range l {
		addrs, _ := i.Addrs()
		fmt.Fprintln(&b, i.Index, i.Name, i.Flags, addrs)
	}
	return b.String()
}

// RunService keeps the way of the devices up to date.
func RunService() error {
	if err := prepare(); err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer cancel()
	s, err := load()
	if err != nil {
		return err
	}
	held, err := os.OpenFile(readyFile, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer held.Close()
	if err := held.Chmod(0o600); err != nil {
		return err
	}
	k := &keeper{s: s, permits: map[string]bool{}, touched: map[string]bool{}}
	var r reader
	defer r.stop()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		st := k.round()
		if w := reading(); st.Status == Works || st.Status == Open {
			st.Names = w.Names
			r.look(k.s.LAN.Iface, w)
		} else {
			r.stop()
		}
		b, err := json.Marshal(st)
		if err == nil {
			err = write(stateFile, b, 0o644)
		}
		if err != nil {
			return err
		}
		syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		select {
		case <-tick.C:
		case <-ctx.Done():
			// The next one goes on from here. remove takes the rest back.
			for d := range k.touched {
				if d != k.s.LAN.Iface {
					quiet(d)
				}
			}
			return nil
		}
	}
}

// Reapply sets everything up once more, the way this version does it. The
// package calls it after an update.
func Reapply() error {
	if err := prepare(); err != nil {
		return err
	}
	s, err := load()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	tool, err := exec.LookPath("nft")
	if err != nil {
		return err
	}
	return errors.Join(store(s), write(unitFile, []byte(unit(exe, tool)), 0o644), run("systemctl daemon-reload"), run("systemctl restart %s", unitName))
}
