//go:build !darwin && !windows && !linux

package main

import "errors"

func uninstallAvailable() bool { return false }

func startUninstall() error {
	return errors.New("uninstall is supported on macOS, Windows and Linux only")
}
