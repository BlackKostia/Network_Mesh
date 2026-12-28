package router

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// The router's DHCP server (dnsmasq) names this computer as the gateway to the
// devices, and its firewall holds back what they still send past the computer.
// Their questions for names must not reach the router either, or it would ask
// the internet provider. All stays after a restart of the router.
const (
	wrtHome   = "/usr/share/nftables.d/chain-pre/forward/91-network-mesh-home.nft"
	wrtHomeIn = "/usr/share/nftables.d/chain-pre/input/91-network-mesh-home.nft"
	wrtNames  = "/etc/dnsmasq.conf"
	wrtBegin  = "# Network_Mesh: VPN for devices at home"
	wrtEnd    = "# Network_Mesh: end"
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
check() { "$@" >/dev/null 2>$t/err || { cat $t/err >&2; return 1; }; }
`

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
	var names, rules strings.Builder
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
	rules.WriteString("# Network_Mesh: these devices have internet only through the VPN of a computer.\n")
	who := "!= { " + strings.Join(append([]string{t.MAC}, t.Except...), ", ") + " }"
	if len(t.Devices) > 0 {
		who = "{ " + strings.Join(t.Devices, ", ") + " }"
	}
	ask := rules.String() + fmt.Sprintf("iifname \"%s\" ether saddr %s meta l4proto { tcp, udp } th dport 53 counter reject\n", lan, who)
	fmt.Fprintf(&rules, "iifname \"%s\" oifname != \"%s\" ether saddr %s counter drop\n", lan, lan, who)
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
check fw4 check
good
/etc/init.d/dnsmasq restart; fw4 -q reload
again %s`, names.String(), rules.String(), ask, strings.Join(hold, "\n"), wrtEnd, strings.Join(append([]string{t.MAC}, t.Devices...), " ")), "")
	return err
}

// trialOf has the router go back by itself, with the function "back" of shell.
// The number in file tells a later trial from this one.
func (r *openwrt) trialOf(file, shell string, d time.Duration) error {
	id := time.Now().UnixNano()
	script := shell + fmt.Sprintf("sleep %d; [ \"$(cat %s 2>/dev/null)\" != %d ] || back", int(d/time.Second), file, id)
	_, err := r.run(wrtFiles+fmt.Sprintf("echo %d > %s; cat > %[2]s.sh; setsid sh %[2]s.sh >/dev/null 2>&1 </dev/null &", id, file), script)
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
		return nil, odd("the settings of Network_Mesh in the router")
	}
	return &t, nil
}
