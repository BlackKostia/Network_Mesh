// Package ovpn prepares the files of OpenVPN connections and talks to OpenVPN's
// own engine while it runs, in the place of OpenVPN's window.
package ovpn

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Files is a connection, ready for the engine.
type Files struct {
	Conf string `json:"conf"`
	// Parts are the files that Conf refers to, by their names in its folder.
	Parts map[string][]byte `json:"parts,omitempty"`
	Login Login             `json:"login"`
}

// Login is what the user would have to enter.
type Login struct {
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
	Key      string `json:"key,omitempty"` // the password of the private key
}

var (
	// ErrServer means that the file is for the server's side.
	ErrServer = errors.New("this file is for an OpenVPN server")
	// ErrNotOpenVPN means that no server is in the file.
	ErrNotOpenVPN = errors.New("this is not a file of an OpenVPN connection")
	// ErrStore means that the key is on a card or in the user's certificates,
	// which a service cannot reach.
	ErrStore = errors.New("the key is outside of the file")
)

// UnknownError names a directive that OpenVPN does not have, or does not have
// any more.
type UnknownError struct{ Name string }

func (e *UnknownError) Error() string { return "OpenVPN does not know " + e.Name }

// MissingError names a file that the connection needs.
type MissingError struct{ Name string }

func (e *MissingError) Error() string { return "the file " + e.Name + " is missing" }

// Words splits a line as OpenVPN does: with quotes, backslashes and comments.
// It has to agree with OpenVPN byte for byte, because Check relies on it. Only
// a backslash before a letter, as in C:\keys, is an error for OpenVPN and stays
// a backslash here.
func Words(line string) (out []string) {
	const (
		between = iota
		plain
		quoted
	)
	var cur []byte
	var quote byte
	state, escaped := between, false
	line += "\n"
	for i := range len(line) {
		c := line[i]
		space := c == ' ' || c >= '\t' && c <= '\r' || c == 0
		if !escaped && c == '\\' && (state != quoted || quote != '\'') {
			escaped = true
			continue
		}
		if escaped && c != '\\' && c != '"' && !space {
			cur = append(cur, '\\')
			if state == between {
				state = plain
			}
		}
		done := false
		switch state {
		case between:
			switch {
			case space:
			case c == '#' || c == ';':
				return out
			case !escaped && (c == '"' || c == '\''):
				state, quote = quoted, c
			default:
				state, cur = plain, append(cur, c)
			}
		case plain:
			if done = !escaped && space; !done {
				cur = append(cur, c)
			}
		case quoted:
			if done = c == quote && !escaped; !done {
				cur = append(cur, c)
			}
		}
		if done {
			out = append(out, string(cur))
			state, cur = between, cur[:0]
		}
		escaped = false
	}
	if state != between {
		out = append(out, strings.TrimSuffix(string(cur), "\n"))
	}
	return out
}

func quoted(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\v\f\r\\\"'#;") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func line(w []string) string {
	out := make([]string, len(w))
	for i := range w {
		out[i] = quoted(w[i])
	}
	return strings.Join(out, " ") + "\n"
}

