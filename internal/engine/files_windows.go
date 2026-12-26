package engine

import "golang.org/x/sys/windows"

// knownDownloads asks the system, because the folder can be on another disk.
func knownDownloads() string {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return ""
	}
	return dir
}
