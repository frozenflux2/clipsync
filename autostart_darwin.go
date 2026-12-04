package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// On macOS, ClipSync starts at login through a LaunchAgent: a small plist in
// ~/Library/LaunchAgents that launchd runs when the user logs in. No admin
// rights are needed, and the user can see it in System Settings → General →
// Login Items.

const launchAgentLabel = "dev.clipsync.ClipSync"

func launchAgentPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", launchAgentLabel+".plist"), nil
}

// launchCommand opens the .app bundle through Launch Services when we are
// running from one, so macOS treats it as the app (one copy, its own icon);
// otherwise it runs the binary directly.
func launchCommand() ([]string, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return nil, err
	}
	if i := strings.Index(exe, ".app/Contents/MacOS/"); i >= 0 {
		return []string{"/usr/bin/open", "-a", exe[:i+len(".app")]}, nil
	}
	return []string{exe}, nil
}

func autostartEnabled() bool {
	path, err := launchAgentPath()
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

func setAutostart(on bool) error {
	path, err := launchAgentPath()
	if err != nil {
		return err
	}
	if !on {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	args, err := launchCommand()
	if err != nil {
		return err
	}
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + launchAgentLabel + `</string>
	<key>ProgramArguments</key>
	<array>
`)
	for _, a := range args {
		b.WriteString("\t\t<string>")
		xml.EscapeText(&b, []byte(a))
		b.WriteString("</string>\n")
	}
	b.WriteString(`	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
`)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}

// refreshAutostart rewrites the login item if it is on, so it follows the app
// when the app is moved (say, from Downloads to Applications).
func refreshAutostart() {
	if autostartEnabled() {
		setAutostart(true)
	}
}
