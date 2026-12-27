package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNews(t *testing.T) {
	defer func(v string) { Version = v }(Version)
	dir := filepath.Join(t.TempDir(), "new")
	want := func(when, news string) {
		t.Helper()
		if got := updatedFrom(dir); got != news {
			t.Errorf("%s: %q, not %q", when, got, news)
		}
	}
	Version = "1.0.0"
	want("the first start", "")
	os.WriteFile(filepath.Join(dir, "config.json"), []byte("{}"), 0o600)
	want("the second start", "")
	Version = "1.1.0"
	want("after an update", "1.0.0")
	want("not read yet", "1.0.0")
	if err := (&Manager{dir: dir}).NewsSeen(); err != nil {
		t.Fatal(err)
	}
	want("read", "")
	os.Remove(seenFile(dir))
	want("after a version that left no number", "?")
}
