package router

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// openwrt works over SSH, which is on by default. The rules are in a file that
// the router's firewall (fw4, OpenWrt 22.03 and later) reads. They hold the
// time when they end, so they work without this computer and after a restart
// of the router.
type openwrt struct {
	c     *ssh.Client
	model string
}

const (
	wrtFile = "/usr/share/nftables.d/ruleset-post/90-network-mesh.nft"
	// wrtOld is where the pauses were up to 0.28. There the firewall had
	// already handed an open connection to its fast path ("flow offloading"),
	// which goes past the rules.
	wrtOld   = "/usr/share/nftables.d/chain-pre/forward/90-network-mesh.nft"
	wrtTable = "inet network_mesh"
)

func detectOpenWrt(ctx context.Context, w *web, _ Login) bool {
	for _, path := range []string{"/cgi-bin/luci/", "/"} {
		if a, err := w.do(ctx, "GET", path, nil); err == nil && a.status != http.StatusNotFound && strings.Contains(string(a.body), "OpenWrt") {
			return true
		}
	}
	return false
}

func openOpenWrt(ctx context.Context, w *web, l *Login) (Router, error) {
	w.close()
	var d net.Dialer
	addr := port(l.Host, "22")
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, &Error{Code: "rt_ssh"}
	}
	end, ok := ctx.Deadline()
	if !ok {
		end = time.Now().Add(time.Minute)
	}
	conn.SetDeadline(end)
	changed := false
	cc, chans, reqs, err := ssh.NewClientConn(conn, addr, &ssh.ClientConfig{
		User: l.User, Timeout: 10 * time.Second,
		Auth: []ssh.AuthMethod{ssh.Password(l.Password)},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			k := ssh.FingerprintSHA256(key)
			if l.HostKey != "" && l.HostKey != k {
				changed = true
				return errHostKey
			}
			l.HostKey = k
			return nil
		},
	})
	if err != nil {
		conn.Close()
		if changed {
			return nil, errHostKey
		}
		if strings.Contains(err.Error(), "unable to authenticate") {
			return nil, ErrPassword
		}
		return nil, &Error{Code: "rt_ssh"}
	}
	r := &openwrt{c: ssh.NewClient(cc, chans, reqs)}
	s, err := r.run("command -v fw4 >/dev/null && echo fw4; cat /tmp/sysinfo/model 2>/dev/null; true", "")
	if err == nil && !strings.HasPrefix(s, "fw4") {
		err = &Error{Code: "rt_openwrt"}
	}
	if err != nil {
		r.c.Close()
		return nil, err
	}
	r.model = named(strings.TrimSpace(strings.TrimPrefix(s, "fw4")), "OpenWrt")
	return r, nil
}

func (r *openwrt) run(command, in string) (string, error) {
	s, err := r.c.NewSession()
	if err != nil {
		return "", &Error{Code: "rt_silent"}
	}
	defer s.Close()
	var out, bad bytes.Buffer
	s.Stdin, s.Stdout, s.Stderr = strings.NewReader(in), &out, &bad
	if err := s.Run(command); err != nil {
		var x *ssh.ExitError
		if errors.As(err, &x) {
			return "", odd(cut(strings.TrimSpace(bad.String()), 200))
		}
		return "", &Error{Code: "rt_silent"}
	}
	return out.String(), nil
}

func (r *openwrt) Model() string { return r.model }
func (r *openwrt) Close()        { r.c.Close() }

type wrtRule struct {
	mac   string
	until int64 // 0 is for ever
}

var wrtLine = regexp.MustCompile(`^ether saddr ([0-9a-f:]{17}) (?:meta time < (\d+) )?counter drop$`)

func (r *openwrt) rules() (out []wrtRule, now int64, err error) {
	s, err := r.run("date +%s; cat "+wrtOld+" "+wrtFile+" 2>/dev/null; true", "")
	if err != nil {
		return nil, 0, err
	}
	head, rest, _ := strings.Cut(s, "\n")
	if now, err = strconv.ParseInt(strings.TrimSpace(head), 10, 64); err != nil {
		return nil, 0, odd("clock")
	}
	for line := range strings.Lines(rest) {
		if m := wrtLine.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			until, _ := strconv.ParseInt(m[2], 10, 64)
			out = slices.DeleteFunc(out, func(o wrtRule) bool { return o.mac == m[1] })
			if until == 0 || until > now {
				out = append(out, wrtRule{m[1], until})
			}
		}
	}
	return out, now, nil
}

