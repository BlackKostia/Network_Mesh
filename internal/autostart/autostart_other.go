//go:build !linux && !windows && !darwin

package autostart

func Login(Target) bool                                     { return false }
func SetLogin(Target, bool) error                           { return ErrUnsupported }
func ServiceSupported() bool                                { return false }
func ServiceInstalled(Target) bool                          { return false }
func InstallService(Target) error                           { return ErrUnsupported }
func RemoveService(Target) error                            { return ErrUnsupported }
func RunService(run func(stop <-chan struct{}) error) error { return ErrUnsupported }
func MoveLogin(Target) error                                { return nil }
func ServiceExists(Target) bool                             { return false }
func UpdateService(string) error                            { return ErrUnsupported }
