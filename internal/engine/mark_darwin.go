package engine

import (
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

// quarantine is the mark that browsers and AirDrop put on files.
const quarantine = "com.apple.quarantine"

// markForeign tells macOS that a file came from another device, so that it
// asks before it starts a program in it.
func markForeign(path string) {
	unix.Setxattr(path, quarantine, fmt.Appendf(nil, "0081;%08x;Network_Mesh;", time.Now().Unix()), 0)
}
