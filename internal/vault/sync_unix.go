//go:build unix

package vault

import "golang.org/x/sys/unix"

func syncDisks() { unix.Sync() }
