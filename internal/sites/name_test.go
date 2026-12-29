package sites

import (
	"crypto/tls"
	"encoding/hex"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"WWW.YouTube.com.": "youtube.com", "uk.wikipedia.org": "uk.wikipedia.org", "192.168.1.1": "", "printer": "", "nas.lan": "",
		"_dns.resolver.arpa": "", "4.3.2.1.in-addr.arpa": "", "a..b": "", "<b>.com": "", "use-application-dns.net": "", "cloudflare-ech.com": "", "": "", ".": "",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func question(t *testing.T, name string, kind dnsmessage.Type, answer bool) []byte {
	m := dnsmessage.Message{Header: dnsmessage.Header{ID: 7, RecursionDesired: true, Response: answer},
		Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name), Type: kind, Class: dnsmessage.ClassINET}}}
	b, err := m.Pack()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestQuestion(t *testing.T) {
	b := question(t, "www.youtube.com.", dnsmessage.TypeA, false)
	if got := Question(b); got != "youtube.com" {
		t.Error(got)
	}
	for i := range b { // a packet that is cut off
		if got := Question(b[:i]); got != "" {
			t.Errorf("%d bytes: %q", i, got)
		}
	}
	if Question(question(t, "youtube.com.", dnsmessage.TypeA, true)) != "" || Question(question(t, "youtube.com.", dnsmessage.TypeTXT, false)) != "" {
		t.Error("an answer or another kind counts")
	}
}

// firstBytes is what Go's own client begins a connection with.
func firstBytes(t *testing.T, name string) []byte {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go tls.Client(a, &tls.Config{ServerName: name, InsecureSkipVerify: true, NextProtos: []string{strings.Repeat("x", 200)}}).Handshake()
	b.SetDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 8192)
	n, err := b.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	return buf[:n]
}

func TestTCP(t *testing.T) {
	b := firstBytes(t, "www.roblox.com")
	for _, step := range []int{1, 7, 500, len(b)} {
		var h Hello
		got, done := "", false
		for i := 0; i < len(b) && !done; i += step {
			got, done = h.TCP(b[i:min(i+step, len(b))])
		}
		if got != "roblox.com" || !done {
			t.Errorf("step %d: %q %v", step, got, done)
		}
	}
	var h Hello
	if got, done := h.TCP([]byte("GET / HTTP/1.1")); got != "" || !done {
		t.Error(got, done)
	}
	for i := range b { // nothing may make it crash
		x := append([]byte{}, b...)
		x[i] ^= 0xff
		new(Hello).TCP(x)
	}
}

// The packet and the keys are the example of RFC 9001, appendix A.
func TestQUICKeys(t *testing.T) {
	conn, _ := hex.DecodeString("8394c8f03e515708")
	k := newQUICKeys(conn)
	if got := hex.EncodeToString(k.iv); got != "fa044b2f42a3fd3b46fb255c" {
		t.Error(got)
	}
}
