package vpn

// FileOf and WayOf are for systems where the internet can be closed without a VPN.
func FileOf(string) string              { return "" }
func WayOf(string, string) (Way, error) { return Way{}, errUnknown }
