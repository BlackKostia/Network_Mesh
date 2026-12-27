package netbird

import (
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func places() []string {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		dir = `C:\Program Files`
	}
	return []string{filepath.Join(dir, "Netbird", "netbird.exe")}
}

func hide(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }

// listens reports whether the service is there, because the command would wait
// for it.
func listens() bool {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(m)
	h, err := windows.OpenService(m, windows.StringToUTF16Ptr("Netbird"), windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false
	}
	s := mgr.Service{Name: "Netbird", Handle: h}
	defer s.Close()
	st, err := s.Query()
	return err == nil && st.State == svc.Running
}
