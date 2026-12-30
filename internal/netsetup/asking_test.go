package netsetup

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestAnswering(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	service, states := newFrames(b), make(chan string, 1)
	app := Answering(newFrames(a), func(q Asking) []byte { return append([]byte(q.Who[0]), q.Query...) }, func(s string) { states <- s })
	packets := make(chan byte)
	go func() {
		b := make([]byte, 1000)
		for {
			if _, err := app.Read(b); err != nil {
				return
			}
			packets <- b[0]
		}
	}()
	service.Write(askingMessage{State: NamesOn}.pack())
	if s := <-states; s != NamesOn {
		t.Error(s)
	}
	service.Write(askingMessage{Asking: Asking{ID: 7, Query: []byte("?"), Who: []string{"a"}}}.pack())
	got := make([]byte, 1000)
	n, err := service.Read(got)
	if err != nil && err != io.EOF || string(got[:n]) != "\x03"+`{"id":7,"query":null,"answer":"YT8="}` {
		t.Errorf("%q %v", got[:n], err)
	}
	service.Write([]byte{0x45, 1})
	if p := <-packets; p != 0x45 {
		t.Error(p)
	}
}

// An answer that does not fit must not look like an app that hangs.
func TestAnsweringTooLong(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	service := newFrames(b)
	app := Answering(newFrames(a), func(Asking) []byte { return make([]byte, 50000) }, nil)
	go app.Read(make([]byte, 1000))
	q, err := (&dnsmessage.Message{Header: dnsmessage.Header{ID: 9}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("a.com."), Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET}}}).Pack()
	if err != nil {
		t.Fatal(err)
	}
	service.Write(askingMessage{Asking: Asking{ID: 7, Query: q}}.pack())
	b.SetReadDeadline(time.Now().Add(5 * time.Second))
	got := make([]byte, 1000)
	n, err := service.Read(got)
	if err != nil {
		t.Fatal(err)
	}
	var m askingMessage
	var out dnsmessage.Message
	if err := errors.Join(json.Unmarshal(got[1:n], &m), out.Unpack(m.Answer)); err != nil || m.ID != 7 || out.ID != 9 || !out.Response || out.RCode != dnsmessage.RCodeServerFailure || len(out.Questions) != 1 {
		t.Errorf("%+v %+v %v", m, out, err)
	}
}
