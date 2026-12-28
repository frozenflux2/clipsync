package main

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// remoteDesktop behaves like Jump Desktop between a Mac and a Windows PC. It
// syncs text only, and does so for file copies too: from the Mac it takes the
// names that Finder adds as text, and from Windows, where a file copy has no
// text, it makes file:// links. Either replaces what the other computer has.
func remoteDesktop(ctx context.Context, mac, win *fakeBoard, delay time.Duration) {
	text := func(b *fakeBoard) (string, int) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b == win && len(b.cur.Files) > 0 {
			var links []string
			for _, p := range b.cur.Files {
				links = append(links, "file:///C:/Users/me/Some Folder/"+filepath.Base(p))
			}
			return strings.Join(links, "\n"), b.gen
		}
		if len(b.cur.Files) > 0 {
			return b.fileText, b.gen
		}
		return string(b.cur.Text), b.gen
	}
	seen := map[*fakeBoard]int{}
	_, seen[mac] = text(mac)
	_, seen[win] = text(win)
	for ctx.Err() == nil {
		for _, from := range []*fakeBoard{mac, win} {
			to := win
			if from == win {
				to = mac
			}
			s, gen := text(from)
			if gen == seen[from] {
				continue
			}
			seen[from] = gen
			if s == "" {
				continue // an image, or files without a name: nothing it can sync
			}
			time.Sleep(delay)
			to.userCopies(Snapshot{Text: []byte(s)}, "")
			_, seen[to] = text(to) // it does not send back its own text
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Files must survive a remote desktop app that syncs the clipboard as well,
// whichever of the two is faster.
func TestFilesSurviveRemoteDesktop(t *testing.T) {
	for _, tc := range []struct {
		name       string
		delay, lag time.Duration // of the remote desktop, and until a copy is noticed
	}{
		{"remote desktop first", 0, 900 * time.Millisecond},
		{"about the same time", 200 * time.Millisecond, 0},
		{"ClipSync first", 1200 * time.Millisecond, 0},
	} {
		for _, dir := range []string{"mac to windows", "windows to mac"} {
			t.Run(tc.name+"/"+dir, func(t *testing.T) {
				t.Parallel()
				mac, win, _ := filePair(t, false, 1<<30, 1<<30)
				from, to := mac, win
				if dir == "windows to mac" {
					from, to = win, mac
				}
				from.board.lag = tc.lag
				ctx, stop := context.WithCancel(context.Background())
				defer stop()
				go remoteDesktop(ctx, mac.board, win.board, tc.delay)
				time.Sleep(100 * time.Millisecond)

				src := t.TempDir()
				doc := writeFile(t, filepath.Join(src, "Résumé 100%.pdf"), "the file")
				writeFile(t, filepath.Join(src, "My Folder", "a.txt"), "in a folder")
				from.board.userCopiesFiles(doc, filepath.Join(src, "My Folder"))
				time.Sleep(5 * time.Second) // let the two fight it out

				got := to.files()
				if len(got) != 2 {
					t.Fatalf("no files to paste, but the text %q", to.text())
				}
				if s := readFile(t, got[0]); s != "the file" {
					t.Errorf("content %q", s)
				}
				if s := readFile(t, filepath.Join(got[1], "a.txt")); s != "in a folder" {
					t.Errorf("content in the folder %q", s)
				}
				if f := from.files(); len(f) != 2 || f[0] != doc {
					t.Errorf("the copied files are gone from the computer they were copied on: %q %q", f, from.text())
				}
				if to.last().State != TransferDone || to.stored() != 1 {
					t.Errorf("ended with %+v and %d copies", to.last(), to.stored())
				}
				// It has settled: nobody is writing any more.
				_, w1 := from.board.state()
				_, w2 := to.board.state()
				time.Sleep(700 * time.Millisecond)
				_, w3 := from.board.state()
				_, w4 := to.board.state()
				if w1 != w3 || w2 != w4 || w3+w4 > 6 {
					t.Errorf("still fighting over the clipboard: %d and %d writes", w3, w4)
				}
				// A real copy still gets through.
				from.board.userCopies(Snapshot{Text: []byte("hello")}, "")
				waitFor(t, "text", func() bool { return to.text() == "hello" })
			})
		}
	}
}

// expireEcho makes the files on s's clipboard old news.
func expireEcho(s *side) {
	s.node.xmu.Lock()
	s.node.echoUntil = time.Now().Add(-time.Second)
	s.node.xmu.Unlock()
}

func TestLateEcho(t *testing.T) {
	a, b, _ := filePair(t, false, 1<<30, 1<<30)
	doc := writeFile(t, filepath.Join(t.TempDir(), "photo.png"), "pixels")
	a.board.userCopiesFiles(doc)
	waitFor(t, "files on b", func() bool { return len(b.files()) == 1 && b.last().State == TransferDone })

	// Some apps send the link only when their window is next used.
	expireEcho(a)
	expireEcho(b)
	for range 2 {
		b.board.userCopies(Snapshot{Text: []byte("file:///C:/Users/me/photo.png")}, "")
		waitFor(t, "files back on b", func() bool { return len(b.files()) == 1 })
		time.Sleep(300 * time.Millisecond)
	}
	if len(a.files()) != 1 {
		t.Fatalf("the link reached a: %q", a.text())
	}
	// The name alone may well be a real copy by now.
	b.board.userCopies(Snapshot{Text: []byte("photo.png")}, "")
	waitFor(t, "the name on a", func() bool { return a.text() == "photo.png" })
	if b.text() != "photo.png" {
		t.Fatal("b's own copy was replaced")
	}
	// The files are history now, so nothing brings them back.
	b.board.userCopies(Snapshot{Text: []byte("file:///C:/Users/me/photo.png")}, "")
	waitFor(t, "the link on a", func() bool { return a.text() == "file:///C:/Users/me/photo.png" })
}

func TestCopyingThePathOfACopiedFile(t *testing.T) {
	// "Copy as Pathname" right after copying the file itself.
	a, b, _ := filePair(t, false, 1<<30, 1<<30)
	doc := writeFile(t, filepath.Join(t.TempDir(), "photo.png"), "pixels")
	a.board.userCopiesFiles(doc)
	waitFor(t, "files on b", func() bool { return len(b.files()) == 1 && a.last().State == TransferDone })
	expireEcho(b)
	a.board.userCopies(Snapshot{Text: []byte(doc)}, "")
	waitFor(t, "the path on b", func() bool { return b.text() == doc })
	if a.text() != doc {
		t.Fatalf("a's clipboard is %q %q, not the path", a.text(), a.files())
	}
}

func TestPutFilesBackGivesUp(t *testing.T) {
	a, b, _ := filePair(t, false, 1<<30, 1<<30)
	doc := writeFile(t, filepath.Join(t.TempDir(), "photo.png"), "pixels")
	a.board.userCopiesFiles(doc)
	waitFor(t, "files on b", func() bool { return len(b.files()) == 1 && b.last().State == TransferDone })
	_, before := b.board.state()
	for range putBackLimit + 3 { // an app that insists
		b.board.userCopies(Snapshot{Text: []byte("photo.png")}, "")
		time.Sleep(250 * time.Millisecond)
	}
	if _, w := b.board.state(); w-before != putBackLimit {
		t.Errorf("put back %d times, not %d", w-before, putBackLimit)
	}
}

// The other computer may send back what was copied here before it has been
// noticed here. It must not replace the original.
func TestEchoBeforeNoticed(t *testing.T) {
	png := append([]byte{}, pngMagic...)
	for name, tc := range map[string]struct {
		copied Snapshot
		text   string
		off    bool
	}{
		"image with a link":  {Snapshot{Image: png, Text: []byte("https://x/y.png")}, "https://x/y.png", false},
		"two lines":          {Snapshot{Text: []byte("a\nb")}, "a\r\nb", false},
		"files not synced":   {Snapshot{Files: []string{"/nowhere/photo.png"}}, "photo.png", true},
		"files, not yet out": {Snapshot{Files: []string{"/nowhere/photo.png"}}, "photo.png", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, b, _ := filePair(t, false, 1<<30, 1<<30)
			a.node.files.Enabled = !tc.off
			a.board.lag = 700 * time.Millisecond
			a.board.userCopies(tc.copied, "")
			b.board.userCopies(Snapshot{Text: []byte(tc.text)}, "")
			time.Sleep(1200 * time.Millisecond)
			if got, writes := a.board.state(); writes != 0 {
				t.Errorf("replaced by %v %q", got, got.Text)
			}
			if len(tc.copied.Image) > 0 {
				waitFor(t, "the image on b", func() bool { got, _ := b.board.state(); return len(got.Image) > 0 })
			}
		})
	}
}

func TestEchoOfOtherText(t *testing.T) {
	// The text that comes with files need not be their full names.
	a, b, _ := filePair(t, false, 1<<30, 1<<30)
	doc := writeFile(t, filepath.Join(t.TempDir(), "photo.png"), "pixels")
	a.board.userCopiesFiles(doc)
	a.board.mu.Lock()
	a.board.fileText = "photo"
	a.board.mu.Unlock()
	waitFor(t, "files on b", func() bool { return len(b.files()) == 1 && b.last().State == TransferDone })
	b.board.userCopies(Snapshot{Text: []byte("photo")}, "")
	time.Sleep(500 * time.Millisecond)
	if len(b.files()) != 1 || len(a.files()) != 1 {
		t.Fatalf("a has %q, b has %q", a.text(), b.text())
	}
}

func TestPaths(t *testing.T) {
	for text, want := range map[string]bool{
		"file:///C:/Users/me/a b": true, `C:\x`: true, "c:/x\n/y": true, `\\server\share\x`: true, "/x": true,
		"x": false, "/x\ny": false, "": false, "C: drive": false, "see file:///x": false,
	} {
		if got := arePaths([]byte(text)); got != want {
			t.Errorf("arePaths(%q) = %v", text, got)
		}
	}
	got := pathLines([]byte("file:///C:/a%20b\rfile:///home/x%20y\n/z\n" + `D:\q`))
	if want := []string{"C:/a b", "/home/x y", "/z", `D:\q`}; !slices.Equal(got, want) {
		t.Errorf("pathLines: %q", got)
	}
}
