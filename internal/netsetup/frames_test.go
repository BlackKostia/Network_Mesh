package netsetup

import (
	"bytes"
	"net"
	"testing"
)

func TestFrames(t *testing.T) {
	x, y := net.Pipe()
	a, b := newFrames(x), newFrames(y)
	packets := [][]byte{{1}, bytes.Repeat([]byte{7}, 1500), {}, {2, 3}}
	go func() {
		for _, p := range packets {
			a.Write(p)
		}
		a.Close()
	}()
	buf := make([]byte, 1000) // too small for the second one
	for _, want := range packets {
		n, err := b.Read(buf)
		if err != nil || !bytes.Equal(buf[:n], want[:min(len(want), 1000)]) {
			t.Fatalf("got %d bytes, %v", n, err)
		}
	}
	if _, err := b.Read(buf); err == nil {
		t.Error("no end")
	}
}
