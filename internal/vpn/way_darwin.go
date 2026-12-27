package vpn

// The protection for the whole computer does not exist on a Mac.
func UserServers(string) ([]Server, error) { return nil, nil }
func WayOf(string) (Way, error)            { return Way{}, errUnknown }
