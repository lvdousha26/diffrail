//go:build !windows

package profile

const Supported = false

func Lock() (func(), error)         { return nil, errUnavailable }
func Load() (Profile, error)        { return Profile{}, nil }
func Save(Profile) error            { return errUnavailable }
func Delete() error                 { return nil }
func HasStartup() bool              { return false }
func StartupFor(string) bool        { return false }
func SetStartup(string, bool) error { return errUnavailable }
