//go:build linux && !android

package vault

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/godbus/dbus/v5"
)

// TestRealKeyring runs with a real GNOME Keyring that is open:
//
//	VAULT_LAB=keyring dbus-run-session -- sh -c 'printf pw | gnome-keyring-daemon --unlock --components=secrets; go test ./internal/vault -run Real -v'
func TestRealKeyring(t *testing.T) {
	if os.Getenv("VAULT_LAB") != "keyring" {
		t.Skip("needs a keyring of its own")
	}
	os.Setenv("DISPLAY", ":0")
	dir := t.TempDir()
	v := Open(dir, false)
	if s := v.State(); s.Kind != "" || s.By != "keyring" {
		t.Fatalf("%+v %v", s, v.Err())
	}
	sealed, _ := v.Seal("x", []byte("secret"))
	if b, err := Open(dir, false).Unseal("x", sealed); err != nil || string(b) != "secret" {
		t.Error(err)
	}
	if meta, _ := os.ReadFile(metaFile(dir)); bytes.Contains(meta, v.now().key) {
		t.Error("the key is in the folder")
	}
	// Other programs of the desktop see the entry.
	if out, err := exec.Command("secret-tool", "search", "application", "netmost").CombinedOutput(); err != nil || !bytes.Contains(out, []byte("Netmost")) {
		t.Errorf("%s %v", out, err)
	}

	lock(t)
	if s := Open(dir, false).State(); s.Kind != "locked" {
		t.Errorf("locked: %+v", s)
	}
	if s := Open(t.TempDir(), false).State(); s.Kind != "locked" {
		t.Errorf("locked, new folder: %+v", s)
	}
	unlock(t)
	if b, err := Open(dir, false).Unseal("x", sealed); err != nil || string(b) != "secret" {
		t.Error("after unlocking:", err)
	}
	exec.Command("secret-tool", "clear", "application", "netmost").Run()
	if s := Open(dir, false).State(); s.Kind != "lost" {
		t.Errorf("deleted: %+v", s)
	}
}

func lock(t *testing.T) {
	c, err := connectKeyring(false)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	p, err := c.collection()
	if err != nil {
		t.Fatal(err)
	}
	var done []dbus.ObjectPath
	var prompt dbus.ObjectPath
	if err := c.root().Call(ssIface+"Service.Lock", 0, []dbus.ObjectPath{p}).Store(&done, &prompt); err != nil {
		t.Fatal(err)
	}
}

// unlock does what the question of the keyring would do.
func unlock(t *testing.T) {
	c, err := connectKeyring(false)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	p, _ := c.collection()
	pw, err := c.encrypt([]byte("pw"))
	if err == nil {
		err = c.root().Call("org.gnome.keyring.InternalUnsupportedGuiltRiddenInterface.UnlockWithMasterPassword", 0, p, pw).Err
	}
	if err != nil {
		t.Fatal(err)
	}
}

// TestRealCreds runs as an ordinary user who may use sudo without a password,
// on a system with systemd. NETMOST is a built program.
func TestRealCreds(t *testing.T) {
	if os.Getenv("VAULT_LAB") != "creds" {
		t.Skip("needs systemd and administrator rights")
	}
	Terminal = true
	program = func() (string, error) { return os.Getenv("NETMOST"), nil }
	dir := t.TempDir()
	v := Open(dir, true)
	if s := v.State(); s.Kind == "" || !s.CanBoot {
		t.Fatalf("%+v", s)
	}
	if err := v.Protect(); err != nil {
		t.Fatal(err)
	}
	id := v.now().id
	t.Cleanup(func() {
		if out, err := exec.Command("sudo", os.Getenv("NETMOST"), "helper", "vault", "remove", id).CombinedOutput(); err != nil {
			t.Errorf("%v %s", err, out)
		}
		if _, err := (creds{}).Get(id, nil, false); !errors.Is(err, ErrLost) {
			t.Error("the key is still there:", err)
		}
	})
	if !v.MayMove() || !v.State().Boot {
		t.Errorf("%+v", v.State())
	}
	sealed, _ := v.Seal("x", []byte("secret"))
	if b, err := Open(dir, true).Unseal("x", sealed); err != nil || string(b) != "secret" {
		t.Error(err)
	}
	// As after a restart of the computer.
	if out, err := exec.Command("sudo", "systemctl", "restart", unitName(id)).CombinedOutput(); err != nil {
		t.Errorf("%v %s", err, out)
	}
	if b, err := Open(dir, true).Unseal("x", sealed); err != nil || string(b) != "secret" {
		t.Error("after a restart:", err)
	}
	file := filepath.Join("/run/credentials", unitName(id), credName)
	out, err := exec.Command("sudo", "-u", "nobody", "cat", file).CombinedOutput()
	if err == nil {
		t.Errorf("another user reads the key: %d bytes", len(out))
	}
	fs, _ := exec.Command("sudo", "stat", "-f", "-c", "%T", file).Output()
	mode, _ := exec.Command("sudo", "stat", "-c", "%A %U", file).Output()
	t.Logf("%s%s", fs, mode)
	store := filepath.Join(storeDir, credName+"-"+id)
	if out, err := exec.Command("cat", store).CombinedOutput(); err == nil {
		t.Errorf("the user reads the store: %d bytes", len(out))
	}
	shown, _ := exec.Command("systemctl", "show", unitName(id)).Output()
	if key, _ := os.ReadFile(file); len(key) == 0 || bytes.Contains(shown, bytes.TrimSpace(key)) {
		t.Error("systemd shows the key")
	}
}