// wrtNear returns the addresses of some devices from the router's list, on one
// of its adapters or on all.
func wrtNear(neigh, dev string, is func(mac string) bool) (v4, v6 []string) {
	for line := range strings.Lines(neigh) { // 192.168.1.5 dev br-lan lladdr aa:… REACHABLE
		f := strings.Fields(line)
		i := slices.Index(f, "lladdr")
		if i < 1 || len(f) < i+2 || dev != "" && (i < 3 || f[2] != dev) || MAC(f[i+1]) == "" || !is(MAC(f[i+1])) {
			continue
		}
		switch a, err := netip.ParseAddr(f[0]); {
		case err != nil || a.Zone() != "" || a.IsLinkLocalUnicast():
		case a.Is4():
			v4 = append(v4, a.String())
		default:
			v6 = append(v6, a.String())
		}
	}
	return v4, v6
}

// wrtKnown is how long an address counts as one of a device after its last
// packet. The router remembers a silent connection for some two hours, and an
// answer that comes in that time must still be known.
var wrtKnown = "3h"

// wrtRules is the text of the rules, in a table of our own that comes before
// the firewall. So a packet of a paused device never reaches the rule that
// hands its connection to the fast path, and nor does an answer to it: answers
// are known by the addresses of the device, both from wrtSeen and from its own
// packets. Of these only an address counts that lies behind the adapter the
// packet came in by, or the device could cut everybody off from any server by
// naming that server as the sender. The check stands in prerouting, because the
// kernel of OpenWrt 22.03 does not take it in forward. "flush" leaves the known
// addresses in place while "fw4 reload" empties the fast path.
func wrtRules(rules []wrtRule) string {
	var sets, learn, chain strings.Builder
	for _, x := range rules {
		when := ""
		if x.until > 0 {
			when = fmt.Sprintf("meta time < %d ", x.until)
		}
		for _, k := range [][3]string{{"v4_", "ipv4_addr", "ip"}, {"v6_", "ipv6_addr", "ip6"}} {
			set, ip := k[0]+strings.ReplaceAll(x.mac, ":", ""), k[2]
			fmt.Fprintf(&sets, "\tset %s {\n\t\ttype %s\n\t\tsize 4096\n\t\tflags dynamic,timeout\n\t\ttimeout %s\n\t}\n", set, k[1], wrtKnown)
			fmt.Fprintf(&learn, "\t\tether saddr %s %sfib saddr . iif oif exists update @%s { %s saddr }\n", x.mac, when, set, ip)
			fmt.Fprintf(&chain, "\t\t%s%s daddr @%s drop\n", when, ip, set)
		}
		fmt.Fprintf(&chain, "\t\tether saddr %s %scounter drop\n", x.mac, when)
	}
	return "# Pauses set by Network_Mesh. Each ends by itself.\n" +
		"table " + wrtTable + "\nflush table " + wrtTable + "\ntable " + wrtTable + " {\n" + sets.String() +
		"\tchain learn {\n\t\ttype filter hook prerouting priority filter - 5; policy accept;\n" + learn.String() + "\t}\n" +
		"\tchain forward {\n\t\ttype filter hook forward priority filter - 5; policy accept;\n" + chain.String() + "\t}\n}\n"
}

// wrtSeen are the commands that add the addresses the paused devices have now,
// from the router's list of neighbours. They are not kept in the file: after a
// restart of the router another device may have them.
func wrtSeen(rules []wrtRule, neigh string) string {
	var out strings.Builder
	for _, x := range rules {
		v4, v6 := wrtNear(neigh, "", func(mac string) bool { return mac == x.mac })
		for i, a := range slices.Concat(v4, v6) {
			set := "v4_"
			if i >= len(v4) {
				set = "v6_"
			}
			fmt.Fprintf(&out, "add element %s %s%s { %s }\n", wrtTable, set, strings.ReplaceAll(x.mac, ":", ""), a)
		}
	}
	return out.String()
}

