package vpn

// WatchEnds has nothing to do: macOS does not tell why a connection ends.
func WatchEnds() {}

// Ended tells why a connection is off.
func Ended(id string) End {
	if id == tsID { // it stays on while it has no internet
		return EndUser
	}
	return EndUnknown
}

// CanReturn is false, because a connection that the user has turned off in the
// menu of the system would come back too.
func CanReturn(string) bool { return false }

// Return turns a connection on again without a question.
func Return(_, _ string) error { return ErrAsks }
