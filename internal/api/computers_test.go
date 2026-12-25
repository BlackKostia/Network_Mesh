package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"network-mesh/internal/config"
	"network-mesh/internal/engine"
)

func TestRemote(t *testing.T) {
	m, err := engine.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	err = m.Update(func(c *config.Config) error {
		c.Settings.ProxyEnabled = false
		c.Profiles = []config.Profile{{ID: "w", Name: "Work", Alias: "work", Hostname: "a"}, {ID: "h", Name: "Home", Alias: "home", Hostname: "a"}}
		c.Modes = []config.Mode{{ID: "off", Name: "Off", Profiles: []string{"h"}}, {ID: "on", Name: "On", Profiles: []string{"w"}}}
		c.Programs = []config.Program{{ID: "p", Name: "secret-program", Command: "sh", Net: "w"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Share("w"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	h := remote(mux, m)
	mux.HandleFunc("POST /api/", func(w http.ResponseWriter, r *http.Request) { reply(w, "passed", nil) })
	for _, tt := range []struct{ path, body, want string }{
		{"profile/enable", `{"id":"h"}`, "passed"},
		{"profile/enable", `{"id":"w","enabled":true}`, "passed"},
		{"profile/enable", `{"id":"w"}`, "own_way"},
		{"profile/save", `{"id":"w","controlURL":"https://other"}`, "own_way"},
		{"profile/save", `{"id":"w"} {}`, "own_way"}, // the handler reads only the first value
		{"profile/enable", `{"id":"w"}]`, "own_way"},
		{"mode/apply", `{"id":"off"}`, "own_way"},
		{"mode/apply", `{"id":"on"}`, "passed"},
		{"bridge/save", `{}`, "passed"},
		{"program/save", `{}`, "not_remote"}, {"invite/save", `{}`, "not_remote"}, {"profile/remove", `{"id":"h"}`, "not_remote"},
		{"computers/code", `{}`, "not_remote"}, {"on/x/state", `{}`, "not_remote"}, {"backup", `{}`, "not_remote"}, {"settings", `{}`, "not_remote"},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/api/"+tt.path, strings.NewReader(tt.body)))
		if !strings.Contains(w.Body.String(), tt.want) {
			t.Errorf("%s %s: got %s, want %s", tt.path, tt.body, w.Body, tt.want)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/state", nil))
	if s := w.Body.String(); !strings.Contains(s, `"Work"`) || strings.Contains(s, "secret-program") {
		t.Error(s)
	}
}
