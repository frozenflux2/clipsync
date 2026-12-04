//go:build !darwin && !windows

package main

import "errors"

func autostartEnabled() bool { return false }

func setAutostart(bool) error {
	return errors.New("start at login is supported on macOS and Windows only")
}

func refreshAutostart() {}
