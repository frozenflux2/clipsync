package main

import (
	"context"
	"testing"
	"time"

	"github.com/ebitengine/purego/objc"
)

// Uses a clipboard of its own, not the user's.
func TestWatchPasteboard(t *testing.T) {
	if _, err := newSystemBoard(); err != nil { // loads AppKit
		t.Skip(err)
	}
	str := func(s string) objc.ID {
		return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), s)
	}
	pb := objc.ID(objc.GetClass("NSPasteboard")).Send(objc.RegisterName("pasteboardWithUniqueName"))
	pb.Send(objc.RegisterName("retain"))
	defer pb.Send(objc.RegisterName("releaseGlobally"))
	write := func(s string) {
		pb.Send(objc.RegisterName("setString:forType:"), str(s), str("public.utf8-plain-text"))
	}
	clear := func() { pb.Send(objc.RegisterName("clearContents")) }
	clear()
	write("before")

	ctx, cancel := context.WithCancel(context.Background())
	changes := watchPasteboard(ctx, pb)
	expect := func(what string, want bool) {
		t.Helper()
		select {
		case <-changes:
			if !want {
				t.Fatalf("a change was reported: %s", what)
			}
		case <-time.After(4 * watchInterval):
			if want {
				t.Fatalf("no change was reported: %s", what)
			}
		}
	}
	expect("nothing happened", false)
	clear()
	expect("cleared but not filled yet", false)
	write("one")
	expect("a copy", true)
	expect("the same copy", false)
	clear()
	write("one")
	expect("the same thing copied again", true)
	cancel()
	for range changes {
	}
}
