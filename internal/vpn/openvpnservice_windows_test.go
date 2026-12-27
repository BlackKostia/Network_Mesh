package vpn

import (
	"net"
	"testing"

	"golang.org/x/sys/windows"
)

func TestIsEngine(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	me := windows.GetCurrentProcessId()
	check := func(when string) {
		t.Helper()
		if !isEngine(c, me) || isEngine(c, me+4) {
			t.Error(when)
		}
	}
	check("before it is accepted")
	there, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer there.Close()
	check("after it is accepted")
}
