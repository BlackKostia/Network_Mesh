package api

import (
	"net/http"
	"time"

	"network-mesh/internal/engine"
)

// routers is for the pages that pause the internet of devices.
func routers(mux *http.ServeMux, m *engine.Manager) {
	type devices struct {
		ID    string    `json:"id"`
		MACs  []string  `json:"macs"`
		Until time.Time `json:"until"` // zero until the user ends it
	}
	post(mux, "router/find", func(r *http.Request, in struct{ Host string }) (any, error) {
		return m.FindRouter(r.Context(), in.Host)
	})
	post(mux, "router/save", func(r *http.Request, in engine.RouterInput) (any, error) {
		id, err := m.SaveRouter(r.Context(), in)
		return idInput{ID: id}, err
	})
	post(mux, "router/remove", func(r *http.Request, in struct {
		ID    string
		Force bool
	}) (any, error) {
		return nil, m.RemoveRouter(r.Context(), in.ID, in.Force)
	})
	post(mux, "router/look", func(r *http.Request, in struct {
		ID   string
		Auto bool
	}) (any, error) {
		return nil, m.LookRouter(r.Context(), in.ID, in.Auto)
	})
	post(mux, "router/pause", func(r *http.Request, in devices) (any, error) {
		return nil, m.PauseDevices(r.Context(), in.ID, in.MACs, in.Until)
	})
	post(mux, "router/resume", func(r *http.Request, in devices) (any, error) {
		return nil, m.ResumeDevices(r.Context(), in.ID, in.MACs)
	})
	post(mux, "router/group", func(r *http.Request, in struct {
		ID    string
		Group engine.RouterGroup
	}) (any, error) {
		return nil, m.SetRouterGroup(r.Context(), in.ID, in.Group)
	})
	post(mux, "router/rules", func(r *http.Request, in struct {
		ID    string
		Rules []engine.RouterRule
	}) (any, error) {
		return nil, m.SetRouterRules(r.Context(), in.ID, in.Rules)
	})
	post(mux, "router/send", func(r *http.Request, in struct {
		ID      string
		All     bool
		Devices []string
	}) (any, error) {
		return nil, m.SendDevices(r.Context(), in.ID, in.All, in.Devices)
	})
	post(mux, "router/keep", func(r *http.Request, in idInput) (any, error) { return nil, m.KeepSending(r.Context(), in.ID) })
	post(mux, "router/back", func(r *http.Request, in idInput) (any, error) { return nil, m.EndSending(r.Context(), in.ID) })
	post(mux, "router/vpn", func(r *http.Request, in engine.RouterVPNInput) (any, error) {
		return nil, m.SetRouterVPN(r.Context(), in)
	})
	post(mux, "router/vpnkeep", func(r *http.Request, in idInput) (any, error) { return nil, m.KeepRouterVPN(r.Context(), in.ID) })
	post(mux, "router/vpnend", func(r *http.Request, in idInput) (any, error) { return nil, m.EndRouterVPN(r.Context(), in.ID) })
	post(mux, "router/vpnlook", func(r *http.Request, in idInput) (any, error) { return nil, m.LookRouterVPN(r.Context(), in.ID) })
	post(mux, "router/device", func(r *http.Request, in engine.RouterDevice) (any, error) {
		return nil, m.SetRouterDevice(r.Context(), in)
	})
}
