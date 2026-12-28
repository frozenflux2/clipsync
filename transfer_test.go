package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// side is one computer in a file test.
type side struct {
	board *fakeBoard
	node  *Node
	store *fileStore

	mu     sync.Mutex
	events []TransferEvent
}

func newSide(t *testing.T, ctx context.Context, limit int64) *side {
	t.Helper()
	s := &side{board: newFakeBoard(), store: &fileStore{dir: filepath.Join(t.TempDir(), "files")}}
	s.node = newNode(s.board, 10<<20, quiet, quiet)
	s.node.files = FileOptions{Enabled: true, MaxBytes: limit, Store: s.store}
	s.node.onTransfer = func(ev TransferEvent) {
		s.mu.Lock()
		s.events = append(s.events, ev)
		s.mu.Unlock()
	}
	go s.node.WatchLocal(ctx)
	return s
}

// last returns the newest event, if there is one.
func (s *side) last() TransferEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.events) == 0 {
		return TransferEvent{State: -1}
	}
	return s.events[len(s.events)-1]
}

func (s *side) files() []string { c, _ := s.board.state(); return c.Files }
func (s *side) text() string    { c, _ := s.board.state(); return string(c.Text) }

func (s *side) stored() int { e, _ := os.ReadDir(s.store.dir); return len(e) }

// slowLink forwards TCP to addr at about 10 MB/s; cut breaks it for good.
func slowLink(t *testing.T, addr string) (proxy string, cut func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	conns := []net.Conn{}
	cut = func() {
		ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			c.Close()
		}
	}
	t.Cleanup(cut)
	pipe := func(dst, src net.Conn) {
		defer dst.Close()
		buf := make([]byte, 64<<10)
		for {
			n, err := src.Read(buf)
			if _, werr := dst.Write(buf[:n]); err != nil || werr != nil {
				return
			}
			time.Sleep(time.Duration(n) * 6 * time.Millisecond / (64 << 10))
		}
	}
	go func() {
		for {
			a, err := ln.Accept()
			if err != nil {
				return
			}
			b, err := net.Dial("tcp", addr)
			if err != nil {
				a.Close()
				return
			}
			mu.Lock()
			conns = append(conns, a, b)
			mu.Unlock()
			go pipe(a, b)
			go pipe(b, a)
		}
	}()
	return ln.Addr().String(), cut
}

func filePair(t *testing.T, slow bool, limitA, limitB int64) (a, b *side, cut func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	a, b = newSide(t, ctx, limitA), newSide(t, ctx, limitB)
	addr := startServer(t, ctx, a.node)
	cut = func() {}
	if slow {
		addr, cut = slowLink(t, addr)
	}
	go b.node.Connect(ctx, addr, testSecret)
	ready := func(s *side) bool { p, _ := s.node.filePeers(nil); return len(p) == 1 }
	waitFor(t, "hello on both sides", func() bool { return ready(a) && ready(b) })
	t.Cleanup(func() { // let everything stop before the folders are deleted
		cancel()
		waitFor(t, "nodes to stop", func() bool { return a.node.peerCount() == 0 && b.node.peerCount() == 0 })
		time.Sleep(50 * time.Millisecond)
	})
	return a, b, cut
}

// bigFile makes a file that takes seconds over slowLink but no disk space.
func bigFile(t *testing.T) string {
	t.Helper()
	p := writeFile(t, filepath.Join(t.TempDir(), "movie.mkv"), "")
	if err := os.Truncate(p, 100<<20); err != nil {
		t.Fatal(err)
	}
	return p
}

func waitMoving(t *testing.T, s *side) {
	t.Helper()
	waitFor(t, "progress", func() bool { ev := s.last(); return ev.State == TransferRunning && ev.Done > 0 })
}

