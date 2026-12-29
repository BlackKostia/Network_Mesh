//go:build !zerotier || !cgo

package zt

import (
	"errors"
	"net/netip"
)

// Supported reports whether this build can do ZeroTier.
const Supported = false

// Node is not there in this build.
type Node struct{}

// Secret keeps the private identity of the node.
type Secret interface {
	Get() ([]byte, bool)
	Put([]byte)
}

// New always fails.
func New(string, Secret, func(string, ...any)) (*Node, error) {
	return nil, errors.New("this build has no ZeroTier")
}

func (*Node) Moved([]netip.Addr)                          {}
func (*Node) Join(uint64, Port) error                     { return nil }
func (*Node) Leave(uint64)                                {}
func (*Node) Subscribe(uint64, uint64, uint32)            {}
func (*Node) Send(uint64, uint64, uint64, uint16, []byte) {}
func (*Node) Address() string                             { return "" }
func (*Node) Online() bool                                { return false }
func (*Node) Close()                                      {}
