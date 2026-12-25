package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"network-mesh/internal/api"
)

// call sends in to the API of the process that serves the data directory.
func (r remote) call(method, path string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(method, "http://"+r.Addr+"/api/"+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: api.CookieName, Value: r.Token})
	c := http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var e struct{ Error string }
		json.NewDecoder(res.Body).Decode(&e)
		return errors.New(e.Error)
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// share lets another computer control this one, which may have no screen.
func share(dir, network string) error {
	r, err := findRemote(dir)
	if err != nil {
		return err
	}
	var state struct {
		Profiles []struct{ ID, Name, Alias, State string }
	}
	if err := r.call("GET", "state", nil, &state); err != nil {
		return err
	}
	var id string
	var names []string
	for _, p := range state.Profiles {
		names = append(names, p.Name)
		if strings.EqualFold(p.Name, network) || strings.EqualFold(p.Alias, network) {
			id = p.ID
		}
	}
	if id == "" {
		return fmt.Errorf("choose a network: %s", strings.Join(names, ", "))
	}
	if err := r.call("POST", "computers/share", map[string]string{"id": id}, &struct{}{}); err != nil {
		return err
	}
	var code struct{ Code string }
	if err := r.call("POST", "computers/code", struct{}{}, &code); err != nil {
		return err
	}
	fmt.Printf("Code: %s %s\nOn the other computer open Network_Mesh > Settings > Several computers and enter it within 10 minutes.\n", code.Code[:4], code.Code[4:])
	return nil
}