func TestFilesSyncBothWays(t *testing.T) {
	a, b, _ := filePair(t, false, 1<<30, 1<<30)
	src := t.TempDir()
	doc := writeFile(t, filepath.Join(src, "report.txt"), "v1")
	writeFile(t, filepath.Join(src, "Project", "src", "main.go"), "package main")

	a.board.userCopies(Snapshot{Files: []string{doc, filepath.Join(src, "Project")}}, "")
	waitFor(t, "files on b", func() bool { return len(b.files()) == 2 })
	if s := readFile(t, b.files()[0]); s != "v1" {
		t.Fatalf("content %q", s)
	}
	if s := readFile(t, filepath.Join(b.files()[1], "src", "main.go")); s != "package main" {
		t.Fatalf("content %q", s)
	}
	waitFor(t, "done on both sides", func() bool { return a.last().State == TransferDone && b.last().State == TransferDone })
	if ev := a.last(); !ev.Sending || ev.Done != ev.Total || ev.Total != 14 || ev.What != "2 items" {
		t.Fatalf("event on a: %+v", ev)
	}

	// Received files are not sent back.
	time.Sleep(400 * time.Millisecond)
	if _, w := a.board.state(); w != 0 {
		t.Fatal("the files bounced back")
	}

	// An edited file copied again is a new copy.
	writeFile(t, doc, "version 2")
	a.board.userCopies(Snapshot{Files: []string{doc}}, "")
	waitFor(t, "new version", func() bool { f := b.files(); return len(f) == 1 && readFile(t, f[0]) == "version 2" })

	// The other way, and then text again.
	back := writeFile(t, filepath.Join(src, "reply.txt"), "from b")
	b.board.userCopies(Snapshot{Files: []string{back}}, "")
	waitFor(t, "files on a", func() bool { f := a.files(); return len(f) == 1 && readFile(t, f[0]) == "from b" })
	a.board.userCopies(Snapshot{Text: []byte("just text")}, "")
	waitFor(t, "text on b", func() bool { return b.text() == "just text" })
}

func TestFilesRelayedToOtherClients(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server, c1, c2 := newSide(t, ctx, 1<<30), newSide(t, ctx, 1<<30), newSide(t, ctx, 1<<30)
	addr := startServer(t, ctx, server.node)
	go c1.node.Connect(ctx, addr, testSecret)
	go c2.node.Connect(ctx, addr, testSecret)
	waitFor(t, "two clients", func() bool { p, _ := server.node.filePeers(nil); return len(p) == 2 })
	waitFor(t, "server's hello", func() bool { p, _ := c1.node.filePeers(nil); return len(p) == 1 })

	c1.board.userCopies(Snapshot{Files: []string{writeFile(t, filepath.Join(t.TempDir(), "x.txt"), "relay")}}, "")
	waitFor(t, "file on the other client", func() bool { f := c2.files(); return len(f) == 1 && readFile(t, f[0]) == "relay" })
	waitFor(t, "relay done", func() bool { return server.last().State == TransferDone && server.last().Sending })
	if len(c1.files()) != 1 || !strings.HasSuffix(c1.files()[0], "x.txt") || c1.stored() != 0 {
		t.Fatal("the file came back to its sender")
	}
}

func TestFilesOverLimit(t *testing.T) {
	a, b, _ := filePair(t, false, 1000, 100)
	src := t.TempDir()

	// Over the sender's limit: nothing leaves.
	a.board.userCopies(Snapshot{Files: []string{writeFile(t, filepath.Join(src, "big"), strings.Repeat("x", 1001))}}, "")
	waitFor(t, "message on a", func() bool { return a.last().State == TransferFailed })
	if ev := a.last(); !strings.Contains(ev.Msg, "limit") || ev.What != "big" {
		t.Fatalf("event %+v", ev)
	}
	// Over the receiver's: refused, and the sender is told why.
	a.board.userCopies(Snapshot{Files: []string{writeFile(t, filepath.Join(src, "medium"), strings.Repeat("x", 500))}}, "")
	waitFor(t, "refusal", func() bool {
		ev := a.last()
		return ev.State == TransferFailed && strings.Contains(ev.Msg, "set there")
	})
	if len(b.files()) != 0 || b.stored() != 0 {
		t.Fatal("b kept something")
	}
	// The connection survives it.
	a.board.userCopies(Snapshot{Text: []byte("still here")}, "")
	waitFor(t, "text after a refusal", func() bool { return b.text() == "still here" })
}

func TestNewerCopyCancelsFiles(t *testing.T) {
	for _, who := range []string{"sender", "receiver"} {
		t.Run(who, func(t *testing.T) {
			t.Parallel()
			a, b, _ := filePair(t, true, 1<<30, 1<<30)
			a.board.userCopies(Snapshot{Files: []string{bigFile(t)}}, "")
			waitMoving(t, b)
			from, to := a, b
			if who == "receiver" {
				from, to = b, a
			}
			start := time.Now()
			from.board.userCopies(Snapshot{Text: []byte("newer")}, "")
			waitFor(t, "text during a transfer", func() bool { return to.text() == "newer" })
			if d := time.Since(start); d > 3*time.Second {
				t.Errorf("the text had to wait %v", d)
			}
			waitFor(t, "cancelled on both sides", func() bool {
				return a.last().State == TransferCancelled && b.last().State == TransferCancelled
			})
			if msg := a.last().Msg + "/" + b.last().Msg; msg != "something else was copied/something else was copied" {
				t.Errorf("messages %q", msg)
			}
			waitFor(t, "partial files deleted", func() bool { return b.stored() == 0 })
			if len(b.files()) != 0 {
				t.Fatal("a cancelled copy reached the clipboard")
			}
		})
	}
}

