package vault

import (
	"bytes"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestRealPipe runs as an ordinary user who may use sudo without a password.
// NETMOST is a built program.
func TestRealPipe(t *testing.T) {
	if os.Getenv("VAULT_LAB") != "pipe" {
		t.Skip("needs administrator rights")
	}
	Terminal = true
	program = func() (string, error) { return os.Getenv("NETMOST"), nil }
	dir := t.TempDir()
	v := Open(dir, true)
	if err := v.Protect(); err != nil {
		t.Fatal(err)
	}
	id, key := v.now().id, v.now().key
	if s := Open(dir, true).State(); s.Kind != "" || !s.Boot {
		t.Errorf("%+v", s)
	}
	// The pipe is the user's from the first moment, also when the key is brought
	// again. Protect reads it at once.
	for range 10 {
		if err := give(pipe{}, &Meta{ID: id}, key, true); err != nil {
			t.Fatal("brought again:", err)
		}
	}
	// Any other account must not get the key.
	as := func(args ...string) string {
		out, err := exec.Command("sudo", append([]string{"-u", "nobody"}, args...)...).CombinedOutput()
		t.Logf("nobody: %s: %d bytes, %v", args[0], len(out), err)
		return strings.TrimSpace(string(out))
	}
	half := as(tool, "find-generic-password", "-s", itemName, "-a", id, "-w", systemChain)
	if b, err := hex.DecodeString(half); err == nil && bytes.Equal(b, key) {
		t.Error("the System Keychain gives the whole key to any account")
	}
	for _, name := range []string{filepath.Join(shareDir, id), filepath.Join(pipeDir, id)} {
		if out := as("/bin/cat", name); !strings.Contains(out, "Permission denied") {
			t.Errorf("another account reads %s", name)
		}
	}
	if out, err := exec.Command("sudo", os.Getenv("NETMOST"), "helper", "vault", "clear").CombinedOutput(); err != nil {
		t.Errorf("%v %s", err, out)
	}
	if _, err := (pipe{}).Get(id, nil, false); err != ErrLost {
		t.Error("the key is still there:", err)
	}
}
