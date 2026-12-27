//go:build !windows && !darwin

package lang

import (
	"os"
	"strings"
)

// preferred follows gettext: LANGUAGE is a list, and it counts only if there
// is a locale at all.
func preferred() []string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" {
			if v == "C" || v == "POSIX" || strings.HasPrefix(v, "C.") {
				return nil
			}
			return append(strings.Split(os.Getenv("LANGUAGE"), ":"), v)
		}
	}
	return nil
}