// allowed are the directives for the client's side that only say how to
// connect. No other one gets through.
var allowed = strings.Fields(`
	allow-compression allow-deprecated-insecure-static-crypto allow-pull-fqdn allow-recursive-routing auth auth-nocache auth-token auth-token-user
	bind block-ipv6 block-outside-dns cipher client client-nat comp-lzo comp-noadapt compat-mode compress connect-retry connect-retry-max
	connect-timeout data-ciphers data-ciphers-fallback dev dev-type dhcp-option disable-dco disable-occ dns ecdh-curve explicit-exit-notify
	fast-io float fragment hand-window http-proxy-option http-proxy-retry http-proxy-timeout ifconfig ifconfig-ipv6 ifconfig-nowarn
	ignore-unknown-option inactive ip-win32 keepalive key-derivation key-direction keysize link-mtu lladdr local lport max-packet-size mode mssfix
	mtu-disc mtu-test multihome mute mute-replay-warnings ncp-ciphers nobind no-replay ns-cert-type opt-verify override-username passtos
	peer-fingerprint persist-key persist-local-ip persist-remote-ip persist-tun ping ping-exit ping-restart ping-timer-rem port preresolve
	proto proto-force pull pull-filter push-peer-info rcvbuf redirect-gateway redirect-private register-dns remote remote-cert-eku
	remote-cert-ku remote-cert-tls remote-random remote-random-hostname reneg-bytes reneg-pkts reneg-sec replay-window resolv-retry route
	route-delay route-gateway route-ipv6 route-ipv6-gateway route-metric route-nopull rport server-poll-timeout session-timeout setenv setenv-safe
	shaper single-session sndbuf socket-flags socks-proxy-retry static-challenge tap-sleep tcp-nodelay tcp-queue-limit tls-cert-profile
	tls-cipher tls-ciphersuites tls-client tls-exit tls-groups tls-server tls-timeout tls-version-max tls-version-min topology tran-window
	tun-ipv6 tun-mtu tun-mtu-extra tun-mtu-max txqueuelen verify-hash verify-x509-name x509-track`)

// dropped are directives that run programs, load libraries, write files or
// belong to whoever starts the engine. Files from the internet have them for
// other systems as a rule, and nobody expects a network to run anything.
var dropped = strings.Fields(`
	up down up-restart up-delay down-pre route-up route-pre-down ipchange tls-verify tls-crypt-v2-verify tls-export-cert auth-user-pass-verify
	dns-updown script-security plugin engine providers log log-append syslog daemon status status-version writepid suppress-timestamps
	machine-readable-output errors-to-stderr echo parameter cd chroot tmp-dir user group setcon nice mlock iproute service win-sys route-method
	route-noexec ifconfig-noexec pause-exit show-net-up dev-node windows-driver verb auth-retry remap-usr1 msg-channel replay-persist mark bind-dev
	route-table max-routes dhcp-release dhcp-renew dhcp-pre-release allow-nonadmin tun-mtu-dynamic gremlin prng use-prediction-resistance
	http-proxy-override connection bcast-buffers hash-size max-clients push`)

// withFile are the directives whose word at that place names a file.
var withFile = map[string]int{
	"ca": 1, "cert": 1, "key": 1, "extra-certs": 1, "pkcs12": 1, "tls-auth": 1, "tls-crypt": 1, "tls-crypt-v2": 1,
	"secret": 1, "crl-verify": 1, "dh": 1, "auth-user-pass": 1, "askpass": 1, "http-proxy-user-pass": 1,
	"http-proxy": 3, "socks-proxy": 3,
}

// blocks are the directives whose file may stand in the text itself.
var blocks = []string{
	"ca", "cert", "key", "extra-certs", "pkcs12", "tls-auth", "tls-crypt", "tls-crypt-v2", "secret", "crl-verify", "dh",
	"auth-user-pass", "http-proxy-user-pass", "peer-fingerprint", "verify-hash", "connection",
}

// OpenVPN cuts longer lines and reads the rest as a line of its own.
const longest = 250

