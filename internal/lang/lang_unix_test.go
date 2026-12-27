//go:build !windows && !darwin

package lang

import "testing"

func TestSystem(t *testing.T) {
	for _, c := range []struct{ all, messages, lang, list, want string }{
		{"", "", "uk_UA.UTF-8", "", "uk"}, {"", "", "en_US.UTF-8", "", "en"}, {"", "", "", "uk", "en"}, {"C", "", "uk_UA.UTF-8", "uk", "en"},
		{"", "uk_UA.UTF-8", "en_US.UTF-8", "", "uk"}, {"", "", "pl_PL.UTF-8", "pl:uk:en", "uk"}, {"", "", "de_DE.UTF-8", "", "en"}, {"", "", "C.UTF-8", "", "en"},
	} {
		t.Setenv("LC_ALL", c.all)
		t.Setenv("LC_MESSAGES", c.messages)
		t.Setenv("LANG", c.lang)
		t.Setenv("LANGUAGE", c.list)
		if got := System(); got != c.want {
			t.Errorf("%+v: got %q", c, got)
		}
	}
}
