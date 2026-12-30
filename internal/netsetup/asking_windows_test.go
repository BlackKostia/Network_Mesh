package netsetup

import (
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"network-mesh/internal/steer"
)

// lead also looks after the routes, so an app that takes nothing must not stop it.
func TestTellNeverWaits(t *testing.T) {
	stuck, sent := make(chan struct{}), make(chan []byte, 10)
	n := newNaming(func(b []byte) { sent <- b; <-stuck })
	done := make(chan struct{})
	go func() {
		for _, s := range []string{"1", "2", "3", "4"} {
			n.tell(s)
			time.Sleep(20 * time.Millisecond)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("it waits")
	}
	n.close()
	close(stuck)
	<-sent
	if b := <-sent; string(b) != string(askingMessage{State: "4"}.pack()) {
		t.Errorf("%q", b)
	}
}

func TestUnknownOrigin(t *testing.T) {
	sent := 0
	n := newNaming(func([]byte) { sent++ })
	defer n.close()
	q, _ := (&dnsmessage.Message{Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("a.com."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}).Pack()
	for range blind {
		if out := n.ask(q, false, func(string) ([]steer.Question, bool) { return nil, false }); out != nil {
			t.Error("answered")
		}
	}
	if sent != 0 || n.blinded() {
		t.Error("one bad moment counts as broken", sent)
	}
	n.since = n.since.Add(-2 * blindFor)
	if !n.blinded() {
		t.Error("it does not count as broken")
	}
	n.known(true)
	if n.blinded() {
		t.Error("it still counts as broken")
	}
}

func TestOthersEnding(t *testing.T) {
	for _, x := range []string{".", ".com", "com"} {
		if why := whyNot([]string{x}); why != NamesOthers {
			t.Errorf("%s: %q", x, why)
		}
	}
	if why := whyNot([]string{".corp.com", ".ts.net"}); why == NamesOthers {
		t.Error("a rule for a single domain is in the way")
	}
}
