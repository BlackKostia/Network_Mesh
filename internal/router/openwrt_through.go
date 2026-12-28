package router

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The router's DHCP server (dnsmasq) names this computer as the gateway to the
// devices, and its firewall holds back what they still send past the computer.
// Their questions for names must not reach the router either, or it would ask
// the internet provider. All stays after a restart of the router.
const (
	wrtHome   = "/usr/share/nftables.d/ruleset-post/91-network-mesh-home.nft"
	wrtHomeIn = "/usr/share/nftables.d/chain-pre/input/91-network-mesh-home.nft"
	wrtGate   = "network_mesh_home" // the table
	wrtNames  = "/etc/dnsmasq.conf"
	wrtBegin  = "# Netmost: VPN for devices at home"
	wrtEnd    = "# Netmost: end"
	wrtRun    = "/var/run/network-mesh" // only for root, and empty after a restart
	wrtTrial  = wrtRun + "/trial"
)

// wrtFiles has what all changes of files need. put writes a whole file or
// nothing, also when the memory of the router is full. After hold, every end
// but one after good brings the files back, and ends the trial if there is one.
const wrtFiles = `umask 022; t=` + wrtRun + `; mkdir -p $t; chmod 700 $t
put() {
	mkdir -p "${2%/*}"
	if cat "$1" > "$2.nm" && cmp -s "$1" "$2.nm" && mv "$2.nm" "$2"; then sync; else rm -f "$2.nm"; echo "cannot write $2" >&2; return 1; fi
}
hold() {
	held="$*"; i=0
	for o in $held; do i=$((i+1)); rm -f $t/old$i; [ ! -f $o ] || cp $o $t/old$i; done
	trap 'c=$?; trap - EXIT; set +e; unhold; [ -z "$trial" ] || rm -f $trial; exit $c' EXIT
}
unhold() {
	i=0
	for o in $held; do
		i=$((i+1))
		if [ ! -f $t/old$i ]; then rm -f $o; elif ! cmp -s $t/old$i $o; then put $t/old$i $o || cat $t/old$i > $o; fi
	done
}
good() { trap - EXIT; set +e; rm -f $t/old*; }
# later runs a script apart from this connection. OpenWrt before 24.10 has no
# setsid; the pid file that is never there keeps other shells out of it.
later() { start-stop-daemon -S -b -q -p $t/none -x /bin/sh -- "$@"; }
check() { "$@" >/dev/null 2>$t/err || { cat $t/err >&2; return 1; }; }
# gate loads the table $1 from the file $2, if the firewall takes the file.
gate() {
	check fw4 check
	fw4 print 2>/dev/null | grep "include.*$2" >/dev/null || { echo "fw4 does not read ruleset-post" >&2; return 1; }
	{ printf 'table inet %s\ndelete table inet %s\n' $1 $1; cat $2 $t/near; } > $t/gate
	check nft -f $t/gate
}
`

// wrtGateRules keeps devices from every way out but some. It is a table of its
// own that comes before the firewall: the firewall hands open connections to a
// fast path ("flow offloading"), which goes past all rules. A packet of these
// devices must not get that far, and nor must an answer to one, so their
// addresses are noted: only those that belong behind the adapter, as in
// wrtRules. The sets stay when the firewall is loaded again.
//
// near is for the shell function "gate", which loads the table at once: with
// the addresses that the router knows now, and without old ones. The fast path
// itself is emptied by "fw4 reload", and that comes after it.
//
// The devices still have their addresses of IPv6 from the router. They get a
// refusal at once and not silence, so that they turn to IPv4 without a wait.
func wrtGateRules(table, lan string, out []string, who string, is func(mac string) bool, neigh string) (rules, near string) {
	ways := `{ "` + strings.Join(append([]string{lan}, out...), `", "`) + `" }`
	from := fmt.Sprintf(`iifname "%s" %s`, lan, who)
	rules = fmt.Sprintf(`table inet %[1]s
flush table inet %[1]s
table inet %[1]s {
	set v4 {
		type ipv4_addr
		size 4096
		flags dynamic,timeout
		timeout %[4]s
	}
	set v6 {
		type ipv6_addr
		size 4096
		flags dynamic,timeout
		timeout %[4]s
	}
	chain learn {
		type filter hook prerouting priority filter - 5; policy accept;
		%[3]sfib saddr . iif oif exists update @v4 { ip saddr }
		%[3]sfib saddr . iif oif exists update @v6 { ip6 saddr }
	}
	chain forward {
		type filter hook forward priority filter - 5; policy accept;
		iifname != %[2]s ip daddr @v4 counter drop
		iifname != %[2]s ip6 daddr @v6 counter drop
		%[3]soifname != %[2]s meta l4proto tcp counter reject with tcp reset
		%[3]soifname != %[2]s counter reject with icmpx type admin-prohibited
	}
}
`, table, ways, from, wrtKnown)
	v4, v6 := wrtNear(neigh, lan, is)
	for _, x := range []struct {
		set string
		has []string
	}{{"v4", v4}, {"v6", v6}} {
		if len(x.has) > 0 {
			near += fmt.Sprintf("add element inet %s %s { %s }\n", table, x.set, strings.Join(x.has, ", "))
		}
	}
	return rules, near
}

