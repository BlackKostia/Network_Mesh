// Package command reads the command lines of programs.
package command

import (
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"network-mesh/internal/config"
)

// Split divides a command line into words. Quotes keep spaces together. On
// Windows, a backslash is part of a path.
func Split(s string) (out []string, err error) {
	var word strings.Builder
	in, quote := false, rune(0)
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		switch {
		case c == '\\' && runtime.GOOS != "windows" && quote != '\'' && i+1 < len(runes):
			i++
			word.WriteRune(runes[i])
			in = true
		case quote != 0 && c == quote:
			quote = 0
		case quote == 0 && (c == '"' || c == '\''):
			quote, in = c, true
		case quote == 0 && (c == ' ' || c == '\t'):
			if in {
				out = append(out, word.String())
				word.Reset()
			}
			in = false
		default:
			word.WriteRune(c)
			in = true
		}
	}
	if quote != 0 {
		return nil, &config.Error{Code: "bad_command"}
	}
	if in {
		out = append(out, word.String())
	}
	if len(out) == 0 {
		return nil, &config.Error{Code: "bad_command"}
	}
	return out, nil
}

// Family is how a browser is told what to do.
type Family int

const (
	Other Family = iota
	Chromium
	Firefox
)

var (
	chromiumRE = regexp.MustCompile(`(?i)^(google-chrome|chrome|chromium|brave|microsoft-edge|msedge|vivaldi|opera|yandex-browser|ungoogled-chromium)([-_].*)?(\.exe)?$`)
	firefoxRE  = regexp.MustCompile(`(?i)^(firefox|librewolf|waterfox|floorp|zen|zen-browser)([-_].*)?(\.exe)?$`)
)

// FamilyOf tells the kind of a program from its names or paths.
func FamilyOf(names ...string) Family {
	for _, n := range names {
		switch n = filepath.Base(n); {
		case chromiumRE.MatchString(n):
			return Chromium
		case firefoxRE.MatchString(n):
			return Firefox
		}
	}
	return Other
}
