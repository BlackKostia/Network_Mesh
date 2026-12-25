package engine

import "golang.org/x/sys/unix"

// systemName is the name and version of the system.
func systemName() string {
	v, _ := unix.Sysctl("kern.osproductversion")
	return "macOS " + v
}
