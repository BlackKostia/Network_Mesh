package sysproxy

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Every network service of macOS (Wi-Fi, Ethernet and so on) has proxy
// settings of its own.
const prefsFile = "/Library/Preferences/SystemConfiguration/preferences.plist"

type service struct {
	Name    string `json:"UserDefinedName"`
	Proxies struct {
		Auto  int    `json:"ProxyAutoConfigEnable"`
		URL   string `json:"ProxyAutoConfigURLString"`
		WPAD  int    `json:"ProxyAutoDiscoveryEnable"`
		HTTP  int    `json:"HTTPEnable"`
		HTTPS int    `json:"HTTPSEnable"`
		SOCKS int    `json:"SOCKSEnable"`
	}
}

// addr returns the auto-configuration address that is in use.
func (s service) addr() string {
	if s.Proxies.Auto == 0 {
		return ""
	}
	return s.Proxies.URL
}

// foreign reports whether somebody else has set up a proxy.
func (s service) foreign() bool {
	p := s.Proxies
	return p.WPAD+p.HTTP+p.HTTPS+p.SOCKS != 0 || s.addr() != "" && !ours(s.addr())
}

func run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		return "", fmt.Errorf("%s: %w: %s", args[0], err, s)
	}
	return s, nil
}

func services() ([]service, error) {
	out, err := run("/usr/bin/plutil", "-extract", "NetworkServices", "json", "-o", "-", prefsFile)
	if err != nil {
		return nil, err
	}
	all := map[string]service{}
	if err := json.Unmarshal([]byte(out), &all); err != nil {
		return nil, err
	}
	// Only the current location counts.
	list, err := run("/usr/sbin/networksetup", "-listallnetworkservices")
	if err != nil {
		return nil, err
	}
	var in []service
	for line := range strings.Lines(list) {
		name := strings.TrimPrefix(strings.TrimSpace(line), "*") // turned off
		for _, s := range all {
			if s.Name == name {
				in = append(in, s)
				break
			}
		}
	}
	return in, nil
}

// Supported reports whether this package can change the system's settings.
func Supported() bool { return true }

// current reports a foreign proxy only if the system uses it now.
func current() (addr string, other bool) {
	out, _ := run("/usr/sbin/scutil", "--proxy")
	now := map[string]string{}
	for line := range strings.Lines(out) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), " : "); ok {
			now[k] = v
		}
	}
	if now["ProxyAutoConfigEnable"] == "1" {
		return now["ProxyAutoConfigURLString"], false
	}
	for _, k := range []string{"HTTPEnable", "HTTPSEnable", "SOCKSEnable", "ProxyAutoDiscoveryEnable"} {
		if now[k] == "1" {
			return "", true
		}
	}
	// Without a connection the system uses none of the services.
	list, _ := services()
	for _, s := range list {
		if ours(s.addr()) {
			return s.addr(), false
		}
	}
	return "", false
}

func set(addr string) error {
	list, err := services()
	if err != nil {
		return err
	}
	var errs []error
	done := 0
	for _, s := range list {
		if s.foreign() || addr == "" && s.addr() == "" {
			continue
		}
		var err error
		if addr == "" {
			_, err = run("/usr/sbin/networksetup", "-setautoproxystate", s.Name, "off")
		} else {
			_, err = run("/usr/sbin/networksetup", "-setautoproxyurl", s.Name, addr)
		}
		if err == nil {
			done++
		}
		errs = append(errs, err)
	}
	if addr != "" && done > 0 {
		return nil // some services, such as those of VPNs, have no proxy
	}
	return errors.Join(errs...)
}