// Prepare takes a file as a provider gives it, and read, which opens the files
// next to it. The result needs nothing else and runs nothing.
func Prepare(text string, read func(name string) ([]byte, error)) (Files, error) {
	if strings.ContainsAny(text, "\x00\x1a") { // where C and Windows stop reading
		return Files{}, ErrNotOpenVPN
	}
	p := preparer{read: read, out: Files{Parts: map[string][]byte{}}}
	var out strings.Builder
	block, within := "", false // within <connection>
	for l := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		l = strings.TrimRight(l, "\r\n")
		if block != "" {
			t := strings.TrimLeft(l, " \t\v\f\r")
			end := strings.HasPrefix(t, "</"+block+">") // whatever follows it
			// For OpenVPN the outer block would end here.
			if within && strings.HasPrefix(t, "</connection>") {
				return Files{}, fmt.Errorf("%w: <%s>", ErrNotOpenVPN, block)
			}
			if !end && len(l) > longest && strings.Contains(l, "</") {
				return Files{}, fmt.Errorf("%w: <%s>", ErrNotOpenVPN, block)
			}
			if end {
				l, block = "</"+block+">", ""
			}
			if p.hidden {
				p.inline(l, end)
			} else {
				out.WriteString(l + "\n")
			}
			continue
		}
		w := Words(l)
		if len(w) == 0 {
			continue
		}
		if w[0] = strings.TrimPrefix(w[0], "--"); within && strings.HasPrefix(w[0], "</connection>") {
			within = false
			out.WriteString("</connection>\n")
			continue
		}
		if name, ok := strings.CutPrefix(w[0], "<"); ok && len(w) == 1 && strings.HasSuffix(name, ">") {
			name = strings.TrimSuffix(name, ">")
			if !slices.Contains(blocks, name) || within && name == "connection" {
				return Files{}, fmt.Errorf("%w: <%s>", ErrNotOpenVPN, name)
			}
			if name == "connection" {
				within = true
			} else {
				block = name
			}
			if p.hidden = name == "auth-user-pass"; p.hidden {
				p.typed = nil
				out.WriteString("auth-user-pass\n")
				continue
			}
			p.static = p.static || name == "secret"
			out.WriteString("<" + name + ">\n")
			continue
		}
		w, err := p.directive(w)
		if err != nil {
			return Files{}, err
		}
		if len(w) > 0 {
			l := line(w)
			if len(l) > longest || len(w) > 16 {
				return Files{}, fmt.Errorf("%w: %s", ErrNotOpenVPN, w[0])
			}
			out.WriteString(l)
		}
	}
	if within {
		block = "connection"
	}
	switch {
	case block != "":
		return Files{}, fmt.Errorf("%w: <%s>", ErrNotOpenVPN, block)
	case p.server:
		return Files{}, ErrServer
	case !p.remote:
		return Files{}, ErrNotOpenVPN
	case p.unknown != nil:
		return Files{}, p.unknown
	}
	if p.static {
		// The engine still has this old way without certificates, but only on request.
		out.WriteString("allow-deprecated-insecure-static-crypto\n")
	}
	p.out.Conf = out.String()
	return p.out, nil
}

type preparer struct {
	read                   func(string) ([]byte, error)
	out                    Files
	remote, server, static bool
	hidden                 bool // the lines of this block are not written
	typed                  []string
	ignored                []string
	unknown                *UnknownError
}

func (p *preparer) inline(l string, end bool) {
	if !end {
		p.typed = append(p.typed, l)
	} else if len(p.typed) > 1 {
		p.out.Login.User, p.out.Login.Password = p.typed[0], p.typed[1]
	}
}

