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
// Both stay after a restart of the router.
const (
	wrtHome  = "/usr/share/nftables.d/chain-pre/forward/91-network-mesh-home.nft"
	wrtNames = "/etc/dnsmasq.conf"
	wrtBegin = "# Network_Mesh: VPN for devices at home"
	wrtEnd   = "# Network_Mesh: end"
	wrtTrial = "/tmp/network-mesh.trial"
)

// wrtShell has what the commands below share. again makes devices on Wi-Fi
// connect anew, or they would keep the old gateway for hours. The first word
// that it gets is the computer, which stays connected.
const wrtShell = `f=` + wrtHome + `; d=` + wrtNames + `
strip() { sed -i '/^` + wrtBegin + `/,/^` + wrtEnd + `$/d' $d; }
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
	strip; rm -f $f ` + wrtTrial + `
	/etc/init.d/dnsmasq restart; fw4 -q reload
	[ -z "$old" ] || again $old
}
`

func (r *openwrt) Send(_ context.Context, t Through, trial time.Duration) error {
	if !t.ok() {
		return errThrough
	}
	lan, err := r.run("uci -q get network.lan.device || uci -q get network.lan.ifname || echo br-lan", "")
	if err != nil {
		return err
	}
	if lan = strings.TrimSpace(lan); lan == "" || strings.ContainsAny(lan, " \n\"") {
		return odd("the home network of the router")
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
	_, err = r.run(wrtShell+fmt.Sprintf(`set -e
umask 022; mkdir -p "${f%%/*}"; [ -f $d ] || : > $d
cp $d /tmp/network-mesh.names; rm -f /tmp/network-mesh.rules; [ ! -f $f ] || cp $f /tmp/network-mesh.rules
undo() {
	cp /tmp/network-mesh.names $d
	if [ -f /tmp/network-mesh.rules ]; then cp /tmp/network-mesh.rules $f; else rm -f $f; fi
	echo "$1" >&2; exit 1
}
strip
[ -z "$(tail -c1 $d)" ] || echo >> $d
cat > /tmp/network-mesh.new.names <<'X'
%sX
cat > $f <<'X'
%sX
while read -r who line; do
	grep -qiE "^dhcp-host=.*($who)" $d /var/etc/dnsmasq.conf* 2>/dev/null || echo "$line" >> /tmp/network-mesh.new.names
done <<'X'
%s
X
echo '%s' >> /tmp/network-mesh.new.names
cat /tmp/network-mesh.new.names >> $d; rm -f /tmp/network-mesh.new.names
fw4 check >/dev/null 2>/tmp/network-mesh.err || undo "$(cat /tmp/network-mesh.err)"
dnsmasq --test -C $d 2>/tmp/network-mesh.err || undo "$(cat /tmp/network-mesh.err)"
/etc/init.d/dnsmasq restart; fw4 -q reload
rm -f /tmp/network-mesh.names /tmp/network-mesh.rules
again %s`, names.String(), rules.String(), strings.Join(hold, "\n"), wrtEnd, strings.Join(append([]string{t.MAC}, t.Devices...), " ")), "")
	if err != nil {
		return err
	}
	return r.trial(trial)
}

// trial has the router go back by itself. Its number tells a later trial from
// this one.
func (r *openwrt) trial(d time.Duration) error {
	id := time.Now().UnixNano()
	script := wrtShell + fmt.Sprintf("sleep %d; [ \"$(cat %s 2>/dev/null)\" != %d ] || back", int(d/time.Second), wrtTrial, id)
	_, err := r.run(fmt.Sprintf("echo %d > %s; cat > /tmp/network-mesh.sh; setsid sh /tmp/network-mesh.sh >/dev/null 2>&1 </dev/null &", id, wrtTrial), script)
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
