package engine

import (
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestMarkForeign(t *testing.T) {
	path, err := save(t.TempDir(), "setup.command", 1, strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	markForeign(path)
	b := make([]byte, 100)
	if n, err := unix.Getxattr(path, quarantine, b); err != nil || !strings.HasPrefix(string(b[:n]), "0081;") {
		t.Errorf("%q %v", b, err)
	}
}