func (p *preparer) directive(w []string) ([]string, error) {
	if w[0] == "setenv" && len(w) > 2 && w[1] == "opt" { // for versions that know what follows
		w[2] = strings.TrimPrefix(w[2], "--")
		unknown := p.unknown
		rest, err := p.directive(w[2:])
		p.unknown = unknown
		if err != nil || len(rest) == 0 {
			return nil, err
		}
		return append([]string{"setenv", "opt"}, rest...), nil
	}
	switch w[0] {
	case "remote":
		p.remote = true
	case "server", "server-bridge", "server-ipv6":
		p.server = true
	case "mode":
		p.server = p.server || len(w) > 1 && w[1] == "server"
	case "secret":
		p.static = true
	case "cryptoapicert":
		return nil, ErrStore
	case "config":
		return nil, fmt.Errorf("%w: config", ErrNotOpenVPN)
	case "capath":
		return nil, &MissingError{strings.Join(w[1:], " ")}
	case "ignore-unknown-option":
		p.ignored = append(p.ignored, w[1:]...)
	}
	if strings.HasPrefix(w[0], "pkcs11-") {
		return nil, ErrStore
	}
	if slices.Contains(dropped, w[0]) || strings.HasPrefix(w[0], "management") {
		return nil, nil
	}
	at, ok := withFile[w[0]]
	if !ok && !slices.Contains(allowed, w[0]) {
		if slices.Contains(p.ignored, w[0]) {
			return nil, nil
		}
		if p.unknown == nil {
			p.unknown = &UnknownError{w[0]}
		}
		return nil, nil
	}
	if !ok || len(w) <= at || w[at] == "[inline]" || w[0] == "http-proxy" && slices.Contains([]string{"auto", "auto-nct", "stdin"}, w[at]) || w[0] == "socks-proxy" && w[at] == "stdin" || w[0] == "dh" && w[at] == "none" {
		return w, nil
	}
	if w[0] == "crl-verify" && len(w) > 2 && w[2] == "dir" {
		return nil, nil // a folder full of files, which only servers have
	}
	b, err := p.read(w[at])
	if err != nil {
		return nil, err
	}
	switch w[0] {
	case "auth-user-pass", "askpass":
		l := strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n")
		if w[0] == "askpass" {
			p.out.Login.Key = l[0]
			return nil, nil
		}
		if p.out.Login.User = l[0]; len(l) > 1 {
			p.out.Login.Password = l[1]
		}
		return []string{"auth-user-pass"}, nil
	}
	w[at] = p.part(w[at], b)
	return w, nil
}

// usual are the endings of files that belong to a connection.
var usual = []string{"", ".crt", ".pem", ".key", ".cer", ".der", ".ca", ".p12", ".pfx", ".crl", ".txt", ".conf"}

func isUsual(name string) bool { return slices.Contains(usual, strings.ToLower(filepath.Ext(name))) }

// part gives a file a name in the folder of the connection. Files from several
// folders may have the same one. The engine works in that folder, so nothing in
// it may look like a program or a library.
func (p *preparer) part(name string, b []byte) string {
	name = filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	if !isUsual(name) {
		name += ".pem"
	}
	for i, try := 2, name; ; i++ {
		if had, ok := p.out.Parts[try]; !ok || bytes.Equal(had, b) {
			p.out.Parts[try] = b
			return try
		}
		try = fmt.Sprintf("%d-%s", i, name)
	}
}

