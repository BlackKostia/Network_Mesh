//go:build !unix

package vault

// syncDisks has nothing to do: the key is in files that this package writes
// to the disk itself.
func syncDisks() {}