func (r *openwrt) neigh() (string, error) { return r.run("ip neigh show 2>/dev/null; true", "") }

// wrtShell has what the commands below share. again makes devices on Wi-Fi
// connect anew, or they would keep the old gateway for hours. The first word
// that it gets is the computer, which stays connected.
const wrtShell = wrtFiles + `f=` + wrtHome + `; g=` + wrtHomeIn + `; d=` + wrtNames + `
strip() { sed '/^` + wrtBegin + `/,/^` + wrtEnd + `$/d' $d > $t/names; }
again() {
	pc=$1; shift
	for h in $(ubus list 'hostapd.*' 2>/dev/null); do
		for m in ${*:-$(ubus call $h get_clients | grep -o '"[0-9a-f:]\{17\}"' | tr -d '"')}; do
			[ $m = $pc ] || ubus call $h del_client "{\"addr\":\"$m\",\"reason\":5,\"deauth\":true,\"ban_time\":0}" 2>/dev/null
		done
	done
	true
}
back() {
	old=$(sed -n 's/^` + wrtBegin + ` for //p' $d)
	rm -f $f $g; rmdir "${f%/*}" "${g%/*}" 2>/dev/null
	[ ! -f $d ] || { strip && { put $t/names $d || cat $t/names > $d; }; }
	rm -f ` + wrtTrial + `
	nft delete table inet ` + wrtGate + ` 2>/dev/null
	/etc/init.d/dnsmasq restart; fw4 -q reload
	[ -z "$old" ] || again $old
}
`

