package engine

import (
	"os"
	"strings"
	"testing"
)

func TestMarkForeign(t *testing.T) {
	path, err := save(t.TempDir(), "setup.exe", 1, strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	markForeign(path)
	if b, err := os.ReadFile(path + ":Zone.Identifier"); err != nil || !strings.Contains(string(b), "ZoneId=3") {
		t.Errorf("%q %v", b, err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "x" {
		t.Errorf("%q %v", b, err)
	}
}
