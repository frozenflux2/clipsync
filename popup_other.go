//go:build !nogui && !darwin && !windows && !linux

package main

import "fyne.io/fyne/v2"

func stylePopup(fyne.Window) {}
