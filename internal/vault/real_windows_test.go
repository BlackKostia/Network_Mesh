package vault

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// TestRealAllowService needs an administrator. The data folder belongs to the
// group of administrators, as when an elevated program has made it.
func TestRealAllowService(t *testing.T) {
	if os.Getenv("VAULT_LAB") != "service" {
		t.Skip("needs administrator rights")
	}
	const service = `NT AUTHORITY\LocalService` // any account but this one
	usual := Holders
	t.Cleanup(func() { Holders = usual })
	folder := func(t *testing.T) string {
		dir := t.TempDir()
		if out, err := exec.Command("icacls", dir, "/setowner", "*S-1-5-32-544").CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		if !byAdmin(dir) {
			t.Fatal("the folder still belongs to the user")
		}
		return dir
	}
	allow := func(t *testing.T, dir string) {
		Holders = usual
		if err := AllowService(dir, service); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := ForgetService(dir); err != nil {
				t.Error(err)
			}
		})
	}

	t.Run("key of this user", func(t *testing.T) {
		dir := folder(t)
		Holders = func(bool) []Holder { return []Holder{account{}} } // as before the service
		sealed, err := Open(dir, false).Seal("x", []byte("secret"))
		if err != nil {
			t.Fatal(err)
		}
		allow(t, dir)
		v := Open(dir, true)
		if b, err := v.Unseal("x", sealed); err != nil || string(b) != "secret" {
			t.Errorf("the service: %v, %+v", err, v.State())
		}
	})
	t.Run("no key yet", func(t *testing.T) {
		dir := folder(t)
		allow(t, dir)
		if _, err := os.Stat(metaFile(dir)); err == nil {
			t.Error("the installation has made a key for somebody")
		}
		sealed, err := Open(dir, true).Seal("x", []byte("secret"))
		if err != nil {
			t.Fatal("the service:", err)
		}
		v := Open(dir, false)
		if b, err := v.Unseal("x", sealed); err != nil || string(b) != "secret" {
			t.Errorf("the user: %v, %+v", err, v.State())
		}
	})
	t.Run("key of somebody else", func(t *testing.T) {
		dir := folder(t)
		m, key := newKey()
		m.Blobs = map[string][]byte{"account": []byte("of another account")}
		if err := (&Vault{dir: dir}).writeMeta(m); err != nil {
			t.Fatal(err)
		}
		before, _ := os.ReadFile(metaFile(dir))
		allow(t, dir)
		if s := Open(dir, true).State(); s.Kind != "locked" {
			t.Errorf("the service: %+v", s)
		}

		// That user has a service already. An administrator can read its key too,
		// and installs the service again, as an update does.
		root, err := keysDir()
		if err != nil {
			t.Fatal(err)
		}
		other := filepath.Join(root, "S-1-5-21-1-2-3-1001")
		if err := ownDir(other, "O:BAD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(other) })
		b, err := protect(key, windows.CRYPTPROTECT_LOCAL_MACHINE)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(other, m.ID), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := (machine{}).Get(m.ID, m, false); err != nil || !bytes.Equal(got, key) {
			t.Fatal("this administrator can't read the key, so the test says nothing:", err)
		}
		if err := AllowService(dir, service); err != nil {
			t.Fatal(err)
		}
		if after, _ := os.ReadFile(metaFile(dir)); !bytes.Equal(after, before) {
			t.Error("the key of somebody else was changed")
		}
	})
}
