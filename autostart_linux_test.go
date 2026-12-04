package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinuxAutostart(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgDir)
	path := filepath.Join(cfgDir, "autostart", "clipsync.desktop")

	if autostartEnabled() {
		t.Fatal("enabled before anything was written")
	}
	if err := setAutostart(true); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	for _, want := range []string{"[Desktop Entry]", "Type=Application", "Exec=" + desktopExecQuote(exe), "Icon=clipsync"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("entry lacks %q:\n%s", want, b)
		}
	}
	if !autostartEnabled() {
		t.Fatal("not enabled after setAutostart(true)")
	}

	// Switched off in the desktop's Startup Applications settings.
	os.WriteFile(path, append(b, "Hidden=true\n"...), 0o644)
	if autostartEnabled() {
		t.Fatal("Hidden=true entry counted as enabled")
	}

	if err := setAutostart(false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("entry not removed")
	}
	if err := setAutostart(false); err != nil {
		t.Fatalf("turning off twice: %v", err)
	}
}

func TestDesktopExecQuote(t *testing.T) {
	for in, want := range map[string]string{
		"/usr/bin/clipsync":     "/usr/bin/clipsync",
		"/opt/My Apps/clipsync": `"/opt/My Apps/clipsync"`,
		`/home/a"b/clipsync`:    `"/home/a\\"b/clipsync"`,
		"/home/x/100%/clipsync": "/home/x/100%%/clipsync",
		"/home/$USER/clipsync":  `"/home/\\$USER/clipsync"`,
	} {
		if got := desktopExecQuote(in); got != want {
			t.Errorf("desktopExecQuote(%q) = %q, want %q", in, got, want)
		}
	}
}
