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
	offered := map[clipboard.Format]bool{}
	for _, f := range formats {
		offered[f] = true
	}
	if offered[clipboard.FmtFiles] {
		// Copying a file in Finder/Explorer also puts its name and icon on
		// the clipboard, so the files are all that counts.
		paths, err := clipboard.ReadFiles(ctx)
		if errors.Is(err, clipboard.ErrNoData) {
			err = nil
		}
		return Snapshot{Files: paths}, "", err
	}
	if secret, _ := clipboard.Sensitive(ctx); secret {
		return Snapshot{}, "marked sensitive by the app that copied it (e.g. a password manager)", nil
	}
	// If the clipboard could list its formats, read only those: on X11 some
	// apps (xclip, for one) answer a request for any format with whatever
	// they hold, so asking for an image would return the copied text.
	known := len(formats) > 0

	var snap Snapshot
	var err error
	if !known || offered[clipboard.FmtText] {
		if snap.Text, err = readFormat(ctx, clipboard.FmtText); err != nil {
			return Snapshot{}, "", err
		}
	}
	if !known || offered[clipboard.FmtImage] {
		if snap.Image, err = readFormat(ctx, clipboard.FmtImage); err != nil {
			return Snapshot{}, "", err
		}
	}
	return cleanSnapshot(snap), "", nil
}

func (systemBoard) Glance(ctx context.Context) (text string, files []string) {
	formats, _ := clipboard.Formats(ctx)
	for _, f := range formats {
		switch f {
		case clipboard.FmtText:
			b, _ := readFormat(ctx, f)
			text = string(b)
		case clipboard.FmtFiles:
			files, _ = clipboard.ReadFiles(ctx)
		}
	}
	return text, files
}

func readFormat(ctx context.Context, f clipboard.Format) ([]byte, error) {
	b, err := clipboard.Read(ctx, f)
	if errors.Is(err, clipboard.ErrNoData) {
		return nil, nil
	}
	return b, err
}

func (systemBoard) Write(ctx context.Context, snap Snapshot) error {
	if len(snap.Files) > 0 {
		return writeFiles(ctx, snap.Files)
	}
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
	in := watchBoard(ctx)
	recopied := watchRecopied(ctx) // nil where Watch is enough
	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		for {
			select {
			case _, ok := <-in:
				if !ok {
					return
				}
			case <-recopied:
			}
			select {
			case out <- struct{}{}:
			default: // a signal is already pending; one is enough
			}
		}
	}()
	return out
}
