package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestRequireToken(t *testing.T) {
	h := RequireToken("secret", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for _, tt := range []struct {
		name, url, token, site string
		want                   int
	}{
		{"no token", "http://127.0.0.1:1/api/state", "", "", 401},
		{"wrong token", "http://127.0.0.1:1/api/state", "x", "", 401},
		{"the page", "http://127.0.0.1:1/", "", "", 200},
		{"another way to write it", "http://127.0.0.1:1//x/..//api/state", "", "", 401},
		{"token", "http://127.0.0.1:1/api/state", "secret", "same-origin", 200},
		{"another local page", "http://127.0.0.1:1/api/state", "secret", "same-site", 403},
		{"rebound name", "http://evil.example/api/state", "secret", "same-origin", 403},
	} {
		r := httptest.NewRequest("GET", tt.url, nil)
		if tt.token != "" {
			r.Header.Set(TokenHeader, tt.token)
		}
		if tt.site != "" {
			r.Header.Set("Sec-Fetch-Site", tt.site)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tt.want {
			t.Errorf("%s: got %d, want %d", tt.name, w.Code, tt.want)
		}
	}
}

func TestShell(t *testing.T) {
	eng := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	quit := make(chan bool, 1)
	h := Shell(eng, fstest.MapFS{"index.html": {Data: []byte("page")}}, Host{Quit: func() { quit <- true }})
	for _, tt := range []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/", "", 200},
		{"GET", "/api/state", "", http.StatusTeapot},
		{"POST", "/api/bridge/save", "{}", http.StatusTeapot},
		{"GET", "/api/host", "", 200},
		{"POST", "/api/host/service", `{"enabled":true}`, 400}, // a browser UI cannot do this
		{"POST", "/api/open", `{"url":"file:///etc/passwd"}`, 400},
		{"POST", "/api/quit", "{}", 200},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body)))
		if w.Code != tt.want {
			t.Errorf("%s %s: got %d, want %d", tt.method, tt.path, w.Code, tt.want)
		}
	}
	<-quit
}
