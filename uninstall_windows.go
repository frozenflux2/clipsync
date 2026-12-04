package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

// The installer puts its uninstaller next to ClipSync.exe; it does all the
// cleanup (see installer/windows.nsi). A copy of ClipSync.exe run without the
// installer has nothing to uninstall: deleting the file is enough.
const uninstallerName = "Uninstall ClipSync.exe"

func uninstallerPath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), uninstallerName)
}

func uninstallAvailable() bool {
	p := uninstallerPath()
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

// startUninstall opens the uninstaller, which asks for confirmation and then
// stops this process; the caller should quit right away.
func startUninstall() error {
	if !uninstallAvailable() {
		return errors.New("ClipSync was not installed with the installer: quit it and delete ClipSync.exe")
	}
	return exec.Command(uninstallerPath()).Start()
}
