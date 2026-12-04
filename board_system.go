package main

import (
	"context"
	"errors"
	"fmt"

	"golang.design/x/clipboard"
)

// systemBoard is the operating system's clipboard. The library converts
// between each platform's native image types (TIFF/PNG on macOS, DIB on
// Windows) and PNG, which is what travels over the wire.
type systemBoard struct{}

func newSystemBoard() (Board, error) {
	if err := clipboard.Init(); err != nil {
		return nil, fmt.Errorf("cannot reach the clipboard (run clipsync inside your desktop session): %w", err)
	}
	return systemBoard{}, nil
}

func (systemBoard) Read(ctx context.Context) (Snapshot, string, error) {
	formats, _ := clipboard.Formats(ctx)
	for _, f := range formats {
		if f == clipboard.FmtFiles {
			// Copying a file in Finder/Explorer also puts its name and icon on
			// the clipboard; syncing those would only be confusing.
			return Snapshot{}, "copied files (not supported yet)", nil
		}
	}
	if secret, _ := clipboard.Sensitive(ctx); secret {
		return Snapshot{}, "marked sensitive by the app that copied it (e.g. a password manager)", nil
	}

	var snap Snapshot
	var err error
	if snap.Text, err = readFormat(ctx, clipboard.FmtText); err != nil {
		return Snapshot{}, "", err
	}
	if snap.Image, err = readFormat(ctx, clipboard.FmtImage); err != nil {
		return Snapshot{}, "", err
	}
	return snap, "", nil
}

func readFormat(ctx context.Context, f clipboard.Format) ([]byte, error) {
	b, err := clipboard.Read(ctx, f)
	if errors.Is(err, clipboard.ErrNoData) {
		return nil, nil
	}
	return b, err
}

func (systemBoard) Write(ctx context.Context, snap Snapshot) error {
	// Image first: when one copy carries both (an image copied in a browser
	// also carries its URL), apps that take images should get the image.
	var items []clipboard.Option
	if len(snap.Image) > 0 {
		items = append(items, clipboard.Item{Format: clipboard.FmtImage, Bytes: snap.Image})
	}
	if len(snap.Text) > 0 {
		items = append(items, clipboard.Item{Format: clipboard.FmtText, Bytes: snap.Text})
	}
	if len(items) == 0 {
		return nil
	}
	_, err := clipboard.WriteAll(ctx, items...)
	return err
}

func (systemBoard) Changes(ctx context.Context) <-chan struct{} {
	in := clipboard.Watch(ctx, clipboard.FmtText, clipboard.FmtImage)
	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		for range in {
			select {
			case out <- struct{}{}:
			default: // a signal is already pending; one is enough
			}
		}
	}()
	return out
}
