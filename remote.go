package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"tailscale-many/internal/api"
)

// remote is a "serve" process or service that owns the data directory. Its
// address and token are in a file that only the user and the service can read.
type remote struct {
	Addr  string `json:"addr"`
	Token string `json:"token"`
	// Version lets a newer window notice an older service.
	Version string `json:"version"`
}

func remoteFile(dir string) string { return filepath.Join(dir, "serve.json") }

func (r remote) openURL() string { return "http://" + r.Addr + "/?token=" + r.Token }

func (r remote) save(dir string) (forget func(), err error) {
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	os.Remove(remoteFile(dir)) // a leftover may have other permissions
	if err := os.WriteFile(remoteFile(dir), b, 0o600); err != nil {
		return nil, err
	}
	return func() { os.Remove(remoteFile(dir)) }, nil
}

// findRemote returns the process that serves dir, if it answers.
func findRemote(dir string) (remote, error) {
	var r remote
	b, err := os.ReadFile(remoteFile(dir))
	if err != nil {
		return r, errors.New("nothing is being served from this data directory")
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return r, err
	}
	return r, r.check()
}

func (r remote) check() error {
	req, err := http.NewRequest("GET", "http://"+r.Addr+"/api/host", nil)
	if err != nil {
		return err
	}
	req.AddCookie(&http.Cookie{Name: api.CookieName, Value: r.Token})
	c := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New(res.Status)
	}
	return nil
}

// handler passes API requests on to the remote process.
func (r remote) handler() http.Handler {
	return &httputil.ReverseProxy{
		Transport: &http.Transport{}, // never through a system proxy
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(&url.URL{Scheme: "http", Host: r.Addr})
			for _, h := range []string{"Cookie", "Origin", "Referer", "Sec-Fetch-Site"} {
				p.Out.Header.Del(h)
			}
			p.Out.AddCookie(&http.Cookie{Name: api.CookieName, Value: r.Token})
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
		},
	}
}
