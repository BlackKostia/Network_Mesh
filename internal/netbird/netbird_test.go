package netbird

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	for _, tt := range []struct {
		name, out, state, label string
		on, login               bool
	}{
		{"cloud", `{"daemonStatus":"Connected","fqdn":"pc.netbird.cloud","netbirdIp":"100.92.1.2/16","profileName":"default","management":{"url":"https://api.netbird.io:443"}}`, "Connected", "NetBird", true, false},
		{"own server", `{"daemonStatus":"Connected","fqdn":"pc.netbird.selfhosted","management":{"url":"https://nb.example.com:443"}}`, "Connected", "nb.example.com", true, false},
		{"profile", `{"daemonStatus":"Idle","fqdn":"","profileName":"Робота"}`, "Idle", "Робота", false, false},
		{"warning first", "note\n" + `{"daemonStatus":"Connecting"}`, "Connecting", "NetBird", true, false},
		{"older", `{"management":{"url":"http://10.0.0.1:80","connected":true},"fqdn":"pc.netbird.cloud"}`, "Connected", "NetBird", true, false},
		{"older and off", `{"management":{"connected":false}}`, "Idle", "NetBird", false, false},
		{"older without a sign-in", "Daemon status: NeedsLogin\n\nRun UP command to log in with SSO (interactive login):\n", "NeedsLogin", "NetBird", false, true},
		{"expired", `{"daemonStatus":"SessionExpired"}`, "SessionExpired", "NetBird", false, true},
	} {
		s, err := parse(tt.out)
		if err != nil || s.State != tt.state || s.Label() != tt.label || s.On() != tt.on || s.Login() != tt.login {
			t.Errorf("%s: %+v, %q, %v", tt.name, s, s.Label(), err)
		}
	}
	if _, err := parse("{"); err == nil {
		t.Error("took half an answer")
	}
	if s, _ := parse(`{"netbirdIp":"100.92.1.2/16","netbirdIpv6":"N/A"}`); !slices.Equal(s.IPs(), []string{"100.92.1.2"}) {
		t.Errorf("addresses: %q", s.IPs())
	}
}

func TestReason(t *testing.T) {
	if got := reason("2026-01-01 WARN x\nError: daemon up failed: no\n"); got != "daemon up failed: no" {
		t.Errorf("got %q", got)
	}
	if got := reason(" plain \n"); got != "plain" {
		t.Errorf("got %q", got)
	}
}

func TestUp(t *testing.T) {
	was, wait := run, patience
	defer func() { run, patience = was, wait }()
	patience = 5 * time.Second

	stopped := make(chan struct{}, 2)
	run = func(ctx context.Context, live io.Writer, env []string, args ...string) (string, error) {
		if args[0] == "up" {
			io.WriteString(live, "Use this URL to log in:\nhttps://example.com/device\n")
		}
		<-ctx.Done() // the browser window stays open
		stopped <- struct{}{}
		return "", ctx.Err()
	}
	start := time.Now()
	if err := Up("", ""); err != nil || time.Since(start) > 3*time.Second {
		t.Fatalf("does not leave the sign-in to the browser: %v", err)
	}
	var got string
	run = func(ctx context.Context, live io.Writer, env []string, args ...string) (string, error) {
		got = strings.Join(append(args, env...), " ")
		return "", errors.New("wrong key")
	}
	if err := Up("https://nb.example.com", "SECRET"); err == nil || err.Error() != "wrong key" {
		t.Errorf("got %v", err)
	}
	if got != "up --management-url https://nb.example.com NB_SETUP_KEY=SECRET" {
		t.Errorf("ran %q", got)
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Error("the first sign-in still waits")
	}
}
