//go:build !nogui

package main

import (
	"context"
	_ "embed"
	"fmt"
	"image/color"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

//go:embed assets/icon.png
var iconPNG []byte

//go:embed assets/tray-color.png
var trayColorPNG []byte

const appID = "dev.clipsync.ClipSync"

var (
	sizeChoices     = []string{"10 MB", "25 MB", "50 MB", "100 MB", "200 MB"}
	fileSizeChoices = []int{100, 500, 1 << 10, 5 << 10, 10 << 10, 50 << 10} // in MB
)

const (
	modeClientLabel = "Client: connects to the remote machine"
	modeServerLabel = "Server: this is the remote machine"
)

type gui struct {
	app fyne.App
	eng *Engine
	cfg Config // as last saved

	status string
	health Health
	paused bool

	fileSizes map[string]int // MB by label, for fileSizeSelect

	popup    *progressPopup
	transfer string // what the menu says about a file transfer, if there is one

	desk      desktop.App
	trayIcons map[string]fyne.Resource // "plain", "ok", "down"
	trayShown string

	// Replaceable in tests: the connection check, and how it is run
	// off the UI thread.
	tester func(Config) TestResult
	async  func(func())

	menu                              *fyne.Menu
	statusItem, pauseItem, loginItem  *fyne.MenuItem
	win                               fyne.Window
	statusLabel, errLabel             *widget.Label
	modeRadio                         *widget.RadioGroup
	serverEntry, portEntry, secretBox *widget.Entry
	sizeSelect                        *widget.Select
	fileSizeSelect                    *widget.Select
	loginCheck, notifyCheck           *widget.Check
	filesCheck                        *widget.Check
	testLabel                         *widget.Label
	testBtn, saveBtn                  *widget.Button
}

func runApp() error {
	logPath := setupLogging()
	hideFromDock()

	a := app.NewWithID(appID)
	a.SetIcon(fyne.NewStaticResource("icon.png", iconPNG))
	g := newGUI(a)

	if !claimInstance(func() { fyne.Do(g.showSettings) }) {
		log.Print("ClipSync is already running; showing its settings")
		return nil
	}
	refreshAutostart()

	board, err := newSystemBoard()
	if err != nil {
		return err
	}
	g.eng = newEngine(board, log.Printf, func(string, ...any) {})
	g.eng.OnStatus = func(h Health, s string) { fyne.Do(func() { g.setStatus(h, s) }) }
	g.eng.OnReceive = g.notifyReceived
	g.eng.OnTransfer = func(ev TransferEvent) { fyne.Do(func() { g.showTransfer(ev, time.Now()) }) }
	if g.eng.Store, err = newFileStore(); err != nil {
		log.Printf("files can't be synced: %v", err)
	}

	g.buildTray(logPath)
	g.buildSettings()

	cfg, found, err := loadConfig()
	if err != nil {
		log.Printf("could not read settings: %v", err)
	}
	g.cfg = cfg
	ready := found && cfg.Validate() == nil
	if !ready {
		g.setStatus(HealthDown, "Not set up yet")
	}
	a.Lifecycle().SetOnStarted(func() {
		g.popup.open(a)
		if ready {
			go g.eng.Apply(cfg)
		} else {
			// First run: start at login unless the user unticks it.
			g.showSettingsWith(cfg, true)
		}
	})

	log.Printf("ClipSync %s started (%s/%s)", version, runtime.GOOS, runtime.GOARCH)
	a.Run()
	g.eng.Stop()
	return nil
}

// setupLogging writes the log to a file next to the settings, since the app
// has no terminal, and returns its path.
func setupLogging() string {
	dir, err := configDir()
	if err != nil {
		return ""
	}
	os.MkdirAll(dir, 0o700)
	path := filepath.Join(dir, "clipsync.log")
	if st, err := os.Stat(path); err == nil && st.Size() > 2<<20 {
		os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return ""
	}
	// File first: in a Windows GUI app stderr is not connected, and
	// MultiWriter stops at the first writer that fails.
	log.SetOutput(io.MultiWriter(f, os.Stderr))
	log.SetFlags(log.Ldate | log.Ltime)
	return path
}

func newGUI(a fyne.App) *gui {
	g := &gui{app: a, async: func(f func()) { go f() }}
	g.tester = func(cfg Config) TestResult { return testConnection(context.Background(), cfg, g.eng) }
	g.popup = newProgressPopup(func() { go g.eng.CancelTransfer() })
	return g
}

// The tray icon: the app icon with a green dot when clips can sync and a red
// one when they can't; no dot while paused.
func makeTrayIcons() map[string]fyne.Resource {
	icons := map[string]fyne.Resource{"plain": fyne.NewStaticResource("tray.png", trayColorPNG)}
	for name, c := range map[string]color.NRGBA{"ok": dotGreen, "down": dotRed} {
		b, err := withDot(trayColorPNG, c)
		if err != nil {
			log.Printf("tray icon: %v", err)
			b = trayColorPNG
		}
		icons[name] = fyne.NewStaticResource("tray-"+name+".png", b)
	}
	return icons
}

func (g *gui) buildTray(logPath string) {
	desk, ok := g.app.(desktop.App)
	if !ok {
		log.Print("no system tray on this platform")
		return
	}
	g.statusItem = fyne.NewMenuItem("Starting…", nil)
	g.statusItem.Disabled = true

	g.pauseItem = fyne.NewMenuItem("Pause syncing", func() {
		g.paused = !g.paused
		g.eng.SetPaused(g.paused)
		g.pauseItem.Checked = g.paused
		g.refreshStatus()
	})
	g.loginItem = fyne.NewMenuItem("Start at login", func() {
		on := !autostartEnabled()
		if err := setAutostart(on); err != nil {
			log.Printf("start at login: %v", err)
		}
		g.loginItem.Checked = autostartEnabled()
		g.menu.Refresh()
	})
	g.loginItem.Checked = autostartEnabled()

	settings := fyne.NewMenuItem("Settings…", g.showSettings)
	openLog := fyne.NewMenuItem("Open log", func() {
		if logPath != "" {
			g.app.OpenURL(&url.URL{Scheme: "file", Path: filepath.ToSlash(logPath)})
		}
	})
	quit := fyne.NewMenuItem("Quit ClipSync", func() { g.app.Quit() })
	quit.IsQuit = true

	items := []*fyne.MenuItem{
		g.statusItem,
		fyne.NewMenuItemSeparator(),
		g.pauseItem,
		settings,
		g.loginItem,
		openLog,
		fyne.NewMenuItemSeparator(),
	}
	if uninstallAvailable() {
		items = append(items, fyne.NewMenuItem("Uninstall ClipSync…", g.confirmUninstall))
	}
	g.menu = fyne.NewMenu("ClipSync", append(items, quit)...)
	desk.SetSystemTrayMenu(g.menu)
	g.desk = desk
	g.trayIcons = makeTrayIcons()
	g.refreshStatus()
}

func (g *gui) setStatus(h Health, s string) {
	g.health, g.status = h, s
	g.refreshStatus()
}

func (g *gui) refreshStatus() {
	text := g.status
	if g.paused {
		text = "Paused · " + text
	}
	if g.statusItem != nil {
		g.statusItem.Label = text
		if g.transfer != "" {
			g.statusItem.Label = g.transfer
		}
		g.menu.Refresh()
	}
	if g.statusLabel != nil {
		g.statusLabel.SetText(text)
		g.statusLabel.Importance = statusImportance(g.health, g.paused)
		g.statusLabel.Refresh()
	}
	if g.desk != nil && g.trayIcons != nil {
		name := "down"
		switch {
		case g.paused:
			name = "plain"
		case g.health == HealthOK:
			name = "ok"
		}
		if name != g.trayShown {
			g.trayShown = name
			g.desk.SetSystemTrayIcon(g.trayIcons[name])
		}
	}
}

func statusImportance(h Health, paused bool) widget.Importance {
	switch {
	case paused:
		return widget.WarningImportance
	case h == HealthOK:
		return widget.SuccessImportance
	}
	return widget.DangerImportance
}

// showTransfer shows a file transfer in the popup and in the menu.
func (g *gui) showTransfer(ev TransferEvent, now time.Time) {
	menu := ""
	if ev.State == TransferRunning {
		verb := "Receiving"
		if ev.Sending {
			verb = "Sending"
		}
		// In steps of 10%: each change rebuilds the menu, which may be open.
		menu = fmt.Sprintf("%s %s: %d%%", verb, ev.What, int(10*transferFraction(ev))*10)
	}
	if menu != g.transfer {
		g.transfer = menu
		g.refreshStatus()
	}
	if !g.popup.update(ev, now) && ev.State == TransferFailed {
		title, detail := transferText(ev, 0)
		g.app.SendNotification(fyne.NewNotification(title, detail))
	}
}

func (g *gui) notifyReceived(s Snapshot, from string, cfg Config) {
	if !cfg.Notify {
		return
	}
	if len(s.Files) > 0 {
		names := make([]string, len(s.Files))
		for i, f := range s.Files {
			names[i] = filepath.Base(f)
		}
		g.app.SendNotification(fyne.NewNotification("Files received",
			fmt.Sprintf("%s from %s, ready to paste.", describeFiles(names), from)))
		return
	}
	what := "Text"
	if len(s.Image) > 0 {
		what = "Image"
	}
	g.app.SendNotification(fyne.NewNotification(
		what+" received",
		fmt.Sprintf("%s from %s, ready to paste.", strings.TrimPrefix(s.String(), strings.ToLower(what)+" "), from),
	))
}

func (g *gui) buildSettings() {
	w := g.app.NewWindow("ClipSync Settings")
	w.SetCloseIntercept(w.Hide) // keep running in the tray
	g.win = w

	g.statusLabel = widget.NewLabel("")
	g.statusLabel.Wrapping = fyne.TextWrapWord
	g.statusLabel.TextStyle.Bold = true

	g.serverEntry = widget.NewEntry()
	g.serverEntry.SetPlaceHolder("e.g. 203.0.113.5 or vps.example.com")
	g.portEntry = widget.NewEntry()
	g.portEntry.SetPlaceHolder("7878")
	g.secretBox = widget.NewPasswordEntry()
	g.secretBox.SetPlaceHolder("Paste or generate a secret")

	var form *widget.Form
	// Hints must be non-empty when the form is built for Fyne to show them.
	serverItem := &widget.FormItem{Text: "Server address", Widget: g.serverEntry,
		HintText: "The IP or host name of the computer running ClipSync as server."}
	portItem := &widget.FormItem{Text: "Port", Widget: g.portEntry, HintText: "The port the server listens on."}
	g.modeRadio = widget.NewRadioGroup([]string{modeClientLabel, modeServerLabel}, func(choice string) {
		if choice == modeServerLabel {
			g.serverEntry.Disable()
			serverItem.HintText = "Not needed: clients connect to this computer."
			portItem.HintText = "The port to listen on. Open it in the firewall."
		} else {
			g.serverEntry.Enable()
			serverItem.HintText = "The IP or host name of the computer running ClipSync as server."
			portItem.HintText = "The port the server listens on."
		}
		if form != nil {
			form.Refresh()
		}
	})
	g.modeRadio.Required = true

	generate := widget.NewButtonWithIcon("Generate", theme.ViewRefreshIcon(), func() {
		set := func() {
			s, err := generateSecret()
			if err == nil {
				g.secretBox.SetText(s)
			}
		}
		if g.secretBox.Text == "" {
			set()
			return
		}
		dialog.ShowConfirm("Make a new secret?",
			"The other computer will need the new secret too,\nand stays disconnected until it has it.",
			func(ok bool) {
				if ok {
					set()
				}
			}, w)
	})
	copySecret := widget.NewButtonWithIcon("Copy", theme.ContentCopyIcon(), func() {
		g.app.Clipboard().SetContent(strings.TrimSpace(g.secretBox.Text))
	})
	secretRow := container.NewBorder(nil, nil, nil, container.NewHBox(generate, copySecret), g.secretBox)

	g.sizeSelect = widget.NewSelect(sizeChoices, nil)
	g.loginCheck = widget.NewCheck("Start ClipSync when I log in", nil)
	g.notifyCheck = widget.NewCheck("Show a notification when a clip arrives", nil)
	g.fileSizeSelect = widget.NewSelect(nil, nil)
	g.filesCheck = widget.NewCheck("Sync copied files and folders", func(on bool) {
		if on {
			g.fileSizeSelect.Enable()
		} else {
			g.fileSizeSelect.Disable()
		}
	})

	form = widget.NewForm(
		widget.NewFormItem("This computer", g.modeRadio),
		serverItem,
		portItem,
		&widget.FormItem{Text: "Secret", Widget: secretRow, HintText: "Must be the same on both computers."},
		&widget.FormItem{Text: "Largest clip", Widget: g.sizeSelect, HintText: "Bigger text and images are not synced."},
		&widget.FormItem{Text: "Files", Widget: g.filesCheck},
		&widget.FormItem{Text: "Largest file copy", Widget: g.fileSizeSelect, HintText: "Bigger copies are not sent. Set it on both computers."},
	)

	g.testLabel = widget.NewLabel("")
	g.testLabel.Wrapping = fyne.TextWrapWord
	g.testLabel.Hide()
	g.testBtn = widget.NewButtonWithIcon("Test connection", theme.SearchIcon(), g.testNow)

	g.errLabel = widget.NewLabel("")
	g.errLabel.Importance = widget.DangerImportance
	g.errLabel.Wrapping = fyne.TextWrapWord
	g.errLabel.Hide()

	cancel := widget.NewButton("Cancel", w.Hide)
	save := widget.NewButtonWithIcon("Save", theme.ConfirmIcon(), g.save)
	save.Importance = widget.HighImportance
	g.saveBtn = save

	content := container.NewVBox(
		widget.NewCard("", "", container.NewBorder(nil, nil, widget.NewIcon(theme.InfoIcon()), nil, g.statusLabel)),
		form,
		container.NewHBox(g.testBtn),
		g.testLabel,
		widget.NewSeparator(),
		g.loginCheck,
		g.notifyCheck,
		g.errLabel,
		container.NewHBox(versionLabel(), layout.NewSpacer(), cancel, save),
	)
	w.SetContent(container.NewPadded(content))
	w.Resize(fyne.NewSize(560, 0))
	w.SetFixedSize(true)
	g.refreshStatus()
}

func versionLabel() *widget.Label {
	l := widget.NewLabel("ClipSync " + version)
	l.Importance = widget.LowImportance
	return l
}

func (g *gui) showSettings() { g.showSettingsWith(g.cfg, false) }

// showSettingsWith fills the window from cfg and brings it to the front.
func (g *gui) showSettingsWith(cfg Config, firstRun bool) {
	if cfg.Mode == ModeServer {
		g.modeRadio.SetSelected(modeServerLabel)
	} else {
		g.modeRadio.SetSelected(modeClientLabel)
	}
	g.serverEntry.SetText(cfg.Server)
	g.portEntry.SetText(strconv.Itoa(cfg.Port))
	g.secretBox.SetText(cfg.Secret)
	g.sizeSelect.SetSelected(sizeLabel(cfg.MaxMB))
	g.notifyCheck.SetChecked(cfg.Notify)
	g.setFileSizes(cfg.MaxFileMB)
	g.filesCheck.SetChecked(cfg.SyncFiles)
	g.filesCheck.OnChanged(cfg.SyncFiles) // also when that changed nothing
	login := autostartEnabled()
	if firstRun && !(runtime.GOOS == "windows" && uninstallAvailable()) {
		login = true // on by default, unless the Windows installer already asked
	}
	g.loginCheck.SetChecked(login)
	g.errLabel.Hide()
	g.testLabel.Hide()
	g.setBusy(false)
	g.win.Show()
	g.win.RequestFocus()
}

func sizeLabel(mb int) string {
	label := fmt.Sprintf("%d MB", mb)
	for _, c := range sizeChoices {
		if c == label {
			return c
		}
	}
	return "50 MB"
}

// setFileSizes fills the list of file size limits and selects mb, which is
// added if someone put another number in the settings file.
func (g *gui) setFileSizes(mb int) {
	g.fileSizes = map[string]int{}
	var labels []string
	sizes := fileSizeChoices
	if !slices.Contains(sizes, mb) {
		sizes = append(slices.Clone(sizes), mb)
		slices.Sort(sizes)
	}
	for _, s := range sizes {
		label := fmt.Sprintf("%d MB", s)
		if s%1024 == 0 {
			label = fmt.Sprintf("%d GB", s/1024)
		}
		g.fileSizes[label] = s
		labels = append(labels, label)
		if s == mb {
			g.fileSizeSelect.Selected = label
		}
	}
	g.fileSizeSelect.SetOptions(labels)
}

// readForm returns the settings as typed, cleaned up and checked.
func (g *gui) readForm() (Config, error) {
	mode := ModeClient
	if g.modeRadio.Selected == modeServerLabel {
		mode = ModeServer
	}
	port := 0 // empty: Normalize fills in the default
	if p := strings.TrimSpace(g.portEntry.Text); p != "" {
		var err error
		if port, err = strconv.Atoi(p); err != nil {
			return Config{}, fmt.Errorf("The port must be a number from 1 to 65535.")
		}
	}
	mb, _ := strconv.Atoi(strings.TrimSuffix(g.sizeSelect.Selected, " MB"))
	cfg := Config{
		Mode:   mode,
		Server: g.serverEntry.Text,
		Port:   port,
		Secret: g.secretBox.Text,
		MaxMB:  mb,
		Notify: g.notifyCheck.Checked,

		SyncFiles: g.filesCheck.Checked,
		MaxFileMB: g.fileSizes[g.fileSizeSelect.Selected],
	}.Normalize()
	return cfg, cfg.Validate()
}

// runTest checks cfg off the UI thread, showing progress and the result
// under the form, then calls done on the UI thread.
func (g *gui) runTest(cfg Config, done func(TestResult)) {
	g.setBusy(true)
	g.errLabel.Hide()
	g.showTestResult(nil)
	g.async(func() {
		r := g.tester(cfg)
		fyne.Do(func() {
			g.setBusy(false)
			g.showTestResult(&r)
			if done != nil {
				done(r)
			}
		})
	})
}

func (g *gui) setBusy(busy bool) {
	if g.testBtn == nil {
		return
	}
	if busy {
		g.testBtn.Disable()
		g.saveBtn.Disable()
	} else {
		g.testBtn.Enable()
		g.saveBtn.Enable()
	}
}

// showTestResult shows r in green or red, or "Testing…" for nil.
func (g *gui) showTestResult(r *TestResult) {
	switch {
	case r == nil:
		g.testLabel.SetText("Testing…")
		g.testLabel.Importance = widget.MediumImportance
	case r.OK:
		g.testLabel.SetText("✓ " + r.Msg)
		g.testLabel.Importance = widget.SuccessImportance
	default:
		g.testLabel.SetText("✗ " + r.Msg)
		g.testLabel.Importance = widget.DangerImportance
	}
	g.testLabel.Show()
	g.testLabel.Refresh()
	g.fitWindow()
}

func (g *gui) testNow() {
	cfg, err := g.readForm()
	if err != nil {
		g.showTestResult(&TestResult{Msg: err.Error()})
		return
	}
	g.runTest(cfg, nil)
}

// save tests the connection first; if the test fails it asks whether to
// save anyway (the other computer may just be off right now).
func (g *gui) save() {
	cfg, err := g.readForm()
	if err != nil {
		g.showError(err.Error())
		return
	}
	g.runTest(cfg, func(r TestResult) {
		if r.OK {
			g.commit(cfg)
			return
		}
		msg := widget.NewLabel(r.Msg + "\n\nSave these settings anyway? ClipSync keeps trying in the background.")
		msg.Wrapping = fyne.TextWrapWord
		d := dialog.NewCustomConfirm("Connection test failed", "Save anyway", "Cancel", msg, func(ok bool) {
			if ok {
				g.commit(cfg)
			}
		}, g.win)
		d.Resize(fyne.NewSize(460, 0))
		d.Show()
	})
}

// commit saves cfg, applies it, and closes the window.
func (g *gui) commit(cfg Config) {
	if err := saveConfig(cfg); err != nil {
		g.showError("Could not save the settings: " + err.Error())
		return
	}
	if err := setAutostart(g.loginCheck.Checked); err != nil {
		g.showError("Saved, but could not change Start at login: " + err.Error())
		return
	}
	if g.loginItem != nil {
		g.loginItem.Checked = autostartEnabled()
		g.menu.Refresh()
	}
	g.cfg = cfg
	g.errLabel.Hide()
	g.win.Hide()
	log.Printf("settings saved: %s mode, %s", cfg.Mode, cfg.addr())
	go g.eng.Apply(cfg)
}

func (g *gui) showError(msg string) {
	g.errLabel.SetText(msg)
	g.errLabel.Show()
	g.fitWindow()
}

// fitWindow resizes the settings window to its content after a message
// appears or goes.
func (g *gui) fitWindow() {
	g.win.Resize(fyne.NewSize(560, g.win.Content().MinSize().Height))
}

// confirmUninstall asks before removing ClipSync. On Windows the installer's
// uninstaller asks instead, with its own window.
func (g *gui) confirmUninstall() {
	if runtime.GOOS == "windows" {
		g.uninstall()
		return
	}
	w := g.app.NewWindow("Uninstall ClipSync")
	msg := widget.NewLabel("Remove ClipSync and everything it stored from this computer?\n\n" +
		"This quits ClipSync and removes the app, its login item, and its settings, secret and log.")
	msg.Wrapping = fyne.TextWrapWord
	cancel := widget.NewButton("Cancel", w.Close)
	remove := widget.NewButtonWithIcon("Uninstall", theme.DeleteIcon(), func() {
		w.Close()
		g.uninstall()
	})
	remove.Importance = widget.DangerImportance
	w.SetContent(container.NewPadded(container.NewVBox(
		container.NewBorder(nil, nil, widget.NewIcon(theme.WarningIcon()), nil, msg),
		container.NewHBox(layout.NewSpacer(), cancel, remove),
	)))
	w.Resize(fyne.NewSize(440, 0))
	w.SetFixedSize(true)
	w.CenterOnScreen()
	w.Show()
	w.RequestFocus()
}

// uninstall runs off the UI thread: on Linux it waits for the password
// prompt and the package removal.
func (g *gui) uninstall() {
	log.Print("uninstalling")
	go func() {
		err := startUninstall()
		fyne.Do(func() {
			if err != nil {
				log.Printf("uninstall: %v", err)
				g.win.Show()
				dialog.ShowError(err, g.win)
				return
			}
			g.eng.Stop()
			g.app.Quit()
		})
	}()
}
