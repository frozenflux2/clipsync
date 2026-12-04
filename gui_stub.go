//go:build nogui

package main

import "errors"

// This build is the command-line tool only (go build -tags nogui), which needs
// no C compiler and cross-compiles anywhere.
func runApp() error {
	return errors.New("this is the command-line build: use `clipsync serve` or `clipsync connect`, or run the ClipSync app")
}
