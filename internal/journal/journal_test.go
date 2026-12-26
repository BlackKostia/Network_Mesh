package journal

import (
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

func TestJournal(t *testing.T) {
	defer log.SetOutput(os.Stderr)
	dir := t.TempDir()
	if err := Open(dir, "x"); err != nil {
		t.Fatal(err)
	}
	log.SetOutput(current) // not on the screen
	for range 3000 {
		log.Print(strings.Repeat("a", 1000))
	}
	log.Print("the last one")
	for _, n := range []string{"x.log", "x.log.old"} {
		if i, err := os.Stat(filepath.Join(dir, n)); err != nil || i.Size() > maxSize || i.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
			t.Errorf("%s: %v %v", n, i, err)
		}
	}
	if l := Tail(900); len(l) != 900 || !strings.HasSuffix(l[899], "the last one") {
		t.Errorf("%d lines", len(l))
	}
	current.f.Close()
	debug.SetCrashOutput(nil, debug.CrashOptions{}) // Windows keeps open files
}
