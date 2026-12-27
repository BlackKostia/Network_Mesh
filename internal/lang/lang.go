// Package lang knows the languages of the program. TRANSLATING.md tells what
// else a new one needs.
package lang

import "strings"

// All are the languages that every text exists in. The first one is used
// where the user's own is not among them.
var All = []string{"en", "uk"}

// Known returns the language of a tag such as "uk-UA" or "uk_UA.UTF-8", or ""
// if the program does not have it.
func Known(tag string) string {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(tag)), "-")
	if i := strings.IndexAny(base, "_.@"); i >= 0 {
		base = base[:i]
	}
	for _, l := range All {
		if l == base {
			return l
		}
	}
	return ""
}

// First returns the first language of tags that the program has. The user
// prefers them in this order.
func First(tags ...string) string {
	for _, t := range tags {
		if l := Known(t); l != "" {
			return l
		}
	}
	return All[0]
}

// System is the language of the user's system.
func System() string { return First(preferred()...) }

// Accepted is the language for a browser with this header Accept-Language.
func Accepted(header string) string {
	var tags []string // browsers send the preferred ones first
	for _, t := range strings.Split(header, ",") {
		t, _, _ = strings.Cut(t, ";")
		tags = append(tags, t)
	}
	return First(tags...)
}
