package main

import (
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// The same script ships in the DMG as "Uninstall ClipSync.app".
//
//go:embed installer/uninstall-mac.sh
var uninstallScript string

func uninstallAvailable() bool { return true }

// startUninstall removes ClipSync and everything it stored. The script runs
// in its own session so it outlives this process, which it stops first; the
// caller should quit right away.
func startUninstall() error {
	args := []string{"-c", uninstallScript, "uninstall-clipsync"}
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			if i := strings.Index(exe, ".app/Contents/MacOS/"); i >= 0 {
				args = append(args, exe[:i+len(".app")]) // wherever this copy lives
			}
		}
	}
	cmd := exec.Command("/bin/sh", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}