// Beside returns a reader for Prepare that only opens files in a folder and in
// those below it. Whoever wrote the .ovpn file does not choose what else is read.
// A full path often is that of another computer, so its file may lie here too.
func Beside(dir string) func(name string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		name = strings.ReplaceAll(name, `\`, "/")
		base := path.Base(name)
		missing := &MissingError{base}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		for _, try := range []string{name, base} {
			if !filepath.IsLocal(try) || strings.Contains(try, ":") || !Plain(base) {
				continue
			}
			b, err := root.ReadFile(filepath.FromSlash(try))
			if !errors.Is(err, os.ErrNotExist) {
				return b, err
			}
		}
		return nil, missing
	}
}

// Check makes sure that a file is the result of Prepare. The administrator's
// part does not rely on whoever sends it.
func (f Files) Check() error {
	again, err := Prepare(f.Conf, func(name string) ([]byte, error) {
		b, ok := f.Parts[name]
		if !ok || !Plain(name) {
			return nil, &MissingError{name}
		}
		return b, nil
	})
	if err != nil {
		return err
	}
	for name := range f.Parts {
		if !Plain(name) || !isUsual(name) {
			return fmt.Errorf("%w: %s", ErrNotOpenVPN, name)
		}
	}
	// Prepare adds one line at the end each time.
	const old = "allow-deprecated-insecure-static-crypto\n"
	if strings.TrimSuffix(again.Conf, old) != f.Conf && again.Conf != f.Conf {
		return ErrNotOpenVPN
	}
	return nil
}

// Plain reports whether a name is that of a file in the same folder.
func Plain(name string) bool {
	return name != "" && filepath.IsLocal(name) && !strings.ContainsAny(name, "/\\:*?\"<>|\x00") && strings.Trim(name, ". ") == name
}

// Old returns a second file for servers that are too old to agree on a cipher.
// The engine then uses the one that the file names, or the one of their time.
// It is not the first choice, because it shuts out the fast driver. modules is
// the path of the engine's library with the oldest ciphers.
func Old(conf, modules string) string {
	cipher, ciphers := "BF-CBC", ""
	for l := range strings.Lines(conf) {
		switch w := Words(l); {
		case len(w) < 2:
		case w[0] == "cipher":
			cipher = w[1]
		case w[0] == "data-ciphers" || w[0] == "ncp-ciphers":
			ciphers = w[1]
		case w[0] == "data-ciphers-fallback":
			return conf // whoever wrote it knows
		}
	}
	add := ""
	if up := strings.ToUpper(cipher); !strings.HasPrefix(up, "AES-") && !strings.HasPrefix(up, "CHACHA20") && !strings.HasPrefix(up, "CAMELLIA") && modules != "" {
		add = line([]string{"providers", modules, "default"})
	}
	if ciphers == "" {
		ciphers = "AES-256-GCM:AES-128-GCM:CHACHA20-POLY1305"
	}
	for _, more := range []string{cipher, "AES-256-CBC", "AES-128-CBC"} {
		if !slices.ContainsFunc(strings.Split(ciphers, ":"), func(c string) bool { return strings.EqualFold(c, more) }) && len(ciphers)+len(more) < 126 {
			ciphers += ":" + more
		}
	}
	return conf + add + line([]string{"data-ciphers", ciphers}) + line([]string{"data-ciphers-fallback", cipher})
}

var openedRE = regexp.MustCompile(`device \[([^\]\r\n]+)\] opened`)

// Device finds the adapter that the engine has opened last, by its log.
func Device(log string) string {
	if all := openedRE.FindAllStringSubmatch(log, -1); len(all) > 0 {
		return all[len(all)-1][1]
	}
	return ""
}

// TooOld reports whether the log says that the server cannot agree on a cipher,
// see Old.
func TooOld(log string) bool {
	return strings.Contains(log, "failed to negotiate cipher with server") || strings.Contains(log, "Data channel cipher negotiation failed")
}

// Address is one that Windows did not give to the adapter with this index,
// because it is there already.
type Address struct {
	IP    string
	Index int
}

var takenRE = regexp.MustCompile(`\[status=5010 if_index=(\d+)\]`)

// Taken finds such addresses, of IPv4 and IPv6. The log holds earlier engines
// too, and only what the last one says counts.
func Taken(log string) (out []Address) {
	if all := openedRE.FindAllStringIndex(log, -1); len(all) > 0 {
		log = log[all[len(all)-1][1]:]
	}
	// Each part begins with the address and holds what became of it.
	for _, part := range strings.Split(log, " address service: add ")[1:] {
		ip, _, _ := strings.Cut(part, "/")
		if m := takenRE.FindStringSubmatch(part); m != nil {
			index, _ := strconv.Atoi(m[1])
			out = append(out, Address{ip, index})
		}
	}
	return out
}

// NoDriver reports whether an engine has ended because it found no adapter or
// no driver for one.
func NoDriver(why string) bool {
	return strings.Contains(why, "driver is missing") || strings.Contains(why, "adapters on this system") || strings.Contains(why, "Cannot allocate TUN/TAP dev")
}

var stampRE = regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d (us=\d+ )?`)

// Reason finds in the log why the engine has ended.
func Reason(log string) string {
	last := ""
	for l := range strings.Lines(log) {
		l = strings.TrimSpace(stampRE.ReplaceAllString(l, ""))
		low := strings.ToLower(l)
		if strings.HasPrefix(l, "MANAGEMENT") || strings.HasPrefix(l, "Exiting due to") || strings.HasPrefix(low, "warning") || strings.HasPrefix(low, "note") {
			continue
		}
		for _, w := range []string{"error", "cannot", "failed", "unrecognized", "auth_failed"} {
			if strings.Contains(low, w) {
				last = l
				break
			}
		}
	}
	return last
}
