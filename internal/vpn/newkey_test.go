package vpn

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"network-mesh/internal/vault"
	"network-mesh/internal/vault/vaulttest"
)

func TestNewKey(t *testing.T) {
	// From RFC 7748, 6.1.
	if got := publicOf("dwdtCnMYpX08FsFyUbJmRd9ML4frwJkqsXf7pR25LCo="); got != "hSDwCYkwp1R0i33ctD73Wg2/Og0mOBr066SpjqqbTmo=" {
		t.Errorf("got %q", got)
	}
	vaulttest.Use()
	dir := t.TempDir()
	v := vault.Open(dir, false)
	file := filepath.Join(dir, "wireguard-key")
	first, err := NewKey(v, dir, false)
	if err != nil || checkKey(first) != nil {
		t.Fatalf("%q %v", first, err)
	}
	if i, err := os.Stat(vault.SealedName(file)); err != nil || runtime.GOOS != "windows" && i.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", i, err)
	}
	if again, _ := NewKey(v, dir, false); again != first {
		t.Error("the key did not wait")
	}
	second, _ := NewKey(v, dir, true)
	if second == first {
		t.Error("no fresh key")
	}

	const text = "[Interface]\nAddress = 10.0.0.2/24\n\n[Peer]\n"
	if err := UseKey(v, dir, first, text, func(string) error { t.Error("used another key"); return nil }); err == nil {
		t.Error("no error for a key that is gone")
	}
	declined := errors.New("declined")
	if err := UseKey(v, dir, second, text, func(string) error { return declined }); err != declined {
		t.Errorf("got %v", err)
	}
	if again, _ := NewKey(v, dir, false); again != second {
		t.Error("the key is lost although nothing was added")
	}
	err = UseKey(v, dir, second, text, func(s string) error {
		_, rest, _ := strings.Cut(s, "PrivateKey = ")
		private, _, _ := strings.Cut(rest, "\n")
		if publicOf(private) != second || strings.Replace(s, "PrivateKey = "+private+"\n", "", 1) != text {
			t.Errorf("got %q", s)
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(vault.SealedName(file)); !os.IsNotExist(err) {
		t.Error("the key is still there")
	}
	if third, _ := NewKey(v, dir, false); third == second {
		t.Error("a second connection gets the same key")
	}
	os.WriteFile(file, []byte("damaged"), 0o600)
	if k, err := NewKey(v, dir, false); err != nil || checkKey(k) != nil {
		t.Errorf("%q %v", k, err)
	}
}
