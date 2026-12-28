package vpn

import "errors"

// End is why a connection is off.
type End int

const (
	EndUnknown End = iota
	EndUser        // somebody turned it off, here or in another program
	EndFault       // it broke off
	EndLogin       // the server does not take the login, or somebody has to type it
)

// ErrAsks means that a connection cannot come back without a question to the
// user, which must not appear out of nowhere.
var ErrAsks = errors.New("this VPN cannot be turned on without a question")

// The rest depends on the system. Ended tells why a connection is off, CanReturn
// whether Return can turn it on again without a question. WatchEnds has to run
// early, because Linux tells the reason only at the moment when it happens.
