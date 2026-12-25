package engine

import (
	"io"

	"network-mesh/internal/netsetup"
)

func openTUN() (io.ReadWriteCloser, error) { return netsetup.OpenAdapter() }
