package ovpn

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func files(m map[string]string) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		if s, ok := m[name]; ok {
			return []byte(s), nil
		}
		return nil, &MissingError{name}
	}
}

func TestPrepare(t *testing.T) {
	f, err := Prepare("\ufeffclient\r\n# a comment\r\ndev tun ; another\r\nremote vpn.example 1194 udp\r\nca \"my ca.crt\"\r\ncert C:\\\\keys\\\\me.crt\r\nkey other/me.crt\r\n"+
		"tls-auth ta.key 1\r\nauth-user-pass login.txt\r\naskpass pw\r\nscript-security 2\r\nup /etc/openvpn/update-resolv-conf\r\nplugin evil.dll\r\nmanagement 0.0.0.0 7505\r\n"+
		"setenv opt block-outside-dns\r\nsetenv opt up evil.exe\r\nsetenv FRIENDLY_NAME \"My VPN\"\r\n<connection>\r\nremote b.example\r\nup x\r\n</connection>\r\n<extra-certs>\r\n# up\r\n</extra-certs>",
		files(map[string]string{"my ca.crt": "CA", `C:\keys\me.crt`: "CERT", "other/me.crt": "KEY", "ta.key": "TA", "login.txt": "bob\r\npa ss\r\n", "pw": "secret\n"}))
	if err != nil {
		t.Fatal(err)
	}
	want := `client
dev tun
remote vpn.example 1194 udp
ca "my ca.crt"
cert me.crt
key 2-me.crt
tls-auth ta.key 1
auth-user-pass
setenv opt block-outside-dns
setenv FRIENDLY_NAME "My VPN"
<connection>
remote b.example
</connection>
<extra-certs>
# up
</extra-certs>
`
	if f.Conf != want {
		t.Errorf("got\n%s", f.Conf)
	}
	if f.Login != (Login{"bob", "pa ss", "secret"}) || string(f.Parts["2-me.crt"]) != "KEY" || len(f.Parts) != 4 {
		t.Errorf("%+v", f)
	}
	if err := f.Check(); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"up x\n", "setenv opt plugin x\n", "----up x\n", "\"up\" x\n", "<ca>\n</ca>x\nup x\n", " <ca> # x\n </ca>\nup x\n",
		"<ca>\n" + strings.Repeat("a", 255) + "</ca>\nup x\n<ca>\n</ca>\n", "route " + strings.Repeat("1", 251) + "up x\n", "client\x00\nup x\n", "\vup x\n",
		"<connection>\nup x\n</connection>\n", "key absent\n",
		"<connection>\n<tls-crypt>\n </connection>\nup x\n</tls-crypt>\n</connection>\n", "key ..\\\\x\n"} {
		x := f
		x.Conf += bad
		if x.Check() == nil {
			t.Errorf("%q passed", bad)
		}
	}
	for _, name := range []string{"../x", `..\x`, "C:x", "", ".", "x."} {
		x := f
		x.Parts = map[string][]byte{name: nil}
		if x.Check() == nil {
			t.Errorf("a part named %q passed", name)
		}
	}
}

