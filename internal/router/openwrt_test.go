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
func TestOpenWrt(t *testing.T) {
	host := os.Getenv("OPENWRT_LAB")
	if host == "" {
		t.Skip("OPENWRT_LAB is not set")
	}
	online := func() bool { return exec.Command("sh", "-c", os.Getenv("OPENWRT_PROBE")).Run() == nil }
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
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
	step("on again", r.Unblock(ctx, c, ""), true)
	_, err = r.Block(ctx, c, time.Now().Add(15*time.Second))
	step("for 15 seconds", err, false)
	time.Sleep(16 * time.Second)
	step("by itself", nil, true)

	// A file that the firewall refuses must not stay.
	w := r.(*openwrt)
	if err := w.save([]wrtRule{{mac: "not an address"}}); err == nil {
		t.Fatal("a wrong rule was taken")
	}
	if s, _ := w.run("cat "+wrtFile+"; true", ""); strings.Contains(s, "not an") {
		t.Fatal("the wrong file stayed: " + s)
	}
	step("after a wrong rule", nil, true)
	step("nothing left", r.Unblock(ctx, c, ""), true)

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
