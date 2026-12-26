package vpn

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestNewKey(t *testing.T) {
	// From RFC 7748, 6.1.
	if got := publicOf("dwdtCnMYpX08FsFyUbJmRd9ML4frwJkqsXf7pR25LCo="); got != "hSDwCYkwp1R0i33ctD73Wg2/Og0mOBr066SpjqqbTmo=" {
		t.Errorf("got %q", got)
	}
	dir := t.TempDir()
	first, err := NewKey(dir, false)
	if err != nil || checkKey(first) != nil {
		t.Fatalf("%q %v", first, err)
	}
	if i, err := os.Stat(keyFile(dir)); err != nil || runtime.GOOS != "windows" && i.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", i, err)
	}
	if again, _ := NewKey(dir, false); again != first {
		t.Error("the key did not wait")
	}
	second, _ := NewKey(dir, true)
	if second == first {
		t.Error("no fresh key")
	}

	const text = "[Interface]\nAddress = 10.0.0.2/24\n\n[Peer]\n"
	if err := UseKey(dir, first, text, func(string) error { t.Error("used another key"); return nil }); err == nil {
		t.Error("no error for a key that is gone")
	}
	declined := errors.New("declined")
	if err := UseKey(dir, second, text, func(string) error { return declined }); err != declined {
		t.Errorf("got %v", err)
	}
	if again, _ := NewKey(dir, false); again != second {
		t.Error("the key is lost although nothing was added")
	}
	err = UseKey(dir, second, text, func(s string) error {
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
	if _, err := os.Stat(keyFile(dir)); !os.IsNotExist(err) {
		t.Error("the key is still there")
	}
	if third, _ := NewKey(dir, false); third == second {
		t.Error("a second connection gets the same key")
	}
	os.WriteFile(keyFile(dir), []byte("damaged"), 0o600)
	if k, err := NewKey(dir, false); err != nil || checkKey(k) != nil {
		t.Errorf("%q %v", k, err)
	}
}
