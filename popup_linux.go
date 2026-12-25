//go:build !nogui

package main

/*
#cgo pkg-config: x11
#include <X11/Xlib.h>
#include <X11/Xatom.h>
#include <X11/Xutil.h>

static void clipsync_mark_notification(unsigned long win) {
	Display *d = XOpenDisplay(NULL);
	if (!d) return;
	Atom type = XInternAtom(d, "_NET_WM_WINDOW_TYPE", False);
	Atom note = XInternAtom(d, "_NET_WM_WINDOW_TYPE_NOTIFICATION", False);
	XChangeProperty(d, (Window)win, type, XA_ATOM, 32, PropModeReplace, (unsigned char *)&note, 1);
	XWMHints *h = XGetWMHints(d, (Window)win);
	if (!h) h = XAllocWMHints();
	if (h) {
		h->flags |= InputHint;
		h->input = False; // never give it the keyboard
		XSetWMHints(d, (Window)win, h);
		XFree(h);
	}
	XCloseDisplay(d);
}
*/
import "C"

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver"
)

// stylePopup tells the window manager that this is a notification: keep it on
// top, out of the window list, and don't give it the keyboard focus.
func stylePopup(w fyne.Window) {
	n, ok := w.(driver.NativeWindow)
	if !ok {
		return
	}
	n.RunNative(func(ctx any) {
		if c, ok := ctx.(driver.X11WindowContext); ok && c.WindowHandle != 0 {
			C.clipsync_mark_notification(C.ulong(c.WindowHandle))
		}
	})
}
