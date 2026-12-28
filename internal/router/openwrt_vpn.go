package router

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The VPN is an interface of the router's own settings, so it comes up by
// itself. The packets of the chosen devices get a mark, and a rule sends these
// into a routing table that has the VPN and otherwise "unreachable".
const (
	wrtVPN      = "nmvpn" // the interface, and the beginning of all names in the settings
	wrtVPNDir   = "/usr/share/nftables.d/chain-pre/"
	wrtVPNFile  = "/92-network-mesh-vpn.nft"
	wrtVPNGate  = "network_mesh_vpn" // the table of wrtVPNWall
	wrtVPNWall  = "/usr/share/nftables.d/ruleset-post/92-network-mesh-vpn.nft"
	wrtVPNTrial = wrtRun + "/vpn-trial"
	wrtMark     = "0x10000000"
	wrtRoutes   = "5206"
)

const wrtVPNShell = wrtFiles + `n=` + wrtVPNDir + `; x=` + wrtVPNFile + `
clear() {
	for s in ` + wrtVPN + ` ` + wrtVPN + `_peer ` + wrtVPN + `_way ` + wrtVPN + `_stop ` + wrtVPN + `_near ` + wrtVPN + `_rule; do uci -q delete network.$s; done
	for s in ` + wrtVPN + `_zone ` + wrtVPN + `_lan; do uci -q delete firewall.$s; done
	true
}
back() {
	clear; uci commit network; uci commit firewall
	rm -f $n*$x ` + wrtVPNWall + ` ` + wrtVPNTrial + `; rmdir $n* 2>/dev/null
	nft delete table inet ` + wrtVPNGate + ` 2>/dev/null
	/etc/init.d/network reload; fw4 -q reload
}
`

// wrtProto installs WireGuard. The router learns of it only when its network
// starts anew, which takes a few seconds.
const wrtProto = wrtFiles + `has() { ubus call network get_proto_handlers | grep -q '"wireguard"'; }
if ! has; then
	# The name server of the router may just have started again. opkg reports an
	# error if one of its many lists does not come, so only the result counts.
	for i in 1 2 3; do
		[ ! -f /lib/netifd/proto/wireguard.sh ] || break
		[ $i = 1 ] || sleep 4
		if command -v apk >/dev/null; then apk add --update-cache wireguard-tools; else opkg update; opkg install wireguard-tools; fi >$t/err 2>&1
	done
	[ -f /lib/netifd/proto/wireguard.sh ] || { tail -n3 $t/err >&2; exit 1; }
	setsid /etc/init.d/network restart >/dev/null 2>&1 </dev/null &
	for i in $(seq 20); do sleep 1; ! has || break; done
	has || { echo wireguard >&2; exit 1; }
	sleep 5
fi`

func (r *openwrt) home() (string, error) {
	lan, err := r.run("uci -q get network.lan.device || uci -q get network.lan.ifname || echo br-lan", "")
	if err != nil {
		return "", err
	}
	if lan = strings.TrimSpace(lan); lan == "" || strings.ContainsAny(lan, " \n\"'") {
		return "", odd("the home network of the router")
	}
	return lan, nil
}

// inHome reports whether an address is in the home network of the router.
func (r *openwrt) inHome(lan string, a netip.Addr) (bool, error) {
	s, err := r.run("ip -4 -o addr show dev "+lan+" 2>&1; true", "")
	for f := range strings.FieldsSeq(s) {
		if p, err := netip.ParsePrefix(f); err == nil && p.Contains(a) {
			return true, nil
		}
	}
	return false, err
}

// vpnRules writes the files for the router's firewall.
func vpnRules(lan string, dns fmt.Stringer, m Members, neigh string) string {
	who := ""
	if len(m) > 0 {
		who = "ether saddr { " + strings.Join(m, ", ") + " } "
	}
	from := fmt.Sprintf(`iifname "%s" %s`, lan, who)
	var b strings.Builder
	for _, f := range [][2]string{
		{"mangle_prerouting", from + "meta mark set meta mark | " + wrtMark},
		// The names go to the server of the VPN, not to the internet provider.
		{"dstnat", from + "meta nfproto ipv4 meta l4proto { tcp, udp } th dport 53 counter dnat ip to " + dns.String()},
		{"input", from + "meta nfproto ipv6 meta l4proto { tcp, udp } th dport 53 counter reject"},
	} {
		fmt.Fprintf(&b, "cat > $t/%s <<'X'\n# Netmost: these devices have internet only through the VPN of the router. dns %s\n%s\nX\nput $t/%[1]s ${n}%[1]s$x\n", f[0], dns, f[1])
	}
	rules, near := wrtGateRules(wrtVPNGate, lan, []string{wrtVPN}, who, func(mac string) bool { return len(m) == 0 || slices.Contains(m, mac) }, neigh)
	fmt.Fprintf(&b, "cat > $t/forward <<'X'\n%sX\nput $t/forward %s\ncat > $t/near <<'X'\n%sX\n", rules, wrtVPNWall, near)
	return b.String()
}

