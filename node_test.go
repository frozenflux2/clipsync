package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeBoard is an in-memory clipboard. transform simulates a platform that
// re-encodes what is written (as Windows does with images).
type fakeBoard struct {
	mu        sync.Mutex
	cur       Snapshot
	skip      string
	writes    int
	transform func(Snapshot) Snapshot
	changes   chan struct{}
	gen       int           // counts every change, like the real ones do
	fileText  string        // the text a file manager adds to a file copy
	lag       time.Duration // how long a change goes unnoticed
}

func newFakeBoard() *fakeBoard { return &fakeBoard{changes: make(chan struct{}, 1)} }

func (b *fakeBoard) notify() {
	time.AfterFunc(b.lag, func() {
		select {
		case b.changes <- struct{}{}:
		default:
		}
	})
}

// userCopies is the user pressing Cmd/Ctrl+C.
func (b *fakeBoard) userCopies(s Snapshot, skip string) {
	b.mu.Lock()
	b.cur, b.skip, b.fileText = s, skip, ""
	b.gen++
	b.mu.Unlock()
	b.notify()
}

// userCopiesFiles is the user copying files in Finder, which adds their names
// as text.
func (b *fakeBoard) userCopiesFiles(paths ...string) {
	names := make([]string, len(paths))
	for i, p := range paths {
		names[i] = filepath.Base(p)
	}
	b.mu.Lock()
	b.cur, b.skip, b.fileText = Snapshot{Files: paths}, "", strings.Join(names, "\r")
	b.gen++
	b.mu.Unlock()
	b.notify()
}

func (b *fakeBoard) state() (Snapshot, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cur, b.writes
}

func (b *fakeBoard) Read(context.Context) (Snapshot, string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cur, b.skip, nil
}

func (b *fakeBoard) Glance(context.Context) (string, []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.cur.Files) > 0 {
		return b.fileText, b.cur.Files
	}
	return string(b.cur.Text), nil
}

func (b *fakeBoard) Write(_ context.Context, s Snapshot) error {
	b.mu.Lock()
	if b.transform != nil {
		s = b.transform(s)
	}
	b.cur, b.skip, b.fileText = s, "", ""
	b.gen++
	b.writes++
	b.mu.Unlock()
	b.notify() // the real watcher also sees our own writes
	return nil
}

func (b *fakeBoard) Changes(ctx context.Context) <-chan struct{} {
	out := make(chan struct{})
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case <-b.changes:
				select {
				case out <- struct{}{}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out
}

var testSecret = []byte("0123456789abcdef0123456789abcdef-test")

func quiet(string, ...any) {}

func startNode(t *testing.T, ctx context.Context, b Board) *Node {
	t.Helper()
	n := newNode(b, 10<<20, quiet, quiet)
	go n.WatchLocal(ctx)
	return n
}

// startServer runs a server node on a loopback port and returns its address.
func startServer(t *testing.T, ctx context.Context, n *Node) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go n.Serve(ctx, ln, testSecret)
	return ln.Addr().String()
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// pair connects a client node to a server node and waits until both see it.
func pair(t *testing.T, transformB func(Snapshot) Snapshot) (ctx context.Context, a, b *fakeBoard) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a, b = newFakeBoard(), newFakeBoard()
	b.transform = transformB
	server := startNode(t, ctx, a)
	addr := startServer(t, ctx, server)
	client := startNode(t, ctx, b)
	go client.Connect(ctx, addr, testSecret)
	waitFor(t, "connection", func() bool { return server.peerCount() == 1 && client.peerCount() == 1 })
	return ctx, a, b
}

func TestTextAndImageSyncBothWays(t *testing.T) {
	_, a, b := pair(t, nil)

	text := Snapshot{Text: []byte("hello from the server")}
	a.userCopies(text, "")
	waitFor(t, "text on client", func() bool { s, _ := b.state(); return bytes.Equal(s.Text, text.Text) })

	img := Snapshot{Image: []byte("\x89PNG fake image bytes")}
	b.userCopies(img, "")
	waitFor(t, "image on server", func() bool { s, _ := a.state(); return bytes.Equal(s.Image, img.Image) })

	both := Snapshot{Text: []byte("https://example.com/cat.png"), Image: []byte("\x89PNG cat")}
	a.userCopies(both, "")
	waitFor(t, "text+image on client", func() bool {
		s, _ := b.state()
		return bytes.Equal(s.Text, both.Text) && bytes.Equal(s.Image, both.Image)
	})
}

func TestNoEcho(t *testing.T) {
	_, a, b := pair(t, nil)
	a.userCopies(Snapshot{Text: []byte("once")}, "")
	waitFor(t, "client write", func() bool { _, w := b.state(); return w == 1 })
	time.Sleep(500 * time.Millisecond)
	if _, w := a.state(); w != 0 {
		t.Fatalf("server clipboard was written %d times: the copy bounced back", w)
	}
	if _, w := b.state(); w != 1 {
		t.Fatalf("client clipboard was written %d times, want 1", w)
	}
}

func TestNoEchoWhenWriteReencodes(t *testing.T) {
	// The client's platform changes image bytes on write, like Windows does.
	reencode := func(s Snapshot) Snapshot {
		if len(s.Image) > 0 {
			s.Image = append(append([]byte{}, s.Image...), " (as bitmap)"...)
		}
		return s
	}
	_, a, b := pair(t, reencode)
	a.userCopies(Snapshot{Image: []byte("\x89PNG screenshot")}, "")
	waitFor(t, "client write", func() bool { _, w := b.state(); return w == 1 })
	time.Sleep(500 * time.Millisecond)
	if _, w := a.state(); w != 0 {
		t.Fatalf("re-encoded image bounced back to the server (%d writes)", w)
	}
}

