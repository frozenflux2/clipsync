package main

import (
	"context"
	"runtime"
	"time"

	"github.com/ebitengine/purego/objc"
)

// watchInterval is how often the Mac's clipboard is checked. macOS does not
// announce changes, but the check is only a look at a counter. The clipboard
// library looks once a second, which let remote desktop apps get in first.
const watchInterval = 250 * time.Millisecond

func watchBoard(ctx context.Context) <-chan struct{} {
	return watchPasteboard(ctx, objc.ID(objc.GetClass("NSPasteboard")).Send(objc.RegisterName("generalPasteboard")))
}

func watchPasteboard(ctx context.Context, pb objc.ID) <-chan struct{} {
	out := make(chan struct{})
	count := func() int { return int(pb.Send(objc.RegisterName("changeCount"))) }
	last := count()
	go func() {
		defer close(out)
		tick := time.NewTicker(watchInterval)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			// An app first clears the clipboard and then fills it. Until it has,
			// there is nothing to read, so look again at the next tick.
			now := count()
			if now == last || pasteboardEmpty(pb) {
				continue
			}
			last = now
			select {
			case out <- struct{}{}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

func pasteboardEmpty(pb objc.ID) bool {
	runtime.LockOSThread() // an autorelease pool belongs to a thread
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("alloc")).Send(objc.RegisterName("init"))
	defer pool.Send(objc.RegisterName("drain"))
	types := pb.Send(objc.RegisterName("types"))
	return types == 0 || types.Send(objc.RegisterName("count")) == 0
}
