package netsetup

import (
	"io"
	"net"
	"testing"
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
