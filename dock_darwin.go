//go:build darwin && !nogui

package main

import "github.com/go-gl/glfw/v3.4/glfw"

// hideFromDock keeps ClipSync out of the Dock and the app switcher.
//
// Info.plist already says LSUIElement, but GLFW (which Fyne uses for its
// windows) turns every app into a regular Dock app when it starts, unless its
// "Cocoa menubar" init hint is off. Must run on the main thread before Fyne
// starts GLFW, which happens in App.Run.
func hideFromDock() {
	glfw.InitHint(glfw.CocoaMenubar, glfw.False)
}
