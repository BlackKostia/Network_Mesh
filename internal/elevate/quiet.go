package elevate

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// Quiet reports whether the administrator's part may do this without a question,
// once the program is installed. Any program of the same user can make this
// program ask for it, so nothing is in the list that would give such a program
// rights it does not have: no command of its own, no file that only the
// administrator can read or change, no key. sid is the user who asks.
//
// Everything else keeps its question: showing the keys of a network, removing a
// connection of another program ("removeother" and "alone"), opening the
// desktop to other computers, and the background service, which gets rights to a
// folder.
func Quiet(args []string, sid string) bool {
	if len(args) == 3 && args[0] == "install-update" {
		return true // it installs only what we have signed, and no older version
	}
	if len(args) < 3 || args[0] != "helper" {
		return false
	}
	rest := args[2:]
	switch args[1] {
	case "lock":
		return slices.Contains([]string{"set", "open", "close"}, rest[0])
	case "net":
		// The plan names the user who may use the adapter.
		b, err := base64.StdEncoding.DecodeString(rest[0])
		var in struct {
			SID  string `json:"sid"`
			Plan struct {
				Programs []struct {
					Path  string `json:"path"`
					Guard bool   `json:"guard"`
				} `json:"programs"`
			} `json:"plan"`
		}
		if len(rest) != 1 || err != nil || json.Unmarshal(b, &in) != nil || sid == "" || in.SID != sid {
			return false
		}
		for _, p := range in.Plan.Programs {
			if p.Guard && (!usualPlace.MatchString(p.Path) || systemPlace.MatchString(p.Path)) {
				return false
			}
		}
		return true
	case "vpn":
		return slices.Contains([]string{"add", "addovpn", "down", "edit", "only", "remove", "scan", "share", "start", "unshare", "up", "whole", "zt"}, rest[0])
	}
	return false
}

// Nobody cuts off a part of Windows or an antivirus, which lives in ProgramData,
// without a question. A short name such as PROGRA~3 could hide such a place,
// and so could a dot or a space at the end of a name, which Windows ignores.
var (
	usualPlace  = regexp.MustCompile(`(?i)^[a-z]:(\\[^\\/~:]*[^\\/~:. ])+$`)
	systemPlace = regexp.MustCompile(`(?i)^[a-z]:\\(windows|programdata)\\`)
)

// carries reports whether the last argument is a file of the user, which is
// passed on with what is in it. Otherwise the administrator's part would read
// for the user what the user may not.
func carries(args []string) bool {
	return len(args) == 4 && args[1] == "vpn" && (args[2] == "add" || args[2] == "addovpn")
}

// baseOf is the name of a file in Windows, or nothing if it is a strange one.
func baseOf(path string) string {
	name := path[strings.LastIndexAny(path, `\/`)+1:]
	if name == "." || name == ".." || strings.ContainsAny(name, `:*?"<>|`) || strings.ContainsFunc(name, func(r rune) bool { return r < ' ' }) {
		return ""
	}
	return name
}
