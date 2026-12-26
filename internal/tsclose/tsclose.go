// Package tsclose stops an embedded Tailscale node without a crash.
package tsclose

import (
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
)

// Close closes srv.
//
// Up to at least tailscale.com v1.106.8, a node that is closed before its first
// network map can take the whole program down. When that map still arrives,
// magicsock.Conn is closed already and does not keep the node itself, but does
// switch its relay client on. The next packet filter then reads the ID of a
// node that is not there (Conn.SetFilter, updateRelayServersSet). So the
// connection gets an empty node of its own first. It is about to close and
// needs the real one no longer.
func Close(srv *tsnet.Server) error {
	unmap(srv)
	return srv.Close()
}

func unmap(srv *tsnet.Server) {
	sys := srv.Sys()
	if sys == nil {
		return // not started
	}
	if ms, ok := sys.MagicSock.GetOK(); ok {
		ms.SetNetworkMap((&tailcfg.Node{}).View(), nil)
	}
}
