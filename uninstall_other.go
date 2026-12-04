//go:build !darwin && !windows

package main

import "errors"

func uninstallAvailable() bool { return false }

func startUninstall() error { return errors.New("uninstall is supported on macOS and Windows only") }
