package lang

import (
	"os/exec"
	"strings"
)

// preferred reads the list from System Settings, a line for each language:
// ( "uk-UA", "en-UA" ).
func preferred() []string {
	out, err := exec.Command("/usr/bin/defaults", "read", "-g", "AppleLanguages").Output()
	if err != nil {
		return nil
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return strings.ContainsRune("() \t\n\",", r) })
}
