package netsetup

// Counter is the traffic of a network adapter since the system has it.
type Counter struct {
	Name    string
	Tunnel  bool // belongs to a VPN
	In, Out int64
}