func TestSkipsSensitive(t *testing.T) {
	_, a, b := pair(t, nil)
	a.userCopies(Snapshot{Text: []byte("hunter2")}, "marked sensitive")
	time.Sleep(500 * time.Millisecond)
	if s, w := b.state(); w != 0 || !s.Empty() {
		t.Fatalf("sensitive content was synced: %v", s)
	}
}

func TestAlreadyPresentIsNotRewritten(t *testing.T) {
	// The remote desktop app synced the text first; ours must not rewrite it.
	_, a, b := pair(t, nil)
	text := Snapshot{Text: []byte("synced by Jump Desktop too")}
	b.userCopies(text, "") // client sends it...
	waitFor(t, "server write", func() bool { _, w := a.state(); return w == 1 })
	a.userCopies(text, "") // ...and the server sees the same text arrive locally
	time.Sleep(500 * time.Millisecond)
	if _, w := b.state(); w != 0 {
		t.Fatalf("client clipboard rewritten with content it already had")
	}
}

func TestServerRelaysBetweenClients(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := startNode(t, ctx, newFakeBoard())
	addr := startServer(t, ctx, server)
	c1, c2 := newFakeBoard(), newFakeBoard()
	go startNode(t, ctx, c1).Connect(ctx, addr, testSecret)
	go startNode(t, ctx, c2).Connect(ctx, addr, testSecret)
	waitFor(t, "two clients", func() bool { return server.peerCount() == 2 })

	c1.userCopies(Snapshot{Image: []byte("\x89PNG relay")}, "")
	waitFor(t, "image on second client", func() bool { s, _ := c2.state(); return string(s.Image) == "\x89PNG relay" })
}

func TestTooLargeIsNotSent(t *testing.T) {
	_, a, b := pair(t, nil)
	a.userCopies(Snapshot{Image: make([]byte, 11<<20)}, "") // limit is 10 MB
	time.Sleep(500 * time.Millisecond)
	if _, w := b.state(); w != 0 {
		t.Fatal("clip over the size limit was sent")
	}
}

func TestWrongSecretIsRejected(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := startNode(t, ctx, newFakeBoard())
	addr := startServer(t, ctx, server)

	raw, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	err = authClient(tls.Client(raw, clientTLSConfig()), []byte("a-different-secret-that-is-long-enough"))
	if !errors.Is(err, errAuth) {
		t.Fatalf("got %v, want errAuth", err)
	}
	if server.peerCount() != 0 {
		t.Fatal("server accepted a peer with the wrong secret")
	}
}

func TestClientRejectsImpostorServer(t *testing.T) {
	// A server that completes TLS but does not know the secret must fail the
	// client's check, even though the client skips certificate verification.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	cfg, _ := serverTLSConfig()
	go func() {
		raw, err := ln.Accept()
		if err != nil {
			return
		}
		c := tls.Server(raw, cfg)
		authServer(c, []byte("impostor-impostor-impostor-impostor")) // fails, then hangs up
		c.Close()
	}()
	raw, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if err := authClient(tls.Client(raw, clientTLSConfig()), testSecret); !errors.Is(err, errAuth) {
		t.Fatalf("got %v, want errAuth", err)
	}
}

func TestSnapshotRoundTrip(t *testing.T) {
	for _, s := range []Snapshot{
		{},
		{Text: []byte("héllo\r\nworld")},
		{Image: []byte{0x89, 'P', 'N', 'G', 0, 0, 1}},
		{Text: []byte("a"), Image: []byte("b")},
	} {
		got, err := decodeSnapshot(encodeSnapshot(s))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got.Text, s.Text) || !bytes.Equal(got.Image, s.Image) {
			t.Fatalf("round trip changed %v into %v", s, got)
		}
	}
	for _, bad := range [][]byte{{}, {0, 0, 0}, {0, 0, 0, 5, 'a'}, {0, 0, 0, 0, 0, 0, 0, 0, 'x'}} {
		if _, err := decodeSnapshot(bad); err == nil {
			t.Fatalf("accepted malformed frame %v", bad)
		}
	}
}

func TestHashSeparatesTextFromImage(t *testing.T) {
	if (Snapshot{Text: []byte("ab")}).Hash() == (Snapshot{Image: []byte("ab")}).Hash() {
		t.Fatal("text and image with the same bytes hash the same")
	}
}

func TestCleanSnapshot(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), 0, 0, 0, 13, 'I', 'H', 'D', 'R')
	for _, tc := range []struct {
		name      string
		in        Snapshot
		text, img bool
	}{
		{"text only", Snapshot{Text: []byte("hello")}, true, false},
		{"image only", Snapshot{Image: png}, false, true},
		{"image and its URL", Snapshot{Text: []byte("https://x/cat.png"), Image: png}, true, true},
		{"text also served as image", Snapshot{Text: []byte("hello"), Image: []byte("hello")}, true, false},
		{"image also served as text", Snapshot{Text: png, Image: png}, false, true},
		{"binary text", Snapshot{Text: []byte{0xff, 0xfe, 0x00}}, false, false},
	} {
		got := cleanSnapshot(tc.in)
		if (len(got.Text) > 0) != tc.text || (len(got.Image) > 0) != tc.img {
			t.Errorf("%s: text kept %v (want %v), image kept %v (want %v)", tc.name, len(got.Text) > 0, tc.text, len(got.Image) > 0, tc.img)
		}
	}
}
