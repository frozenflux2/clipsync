//go:build !nogui

package main

import (
	"bytes"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

func newTestGUI(t *testing.T) *gui {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", home)
	g := newGUI(test.NewApp())
	g.async = func(f func()) { f() }
	g.tester = func(Config) TestResult { return TestResult{OK: true, Msg: "Connected (test stub)."} }
	g.eng = newEngine(newFakeBoard(), quiet, quiet)
	t.Cleanup(g.eng.Stop)
	g.buildSettings()
	return g
}

// snapshot saves what the window looks like when CLIPSYNC_SHOTS names a
// directory, for checking the layout by eye.
func snapshot(t *testing.T, g *gui, name string) {
	dir := os.Getenv("CLIPSYNC_SHOTS")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	png.Encode(f, g.win.Canvas().Capture())
}

func TestSettingsFirstRun(t *testing.T) {
	g := newTestGUI(t)
	g.setStatus(HealthDown, "Not set up yet")
	g.showSettingsWith(defaultConfig(), true)
	g.win.Resize(fyne.NewSize(560, g.win.Content().MinSize().Height))
	snapshot(t, g, "settings-first-run")

	if !g.loginCheck.Checked {
		t.Error("first run: Start at login should be ticked")
	}
	if g.notifyCheck.Checked {
		t.Error("notifications should be off by default")
	}
	if !g.filesCheck.Checked || g.fileSizeSelect.Selected != "1 GB" || g.fileSizeSelect.Disabled() {
		t.Errorf("files: on %v, limit %q", g.filesCheck.Checked, g.fileSizeSelect.Selected)
	}
	if g.modeRadio.Selected != modeClientLabel {
		t.Errorf("default mode = %q", g.modeRadio.Selected)
	}

	// Save with nothing filled in: an error, nothing saved.
	g.save()
	if !g.errLabel.Visible() || !strings.Contains(g.errLabel.Text, "server's address") {
		t.Fatalf("error label = %q (visible %v)", g.errLabel.Text, g.errLabel.Visible())
	}
	g.win.Resize(fyne.NewSize(560, g.win.Content().MinSize().Height))
	snapshot(t, g, "settings-error")
	if _, found, _ := loadConfig(); found {
		t.Fatal("invalid settings were saved")
	}
}

func TestSettingsSaveClient(t *testing.T) {
	g := newTestGUI(t)
	g.showSettingsWith(defaultConfig(), true)
	g.serverEntry.SetText("203.0.113.5:9000")
	g.secretBox.SetText(string(testSecret))
	g.notifyCheck.SetChecked(true)
	g.sizeSelect.SetSelected("100 MB")
	g.fileSizeSelect.SetSelected("5 GB")
	g.filesCheck.SetChecked(false)
	g.loginCheck.SetChecked(false)
	g.save()
	if g.errLabel.Visible() {
		t.Fatalf("unexpected error: %s", g.errLabel.Text)
	}
	cfg, found, err := loadConfig()
	if err != nil || !found {
		t.Fatalf("not saved: %v", err)
	}
	want := Config{Mode: ModeClient, Server: "203.0.113.5", Port: 9000, Secret: string(testSecret), MaxMB: 100, Notify: true, SyncFiles: false, MaxFileMB: 5 << 10}
	if cfg != want {
		t.Fatalf("saved %+v, want %+v", cfg, want)
	}
	if autostartEnabled() {
		t.Fatal("start at login was turned on although unticked")
	}
}

func TestSettingsSaveServerTurnsOnLogin(t *testing.T) {
	g := newTestGUI(t)
	secret, _ := generateSecret()
	g.showSettingsWith(Config{Mode: ModeServer, Port: 7878, Secret: secret, MaxMB: 50}, false)
	g.setStatus(HealthOK, "Listening on port 7878 · 1 client connected")
	g.loginCheck.SetChecked(true)
	g.win.Resize(fyne.NewSize(560, g.win.Content().MinSize().Height))
	snapshot(t, g, "settings-server")
	if !g.serverEntry.Disabled() {
		t.Error("server address should be disabled in server mode")
	}
	g.portEntry.SetText(strconv.Itoa(freePort(t))) // so the engine can start
	g.save()
	if g.errLabel.Visible() {
		t.Fatalf("unexpected error: %s", g.errLabel.Text)
	}
	if !autostartEnabled() {
		t.Fatal("start at login not turned on")
	}
	if cfg, _, _ := loadConfig(); cfg.Mode != ModeServer {
		t.Fatalf("saved mode %q", cfg.Mode)
	}
}

func fillClient(g *gui) {
	g.showSettingsWith(defaultConfig(), true)
	g.serverEntry.SetText("203.0.113.5")
	g.secretBox.SetText(string(testSecret))
}

func TestTestConnectionButton(t *testing.T) {
	g := newTestGUI(t)
	fillClient(g)
	var tested Config
	g.tester = func(c Config) TestResult {
		tested = c
		return TestResult{Msg: "203.0.113.5:7878 refused the connection."}
	}
	g.testBtn.OnTapped()
	if tested.Server != "203.0.113.5" || tested.Port != 7878 {
		t.Fatalf("tested %+v", tested)
	}
	if !strings.HasPrefix(g.testLabel.Text, "✗ ") || g.testLabel.Importance != widget.DangerImportance {
		t.Fatalf("result %q (importance %v)", g.testLabel.Text, g.testLabel.Importance)
	}
	g.win.Resize(fyne.NewSize(560, g.win.Content().MinSize().Height))
	snapshot(t, g, "settings-test-failed")
	if _, found, _ := loadConfig(); found {
		t.Fatal("Test connection saved the settings")
	}

	g.tester = func(Config) TestResult {
		return TestResult{OK: true, Msg: "Connected to 203.0.113.5:7878, and the secret matches."}
	}
	g.testBtn.OnTapped()
	if !strings.HasPrefix(g.testLabel.Text, "✓ ") || g.testLabel.Importance != widget.SuccessImportance {
		t.Fatalf("result %q", g.testLabel.Text)
	}
	g.win.Resize(fyne.NewSize(560, g.win.Content().MinSize().Height))
	snapshot(t, g, "settings-test-ok")
}

func TestSaveAsksWhenTestFails(t *testing.T) {
	g := newTestGUI(t)
	fillClient(g)
	g.tester = func(Config) TestResult { return TestResult{Msg: "No answer from 203.0.113.5:7878."} }
	g.save()
	if _, found, _ := loadConfig(); found {
		t.Fatal("saved although the test failed and nobody confirmed")
	}
	snapshot(t, g, "settings-save-anyway")
	tapButton(t, g, "Save anyway")
	if cfg, found, _ := loadConfig(); !found || cfg.Server != "203.0.113.5" {
		t.Fatalf("Save anyway did not save (found=%v)", found)
	}
}

// tapButton taps the button labelled text in the window's top overlay (a
// dialog).
func tapButton(t *testing.T, g *gui, text string) {
	t.Helper()
	var find func(o fyne.CanvasObject) *widget.Button
	find = func(o fyne.CanvasObject) *widget.Button {
		switch v := o.(type) {
		case *widget.Button:
			if v.Text == text {
				return v
			}
		case *fyne.Container:
			for _, c := range v.Objects {
				if b := find(c); b != nil {
					return b
				}
			}
		}
		if w, ok := o.(fyne.Widget); ok {
			for _, c := range test.TempWidgetRenderer(t, w).Objects() {
				if b := find(c); b != nil {
					return b
				}
			}
		}
		return nil
	}
	top := g.win.Canvas().Overlays().Top()
	if top == nil {
		t.Fatal("no dialog shown")
	}
	b := find(top)
	if b == nil {
		t.Fatalf("no %q button in the dialog", text)
	}
	test.Tap(b)
}

type fakeDesk struct{ icon fyne.Resource }

func (*fakeDesk) SetSystemTrayMenu(*fyne.Menu)        {}
func (d *fakeDesk) SetSystemTrayIcon(r fyne.Resource) { d.icon = r }
func (*fakeDesk) SetSystemTrayWindow(fyne.Window)     {}

var _ desktop.App = (*fakeDesk)(nil)

func TestTrayIconDot(t *testing.T) {
	g := newTestGUI(t)
	d := &fakeDesk{}
	g.desk, g.trayIcons = d, makeTrayIcons()
	for _, step := range []struct {
		h      Health
		paused bool
		want   string
	}{
		{HealthDown, false, "tray-down.png"},
		{HealthOK, false, "tray-ok.png"},
		{HealthOK, true, "tray.png"},
		{HealthDown, false, "tray-down.png"},
	} {
		g.paused = step.paused
		g.setStatus(step.h, "status")
		if d.icon == nil || d.icon.Name() != step.want {
			t.Fatalf("health %v paused %v: icon %v, want %s", step.h, step.paused, d.icon, step.want)
		}
	}
}

func TestWithDotColors(t *testing.T) {
	b, err := withDot(trayColorPNG, dotGreen)
	if err != nil {
		t.Fatal(err)
	}
	img, _ := png.Decode(bytes.NewReader(b))
	size := img.Bounds().Dx()
	r, g, bl, _ := img.At(size*79/100, size*79/100).RGBA()
	if r>>8 != uint32(dotGreen.R) || g>>8 != uint32(dotGreen.G) || bl>>8 != uint32(dotGreen.B) {
		t.Fatalf("dot center is %02x%02x%02x", r>>8, g>>8, bl>>8)
	}
	orig, _ := png.Decode(bytes.NewReader(trayColorPNG))
	if img.At(size/2, size/4) != orig.At(size/2, size/4) {
		t.Fatal("the dot changed the icon away from its corner")
	}
	if os.Getenv("CLIPSYNC_SHOTS") != "" {
		for name, c := range map[string]color.NRGBA{"ok": dotGreen, "down": dotRed} {
			b, _ := withDot(iconPNG, c)
			os.WriteFile(filepath.Join(os.Getenv("CLIPSYNC_SHOTS"), "tray-"+name+".png"), b, 0o644)
		}
	}
}
