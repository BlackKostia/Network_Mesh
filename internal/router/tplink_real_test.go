package router

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// realTPLink runs against the software of a real router. TPLINK_LAB is its
// address, TPLINK_CLIENT the hardware address of a device that got its address
// from it, and TPLINK_PROBE a command that succeeds while that device has
// internet. The firmware of TL-WR845N V4 boots in QEMU as a Malta board with a
// kernel of one's own, those of TL-WR740N V6 and TL-WR841N V11 as a big endian one.
func realTPLink(t *testing.T, kind string, left func(context.Context, Router)) {
	host := os.Getenv("TPLINK_LAB")
	if host == "" {
		t.Skip("TPLINK_LAB is not set")
	}
	ctx, mac := t.Context(), MAC(os.Getenv("TPLINK_CLIENT"))
	if k := Detect(ctx, host); k != kind {
		t.Fatalf("detected %q", k)
	}
	l := &Login{Kind: kind, Host: host, Password: os.Getenv("TPLINK_PASSWORD")}
	if _, err := Open(ctx, &Login{Kind: kind, Host: host, Password: "wrong"}); err != ErrPassword {
		t.Errorf("wrong password: %v", err)
	}
	var r Router
	open := func() {
		t.Helper()
		var err error
		if r, err = Open(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	open()
	t.Logf("%s, %s", r.Model(), l.Variant)
	blocked := func(want bool) Client {
		t.Helper()
		list, err := r.Clients(ctx)
		if err != nil {
			t.Fatal(err)
		}
		c, ok := find(list, mac)
		online := exec.Command("sh", "-c", os.Getenv("TPLINK_PROBE")).Run() == nil
		if !ok || c.Blocked != want || online == want {
			t.Fatalf("want %v: internet %v, %+v", want, online, list)
		}
		return c
	}
	c := blocked(false)
	other := Client{MAC: tablet}
	step := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := r.Block(ctx, c, time.Time{})
	step(err)
	blocked(true)
	_, err = r.Block(ctx, c, time.Time{})
	step(err)
	_, err = r.Block(ctx, other, time.Time{})
	step(err)
	r.Close()
	open()
	blocked(true)
	step(r.Unblock(ctx, c, ""))
	blocked(false)
	step(r.Unblock(ctx, other, ""))
	left(ctx, r)
	r.Close()
}

func TestRealTPCGI(t *testing.T) {
	realTPLink(t, "tpcgi", func(ctx context.Context, r Router) {
		v, err := r.(*tpCGI).access(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if v.on || slices.ContainsFunc(slices.Concat(v.rules, v.hosts), func(x tpItem) bool { return strings.HasPrefix(x.attr["ruleName"]+x.attr["entryName"], "NM") }) {
			t.Errorf("left behind: %+v", v)
		}
	})
}

func TestRealTPRpm(t *testing.T) {
	realTPLink(t, "tprpm", func(ctx context.Context, r Router) {
		v, err := r.(*tpRpm).access(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if v.on || slices.ContainsFunc(v.rules, func(x rpmRule) bool { return strings.HasPrefix(x.name, "NM") }) ||
			slices.ContainsFunc(v.hosts, func(x rpmHost) bool { return strings.HasPrefix(x.name, "NM") }) {
			t.Errorf("left behind: %+v", v)
		}
	})
}
