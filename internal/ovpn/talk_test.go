package ovpn

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// lab runs OpenVPN itself, a server and a client on one computer.
type lab struct {
	t       *testing.T
	dir     string
	port    int
	session *Session
	saved   Login
}

func freePort(t *testing.T) int {
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func newLab(t *testing.T, server string) *lab {
	if _, err := exec.LookPath("openvpn"); err != nil {
		t.Skip("no openvpn here")
	}
	if os.Getuid() != 0 {
		t.Skip("adapters need root")
	}
	t.Parallel()
	l := &lab{t: t, dir: t.TempDir(), port: freePort(t)}
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ca"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, _ := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	l.write("ca.crt", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), 0o600)
	for name, use := range map[string]x509.ExtKeyUsage{"server": x509.ExtKeyUsageServerAuth, "client": x509.ExtKeyUsageClientAuth} {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{use}}
		der, _ := x509.CreateCertificate(rand.Reader, c, ca, &k.PublicKey, caKey)
		kb, _ := x509.MarshalPKCS8PrivateKey(k)
		l.write(name+".crt", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), 0o600)
		l.write(name+".key", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb})), 0o600)
	}
	l.write("auth.sh", "#!/bin/sh\n{ read -r u; read -r p; } < $1\n[ \"$u\" = bob ] || exit 1\ncase \"$p\" in 'p\"w\\ d'|SCRV1:cCJ3XCBk:NDI=) exit 0;; esac\nexit 1\n", 0o700)
	l.write("server.conf", fmt.Sprintf("dev tun\nifconfig-noexec\nroute-noexec\nmode server\ntls-server\ntopology subnet\nifconfig 10.8.0.1 255.255.255.0\nifconfig-pool 10.8.0.2 10.8.0.99\npush \"topology subnet\"\nlocal 127.0.0.1\nport %d\ndh none\nca ca.crt\ncert server.crt\nkey server.key\nkeepalive 1 5\nscript-security 2\nverb 3\n%s", l.port, server), 0o600)
	l.start("server.conf")
	return l
}

func (l *lab) write(name, text string, mode os.FileMode) {
	if err := os.WriteFile(filepath.Join(l.dir, name), []byte(text), mode); err != nil {
		l.t.Fatal(err)
	}
}

