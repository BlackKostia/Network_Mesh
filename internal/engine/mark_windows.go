package engine

import "os"

// markForeign tells Windows that a file came from another device, as browsers
// do, so that it warns before it starts a program or a macro in it. Disks
// without NTFS cannot keep the mark.
func markForeign(path string) {
	os.WriteFile(path+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o600)
}
