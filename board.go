package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"unicode/utf8"
)

// Snapshot is what clipsync syncs: the plain text and/or the image that one
// copy put on the clipboard. Either part may be empty.
type Snapshot struct {
	Text  []byte // UTF-8
	Image []byte // PNG
}

func (s Snapshot) Empty() bool { return len(s.Text) == 0 && len(s.Image) == 0 }

func (s Snapshot) Size() int { return len(s.Text) + len(s.Image) }

// Hash identifies the content, so a node can tell content it already has from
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
	switch {
	case len(s.Text) > 0 && len(s.Image) > 0:
		return fmt.Sprintf("image (%s) + text (%s)", humanSize(len(s.Image)), humanSize(len(s.Text)))
	case len(s.Image) > 0:
		return fmt.Sprintf("image (%s)", humanSize(len(s.Image)))
	case len(s.Text) > 0:
		return fmt.Sprintf("text (%s)", humanSize(len(s.Text)))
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
	// content must not be synced, and why (a password, a file list...).
	Read(ctx context.Context) (snap Snapshot, skip string, err error)
	// Write replaces the clipboard with snap, all formats at once.
	Write(ctx context.Context, snap Snapshot) error
	// Changes fires whenever the clipboard may have changed, including after
	// our own writes. It is closed when ctx is done.
	Changes(ctx context.Context) <-chan struct{}
}

func humanSize(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
