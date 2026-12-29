package netsetup

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// CanOrderNames tells whether OrderNames can work on this system.
const CanOrderNames = true

// OrderNames passes an order to the service. It is false if that is not
// possible.
func OrderNames(adapter io.Writer, o NamesOrder) bool {
	b, err := json.Marshal(o)
	if err != nil || len(b) > maxOrder {
		return false
	}
	_, err = adapter.Write(append([]byte{orderMark}, b...))
	return err == nil
}

// obey sets up names, carries out orders until there are no more, and makes
// room when another program gets rules for the same names.
func obey(orders <-chan []byte, luid winipcfg.LUID, plan Plan) {
	refused := false
	others := setNames(luid, plan)
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		var b []byte
		select {
		case <-tick.C:
			if len(plan.Domains) > 0 && !slices.Equal(others, othersNames()) {
				others = setNames(luid, plan)
			}
			continue
		case order, ok := <-orders:
			if !ok {
				return
			}
			b = order
		}
		var o NamesOrder
		if json.Unmarshal(b, &o) != nil {
			continue
		}
		if o.Again {
			others = setNames(luid, plan)
			// As the official client of Tailscale does: only this makes Windows
			// notice everything that has changed in the settings of adapters.
			if dir, err := windows.GetSystemDirectory(); err == nil {
				c := exec.Command(filepath.Join(dir, "ipconfig.exe"), "/registerdns")
				c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
				c.Run()
			}
			FlushNames()
		}
		if refused { // a program protects the file, and that is final
			continue
		}
		refused = errors.Is(setHosts(allowedHosts(plan, o.Hosts)), os.ErrPermission)
	}
}

// OnlyHosts and NamesWhy are for Linux.
func OnlyHosts() bool { return false }

func NamesWhy() string { return "" }

func hostsFile() (string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\Tcpip\Parameters`, registry.QUERY_VALUE)
	if err == nil {
		defer k.Close()
		if dir, _, err := k.GetStringValue("DataBasePath"); err == nil {
			if dir, err = registry.ExpandString(dir); err == nil && filepath.IsAbs(dir) {
				return filepath.Join(dir, "hosts"), nil
			}
		}
	}
	dir, err := windows.GetSystemDirectory()
	return filepath.Join(dir, "drivers", "etc", "hosts"), err
}

// setHosts writes our part of the hosts file. If somebody protects the file,
// it stays as it is: that is for the user to decide.
func setHosts(hosts map[string]string) error {
	return setPart(hosts, hostsBegin, hostsEnd)
}

// SetServers does so for the servers of VPNs.
func SetServers(hosts map[string]string) error {
	return setPart(hosts, serversBegin, serversEnd)
}

func setPart(hosts map[string]string, begin, last string) error {
	path, err := hostsFile()
	if err != nil {
		return err
	}
	old, err := os.ReadFile(path)
	if err != nil && (!errors.Is(err, os.ErrNotExist) || len(hosts) == 0) {
		return err
	}
	b, err := withPart(old, hosts, begin, last)
	if err != nil || string(b) == string(old) {
		return err
	}
	for range 10 {
		// The DNS client reads the file at times.
		if err = overwrite(path, old, b); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	FlushNames()
	return err
}

// overwrite keeps the file itself, with the rights that it has. If it fails,
// the file gets its old text back.
func overwrite(path string, old, b []byte) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	put := func(b []byte) error {
		_, err := f.WriteAt(b, 0)
		return errors.Join(err, f.Truncate(int64(len(b))))
	}
	if err := put(b); err != nil {
		put(old)
		return err
	}
	return nil
}

// othersNames lists the names that rules of other programs are about, sorted.
func othersNames() (out []string) {
	for _, base := range []string{rulesLocal, rulesPolicy} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, base, registry.READ)
		if err != nil {
			continue
		}
		ids, _ := k.ReadSubKeyNames(0)
		k.Close()
		for _, id := range ids {
			if low := strings.ToLower(id); strings.HasPrefix(low, ruleID[:len(ruleID)-len("%02x}")]) || strings.HasPrefix(low, namingID[:len(namingID)-len("%02x}")]) {
				continue
			}
			r, err := registry.OpenKey(registry.LOCAL_MACHINE, base+`\`+id, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			names, _, _ := r.GetStringsValue("Name")
			r.Close()
			for _, n := range names {
				out = append(out, strings.ToLower(n))
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// FlushNames makes Windows forget the names that it has asked for, and those
// that it could not find.
func FlushNames() {
	windows.NewLazySystemDLL("dnsapi.dll").NewProc("DnsFlushResolverCache").Call()
}

// dropEmptyPolicy removes the policy key for name rules if nothing is in it.
// Its mere presence makes Windows ignore all rules but those of an
// organization, and programs leave it behind.
func dropEmptyPolicy() (dropped bool) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, rulesPolicy, registry.READ)
	if err != nil {
		return false
	}
	i, err := k.Stat()
	k.Close()
	return err == nil && i.SubKeyCount == 0 && i.ValueCount == 0 && registry.DeleteKey(registry.LOCAL_MACHINE, rulesPolicy) == nil
}

// rereadNames tells the DNS client that its parameters have changed.
func rereadNames() {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return
	}
	defer windows.CloseServiceHandle(m)
	s, err := windows.OpenService(m, windows.StringToUTF16Ptr("Dnscache"), windows.SERVICE_PAUSE_CONTINUE)
	if err != nil {
		return
	}
	defer windows.CloseServiceHandle(s)
	var st windows.SERVICE_STATUS
	windows.ControlService(s, windows.SERVICE_CONTROL_PARAMCHANGE, &st)
}

// Guards lists programs that protect the computer and may keep names away.
// Windows' own does not.
func Guards() (out []string) {
	const base = `SOFTWARE\Microsoft\Security Center\Provider\Av`
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, base, registry.READ|registry.WOW64_64KEY)
	if err != nil {
		return nil
	}
	defer k.Close()
	ids, _ := k.ReadSubKeyNames(0)
	for _, id := range ids {
		p, err := registry.OpenKey(registry.LOCAL_MACHINE, base+`\`+id, registry.QUERY_VALUE|registry.WOW64_64KEY)
		if err != nil {
			continue
		}
		name, _, _ := p.GetStringValue("DISPLAYNAME")
		p.Close()
		if name != "" && !strings.Contains(name, "Defender") && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// NamesService is only for Linux.
func NamesService(bool) error { return errors.New("not used on this system") }
