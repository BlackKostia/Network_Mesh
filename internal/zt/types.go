// Package zt runs a ZeroTier node inside this program. It uses the open core of
// ZeroTierOne (the directories node and osdep, MPL 2.0), which android/zerotier.sh
// fetches and builds. Without the build tag zerotier there is no ZeroTier.
package zt

import "net/netip"

// Port is what a network needs from the other side of the node. Its functions
// must not call the node.
type Port struct {
	Config func(Config)
	Frame  func(src, dst uint64, kind uint16, data []byte)
}

// Route is one that the network's controller hands out.
type Route struct {
	Dst netip.Prefix
	Via netip.Addr
}

// Config is what the controller says about a network.
type Config struct {
	Status string // requesting, ok, denied, notfound, old, sso or error
	Name   string
	MAC    uint64
	MTU    int
	Addrs  []netip.Prefix
	Routes []Route
	Domain string
	DNS    []netip.Addr
}
