package router

import (
	"context"
	"os"
	"os/exec"
	"path"
	"strings"
	"testing"
	"time"
)

// TestOpenWrt runs against a real OpenWrt (22.03 or later), such as its rootfs
// in a network namespace. OPENWRT_LAB is its address, OPENWRT_CLIENT the
// hardware address of a device behind it, and OPENWRT_PROBE a command that
// succeeds while that device has internet. OPENWRT_OPEN, if set, is one that
// succeeds while any connection that the device opened before the test lives.
//
// OPENWRT_FORGE, if set, is a command that sends packets from the paused device
// in the name of a server on the internet, and succeeds if another device at
// home still reaches that server.
func TestOpenWrt(t *testing.T) {
	host := os.Getenv("OPENWRT_LAB")
	if host == "" {
		t.Skip("OPENWRT_LAB is not set")
	}
	online := func() bool { return exec.Command("sh", "-c", os.Getenv("OPENWRT_PROBE")).Run() == nil }
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	if _, err := Open(ctx, &Login{Kind: "openwrt", Host: host, Password: "wrong"}); err != ErrPassword {
		t.Fatalf("wrong password: %v", err)
	}
	l := &Login{Kind: "openwrt", Host: host, Password: os.Getenv("OPENWRT_PASSWORD")}
	r, err := Open(ctx, l)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := Open(ctx, &Login{Kind: "openwrt", Host: host, Password: l.Password, HostKey: "SHA256:other"}); err != errHostKey {
		t.Fatalf("another key: %v", err)
	}
	mac := MAC(os.Getenv("OPENWRT_CLIENT"))
	client := func() Client {
		t.Helper()
		list, err := r.Clients(ctx)
		if err != nil {
			t.Fatal(err)
		}
		c, ok := find(list, mac)
		if !ok {
			t.Fatalf("%s is not in %+v", mac, list)
		}
		return c
	}
	if !online() {
		t.Fatal("no internet at the start")
	}
	c := client()
	t.Logf("%s: %+v", r.Model(), c)
	if c.Blocked || !c.Online || c.IP == "" {
		t.Fatalf("%+v", c)
	}
	step := func(name string, err error, want bool) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if online() != want || client().Blocked == want {
			t.Fatalf("%s: internet %v, %+v", name, online(), client())
		}
	}
	_, err = r.Block(ctx, c, time.Time{})
	step("for ever", err, false)
	if open := os.Getenv("OPENWRT_OPEN"); open != "" {
		if out, err := exec.Command("sh", "-c", open).CombinedOutput(); err == nil {
			t.Fatalf("an open connection outlived the start of the pause: %s", out)
		}
	}
	w := r.(*openwrt)
	if s, _ := w.run("cat "+wrtFile, ""); strings.Contains(s, c.IP) {
		t.Fatal("the file keeps an address: " + s)
	}
	if s, _ := w.run("nft list table "+wrtTable, ""); !strings.Contains(s, c.IP) {
		t.Fatal("the address of the device is not known: " + s)
	}
	if forge := os.Getenv("OPENWRT_FORGE"); forge != "" {
		if out, err := exec.Command("sh", "-c", forge).CombinedOutput(); err != nil {
			t.Fatalf("the paused device cut others off from a server: %s", out)
		}
	}
	step("on again", r.Unblock(ctx, c, ""), true)
	_, err = r.Block(ctx, c, time.Now().Add(15*time.Second))
	step("for 15 seconds", err, false)
	time.Sleep(16 * time.Second)
	step("by itself", nil, true)

	// A file that the firewall refuses must not stay.
	if err := w.save([]wrtRule{{mac: "not an address"}}); err == nil {
		t.Fatal("a wrong rule was taken")
	}
	if s, _ := w.run("cat "+wrtFile+"; true", ""); strings.Contains(s, "not an") {
		t.Fatal("the wrong file stayed: " + s)
	}
	step("after a wrong rule", nil, true)
	step("nothing left", r.Unblock(ctx, c, ""), true)

	// Nor may one stay if a later step fails, or the pause would begin by itself.
	for _, broken := range []string{"/usr/sbin/nft", "/sbin/fw4"} {
		fail := `case "$1" in -f|reload) exit 1;; esac; exec ` + broken + `.real "$@"`
		if _, err := w.run("mv "+broken+" "+broken+".real; cat > "+broken+"; chmod +x "+broken, "#!/bin/sh\n"+fail+"\n"); err != nil {
			t.Fatal(err)
		}
		_, err = r.Block(ctx, c, time.Time{})
		if _, err := w.run("mv "+broken+".real "+broken, ""); err != nil {
			t.Fatal(err)
		}
		if err == nil {
			t.Fatalf("no error without %s", broken)
		}
		step("after a failure of "+broken, nil, true)
		if s, _ := w.run("ls "+wrtFile+" 2>/dev/null; nft list tables; true", ""); strings.Contains(s, "network") {
			t.Fatalf("%s failed and this stayed: %s", broken, s)
		}
	}

	// A pause set by 0.28 or earlier.
	_, err = w.run("mkdir -p "+path.Dir(wrtOld)+"; echo 'ether saddr "+mac+" counter drop' > "+wrtOld+"; fw4 reload", "")
	step("an old pause", err, false)
	_, err = r.Block(ctx, c, time.Time{})
	step("moved", err, false)
	if s, _ := w.run("ls "+wrtOld+" 2>/dev/null; true", ""); s != "" {
		t.Fatal("the old file stayed")
	}
	step("nothing left of it", r.Unblock(ctx, c, ""), true)
}

func TestWrtRules(t *testing.T) {
	rules := []wrtRule{{mac: phone}, {mac: tablet, until: 1700}}
	id := strings.ReplaceAll(phone, ":", "")
	text := wrtRules(rules)
	for _, want := range []string{
		"table inet network_mesh\nflush table inet network_mesh\n",
		"ether saddr " + phone + " fib saddr . iif oif exists update @v4_" + id + " { ip saddr }\n",
		"ether saddr " + phone + " fib saddr . iif oif exists update @v6_" + id + " { ip6 saddr }\n",
		"ether saddr " + tablet + " meta time < 1700 fib saddr . iif oif exists update @v4_",
		"ether saddr " + tablet + " meta time < 1700 counter drop\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	// Every address a device names itself must pass the check.
	if strings.Count(text, "update @") != strings.Count(text, "fib saddr . iif oif exists update @") {
		t.Errorf("an address is taken without a check:\n%s", text)
	}
	seen := wrtSeen(rules, "192.168.1.5 dev br-lan lladdr "+phone+" STALE\n2001:db8::5 dev br-lan lladdr "+phone+" REACHABLE\n"+
		"fe80::5 dev br-lan lladdr "+phone+" STALE\n192.168.1.7 dev br-lan lladdr 02:00:5e:00:53:77 STALE\n192.168.1.8 dev br-lan FAILED\n")
	if want := "add element inet network_mesh v4_" + id + " { 192.168.1.5 }\nadd element inet network_mesh v6_" + id + " { 2001:db8::5 }\n"; seen != want {
		t.Errorf("got  %q\nwant %q", seen, want)
	}
}
