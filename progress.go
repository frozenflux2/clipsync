//go:build !nogui

package main

import (
	"fmt"
	"math"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/go-gl/glfw/v3.4/glfw"
)

// progressPopup is the small window at the bottom right of the screen that
// shows a file transfer. It stays above other windows, never takes the
// keyboard focus, and goes away by itself. Use it on the UI thread only.
type progressPopup struct {
	onCancel func()

	win     fyne.Window // nil where windows can't be placed (Wayland) or in tests
	content fyne.CanvasObject
	border  *canvas.Rectangle
	title   *widget.Label
	bar     *widget.ProgressBar
	detail  *widget.Label
	button  *widget.Button

	id      uint64 // the transfer shown
	started time.Time
	visible bool
	hiding  *time.Timer

	speed    float64 // bytes per second, smoothed
	lastDone int64
	lastAt   time.Time
}

const (
	popupWidth  = 420
	popupMargin = 16
	popupDelay  = 400 * time.Millisecond // quick transfers don't need a popup
	showDone    = 4 * time.Second
	showStopped = 3 * time.Second
	showFailed  = 10 * time.Second
)

func newProgressPopup(onCancel func()) *progressPopup {
	p := &progressPopup{onCancel: onCancel}
	p.border = canvas.NewRectangle(nil)
	p.border.StrokeWidth = 1
	p.title = widget.NewLabel("")
	p.title.TextStyle.Bold = true
	p.title.Truncation = fyne.TextTruncateEllipsis
	p.bar = widget.NewProgressBar()
	p.bar.TextFormatter = func() string { return "" } // the percentage is in the line below
	p.detail = widget.NewLabel("")
	p.detail.Wrapping = fyne.TextWrapWord
	p.button = widget.NewButton("Cancel", nil)
	p.content = container.NewStack(p.border, container.NewPadded(container.NewVBox(
		p.title,
		p.bar,
		container.NewBorder(nil, nil, nil, container.NewVBox(p.button), p.detail),
	)))
	return p
}

// open creates the window, hidden, once the app is running.
func (p *progressPopup) open(app fyne.App) {
	drv, ok := app.Driver().(desktop.Driver)
	if !ok || glfw.GetPlatform() == glfw.PlatformWayland {
		return // Wayland does not let apps place their windows
	}
	w := drv.CreateSplashWindow() // the only kind without a title bar
	d, ok := w.(desktop.Window)
	if !ok {
		return
	}
	w.SetTitle("ClipSync")
	d.RequestAlwaysOnTop()

	// Fyne creates the system's window on the first Show, and centers it. Get
	// that over with now, while there is nothing in it to see. The hint keeps
	// this window from taking the focus, now and whenever it is shown.
	glfw.WindowHint(glfw.FocusOnShow, glfw.False)
	w.Show()
	w.Hide()
	glfw.WindowHint(glfw.FocusOnShow, glfw.True)

	stylePopup(w)
	w.SetContent(p.content)
	p.win = w
}

// update shows what a transfer event says. It reports false if the event is
// worth showing but there is no window to show it in.
func (p *progressPopup) update(ev TransferEvent, now time.Time) bool {
	if ev.State == TransferRunning {
		if ev.ID != p.id {
			p.id, p.started = ev.ID, now
			p.speed, p.lastDone, p.lastAt = 0, ev.Done, now
		}
		p.measure(ev.Done, now)
		p.stopHiding()
		p.render(ev)
		if !p.visible && now.Sub(p.started) >= popupDelay {
			p.show()
		}
		return true
	}
	// The end of a transfer matters if the user has seen it, or if it failed.
	if ev.State != TransferFailed && (ev.ID != p.id || !p.visible) {
		return true
	}
	p.id = ev.ID
	p.render(ev)
	p.show()
	switch ev.State {
	case TransferDone:
		p.hideAfter(showDone)
	case TransferCancelled:
		p.hideAfter(showStopped)
	default:
		p.hideAfter(showFailed)
	}
	return p.win != nil
}

func (p *progressPopup) measure(done int64, now time.Time) {
	dt := now.Sub(p.lastAt).Seconds()
	if dt < 0.1 {
		return
	}
	rate := float64(done-p.lastDone) / dt
	if p.speed == 0 {
		p.speed = rate
	} else {
		p.speed = 0.85*p.speed + 0.15*rate
	}
	p.lastDone, p.lastAt = done, now
}

