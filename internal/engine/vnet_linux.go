package engine

import (
	"io"
	"os"

	"golang.org/x/sys/unix"

	"network-mesh/internal/netsetup"
)

func openTUN() (io.ReadWriteCloser, error) {
	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	req, err := unix.NewIfreq(netsetup.Device)
	if err == nil {
		req.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI)
		err = unix.IoctlIfreq(fd, unix.TUNSETIFF, req)
	}
	if err != nil {
		unix.Close(fd)
		return nil, err
	}
	// Only now: the poller must see the device, not the empty file.
	return &netsetup.Tunnel{File: os.NewFile(uintptr(fd), "/dev/net/tun")}, nil
}
