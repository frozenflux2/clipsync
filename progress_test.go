//go:build !nogui

package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"
)

func TestTransferText(t *testing.T) {
	const mb = 1 << 20
	for _, tc := range []struct {
		ev            TransferEvent
		speed         float64
		title, detail string
	}{
		{TransferEvent{Sending: true, Peer: "1.2.3.4", What: "Photos", Done: 460 * mb, Total: 1024 * mb}, 12 * mb,
			"Sending Photos to 1.2.3.4", "44% · 460 MB of 1.0 GB · 12.0 MB/s · 47 s left"},
		{TransferEvent{Peer: "vps", What: "3 items", Total: 100 * mb}, 0,
			"Receiving 3 items from vps", "0% · 0 B of 100 MB"},
		{TransferEvent{Peer: "vps", What: "a", Done: 5, Total: 5}, 1, "Receiving a from vps", "Finishing…"},
		{TransferEvent{Sending: true, Peer: "vps", What: "a", State: TransferDone}, 1, "Sent a", "Ready to paste on vps"},
		{TransferEvent{Peer: "vps", What: "a", State: TransferDone}, 1, "Received a", "Ready to paste here"},
		{TransferEvent{Peer: "vps", What: "a", State: TransferCancelled, Msg: "something else was copied"}, 1,
			"Stopped: a", "Something else was copied."},
		{TransferEvent{Sending: true, What: "a", State: TransferFailed, Msg: "vps: not enough disk space"}, 1,
			"Not sent: a", "Vps: not enough disk space."},
	} {
		title, detail := transferText(tc.ev, tc.speed)
		if title != tc.title || detail != tc.detail {
			t.Errorf("%+v:\n got %q, %q\nwant %q, %q", tc.ev, title, detail, tc.title, tc.detail)
		}
	}
}

func TestBottomRight(t *testing.T) {
	// A 1920x1080 screen with a 40 pixel taskbar, and one left of the main one.
	if x, y := bottomRight(0, 0, 1920, 1040, 360, 120, 16); x != 1544 || y != 904 {
		t.Errorf("%d, %d", x, y)
	}
	if x, y := bottomRight(-1280, 25, 1280, 900, 360, 120, 16); x != -376 || y != 789 {
		t.Errorf("%d, %d", x, y)
	}
	// Never off the top left of a tiny screen.
	if x, y := bottomRight(0, 0, 300, 100, 360, 120, 16); x != 0 || y != 0 {
		t.Errorf("%d, %d", x, y)
	}
}

func TestPopupShowsOnlyWhatMatters(t *testing.T) {
	test.NewApp()
	cancelled := false
	p := newProgressPopup(func() { cancelled = true })
	now := time.Now()
	at := func(d time.Duration) time.Time { return now.Add(d) }

	// Quick transfers come and go unseen.
	p.update(TransferEvent{ID: 1, Total: 100}, now)
	p.update(TransferEvent{ID: 1, Total: 100, Done: 50}, at(250*time.Millisecond))
	p.update(TransferEvent{ID: 1, Total: 100, Done: 100, State: TransferDone}, at(300*time.Millisecond))
	if p.visible {
		t.Fatal("shown for a quick transfer")
	}
	// Longer ones show up, and say so when they are done.
	p.update(TransferEvent{ID: 2, Total: 100}, now)
	p.update(TransferEvent{ID: 2, Total: 100, Done: 50}, at(500*time.Millisecond))
	if !p.visible || p.button.Text != "Cancel" || p.bar.Value != 0.5 {
		t.Fatalf("visible %v, button %q, bar %v", p.visible, p.button.Text, p.bar.Value)
	}
	p.button.OnTapped()
	if !cancelled {
		t.Fatal("Cancel did nothing")
	}
	// The end of an older transfer does not replace the one in progress.
	p.update(TransferEvent{ID: 1, State: TransferCancelled}, at(600*time.Millisecond))
	if p.id != 2 || p.button.Text != "Cancel" {
		t.Fatal("an old transfer took over")
	}
	p.update(TransferEvent{ID: 2, Total: 100, Done: 100, State: TransferDone}, at(time.Second))
	if !p.visible || p.button.Text != "Close" || p.hiding == nil {
		t.Fatal("the end is not shown")
	}
	p.button.OnTapped()
	if p.visible {
		t.Fatal("Close did nothing")
	}
	// Failures always show.
	p.update(TransferEvent{ID: 3, State: TransferFailed, Msg: "x"}, at(2*time.Second))
	if !p.visible {
		t.Fatal("a failure was not shown")
	}
	p.hide()
}

func TestPopupLooks(t *testing.T) {
	a := test.NewApp()
	const mb = 1 << 20
	for name, ev := range map[string]TransferEvent{
		"popup-running": {Sending: true, Peer: "203.0.113.5", What: "Holiday photos 2026", Done: 460 * mb, Total: 1024 * mb},
		"popup-done":    {Peer: "203.0.113.5", What: "3 items", State: TransferDone},
		"popup-failed": {Sending: true, What: "backup.zip", State: TransferFailed,
			Msg: "Bigger than the 1.0 GB limit. You can raise it in Settings."},
	} {
		p := newProgressPopup(func() {})
		w := a.NewWindow("")
		w.SetPadded(false)
		w.SetContent(p.content)
		p.speed = 12 * mb
		p.render(ev)
		size := p.size()
		if size.Width != popupWidth || size.Height < 80 || size.Height > 200 {
			t.Errorf("%s: size %v", name, size)
		}
		if dir := os.Getenv("CLIPSYNC_SHOTS"); dir != "" {
			w.Resize(size)
			f, err := os.Create(filepath.Join(dir, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			png.Encode(f, w.Canvas().Capture())
			f.Close()
		}
	}
}

func TestMenuShowsTransfer(t *testing.T) {
	g := newTestGUI(t)
	now := time.Now()
	g.showTransfer(TransferEvent{ID: 1, Sending: true, What: "Photos", Done: 47, Total: 100}, now)
	if g.transfer != "Sending Photos: 40%" {
		t.Fatalf("menu says %q", g.transfer)
	}
	g.showTransfer(TransferEvent{ID: 1, Sending: true, What: "Photos", State: TransferDone}, now)
	if g.transfer != "" {
		t.Fatalf("menu still says %q", g.transfer)
	}
}