func (p *progressPopup) render(ev TransferEvent) {
	title, detail := transferText(ev, p.speed)
	p.title.SetText(title)
	p.detail.SetText(detail)
	p.bar.SetValue(transferFraction(ev))
	p.detail.Importance = widget.MediumImportance
	if ev.State == TransferFailed {
		p.detail.Importance = widget.DangerImportance
	}
	p.detail.Refresh()
	if ev.State == TransferRunning {
		p.bar.Show()
		p.button.SetText("Cancel")
		p.button.OnTapped = p.onCancel
	} else {
		if ev.State == TransferDone {
			p.bar.SetValue(1)
		} else {
			p.bar.Hide()
		}
		p.button.SetText("Close")
		p.button.OnTapped = p.hide
	}
	p.border.FillColor = theme.Color(theme.ColorNameBackground)
	p.border.StrokeColor = theme.Color(theme.ColorNameSeparator)
	p.border.Refresh()
	p.place()
}

// size is the popup's size: fixed width, as tall as the text needs.
func (p *progressPopup) size() fyne.Size {
	p.content.Resize(fyne.NewSize(popupWidth, p.content.MinSize().Height)) // wraps the text
	return fyne.NewSize(popupWidth, p.content.MinSize().Height)
}

// place puts the window at the bottom right of the main screen, clear of the
// Dock or taskbar.
func (p *progressPopup) place() {
	if p.win == nil {
		return
	}
	size := p.size()
	if p.win.Canvas().Size() != size {
		p.win.Resize(size)
	}
	mon := glfw.GetPrimaryMonitor()
	if mon == nil {
		return
	}
	scale := float64(p.win.Canvas().Scale())
	x, y, w, h := mon.GetWorkarea()
	x, y = bottomRight(x, y, w, h, float64(size.Width)*scale, float64(size.Height)*scale, popupMargin*scale)
	p.win.(desktop.Window).RequestPosition(x, y)
}

func bottomRight(x, y, w, h int, width, height, margin float64) (int, int) {
	return max(x, x+w-int(math.Ceil(width+margin))), max(y, y+h-int(math.Ceil(height+margin)))
}

func (p *progressPopup) show() {
	p.stopHiding()
	if p.visible {
		return
	}
	p.visible = true
	if p.win != nil {
		p.win.Show()
		p.place() // again, now that the screen's scale is certain
	}
}

func (p *progressPopup) hide() {
	p.stopHiding()
	p.visible = false
	if p.win != nil {
		p.win.Hide()
	}
}

func (p *progressPopup) hideAfter(d time.Duration) {
	p.stopHiding()
	var t *time.Timer
	t = time.AfterFunc(d, func() {
		fyne.Do(func() {
			if p.hiding == t { // nothing new was shown meanwhile
				p.hide()
			}
		})
	})
	p.hiding = t
}

func (p *progressPopup) stopHiding() {
	if p.hiding != nil {
		p.hiding.Stop()
		p.hiding = nil
	}
}

func transferFraction(ev TransferEvent) float64 {
	if ev.Total <= 0 {
		return 0
	}
	return math.Min(1, float64(ev.Done)/float64(ev.Total))
}

// transferText words an event: a title and a line of detail. speed is in
// bytes per second.
func transferText(ev TransferEvent, speed float64) (title, detail string) {
	verb, past, where := "Receiving ", "Received ", " from "+ev.Peer
	if ev.Sending {
		verb, past, where = "Sending ", "Sent ", " to "+ev.Peer
	}
	switch ev.State {
	case TransferRunning:
		title = verb + ev.What + where
		if ev.Done >= ev.Total {
			return title, "Finishing…"
		}
		detail = fmt.Sprintf("%d%% · %s of %s", int(100*transferFraction(ev)), humanSize(ev.Done), humanSize(ev.Total))
		if speed > 1 {
			detail += fmt.Sprintf(" · %s/s", humanSize(int64(speed)))
			if left := time.Duration(float64(ev.Total-ev.Done) / speed * float64(time.Second)); left > 3*time.Second {
				detail += " · " + timeLeft(left)
			}
		}
	case TransferDone:
		title, detail = past+ev.What, "Ready to paste here"
		if ev.Sending {
			detail = "Ready to paste on " + ev.Peer
		}
	case TransferCancelled:
		title, detail = "Stopped: "+ev.What, sentence(ev.Msg)
	default:
		title, detail = "Not received: "+ev.What, sentence(ev.Msg)
		if ev.Sending {
			title = "Not sent: " + ev.What
		}
	}
	return title, detail
}

func timeLeft(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s left", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min left", int(math.Ceil(d.Minutes())))
	}
	return "over an hour left"
}

// sentence starts s with a capital and ends it with a full stop.
func sentence(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return ""
	}
	if r[0] >= 'a' && r[0] <= 'z' && len(s) > 5 && s[:5] != "macOS" {
		r[0] -= 'a' - 'A'
	}
	if last := r[len(r)-1]; last != '.' && last != '!' && last != '?' {
		r = append(r, '.')
	}
	return string(r)
}
