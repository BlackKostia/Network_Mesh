package netsetup

// Device is the name of the virtual adapter. macOS allows only "utun" and a
// number; other programs take the lowest free ones.
const Device = "utun7213"

// CanForward reports whether devices of other networks can use the adapter.
// macOS can forward packets only between all of its networks at once, which
// would open more than a bridge should.
const CanForward = false
