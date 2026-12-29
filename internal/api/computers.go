package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"network-mesh/internal/config"
	"network-mesh/internal/engine"
)

// remotePaths is what another computer may use. It can manage networks and
// bridges, but it can't start programs, read a backup, open the computer to
// guests, or change who may control it.
var remotePaths = map[string]bool{
	"state": true, "stats": true, "refresh": true,
	"profile/save": true, "profile/enable": true, "profile/order": true, "profile/logs": true, "profile/ping": true,
	"bridge/save": true, "bridge/remove": true, "bridge/log": true,
	"reserve/save": true, "reserve/remove": true, "conflict/ignore": true,
	"device/save": true, "device/remove": true,
	"watch/save": true, "watch/remove": true, "watch/check": true,
	"mode/save": true, "mode/remove": true, "mode/apply": true,
	"check": true, "check/all": true, "check/device": true, "why": true,
}

// remote limits mux, the API of this computer, to what another one may do.
func remote(mux http.Handler, m *engine.Manager) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/")
		if !remotePaths[path] {
			reply(w, nil, &config.Error{Code: "not_remote"})
			return
		}
		if path == "state" {
			s := m.State()
			s.Invites, s.Programs, s.Users = []engine.InviteState{}, []engine.ProgramState{}, map[string]string{}
			s.Routers, s.Secrets, s.Visits = []engine.RouterState{}, engine.Secrets{}, engine.VisitsState{}
			s.Computers = engine.ComputersState{Share: s.Computers.Share, Trusted: []engine.ComputerState{}, Computers: []engine.ComputerState{}}
			reply(w, s, nil)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			reply(w, nil, err)
			return
		}
		if cutsOff(m, path, body) {
			reply(w, nil, &config.Error{Code: "own_way"})
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		mux.ServeHTTP(w, r)
	})
}

// cutsOff reports whether a request would turn off the network that it came
// through. Nobody could undo that from afar.
func cutsOff(m *engine.Manager, path string, body []byte) bool {
	var in idInput
	// Read as post does, or the two could understand a request differently. The
	// handler complains about a bad one.
	json.NewDecoder(bytes.NewReader(body)).Decode(&in)
	net := m.SharedNet()
	switch path {
	case "profile/save":
		return in.ID == net
	case "profile/enable":
		return in.ID == net && !in.Enabled
	case "mode/apply":
		for _, v := range m.Config().Modes {
			if v.ID == in.ID {
				return !slices.Contains(v.Profiles, net)
			}
		}
	}
	return false
}

// computers registers what this computer does with others.
func computers(mux *http.ServeMux, m *engine.Manager) {
	m.SetRemote(remote(mux, m))
	mux.HandleFunc("/api/on/{id}/{path...}", func(w http.ResponseWriter, r *http.Request) {
		m.OnComputer(w, r, r.PathValue("id"), r.PathValue("path"))
	})
	post(mux, "computers/share", func(r *http.Request, in idInput) (any, error) { return nil, m.Share(in.ID) })
	post(mux, "computers/code", func(r *http.Request, in struct{}) (any, error) {
		code, until, err := m.ShareCode()
		return map[string]any{"code": code, "until": until}, err
	})
	post(mux, "computers/distrust", func(r *http.Request, in idInput) (any, error) { return nil, m.Distrust(in.ID) })
	post(mux, "computers/find", func(r *http.Request, in struct{}) (any, error) { return m.FindComputers(r.Context()), nil })
	post(mux, "computers/pair", func(r *http.Request, in struct{ Net, Node, Code string }) (any, error) {
		id, err := m.PairComputer(r.Context(), in.Net, in.Node, in.Code)
		return idInput{ID: id}, err
	})
	post(mux, "computers/rename", func(r *http.Request, in struct{ ID, Name string }) (any, error) {
		return nil, m.RenameComputer(in.ID, in.Name)
	})
	post(mux, "computers/remove", func(r *http.Request, in idInput) (any, error) { return nil, m.RemoveComputer(r.Context(), in.ID) })
}