func (r *openwrt) Connect(_ context.Context, w *WireGuard, m Members, trial time.Duration) error {
	if w == nil || !w.ok() || !m.ok() {
		return errVPNFile
	}
	lan, err := r.home()
	if err != nil {
		return err
	}
	if _, err := r.run(wrtProto, ""); err != nil {
		return &Error{Code: "rt_vpn_install", Detail: err.Error()}
	}
	// There the router itself would answer, and ask the internet provider.
	dns := w.DNS
	if near, err := r.inHome(lan, dns); err != nil {
		return err
	} else if near {
		dns = publicDNS
	}
	neigh, err := r.neigh()
	if err != nil {
		return err
	}
	var u strings.Builder
	bad := false
	line := func(what, name, value string) {
		// ok has looked at all of them, but this runs as root.
		bad = bad || strings.ContainsFunc(value, func(c rune) bool { return c <= ' ' || c > '~' || c == '\'' || c == '"' || c == '\\' })
		fmt.Fprintf(&u, "%s %s='%s'\n", what, name, value)
	}
	set := func(name, value string) { line("set", name, value) }
	const net, wall = "network." + wrtVPN, "firewall." + wrtVPN
	set(net, "interface")
	set(net+".proto", "wireguard")
	set(net+".private_key", w.Key)
	set(net+".nohostroute", "1")
	for _, a := range w.Addresses {
		line("add_list", net+".addresses", a.String())
	}
	if w.MTU != 0 {
		set(net+".mtu", strconv.Itoa(w.MTU))
	}
	set(net+"_peer", "wireguard_"+wrtVPN)
	set(net+"_peer.public_key", w.Peer.Key)
	if w.Peer.Shared != "" {
		set(net+"_peer.preshared_key", w.Peer.Shared)
	}
	set(net+"_peer.endpoint_host", w.Peer.Host)
	set(net+"_peer.endpoint_port", strconv.Itoa(int(w.Peer.Port)))
	set(net+"_peer.persistent_keepalive", "25")
	set(net+"_peer.route_allowed_ips", "0")
	line("add_list", net+"_peer.allowed_ips", "0.0.0.0/0")
	for _, x := range [][3]string{{"way", wrtVPN, "0"}, {"stop", "loopback", "9999"}} {
		s := net + "_" + x[0]
		set(s, "route")
		set(s+".interface", x[1])
		set(s+".target", "0.0.0.0/0")
		set(s+".table", wrtRoutes)
		set(s+".metric", x[2])
	}
	set(net+"_stop.type", "unreachable")
	for _, x := range [][3]string{{"near", "5205", "main"}, {"rule", "5206", wrtRoutes}} {
		s := net + "_" + x[0]
		set(s, "rule")
		set(s+".mark", wrtMark+"/"+wrtMark)
		set(s+".priority", x[1])
		set(s+".lookup", x[2])
	}
	set(net+"_near.suppress_prefixlength", "0")
	set(wall+"_zone", "zone")
	for _, x := range [][2]string{{"name", wrtVPN}, {"network", wrtVPN}, {"input", "REJECT"}, {"output", "ACCEPT"}, {"forward", "REJECT"}, {"masq", "1"}, {"mtu_fix", "1"}} {
		set(wall+"_zone."+x[0], x[1])
	}
	set(wall+"_lan", "forwarding")
	set(wall+"_lan.src", "lan")
	set(wall+"_lan.dest", wrtVPN)

	if bad {
		return errVPNFile
	}
	// The keys come in through the pipe, as others see the commands. The trial
	// is set first: should this connection break, the router goes back anyway.
	if err := r.trialOf(wrtVPNTrial, wrtVPNShell, trial); err != nil {
		return err
	}
	_, err = r.run(wrtVPNShell+`trap 'c=$?; trap - EXIT; set +e; back; exit $c' EXIT
clear
set -e
`+vpnRules(lan, dns, m, neigh)+`(umask 077; check uci batch)
uci commit network; uci commit firewall
check fw4 check
good
gate `+wrtVPNGate+` `+wrtVPNWall+`
fw4 -q reload; /etc/init.d/network reload; ifup `+wrtVPN+`; true`, u.String())
	return err
}

func (r *openwrt) Members(_ context.Context, m Members) error {
	if !m.ok() {
		return errVPNFile
	}
	lan, err := r.home()
	if err != nil {
		return err
	}
	neigh, err := r.neigh()
	if err != nil {
		return err
	}
	s, err := r.run("sed -n 's/^# Netmost: .* dns //p' "+wrtVPNDir+"mangle_prerouting"+wrtVPNFile, "")
	if err != nil {
		return err
	}
	dns, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return odd("the VPN of the router")
	}
	_, err = r.run(wrtVPNShell+`set -e
hold $n*$x `+wrtVPNWall+`
`+vpnRules(lan, dns, m, neigh)+"check fw4 check\ngood\ngate "+wrtVPNGate+" "+wrtVPNWall+"\nfw4 -q reload", "")
	return err
}

func (r *openwrt) KeepVPN(context.Context) error {
	_, err := r.run("rm "+wrtVPNTrial, "") // an error if it has gone back
	return err
}

func (r *openwrt) Disconnect(context.Context) error {
	_, err := r.run(wrtVPNShell+"back", "")
	return err
}

func (r *openwrt) VPN(context.Context) (*VPNState, error) {
	s, err := r.run("f="+wrtVPNDir+"mangle_prerouting"+wrtVPNFile+`; [ -f $f ] || exit 0; echo yes
sed -n 's/.*ether saddr { \(.*\) } meta mark.*/\1/p' $f | tr -d , | grep . || echo
date +%s; wg show `+wrtVPN+` latest-handshakes 2>/dev/null | cut -f2; true`, "")
	if err != nil || s == "" {
		return nil, err
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	if len(lines) < 3 {
		return nil, odd("the VPN of the router")
	}
	v := &VPNState{Devices: strings.Fields(lines[1])}
	now, err := strconv.ParseInt(lines[2], 10, 64)
	if err != nil || !v.Devices.ok() {
		return nil, odd("the VPN of the router")
	}
	if len(lines) > 3 {
		if t, _ := strconv.ParseInt(lines[3], 10, 64); t > 0 {
			v.Seen = time.Now().Add(-time.Duration(now-t) * time.Second)
		}
	}
	return v, nil
}
