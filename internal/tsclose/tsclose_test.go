package tsclose

import (
	"net/http/httptest"
	"testing"

	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
	"tailscale.com/wgengine/filter"
)

func start(t *testing.T) *tsnet.Server {
	c := &testcontrol.Server{DERPMap: &tailcfg.DERPMap{}, Logf: logger.Discard}
	web := httptest.NewServer(c)
	t.Cleanup(web.Close)
	c.HTTPTestServer = web
	srv := &tsnet.Server{Dir: t.TempDir(), Hostname: "a", ControlURL: web.URL, UserLogf: logger.Discard}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	return srv
}

// late does what the backend does when the first map arrives while the node
// closes.
func late(t *testing.T, srv *tsnet.Server) (panicked bool) {
	ms := srv.Sys().MagicSock.Get()
	if err := ms.Close(); err != nil {
		t.Fatal(err)
	}
	defer func() { panicked = recover() != nil }()
	ms.SetNetworkMap((&tailcfg.Node{ID: 1}).View(), nil)
	ms.SetFilter(filter.NewAllowNone(logger.Discard, nil))
	return
}

func TestLateMap(t *testing.T) {
	srv := start(t)
	unmap(srv)
	if late(t, srv) {
		t.Error("a map that arrives late still ends the program")
	}
	Close(srv)

	// Without the empty node it does. Once this no longer fails, Tailscale has
	// mended it and this package can go.
	srv = start(t)
	if !late(t, srv) {
		t.Log("Tailscale has mended this: tsclose is no longer needed")
	}
	srv.Close()
}

func TestNotStarted(t *testing.T) {
	Close(&tsnet.Server{Dir: t.TempDir()})
}
