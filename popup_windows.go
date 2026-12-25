//go:build !nogui

package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver"
	"golang.org/x/sys/windows"
)

// stylePopup keeps the popup out of the taskbar and Alt+Tab, and stops a click
// on it from taking the keyboard focus.
func stylePopup(w fyne.Window) {
	const (
		gwlExStyle     = ^uintptr(19) // -20
		wsExToolWindow = 0x00000080
		wsExAppWindow  = 0x00040000
		wsExNoActivate = 0x08000000
	)
	n, ok := w.(driver.NativeWindow)
	if !ok {
		return
	}
	user32 := windows.NewLazySystemDLL("user32.dll")
	get, set := user32.NewProc("GetWindowLongPtrW"), user32.NewProc("SetWindowLongPtrW")
	n.RunNative(func(ctx any) {
		if c, ok := ctx.(driver.WindowsWindowContext); ok && c.HWND != 0 && get.Find() == nil && set.Find() == nil {
			style, _, _ := get.Call(c.HWND, gwlExStyle)
			set.Call(c.HWND, gwlExStyle, style&^wsExAppWindow|wsExToolWindow|wsExNoActivate)
		}
	})
}
