// Package journal keeps what the program logs in a file, because a window has
// no terminal to show it in.
package journal

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
)

// maxSize is when a new file begins. One old file is kept.
const maxSize = 1 << 20

type file struct {
	mu   sync.Mutex
	name string
	f    *os.File
	size int64
}

// current is what Tail reads.
var current *file

// Open sends the log to a file in dir too, and a crash into one next to it.
func Open(dir, name string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	j := &file{name: filepath.Join(dir, name+".log")}
	if err := j.open(); err != nil {
		return err
	}
	current = j
	// The file is first, because Windows gives a window no usable stderr.
	log.SetOutput(io.MultiWriter(j, os.Stderr))
	crash := filepath.Join(dir, name+"-crash.log")
	if i, err := os.Stat(crash); err == nil && i.Size() > maxSize {
		os.Remove(crash)
	}
	if f, err := os.OpenFile(crash, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		debug.SetCrashOutput(f, debug.CrashOptions{})
		f.Close() // it has its own handle now
	}
	return nil
}

func (j *file) open() error {
	f, err := os.OpenFile(j.name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	j.f, j.size = f, 0
	if i, err := f.Stat(); err == nil {
		j.size = i.Size()
	}
	return nil
}

func (j *file) Write(b []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.size+int64(len(b)) > maxSize {
		j.f.Close()
		os.Rename(j.name, j.name+".old")
		if j.open() != nil {
			return len(b), nil // a full disk must not stop the program
		}
	}
	n, _ := j.f.Write(b)
	j.size += int64(n)
	return len(b), nil
}

// Tail returns the last lines of the log.
func Tail(lines int) []string {
	if current == nil {
		return nil
	}
	b, _ := os.ReadFile(current.name)
	l := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(l) < lines {
		old, _ := os.ReadFile(current.name + ".old")
		if t := strings.TrimSpace(string(old)); t != "" {
			l = append(strings.Split(t, "\n"), l...)
		}
	}
	return l[max(0, len(l)-lines):]
}