func TestCancelButton(t *testing.T) {
	for _, who := range []string{"sender", "receiver"} {
		t.Run(who, func(t *testing.T) {
			t.Parallel()
			a, b, _ := filePair(t, true, 1<<30, 1<<30)
			a.board.userCopies(Snapshot{Files: []string{bigFile(t)}}, "")
			waitMoving(t, b)
			if who == "sender" {
				a.node.CancelTransfer()
			} else {
				b.node.CancelTransfer()
			}
			waitFor(t, "cancelled on both sides", func() bool {
				return a.last().State == TransferCancelled && b.last().State == TransferCancelled && b.stored() == 0
			})
			// The next copy works.
			small := writeFile(t, filepath.Join(t.TempDir(), "small"), "ok")
			a.board.userCopies(Snapshot{Files: []string{small}}, "")
			waitFor(t, "next copy", func() bool { f := b.files(); return len(f) == 1 && readFile(t, f[0]) == "ok" })
		})
	}
}

func TestConnectionLostDuringFiles(t *testing.T) {
	a, b, cut := filePair(t, true, 1<<30, 1<<30)
	a.board.userCopies(Snapshot{Files: []string{bigFile(t)}}, "")
	waitMoving(t, b)
	cut()
	waitFor(t, "failure on both sides", func() bool {
		return a.last().State == TransferFailed && b.last().State == TransferFailed && b.stored() == 0
	})
	if !strings.Contains(a.last().Msg, "connection was lost") || !strings.Contains(b.last().Msg, "connection was lost") {
		t.Fatalf("messages %q, %q", a.last().Msg, b.last().Msg)
	}
}

func TestCopyingAgainRetries(t *testing.T) {
	a, b, _ := filePair(t, true, 1<<30, 1<<30)
	doc := bigFile(t)
	a.board.userCopies(Snapshot{Files: []string{doc}}, "")
	waitMoving(t, b)
	b.node.CancelTransfer()
	waitFor(t, "cancelled", func() bool { return a.last().State == TransferCancelled })
	first := a.last().ID
	a.board.userCopies(Snapshot{Files: []string{doc}}, "")
	waitFor(t, "a second try", func() bool { ev := a.last(); return ev.ID != first && ev.State == TransferRunning })
}

func TestFileNamesAsTextAreIgnored(t *testing.T) {
	// The remote desktop app syncs the text Finder adds to a file copy.
	a, b, _ := filePair(t, false, 1<<30, 1<<30)
	doc := writeFile(t, filepath.Join(t.TempDir(), "photo.png"), "pixels")
	a.board.userCopies(Snapshot{Files: []string{doc}}, "")
	waitFor(t, "files on b", func() bool { return len(b.files()) == 1 })
	b.board.userCopies(Snapshot{Text: []byte("photo.png")}, "")
	time.Sleep(500 * time.Millisecond)
	if f := a.files(); len(f) != 1 || f[0] != doc {
		t.Fatalf("a's clipboard was replaced: %q %q", f, a.text())
	}
	b.board.userCopies(Snapshot{Text: []byte("real text")}, "")
	waitFor(t, "real text", func() bool { return a.text() == "real text" })
}

func TestFilesTurnedOffOrOutdated(t *testing.T) {
	a, b, _ := filePair(t, false, 1<<30, 1<<30)
	doc := writeFile(t, filepath.Join(t.TempDir(), "x"), "x")
	set := func(h *helloMsg) {
		a.node.pmu.Lock()
		defer a.node.pmu.Unlock()
		for p := range a.node.peers {
			p.hello.Store(h)
			p.since = time.Now().Add(-time.Minute)
		}
	}
	// Turned off over there: nothing happens.
	set(&helloMsg{Version: "1.2.0"})
	a.board.userCopies(Snapshot{Files: []string{doc}}, "")
	time.Sleep(400 * time.Millisecond)
	if a.last().State != -1 || len(b.files()) != 0 {
		t.Fatalf("event %+v, files %q", a.last(), b.files())
	}
	// Too old to say hello: one message, not one per copy.
	set(nil)
	for range 2 {
		a.board.userCopies(Snapshot{Files: []string{doc}}, "")
		time.Sleep(400 * time.Millisecond)
	}
	if a.mu.Lock(); len(a.events) != 1 || !strings.Contains(a.events[0].Msg, "Update ClipSync") {
		t.Errorf("events %+v", a.events)
	}
	a.mu.Unlock()
}
