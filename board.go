package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"unicode/utf8"
)

// Snapshot is what is on a clipboard: the plain text and/or the image that one
// copy put there, or the files. Text and image travel to the other computer as
// they are; files are paths on this computer and are sent by transfer.go.
type Snapshot struct {
	Text  []byte   // UTF-8
	Image []byte   // PNG
	Files []string // absolute paths; if set, Text and Image are empty
}

func (s Snapshot) Empty() bool {
	return len(s.Text) == 0 && len(s.Image) == 0 && len(s.Files) == 0
}

func (s Snapshot) Size() int { return len(s.Text) + len(s.Image) }

// Hash identifies the text and image, so a node can tell content it already has from
// new content and never bounce a copy back to where it came from.
func (s Snapshot) Hash() [32]byte {
	h := sha256.New()
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(s.Text)))
	h.Write(n[:])
	h.Write(s.Text)
	binary.BigEndian.PutUint64(n[:], uint64(len(s.Image)))
	h.Write(n[:])
	h.Write(s.Image)
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// String describes the content without revealing it, for logs.
func (s Snapshot) String() string {
	text, image := humanSize(int64(len(s.Text))), humanSize(int64(len(s.Image)))
	switch {
	case len(s.Files) > 0:
		return plural(len(s.Files), "copied item", "copied items")
	case len(s.Text) > 0 && len(s.Image) > 0:
		return fmt.Sprintf("image (%s) + text (%s)", image, text)
	case len(s.Image) > 0:
		return fmt.Sprintf("image (%s)", image)
	case len(s.Text) > 0:
		return fmt.Sprintf("text (%s)", text)
	}
	return "nothing"
}

var pngMagic = []byte("\x89PNG\r\n\x1a\n")

// cleanSnapshot drops parts that are not what they claim to be: an "image"
// that is not a PNG, or "text" that is not UTF-8 (such as the image's bytes,
// handed out by an app that answers every format request with the same
// data). Nothing like that should reach the other computer's clipboard.
func cleanSnapshot(s Snapshot) Snapshot {
	if len(s.Image) > 0 && !bytes.HasPrefix(s.Image, pngMagic) {
		s.Image = nil
	}
	if len(s.Text) > 0 && (!utf8.Valid(s.Text) || bytes.HasPrefix(s.Text, pngMagic)) {
		s.Text = nil
	}
	return s
}

// Board is the local clipboard. The real one is in board_system.go; tests use
// a fake.
type Board interface {
	// Read returns what is on the clipboard now. A non-empty skip says the
	// content must not be synced, and why (a password, say).
	Read(ctx context.Context) (snap Snapshot, skip string, err error)
	// Glance returns the text and the files on the clipboard now, without the
	// cost of converting an image. Unlike Read it returns the text of a file
	// copy as well: file managers add the names of the files.
	Glance(ctx context.Context) (text string, files []string)
	// Write replaces the clipboard with snap, all formats at once.
	Write(ctx context.Context, snap Snapshot) error
	// Changes fires whenever the clipboard may have changed, including after
	// our own writes. It is closed when ctx is done.
	Changes(ctx context.Context) <-chan struct{}
}

// humanSize words a number of bytes in about three digits: 1.5 KB, 460 MB.
func humanSize(n int64) string {
	if n < 1<<10 {
		return fmt.Sprintf("%d B", n)
	}
	v, unit := float64(n)/(1<<10), "KB"
	for _, u := range []string{"MB", "GB", "TB"} {
		if v < 1000 {
			break
		}
		v, unit = v/1024, u
	}
	if v >= 100 {
		return fmt.Sprintf("%.0f %s", v, unit)
	}
	return fmt.Sprintf("%.1f %s", v, unit)
}
