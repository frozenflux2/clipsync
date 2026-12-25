//go:build !nogui

package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver"
	"github.com/ebitengine/purego/objc"
)

// stylePopup lets the popup appear on whichever desktop (Space) is showing,
// including over a full-screen app such as a remote desktop.
func stylePopup(w fyne.Window) {
	const (
		canJoinAllSpaces    = 1 << 0
		ignoresCycle        = 1 << 6
		fullScreenAuxiliary = 1 << 8
	)
	n, ok := w.(driver.NativeWindow)
	if !ok {
		return
	}
	n.RunNative(func(ctx any) {
		if c, ok := ctx.(driver.MacWindowContext); ok && c.NSWindow != 0 {
			objc.ID(c.NSWindow).Send(objc.RegisterName("setCollectionBehavior:"),
				uint(canJoinAllSpaces|ignoresCycle|fullScreenAuxiliary))
		}
	})
}