func (l *lab) start(conf string, more ...string) (*exec.Cmd, chan struct{}) {
	c := exec.Command("openvpn", append([]string{"--config", conf}, more...)...)
	c.Dir = l.dir
	log, err := os.Create(filepath.Join(l.dir, conf+".log"))
	if err != nil {
		l.t.Fatal(err)
	}
	c.Stdout, c.Stderr = log, log
	if err := c.Start(); err != nil {
		l.t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { c.Wait(); close(done) }()
	l.t.Cleanup(func() {
		c.Process.Kill()
		<-done
		if l.t.Failed() {
			b, _ := os.ReadFile(log.Name())
			l.t.Logf("%s:\n%s", conf, b)
		}
	})
	return c, done
}

// connect runs the client again and again, as the service does.
func (l *lab) connect(known Login, client string) *Session {
	l.write("client.conf", fmt.Sprintf("client\ndev tun\nifconfig-noexec\nroute-noexec\nremote 127.0.0.1 %d\nnobind\nca ca.crt\ncert client.crt\nkey client.key\nremote-cert-tls server\nconnect-retry 1 1\nverb 3\nauth-retry interact\n%s", l.port, client), 0o600)
	l.write("pw", "manage\n", 0o600)
	s := NewSession(known, func(x Login) { l.saved = x })
	l.session = s
	stop := make(chan struct{})
	l.t.Cleanup(func() { close(stop); s.Stop() })
	go func() {
		for {
			port := freePort(l.t)
			_, done := l.start("client.conf", "--management", "127.0.0.1", fmt.Sprint(port), "pw", "--management-query-passwords", "--management-hold", "--management-signal")
			for range 100 {
				if c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
					s.Talk(c, "manage")
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			<-done
			select {
			case <-stop:
				return
			default:
				if !s.WrongKey() {
					return
				}
			}
		}
	}()
	return s
}

func (l *lab) until(what string, ok func(Status) bool) Status {
	l.t.Helper()
	for range 400 {
		if s := l.session.Status(); ok(s) {
			return s
		}
		time.Sleep(50 * time.Millisecond)
	}
	l.t.Fatalf("not %s: %+v %+v", what, l.session.Status(), l.session.Status().Question)
	return Status{}
}

func on(s Status) bool        { return s.On }
func asks(s Status) bool      { return s.Question != nil }
func asksAgain(s Status) bool { return s.Question != nil && s.Question.Wrong }

func (l *lab) answer(a Answer) {
	l.t.Helper()
	if err := l.session.Answer(a); err != nil {
		l.t.Fatal(err)
	}
}

func TestPlain(t *testing.T) {
	l := newLab(t, "")
	s := l.connect(Login{}, "")
	l.until("on", on)
	s.Reconnect() // as after the computer slept
	l.until("connecting anew", func(s Status) bool { return !s.On })
	l.until("on again", on)
	s.Stop()
	l.until("off", func(s Status) bool { return !s.On && s.Phase == "" })
}

const checks = "auth-user-pass-verify ./auth.sh via-file\n"

func TestLogin(t *testing.T) {
	l := newLab(t, checks)
	l.connect(Login{}, "auth-user-pass\n")
	if q := l.until("asking", asks).Question; q.Kind != "login" || q.Wrong || q.Code {
		t.Errorf("%+v", q)
	}
	l.answer(Answer{User: "bob", Password: "no", Remember: true})
	if q := l.until("asking again", asksAgain).Question; q.User != "bob" {
		t.Errorf("%+v", q)
	}
	if l.saved != (Login{}) {
		t.Error("a wrong password was saved")
	}
	l.answer(Answer{User: "bob", Password: `p"w\ d`, Remember: true})
	l.until("on", on)
	if l.saved != (Login{User: "bob", Password: `p"w\ d`}) || !l.session.Saved() {
		t.Errorf("%+v", l.saved)
	}
}

func TestSavedLogin(t *testing.T) {
	l := newLab(t, checks)
	l.connect(Login{User: "bob", Password: `p"w\ d`}, "auth-user-pass\n")
	if s := l.until("on or asking", func(s Status) bool { return s.On || asks(s) }); !s.On {
		t.Errorf("%+v", s.Question)
	}
}

func TestCode(t *testing.T) {
	l := newLab(t, checks)
	l.connect(Login{User: "bob", Password: `p"w\ d`}, "auth-user-pass\nstatic-challenge \"The code, please\" 1\n")
	if q := l.until("asking", asks).Question; !q.Code || !q.Saved || !q.Echo || q.Text != "The code, please" {
		t.Errorf("%+v", q)
	}
	l.answer(Answer{Code: "42"})
	l.until("on", on)
}

func TestKeyPassword(t *testing.T) {
	l := newLab(t, "")
	if out, err := exec.Command("openssl", "pkcs8", "-topk8", "-in", l.dir+"/client.key", "-out", l.dir+"/locked.key", "-passout", "pass:hunter2").CombinedOutput(); err != nil {
		t.Skipf("openssl: %v %s", err, out)
	}
	os.Rename(l.dir+"/locked.key", l.dir+"/client.key")
	l.connect(Login{}, "")
	if q := l.until("asking", asks).Question; q.Kind != "key" {
		t.Errorf("%+v", q)
	}
	l.answer(Answer{Password: "no"})
	l.until("asking again", asksAgain)
	l.answer(Answer{Password: "hunter2", Remember: true})
	l.until("on", on)
	if l.saved.Key != "hunter2" {
		t.Errorf("%+v", l.saved)
	}
}

func TestOldServer(t *testing.T) {
	l := newLab(t, "providers legacy default\ndata-ciphers BF-CBC\ncipher BF-CBC\n")
	l.connect(Login{}, "")
	l.until("refused", func(Status) bool { b, _ := os.ReadFile(l.dir + "/client.conf.log"); return TooOld(string(b)) })
	l.session.Stop()
	time.Sleep(time.Second)
	l.connect(Login{}, Old("cipher BF-CBC\n", "legacy"))
	l.until("on", on)
}
