package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// On Linux ClipSync is installed from a .deb, whose removal script cleans up
// everything ClipSync stored for every user (installer/linux/postrm). The
// app's Uninstall menu item asks for the admin password through polkit and
// removes the package.

const debPackage = "clipsync"

func uninstallAvailable() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil || exe != "/usr/bin/clipsync" {
		return false // not the packaged copy
	}
	out, err := exec.Command("dpkg-query", "-W", "-f=${Status}", debPackage).Output()
	return err == nil && strings.Contains(string(out), "install ok installed")
}

// startUninstall removes the package and waits. If it works, the package's
// removal script stops this process before this returns.
func startUninstall() error {
	if !uninstallAvailable() {
		return errors.New("ClipSync was not installed from its .deb package: quit it and delete the clipsync file")
	}
	out, err := exec.Command("pkexec", "/usr/bin/dpkg", "--purge", debPackage).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return errors.New("Could not remove ClipSync (" + msg + ").\n\nRemove it from a terminal instead:\n\n    sudo apt purge clipsync")
	}
	return nil
}