// save writes the rules. If the firewall does not take them, the old file
// comes back, or the router could be without a firewall after a restart.
func (r *openwrt) save(rules []wrtRule) error {
	if len(rules) == 0 {
		_, err := r.run("rm -f "+wrtOld+" "+wrtFile+"; nft delete table "+wrtTable+" 2>/dev/null; fw4 reload", "")
		return err
	}
	neigh, err := r.run("ip neigh show 2>/dev/null; true", "")
	if err != nil {
		return err
	}
	// The table is loaded with the addresses before the reload, so that no
	// answer slips into the fast path after it.
	_, err = r.run(`set -e; f=`+wrtFile+`; table='`+wrtTable+`'; seen='`+wrtSeen(rules, neigh)+`'
mkdir -p "${f%/*}"; old=/tmp/network-mesh.old; rm -f $old; [ ! -f $f ] || cp $f $old
undo() {
	if [ -f $old ]; then mv $old $f; else rm -f $f; fi
	if [ -n "$2" ]; then nft delete table $table 2>/dev/null || true; [ ! -f $f ] || nft -f $f || true; fi
	echo "$1" >&2; exit 1
}
cat > $f
fw4 check >/dev/null 2>/tmp/network-mesh.err || undo "$(cat /tmp/network-mesh.err)"
fw4 print 2>/dev/null | grep "include.*$f" >/dev/null || undo "fw4 does not read ruleset-post"
{ echo "table $table"; echo "delete table $table"; cat $f; echo "$seen"; } | nft -f - 2>/tmp/network-mesh.err || undo "$(cat /tmp/network-mesh.err)"
rm -f `+wrtOld+`
fw4 reload || undo "fw4 reload failed" loaded
nft list table $table >/dev/null 2>&1 || undo "no table after fw4 reload" loaded
rm -f $old`, wrtRules(rules))
	return err
}

func (r *openwrt) Clients(context.Context) ([]Client, error) {
	s, err := r.run("cat /tmp/dhcp.leases 2>/dev/null; echo ==; ip -4 neigh show 2>/dev/null; true", "")
	if err != nil {
		return nil, err
	}
	rules, _, err := r.rules()
	if err != nil {
		return nil, err
	}
	leases, neigh, _ := strings.Cut(s, "==\n")
	var out []Client
	for line := range strings.Lines(leases) { // expiry, MAC, IP, name, ID
		if f := strings.Fields(line); len(f) >= 4 && MAC(f[1]) != "" {
			out = append(out, Client{MAC: MAC(f[1]), IP: validIP(f[2]), Name: named(f[3])})
		}
	}
	lan := r.lan()
	for line := range strings.Lines(neigh) { // 192.168.1.5 dev br-lan lladdr aa:… REACHABLE
		f := strings.Fields(line)
		i := slices.Index(f, "lladdr")
		if i < 3 || len(f) < i+3 {
			continue
		}
		mac, live := MAC(f[i+1]), f[len(f)-1] != "FAILED" // a phone that sleeps is STALE
		if j := slices.IndexFunc(out, func(c Client) bool { return c.MAC == mac }); j >= 0 {
			out[j].Online = out[j].Online || live
		} else if mac != "" && slices.Contains(lan, f[2]) {
			out = append(out, Client{MAC: mac, IP: f[0], Online: live})
		}
	}
	for _, x := range rules {
		if i := slices.IndexFunc(out, func(c Client) bool { return c.MAC == x.mac }); i >= 0 {
			out[i].Blocked = true
		} else {
			out = append(out, Client{MAC: x.mac, Blocked: true})
		}
	}
	return out, nil
}

// lan lists the adapters of the home network, so that the provider's devices
// stay out of the list.
func (r *openwrt) lan() []string {
	s, _ := r.run("uci -q get network.lan.device || uci -q get network.lan.ifname; true", "")
	return append(strings.Fields(s), "br-lan")
}

func (r *openwrt) Block(_ context.Context, c Client, until time.Time) (string, error) {
	if MAC(c.MAC) != c.MAC || c.MAC == "" {
		return "", ErrUnknown
	}
	rules, now, err := r.rules()
	if err != nil {
		return "", err
	}
	x := wrtRule{mac: c.MAC}
	if !until.IsZero() { // by the router's clock, which can differ from ours
		x.until = now + int64(max(time.Until(until), time.Second)/time.Second)
	}
	rules = slices.DeleteFunc(rules, func(o wrtRule) bool { return o.mac == c.MAC })
	return "", r.save(append(rules, x))
}

func (r *openwrt) Unblock(_ context.Context, c Client, _ string) error {
	rules, _, err := r.rules()
	if err != nil {
		return err
	}
	return r.save(slices.DeleteFunc(rules, func(o wrtRule) bool { return o.mac == c.MAC }))
}
