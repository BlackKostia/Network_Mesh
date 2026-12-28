package router

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestOpenWrtVPN uses the lab of TestOpenWrt too. OPENWRT_VPN is a file of
// WireGuard. OPENWRT_SEEN is a command that prints what a server on the
// internet sees: "vpn" or "direct", with a second word "dns" if the names came
// from the VPN, or nothing. Its last word is the device, as for OPENWRT_LEASE,
// or "break" and "mend", which stop and start the VPN server.
func TestOpenWrtVPN(t *testing.T) {
	host, seen, file := os.Getenv("OPENWRT_LAB"), os.Getenv("OPENWRT_SEEN"), os.Getenv("OPENWRT_VPN")
	if host == "" || seen == "" || file == "" {
		t.Skip("OPENWRT_LAB, OPENWRT_SEEN or OPENWRT_VPN is not set")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	w, err := ParseWireGuard(string(b))
	if err != nil {
		t.Fatal(err)
	}
	ask := func(who string) string {
		out, _ := exec.Command("sh", "-c", seen+" "+who).Output()
		return strings.TrimSpace(string(out))
	}
	is := func(when, who, want string) {
		t.Helper()
		got := ""
		for range 20 {
			if got = ask(who); got == want {
				t.Logf("%s, %s: %q", when, who, got)
				return
			}
			time.Sleep(time.Second)
		}
		t.Errorf("%s, %s: %q, want %q", when, who, got, want)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	x, err := Open(ctx, &Login{Kind: "openwrt", Host: host, Password: os.Getenv("OPENWRT_PASSWORD")})
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	r := x.(Tunnel)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	files := func() string {
		s, err := x.(*openwrt).run("uci show network; uci show firewall; find "+wrtVPNDir+" -type f 2>/dev/null; true", "")
		must(err)
		return s
	}
	must(r.Disconnect(ctx))
	before := files()
	is("at first", "tv", "direct")
	tv := Members{MAC(os.Getenv("OPENWRT_CLIENT"))}

	must(r.Connect(ctx, w, tv, 25*time.Second))
	is("on trial", "tv", "vpn dns")
	is("on trial", "other", "direct")
	if v, err := r.VPN(ctx); err != nil || v == nil || time.Since(v.Seen) > time.Minute || len(v.Devices) != 1 {
		t.Errorf("%+v, %v", v, err)
	}
	time.Sleep(25 * time.Second)
	is("nobody answered", "tv", "direct")
	if s := files(); s != before {
		t.Errorf("left behind:\n%s", s)
	}
	if r.KeepVPN(ctx) == nil {
		t.Error("kept although it has gone back")
	}

	must(r.Connect(ctx, w, tv, time.Minute))
	must(r.KeepVPN(ctx))
	must(r.Members(ctx, nil))
	is("all", "tv", "vpn dns")
	is("all", "other", "vpn dns")
	must(r.Members(ctx, tv))
	is("one again", "other", "direct")
	ask("break")
	is("the VPN is down", "tv", "")
	is("the VPN is down", "other", "direct")
	_, err = x.(*openwrt).run("ifdown "+wrtVPN, "")
	must(err)
	is("the interface is down", "tv", "")
	_, err = x.(*openwrt).run("ifup "+wrtVPN, "")
	must(err)
	ask("mend")
	is("the VPN is back", "tv", "vpn dns")
	_, err = x.(*openwrt).run("fw4 -q restart; /etc/init.d/network restart; sleep 3", "")
	must(err)
	is("after a restart of the network", "tv", "vpn dns")
	must(r.Disconnect(ctx))
	is("at the end", "tv", "direct")
	if s := files(); s != before {
		t.Errorf("left behind:\n%s", s)
	}
}
