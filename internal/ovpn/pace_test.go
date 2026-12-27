package ovpn

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"
)

// TestPace plays an engine that loses its first question, and one that asks to
// wait before the next try.
func TestPace(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	s := NewSession(Login{}, nil)
	go s.Talk(a, "pw")
	in := bufio.NewReader(b)
	hear := func(want string, least, most time.Duration) {
		t.Helper()
		start := time.Now()
		b.SetReadDeadline(start.Add(5 * time.Second))
		l, err := in.ReadString('\n')
		if took := time.Since(start); err != nil || strings.TrimSpace(l) != want || took < least || took > most {
			t.Fatalf("%q %v after %v", l, err, took)
		}
	}
	say := func(l string) { b.Write([]byte(l + "\n")) }
	hear("pw", 0, time.Second)
	say("ENTER PASSWORD:SUCCESS: password is correct")
	hear("state on", quiet/2, time.Second)
	say("SUCCESS: ")
	hear("hold release", time.Second, 2*time.Second)
	say("SUCCESS: ")
	say(">HOLD:Waiting for hold release:2")
	hear("hold release", 1900*time.Millisecond, 3*time.Second)
	say(">HOLD:Waiting for hold release:200")
	time.AfterFunc(100*time.Millisecond, s.Reconnect) // the computer wakes up
	hear("hold release", 0, 3500*time.Millisecond)
}
