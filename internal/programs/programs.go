// Package programs starts programs whose connections go into one network. The
// rules are in the engine; this package prepares the program so that it cannot
// get around them, or at least gives it a proxy.
package programs

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"network-mesh/internal/command"
	"network-mesh/internal/config"
	"network-mesh/internal/engine"
)

// App is an installed program that the user can choose.
type App struct {
	Name    string `json:"name"`
	Command string `json:"command"`
	// Find has other words that people may look for, such as the name in
	// English.
	Find    string `json:"find,omitempty"`
	Browser bool   `json:"browser,omitempty"`
	icon    string // as the system names it, see Icons
}

// Options say how to start.
type Options struct {
	// Args replace the command of the rule if there are any.
	Args []string
	// Check refuses if a copy without the rule is running. Many programs would
	// then only open another window of that copy.
	Check bool
}

// browserArgs gives a browser a profile of its own. Otherwise it would only
// open a tab in the copy that runs already, outside the rule. An empty proxy
// means that the browser has a network of its own and needs none.
func browserArgs(f command.Family, profile, proxy string) ([]string, error) {
	if f == command.Other {
		return nil, nil
	}
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return nil, err
	}
	if f == command.Chromium {
		args := []string{"--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check"}
		if proxy == "" {
			return append(args, "--no-proxy-server"), nil
		}
		// Calls in a browser would otherwise look for a way past the proxy.
		return append(args, "--proxy-server=socks5://"+proxy, "--force-webrtc-ip-handling-policy=disable_non_proxied_udp"), nil
	}
	prefs := map[string]any{"network.proxy.type": 0, "browser.shell.checkDefaultBrowser": false}
	if proxy != "" {
		host, port, _ := net.SplitHostPort(proxy)
		prefs = map[string]any{
			"network.proxy.type": 1, "network.proxy.socks": host, "network.proxy.socks_port": json.RawMessage(port),
			"network.proxy.socks_version": 5, "network.proxy.socks_remote_dns": true, "network.proxy.no_proxies_on": "",
			"media.peerconnection.ice.proxy_only": true, "network.trr.mode": 5, "browser.shell.checkDefaultBrowser": false,
		}
	}
	var text strings.Builder
	keys := []string{}
	for k := range prefs {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		v, _ := json.Marshal(prefs[k])
		fmt.Fprintf(&text, "user_pref(%q, %s);\n", k, v)
	}
	if err := os.WriteFile(filepath.Join(profile, "user.js"), []byte(text.String()), 0o600); err != nil {
		return nil, err
	}
	return []string{"--no-remote", "--profile", profile}, nil
}

// proxyEnv is the environment for programs that take a proxy from it.
func proxyEnv(env []string, proxy string) []string {
	env = withoutProxy(env)
	if proxy == "" {
		return env
	}
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		env = append(env, k+"=http://"+proxy)
	}
	return append(env, "ALL_PROXY=socks5h://"+proxy, "all_proxy=socks5h://"+proxy, "NO_PROXY=localhost,127.0.0.1", "no_proxy=localhost,127.0.0.1")
}

func withoutProxy(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(s string) bool {
		k, _, _ := strings.Cut(strings.ToUpper(s), "=")
		return slices.Contains([]string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "FTP_PROXY"}, k)
	})
}

// ErrNoEngine means that Network_Mesh is not running.
var ErrNoEngine = errors.New("Network_Mesh is not running")

type link struct {
	c *net.UnixConn
	r *bufio.Reader
}

func connect(dir string) (*link, error) {
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: filepath.Join(dir, engine.SocketName), Net: "unix"})
	if err != nil {
		return nil, ErrNoEngine
	}
	return &link{c, bufio.NewReader(c)}, nil
}

func (l *link) ask(q engine.Ask) (engine.Answer, error) {
	return engine.AskLauncher(l.c, l.r, q, func(b []byte) error { _, err := l.c.Write(b); return err })
}

// report is how an error reaches the process that started this one.
type report struct {
	Error  string `json:"error"`
	Code   string `json:"code,omitempty"`
	Detail string `json:"detail,omitempty"`
}

func (r report) err() error {
	if r.Code != "" {
		return &config.Error{Code: r.Code, Detail: r.Detail}
	}
	return errors.New(cmp.Or(r.Error, "the program did not start"))
}

func reportOf(err error) report {
	r := report{Error: err.Error()}
	var ce *config.Error
	if errors.As(err, &ce) {
		r.Code, r.Detail = ce.Code, ce.Detail
	}
	return r
}

func profileDir(dir, id string) string { return filepath.Join(dir, "programs", id) }

// Forget deletes the browser profile of a rule that is gone.
func Forget(dir, id string) error {
	if !config.ValidLabel(id) {
		return nil
	}
	return os.RemoveAll(profileDir(dir, id))
}

func newLineReader(c *net.UnixConn) *bufio.Reader { return bufio.NewReader(c) }
