package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// On Linux, ClipSync starts at login through an XDG autostart entry in
// ~/.config/autostart, which GNOME, KDE, Xfce and MATE all read (and show in
// their "Startup Applications" settings). No root needed.

func autostartPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "autostart", "clipsync.desktop"), nil
}

func autostartEnabled() bool {
	path, err := autostartPath()
	if err != nil {
		return false
	}
	b, err := os.ReadFile(path)
	// A user can switch an entry off in their desktop's settings without
	// deleting it.
	return err == nil && !strings.Contains(string(b), "\nHidden=true")
}

func setAutostart(on bool) error {
	path, err := autostartPath()
	if err != nil {
		return err
	}
	if !on {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	entry := "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=ClipSync\n" +
		"Comment=Sync copied text and images between computers\n" +
		"Exec=" + desktopExecQuote(exe) + "\n" +
		"Icon=clipsync\n" +
		"Terminal=false\n" +
		"X-GNOME-Autostart-enabled=true\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(entry), 0o644)
}

// desktopExecQuote quotes a path for a .desktop file's Exec key when needed.
func desktopExecQuote(s string) string {
	s = strings.ReplaceAll(s, "%", "%%") // field codes start with %
	if !strings.ContainsAny(s, " \t\"'\\$`") {
		return s
	}
	r := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", "$", `\\$`)
	return `"` + r.Replace(s) + `"`
}

// refreshAutostart rewrites the entry if it is on, so it follows the binary
// when it moves.
func refreshAutostart() {
	if autostartEnabled() {
		setAutostart(true)
	}
}