func TestBeside(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "in")
	os.MkdirAll(filepath.Join(dir, "keys"), 0o700)
	for name, text := range map[string]string{"in/ca.crt": "CA", "in/keys/me.key": "KEY", "secret.txt": "S"} {
		if err := os.WriteFile(filepath.Join(top, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	os.Symlink(filepath.Join(top, "secret.txt"), filepath.Join(dir, "link")) // Windows may not allow it
	read := Beside(dir)
	for name, want := range map[string]string{"ca.crt": "CA", `keys\me.key`: "KEY", "keys/me.key": "KEY", `C:\Users\x\ca.crt`: "CA", "/etc/openvpn/ca.crt": "CA", "other/ca.crt": "CA"} {
		if b, err := read(name); err != nil || string(b) != want {
			t.Errorf("%s: %q %v", name, b, err)
		}
	}
	for _, name := range []string{"../secret.txt", filepath.Join(top, "secret.txt"), `\\server\share\x`, `\\server\share`, `\\.\pipe\x`, "C:secret.txt", "ca.crt:x", "link", "..", ".", "/", ""} {
		if b, err := read(name); err == nil {
			t.Errorf("%s: %q", name, b)
		}
	}
}

func TestPartNames(t *testing.T) {
	f, err := Prepare("remote a\nca VERSION.DLL\ncert me.crt\n", files(map[string]string{"VERSION.DLL": "x", "me.crt": "y"}))
	if err != nil || f.Parts["VERSION.DLL.pem"] == nil || f.Parts["me.crt"] == nil || f.Check() != nil {
		t.Errorf("%+v %v %v", f, err, f.Check())
	}
	f = Files{Conf: "remote a\nca x.dll\n", Parts: map[string][]byte{"x.dll": nil}}
	if f.Check() == nil {
		t.Error("a library passed")
	}
	f = Files{Conf: "remote a\n", Parts: map[string][]byte{"x.dll": nil}}
	if f.Check() == nil {
		t.Error("a library that nothing names passed")
	}
}

func TestPrepareInline(t *testing.T) {
	f, err := Prepare("client\nremote a.example\n<auth-user-pass>\nbob\npw\n</auth-user-pass>\nverb 3\n", files(nil))
	if err != nil || f.Conf != "client\nremote a.example\nauth-user-pass\n" || f.Login.Password != "pw" {
		t.Errorf("%+v %v", f, err)
	}
	f, err = Prepare("remote a.example\nifconfig 10.0.0.1 10.0.0.2\n<secret>\nx\n</secret>\n", files(nil))
	if err != nil || !strings.HasSuffix(f.Conf, "allow-deprecated-insecure-static-crypto\n") || f.Check() != nil {
		t.Errorf("%+v %v %v", f, err, f.Check())
	}
}

func TestPrepareRefuses(t *testing.T) {
	var missing *MissingError
	if _, err := Prepare("remote a\nca ca.crt\n", files(nil)); !errors.As(err, &missing) || missing.Name != "ca.crt" {
		t.Error(err)
	}
	for text, want := range map[string]error{
		"server 10.0.0.0 255.0.0.0\nca [inline]\n": ErrServer, "hello\n": ErrNotOpenVPN, "remote a\n<ca>\n": ErrNotOpenVPN,
		"remote a\ncryptoapicert \"SUBJ:x\"\n": ErrStore, "remote a\npkcs11-id x\n": ErrStore,
	} {
		if _, err := Prepare(text, files(nil)); !errors.Is(err, want) {
			t.Errorf("%q: %v", text, err)
		}
	}
}

func TestWords(t *testing.T) {
	for l, want := range map[string][]string{
		`a "b c"d 'e\f' g\ h`: {"a", "b c", "d", `e\f`, "g h"}, `C:\keys\a "C:\\b"`: {`C:\keys\a`, `C:\b`}, `a#b #c`: {"a#b"}, `\#a`: {`\#a`}, `a "" ;`: {"a", ""},
	} {
		if got := Words(l); !slices.Equal(got, want) {
			t.Errorf("%s: %q", l, got)
		}
	}
}

func TestUnknown(t *testing.T) {
	var unknown *UnknownError
	if _, err := Prepare("remote a\nfoo x\n", files(nil)); !errors.As(err, &unknown) || unknown.Name != "foo" {
		t.Error(err)
	}
	if _, err := Prepare("remote a\nignore-unknown-option foo\nfoo x\nsetenv opt bar\n", files(nil)); err != nil {
		t.Error(err)
	}
}

func TestOld(t *testing.T) {
	for conf, want := range map[string][]string{
		"remote a\ncipher AES-128-CBC\n": {"data-ciphers AES-256-GCM:AES-128-GCM:CHACHA20-POLY1305:AES-128-CBC:AES-256-CBC", "data-ciphers-fallback AES-128-CBC"},
		"remote a\n":                     {`providers "C:\\a b\\legacy.dll" default`, "data-ciphers AES-256-GCM:AES-128-GCM:CHACHA20-POLY1305:BF-CBC:AES-256-CBC:AES-128-CBC", "data-ciphers-fallback BF-CBC"},
		"cipher AES-256-CBC\ndata-ciphers AES-256-GCM:aes-256-cbc\n": {"data-ciphers AES-256-GCM:aes-256-cbc:AES-128-CBC", "data-ciphers-fallback AES-256-CBC"},
	} {
		got := strings.Split(strings.TrimSpace(strings.TrimPrefix(Old(conf, `C:\a b\legacy.dll`), conf)), "\n")
		if !slices.Equal(got, want) {
			t.Errorf("%q: %q", conf, got)
		}
	}
	if s := "data-ciphers-fallback X\n"; Old(s, "") != s {
		t.Error("changed")
	}
}

func FuzzPrepare(f *testing.F) {
	f.Add("client\nremote a \"b\\\\\" 'c'\n<ca>\n</ca>\n")
	f.Fuzz(func(t *testing.T, text string) {
		x, err := Prepare(text, func(string) ([]byte, error) { return nil, os.ErrNotExist })
		if err == nil && x.Check() != nil {
			t.Errorf("%q\n%q\n%v", text, x.Conf, x.Check())
		}
	})
}

func TestTaken(t *testing.T) {
	const opened = "2026-12-28 16:44:58 ovpn-dco device [OpenVPN Data Channel Offload] opened\r\n"
	const v4, v6 = "2026-12-28 16:44:58 INET address service: add 10.8.0.2/24\r\n", "2026-12-28 16:44:58 INET6 address service: add fd00:8::2/64\r\n"
	const failed = "2026-12-28 16:44:58 TUN: adding address failed using service: The object already exists.   [status=5010 if_index=23]\r\n"
	const rest = "2026-12-28 16:44:58 IPv4 MTU set to 1500 on interface 23 using service\r\n"
	a4, a6 := Address{"10.8.0.2", 23}, Address{"fd00:8::2", 23}
	for name, tt := range map[string]struct {
		log  string
		want []Address
	}{
		"none":              {opened + v4 + rest + v6 + rest, nil},
		"IPv4":              {opened + v4 + failed + rest + v6 + rest, []Address{a4}},
		"IPv6":              {opened + v4 + rest + v6 + failed + rest, []Address{a6}},
		"both":              {opened + v4 + failed + rest + v6 + failed + rest, []Address{a4, a6}},
		"an earlier engine": {opened + v4 + failed + rest + opened + v4 + rest, nil},
		"only the last one": {opened + v4 + rest + opened + v4 + failed + rest, []Address{a4}},
	} {
		if got := Taken(tt.log); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %v", name, got)
		}
	}
}
