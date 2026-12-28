package vpn

// SetOnly is not for macOS, where programs cannot have a VPN of their own.
func SetOnly(string, string, bool) error { return errUnknown }