func (r *openwrt) Send(_ context.Context, t Through, trial time.Duration) error {
	if !t.ok() {
		return errThrough
	}
	lan, err := r.home()
	if err != nil {
		return err
	}
	note, err := json.Marshal(t)
	if err != nil {
		return err
	}
	neigh, err := r.neigh()
	if err != nil {
		return err
	}
	var names strings.Builder
	fmt.Fprintf(&names, "%s for %s\n# %s\n", wrtBegin, strings.Join(append([]string{t.MAC}, t.Devices...), " "), base64.StdEncoding.EncodeToString(note))
	for _, m := range append([]string{t.MAC}, t.Except...) {
		names.WriteString("dhcp-mac=set:nm-own," + m + "\n")
	}
	if len(t.Devices) == 0 {
		names.WriteString("dhcp-mac=set:nm-home,*:*:*:*:*:*\n")
	}
	for _, m := range t.Devices {
		names.WriteString("dhcp-mac=set:nm-home," + m + "\n")
	}
	fmt.Fprintf(&names, "dhcp-option-force=tag:lan,tag:nm-home,tag:!nm-own,option:router,%s\ndhcp-option-force=tag:lan,tag:nm-home,tag:!nm-own,option:dns-server,%s\n", t.IP, t.DNS)
	who, is := "!= { "+strings.Join(append([]string{t.MAC}, t.Except...), ", ")+" }", func(mac string) bool { return mac != t.MAC && !slices.Contains(t.Except, mac) }
	if len(t.Devices) > 0 {
		who, is = "{ "+strings.Join(t.Devices, ", ")+" }", func(mac string) bool { return slices.Contains(t.Devices, mac) }
	}
	const about = "# Netmost: these devices have internet only through the VPN of a computer.\n"
	ask := about + fmt.Sprintf("iifname \"%s\" ether saddr %s meta l4proto { tcp, udp } th dport 53 counter reject\n", lan, who)
	rules, near := wrtGateRules(wrtGate, lan, nil, "ether saddr "+who+" ", is, neigh)
	rules = about + rules
	// The devices ask again every few minutes, so that also those on a cable
	// soon learn of a change. The computer keeps its address, or they would lose
	// it. Entries of the user come first, and a second one for the same address
	// would stop dnsmasq.
	hold := []string{fmt.Sprintf("%s|,%s(,|$) dhcp-host=%s,%s", t.MAC, strings.ReplaceAll(t.IP.String(), ".", `\.`), t.MAC, t.IP)}
	for _, m := range t.Devices {
		hold = append(hold, m+" dhcp-host="+m+",5m")
	}
	if len(t.Devices) == 0 {
		hold = append(hold, "nobody dhcp-host=*:*:*:*:*:*,5m")
	}
	// The trial is set first: should this connection break, the router goes back
	// anyway.
	if err := r.trialOf(wrtTrial, wrtShell, trial); err != nil {
		return err
	}
	_, err = r.run(wrtShell+fmt.Sprintf(`set -e; trial=`+wrtTrial+`
[ -f $d ] || : > $d
hold $f $g $d
cat > $t/new <<'X'
%sX
cat > $t/forward <<'X'
%sX
cat > $t/input <<'X'
%sX
cat > $t/near <<'X'
%sX
strip
[ -z "$(tail -c1 $t/names)" ] || echo >> $t/names
while read -r who line; do
	grep -qiE "^dhcp-host=.*($who)" $t/names /var/etc/dnsmasq.conf* 2>/dev/null || echo "$line" >> $t/new
done <<'X'
%s
X
echo '%s' >> $t/new
cat $t/new >> $t/names
check dnsmasq --test -C $t/names
put $t/names $d; put $t/forward $f; put $t/input $g
gate `+wrtGate+` $f
good
/etc/init.d/dnsmasq restart; fw4 -q reload
again %s`, names.String(), rules, ask, near, strings.Join(hold, "\n"), wrtEnd, strings.Join(append([]string{t.MAC}, t.Devices...), " ")), "")
	return err
}

// trialOf has the router go back by itself, with the function "back" of shell.
// The number in file tells a later trial from this one.
func (r *openwrt) trialOf(file, shell string, d time.Duration) error {
	id := time.Now().UnixNano()
	script := shell + fmt.Sprintf("sleep %d; [ \"$(cat %s 2>/dev/null)\" != %d ] || back", int(d/time.Second), file, id)
	_, err := r.run(wrtFiles+fmt.Sprintf("echo %d > %s; cat > %[2]s.sh; later %[2]s.sh", id, file), script)
	return err
}

func (r *openwrt) Keep(context.Context) error {
	_, err := r.run("rm "+wrtTrial, "") // an error if it has gone back
	return err
}

func (r *openwrt) Back(context.Context) error {
	_, err := r.run(wrtShell+"back", "")
	return err
}

func (r *openwrt) Sent(context.Context) (*Through, error) {
	s, err := r.run("sed -n '/^"+wrtBegin+"/{n;p}' "+wrtNames+" 2>/dev/null; true", "")
	if err != nil {
		return nil, err
	}
	if s = strings.TrimSpace(strings.TrimPrefix(s, "#")); s == "" {
		return nil, nil
	}
	b, err := base64.StdEncoding.DecodeString(s)
	var t Through
	if err != nil || json.Unmarshal(b, &t) != nil || !t.ok() {
		return nil, odd("the settings of Netmost in the router")
	}
	return &t, nil
}
