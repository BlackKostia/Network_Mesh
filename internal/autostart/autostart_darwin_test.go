package autostart

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"network-mesh/internal/launchd"
)

func TestLogin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a, b := Target{"/Applications/A & <B>.app/x", "/Users/me/Мої дані"}, Target{"/Applications/New.app/x", "/Users/me/Мої дані"}
	if Login(a) {
		t.Error("on before it was turned on")
	}
	if err := SetLogin(a, true); err != nil || !Login(a) || Login(b) {
		t.Errorf("turning on: %v", err)
	}
	p, _ := loginFile()
	if out, err := exec.Command("/usr/bin/plutil", "-lint", p).CombinedOutput(); err != nil {
		t.Errorf("%s", out)
	}
	if out, _ := exec.Command("/usr/bin/plutil", "-extract", "ProgramArguments.0", "raw", p).Output(); string(out) != a.Exe+"\n" {
		t.Errorf("got %s", out)
	}
	if err := MoveLogin(b); err != nil || Login(a) || !Login(b) {
		t.Errorf("moving: %v", err)
	}
	if err := SetLogin(b, false); err != nil || Login(b) {
		t.Errorf("turning off: %v", err)
	}
	if err := MoveLogin(b); err != nil || Login(b) {
		t.Errorf("moving nothing turned it on: %v", err)
	}
}

func TestServiceJob(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	os.Mkdir(dir, 0o700)
	j, err := serviceJob(Target{"/x", dir})
	home, _ := os.UserHomeDir()
	if os.Getuid() != 0 && (err != nil || j.User == "" || j.Home != home) {
		t.Errorf("%+v %v", j, err)
	}
	if ServiceExists(Target{"/x", dir}) || launchd.DaemonFile(j.Label) != "/Library/LaunchDaemons/com.blackkostia.networkmesh.service.plist" {
		t.Error("wrong file")
	}
}
