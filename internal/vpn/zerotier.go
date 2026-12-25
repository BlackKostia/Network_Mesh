//go:build !windows

package vpn

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"

	"network-mesh/internal/elevate"
)

var ztID = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ZeroTier lists the networks of ZeroTier. Before that it can "join" or "leave"
// one, or set an option such as "allowDefault" to "0" or "1". ZeroTier obeys
// only the administrator.
func ZeroTier(exe string, args ...string) ([]ZTNetwork, error) {
	if err := ztCheck(args); err != nil {
		return nil, err
	}
	out, err := elevate.Run(exe, append([]string{"helper", "vpn", "zt"}, args...)...)
	if err != nil {
		return nil, err
	}
	list := []ZTNetwork{}
	err = json.Unmarshal([]byte(out), &list)
	return list, err
}

func ztCheck(args []string) error {
	if len(args) == 0 {
		return nil
	}
	ok := len(args) == 2 && (args[0] == "join" || args[0] == "leave") ||
		len(args) == 3 && slices.Contains([]string{"allowManaged", "allowGlobal", "allowDefault", "allowDNS"}, args[0]) && (args[2] == "0" || args[2] == "1")
	if !ok {
		return errors.New("bad request")
	}
	if !ztID.MatchString(args[1]) {
		return bad("zt", args[1])
	}
	return nil
}

func ztHelper(args []string, out io.Writer) error {
	if err := ztCheck(args); err != nil {
		return err
	}
	var err error
	switch len(args) {
	case 2:
		_, err = system(ztTool, args...)
	case 3:
		_, err = system(ztTool, "set", args[1], args[0]+"="+args[2])
	}
	if err != nil {
		return err
	}
	text, err := system(ztTool, "-j", "listnetworks")
	if err != nil {
		return err
	}
	list := []ZTNetwork{}
	if err := json.Unmarshal([]byte(text), &list); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(list)
}
