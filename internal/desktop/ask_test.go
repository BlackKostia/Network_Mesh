package desktop

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestAnswers(t *testing.T) {
	for _, c := range []struct {
		name, reply string
		want        bool
	}{
		{"desktop", "\x03\x00\x00\x13\x0e\xd0\x00\x00\x12\x34\x00\x02\x1f\x08\x00\x08\x00\x00\x00", true},
		{"ssh", "SSH-2.0-OpenSSH_9.6\r\n", false}, {"closed", "", false},
	} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			if c2, err := ln.Accept(); err == nil {
				c2.Read(make([]byte, 64))
				c2.Write([]byte(c.reply))
				c2.Close()
			}
		}()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		if got := Answers(ctx, ln.Addr().String()); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
		cancel()
		ln.Close()
		if Answers(t.Context(), ln.Addr().String()) {
			t.Error("a closed port answers")
		}
	}
}
