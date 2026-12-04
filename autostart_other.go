//go:build !darwin && !windows && !linux

package main

import "errors"

func autostartEnabled() bool { return false }

func setAutostart(bool) error {
	return errors.New("start at login is supported on macOS, Windows and Linux only")
}

func refreshAutostart() {}
