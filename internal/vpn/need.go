package vpn

import (
	"errors"
	"slices"
	"strings"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
	"network-mesh/internal/netbird"
)

// Need is a program that this computer lacks for one kind of network.
type Need struct {
	// Stopped means that the program is there, but its service does not run.
	Stopped bool `json:"stopped,omitempty"`
	// From is where Install gets the program, or empty if the user has to do it.
	From string `json:"from,omitempty"`
}

const (
	fromSystem = "system" // the packages of the system
	fromMaker  = "maker"  // the maker's packages, which the system then keeps up to date
	fromWinget = "winget"
)

// needs says which programs are missing. there reports whether the program for
// a kind of network is on this computer.
func needs(vpns []VPN, kinds []string, there func(kind string) bool) map[string]Need {
	out := map[string]Need{}
	for _, kind := range kinds {
		switch {
		case !there(kind):
			out[kind] = Need{From: source(kind)}
		case kind == "netbird" && !slices.ContainsFunc(vpns, func(v VPN) bool { return v.ID == nbID }):
			out[kind] = Need{Stopped: true}
		}
	}
	return out
}

// Provide installs the program that a kind of network needs, or starts it if it
// is there already.
func Provide(exe, kind string) error {
	n, missing := Find(nil).Needs[kind]
	switch {
	case !missing:
		return nil
	case n.Stopped:
		if _, err := elevate.Run(exe, "helper", "vpn", "start", kind); err != nil {
			return err
		}
	case n.From == "":
		return errors.New("bad request")
	default:
		if err := install(exe, kind); errors.Is(err, elevate.ErrDeclined) {
			return err
		} else if err != nil {
			return &config.Error{Code: "vpn_install", Detail: lastLine(err.Error())}
		}
	}
	// The service needs a moment to answer.
	for range 40 {
		if _, missing = Find(nil).Needs[kind]; !missing {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return &config.Error{Code: "vpn_install_silent"}
}

// startHelper is the administrator's part of Provide for a stopped service.
func startHelper(kind string) error {
	if kind != "netbird" {
		return errors.New("bad request")
	}
	return netbird.Start()
}

// lastLine finds what went wrong in the output of a package manager.
func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for _, l := range lines {
		if after, ok := strings.CutPrefix(strings.TrimSpace(l), "E: "); ok {
			return after
		}
	}
	return strings.TrimSpace(lines[len(lines)-1])
}
