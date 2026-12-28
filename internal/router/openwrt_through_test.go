package router

import (
	"context"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestOpenWrtThrough uses the lab of TestOpenWrt. OPENWRT_LEASE is a command
// that asks for an address anew, for a device or, with "other" or "pc" as its
// last word, for another one or the computer. It prints "ADDRESS GATEWAY DNS".
// OPENWRT_NAMES asks the router for a name, from the device. OPENWRT_PC is the hardware address of the computer.
func TestOpenWrtThrough(t *testing.T) {
	host, lease := os.Getenv("OPENWRT_LAB"), os.Getenv("OPENWRT_LEASE")
	if host == "" || lease == "" {
		t.Skip("OPENWRT_LAB or OPENWRT_LEASE is not set")
	}
	ask := func(who string) string {
		out, _ := exec.Command("sh", "-c", lease+" "+who).CombinedOutput()
		return strings.TrimSpace(string(out))
	}
	online := func() bool { return exec.Command("sh", "-c", os.Getenv("OPENWRT_PROBE")).Run() == nil }
	// Another name server than the one from the DHCP server.
	named := func() bool {
		return exec.Command("sh", "-c", os.Getenv("OPENWRT_NAMES")).Run() == nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	x, err := Open(ctx, &Login{Kind: "openwrt", Host: host, Password: os.Getenv("OPENWRT_PASSWORD")})
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	r := x.(Gateway)
	if err := r.Back(ctx); err != nil {
		t.Fatal(err)
	}
	files := func() string {
		s, err := x.(*openwrt).run("cat "+wrtNames+"; ls "+wrtHome+" "+wrtHomeIn+" 2>/dev/null; true", "")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := files()
	is := func(when, who, want string) {
		t.Helper()
		got := ""
		for range 5 { // the DHCP server has just started again
			if got = ask(who); strings.HasSuffix(got, want) {
				t.Logf("%s, %s: %s", when, who, got)
				return
			}
			time.Sleep(time.Second)
		}
		t.Errorf("%s, %s: %q, want %q", when, who, got, want)
	}
	usual := host + " " + host
	is("at first", "", usual)
	if !named() {
		t.Error("the router tells no names at first")
	}
	pc := strings.Fields(ask("pc"))[0]
	th := Through{MAC: os.Getenv("OPENWRT_PC"), IP: netip.MustParseAddr(pc), DNS: netip.MustParseAddr("9.9.9.9"), Devices: []string{MAC(os.Getenv("OPENWRT_CLIENT"))}}
	ours := pc + " 9.9.9.9"

	if err := r.Send(ctx, th, 12*time.Second); err != nil {
		t.Fatal(err)
	}
	if online() {
		t.Error("the device goes past the computer until it connects anew")
	}
	is("one device", "", ours)
	if named() {
		t.Error("the router tells the device names")
	}
	is("one device", "other", usual)
	is("one device", "pc", pc+" "+usual)
	if got, err := r.Sent(ctx); err != nil || got == nil || got.IP != th.IP || !slices.Equal(got.Devices, th.Devices) {
		t.Errorf("%+v, %v", got, err)
	}
	time.Sleep(13 * time.Second)
	if err := r.Keep(ctx); err == nil {
		t.Error("kept after the trial")
	}
	if s := files(); s != before {
		t.Errorf("left after the trial:\n%s", s)
	}
	is("after the trial", "", usual)
	if !online() {
		t.Error("no internet after the trial")
	}

	th.Devices = nil
	if err := r.Send(ctx, th, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := r.Keep(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(6 * time.Second)
	is("all", "", ours)
	is("all", "other", ours)
	is("all", "pc", pc+" "+usual)
	th.Except = []string{MAC(os.Getenv("OPENWRT_CLIENT"))}
	if err := r.Send(ctx, th, time.Minute); err != nil {
		t.Fatal(err)
	}
	is("all but one", "", usual)
	is("all but one", "other", ours)
	if !online() {
		t.Error("the one without the VPN is offline")
	}
	bad := th
	bad.Devices = []string{"02:00:00:00:00:0a\nx"}
	if err := r.Send(ctx, bad, time.Second); err != errThrough {
		t.Errorf("a bad address: %v", err)
	}
	if err := r.Back(ctx); err != nil {
		t.Fatal(err)
	}
	is("back", "", usual)
	is("back", "other", usual)
	if s := files(); s != before {
		t.Errorf("left at the end:\n%s", s)
	}
	if got, err := r.Sent(ctx); got != nil || err != nil {
		t.Errorf("%+v, %v", got, err)
	}
}
