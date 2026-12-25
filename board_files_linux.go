package main

import (
	"context"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
	"golang.design/x/clipboard"
)

// Linux file managers do not agree on one clipboard format for files. KDE's
// Dolphin reads text/uri-list; GNOME's Files (Nautilus), Thunar, Caja and Nemo
// want their own type, which also says whether it is a copy or a cut.
var fmtGnomeFiles = clipboard.Register("x-special/gnome-copied-files")

func writeFiles(ctx context.Context, paths []string) error {
	uris := make([]string, len(paths))
	for i, p := range paths {
		uris[i] = (&url.URL{Scheme: "file", Path: p}).String()
	}
	_, err := clipboard.WriteAll(ctx,
		clipboard.Item{Format: fmtGnomeFiles, Bytes: []byte("copy\n" + strings.Join(uris, "\n"))},
		clipboard.Item{Format: clipboard.FmtFiles, Bytes: []byte(strings.Join(uris, "\r\n") + "\r\n")},
	)
	return err
}

// On X11 the library notices a copy only when the content differs, and for
// files the content is just their paths. Editing a file and copying it again
// would go unnoticed, and the other computer would paste the old version. The
// X server announces every copy through its XFIXES extension, so listen to it.
func watchRecopied(ctx context.Context) <-chan struct{} {
	if os.Getenv("DISPLAY") == "" {
		return nil
	}
	xgb.Logger.SetOutput(io.Discard) // it reports a missing .Xauthority, which is normal
	c, err := xgb.NewConn()
	if err != nil {
		return nil
	}
	if err := selectCopies(c); err != nil {
		c.Close()
		return nil
	}
	context.AfterFunc(ctx, c.Close) // ends the loop below
	out := make(chan struct{}, 1)
	go func() {
		for {
			ev, err := c.WaitForEvent()
			if ev == nil && err == nil {
				return // closed
			}
			if _, ok := ev.(xfixes.SelectionNotifyEvent); !ok {
				continue
			}
			select {
			case out <- struct{}{}:
			default:
			}
		}
	}()
	return out
}

func selectCopies(c *xgb.Conn) error {
	if err := xfixes.Init(c); err != nil {
		return err
	}
	if _, err := xfixes.QueryVersion(c, 5, 0).Reply(); err != nil {
		return err
	}
	const name = "CLIPBOARD"
	atom, err := xproto.InternAtom(c, false, uint16(len(name)), name).Reply()
	if err != nil {
		return err
	}
	root := xproto.Setup(c).DefaultScreen(c).Root
	return xfixes.SelectSelectionInputChecked(c, root, atom.Atom, xfixes.SelectionEventMaskSetSelectionOwner).Check()
}
