package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Health is what the tray icon's dot shows.
type Health int

const (
	HealthDown Health = iota // red: clips cannot sync right now
	HealthOK                 // green: connected to at least one peer
)

// debounce collects the burst of change signals one copy can cause (one per
// format) into a single read.
const debounce = 150 * time.Millisecond

// Node keeps the local clipboard in sync with every connected peer. The same
// Node runs on both machines; only how the connection is made differs.
type Node struct {
	board   Board
	maxSize int
	logf    func(format string, args ...any)
	debugf  func(format string, args ...any)

	// mu serializes clipboard reads and writes with the bookkeeping below, so
	// a change we just wrote is never mistaken for one the user made.
	mu sync.Mutex
	// known holds the hashes of what is on the local clipboard now, as it was
	// sent or received and as it reads back after we wrote it. They can differ
	// because writing an image can re-encode it (Windows stores images as
	// bitmaps), and comparing against both is what stops echoes.
	known [2][32]byte
	// clip is the file copy the clipboard should be holding, if any, and the
	// rest is about putting it back when another app replaces it. See
	// transfer.go. All of it is guarded by mu.
	clip     *fileClip
	putBack  []string    // our own write, to be recognized when it is noticed
	putBacks []time.Time // recent ones

	pmu   sync.Mutex
	peers map[*peer]struct{}

	// files is set before the node starts. The rest is the file transfer in
	// progress, if any; see transfer.go. xmu may be taken while holding mu, not
	// the other way round.
	files     FileOptions
	xmu       sync.Mutex
	cur       *transfer
	scanStop  context.CancelFunc // stops listing files that were just copied
	echoNames []string
	echoUntil time.Time

	// paused stops syncing in both directions without dropping connections.
	paused atomic.Bool
	// Optional hooks for the app. They are called from network goroutines
	// and must not block.
	onStatus   func(Health, string)             // whether clips can sync, and a one-line description
	onPeers    func(count int)                  // the number of connected peers changed
	onReceive  func(snap Snapshot, from string) // a clip from a peer is now on the clipboard
	onTransfer func(TransferEvent)              // a file transfer started, moved on or ended
}

type peer struct {
	name string
	conn net.Conn
	out  chan Snapshot // holds at most the latest clip: older ones are moot
	gone chan struct{} // closed when the connection ends

	// For files, see transfer.go.
	hello    atomic.Pointer[helloMsg] // nil until it says hello; ClipSync 1.1 never does
	since    time.Time
	outdated atomic.Bool   // the user has been told that it is too old
	ctl      chan outFrame // small frames that go ahead of file data
	files    chan outFrame
	rmu      sync.Mutex
	results  map[uint64]chan error // by transfer, for the ones we are sending
	// nodeCtx outlives the connection: files that have fully arrived are still
	// put on the clipboard if it ends right then.
	nodeCtx context.Context
	in      *incoming // being received; only the read loop uses it
	lastIn  *transfer // likewise, and still set after the last data
}

func newNode(b Board, maxSize int, logf, debugf func(string, ...any)) *Node {
	return &Node{board: b, maxSize: maxSize, logf: logf, debugf: debugf, peers: map[*peer]struct{}{}}
}

func (n *Node) isKnown(h [32]byte) bool { return h == n.known[0] || h == n.known[1] }

// WatchLocal sends local clipboard changes to every peer until ctx is done.
func (n *Node) WatchLocal(ctx context.Context) {
	changes := n.board.Changes(ctx)
	for range changes {
		t := time.NewTimer(debounce)
	drain:
		for {
			select {
			case _, ok := <-changes:
				if !ok {
					t.Stop()
					return
				}
			case <-t.C:
				break drain
			}
		}
		n.localChanged(ctx)
	}
}

func (n *Node) localChanged(ctx context.Context) {
	if n.paused.Load() {
		return
	}
	n.mu.Lock()
	snap, skip, err := n.board.Read(ctx)
	if err != nil {
		n.mu.Unlock()
		n.logf("could not read the clipboard: %v", err)
		return
	}
	if skip != "" {
		n.mu.Unlock()
		n.debugf("not syncing: %s", skip)
		return
	}
	if snap.Empty() {
		n.mu.Unlock()
		return
	}
	if len(snap.Files) > 0 {
		ours := slices.Equal(snap.Files, n.putBack)
		n.putBack = nil
		n.mu.Unlock()
		if !ours {
			n.filesCopied(ctx, snap.Files)
		}
		return
	}
	h := snap.Hash()
	if n.isKnown(h) {
		n.mu.Unlock()
		return // our own write, or a copy we already sent
	}
	if echo, replaced := n.localEcho(snap); echo {
		if replaced != nil {
			n.putFilesBack(ctx, replaced)
		}
		n.mu.Unlock()
		n.debugf("not syncing: just the names of the copied files")
		return
	}
	n.supersede(errSuperseded)
	n.releaseFiles()
	n.known = [2][32]byte{h, h}
	n.mu.Unlock()

	if snap.Size() > n.maxSize {
		n.logf("not syncing %v: over the %s limit (-max-mb)", snap, humanSize(int64(n.maxSize)))
		return
	}
	if n.broadcast(snap, nil) == 0 {
		n.debugf("copied %v, but no peer is connected", snap)
		return
	}
	n.logf("sent %v", snap)
}

// received puts a clip from a peer on the local clipboard and passes it on to
// the other peers (the server relays between its clients).
func (n *Node) received(ctx context.Context, snap Snapshot, from *peer) {
	if snap.Empty() {
		return
	}
	if n.paused.Load() {
		n.debugf("paused: dropped %v from %s", snap, from.name)
		return
	}
	h := snap.Hash()
	n.mu.Lock()
	if n.isKnown(h) {
		n.mu.Unlock()
		return // already here, e.g. the remote desktop app synced the same text
	}
	if n.nameEcho(snap) {
		n.mu.Unlock()
		n.debugf("ignored the names of the copied files from %s", from.name)
		return
	}
	if len(snap.Image) == 0 && n.alreadyHere(ctx, string(snap.Text)) {
		n.mu.Unlock()
		n.debugf("ignored %v from %s: it is what was just copied here", snap, from.name)
		return
	}
	n.supersede(errSuperseded)
	if err := n.board.Write(ctx, snap); err != nil {
		n.mu.Unlock()
		n.logf("could not write to the clipboard: %v", err)
		return
	}
	readBack := h
	if back, skip, err := n.board.Read(ctx); err == nil && skip == "" && !back.Empty() {
		readBack = back.Hash()
	}
	n.known = [2][32]byte{h, readBack}
	n.releaseFiles()
	n.mu.Unlock()

	n.logf("received %v from %s", snap, from.name)
	if n.onReceive != nil {
		n.onReceive(snap, from.name)
	}
	n.broadcast(snap, from)
}

// releaseFiles notes that something else than files is on the clipboard now.
// The caller holds mu.
func (n *Node) releaseFiles() {
	n.clip, n.putBack = nil, nil
	if n.files.Store != nil {
		n.files.Store.hold("")
	}
}

// broadcast queues snap for every peer except skip, and says how many.
func (n *Node) broadcast(snap Snapshot, skip *peer) int {
	n.pmu.Lock()
	defer n.pmu.Unlock()
	count := 0
	for p := range n.peers {
		if p == skip {
			continue
		}
		p.enqueue(snap)
		count++
	}
	return count
}

func (p *peer) enqueue(s Snapshot) {
	for {
		select {
		case p.out <- s:
			return
		default:
			select { // replace the stale clip still waiting
			case <-p.out:
			default:
			}
		}
	}
}

func (n *Node) peersChanged(count int) {
	if n.onPeers != nil {
		n.onPeers(count)
	}
}

func (n *Node) status(h Health, format string, args ...any) {
	if n.onStatus != nil {
		n.onStatus(h, fmt.Sprintf(format, args...))
	}
}

func (n *Node) peerCount() int {
	n.pmu.Lock()
	defer n.pmu.Unlock()
	return len(n.peers)
}

// servePeer exchanges clips with one authenticated peer until the connection
// breaks or ctx is done.
func (n *Node) servePeer(ctx context.Context, conn net.Conn, name string) error {
	p := &peer{name: name, conn: conn, out: make(chan Snapshot, 1), gone: make(chan struct{}), since: time.Now(), nodeCtx: ctx,
		ctl: make(chan outFrame, 64), files: make(chan outFrame), results: map[uint64]chan error{}}
	n.pmu.Lock()
	n.peers[p] = struct{}{}
	count := len(n.peers)
	n.pmu.Unlock()
	n.peersChanged(count)
	defer func() {
		n.pmu.Lock()
		delete(n.peers, p)
		count := len(n.peers)
		n.pmu.Unlock()
		n.peersChanged(count)
	}()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errc := make(chan error, 2)
	go func() { errc <- n.writeLoop(ctx, p) }()
	go func() { errc <- n.readLoop(ctx, p) }()
	err := <-errc
	cancel()
	close(p.gone)
	conn.Close()
	<-errc
	if p.in != nil { // cut off in the middle of receiving files
		p.in.t.cancel(errPeerLost)
	}
	if ctx.Err() != nil && errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

func (n *Node) writeLoop(ctx context.Context, p *peer) error {
	w := bufio.NewWriterSize(p.conn, 64<<10)
	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	send := func(typ byte, payload []byte, timeout time.Duration) error {
		p.conn.SetWriteDeadline(time.Now().Add(timeout))
		if err := writeFrame(w, typ, payload); err != nil {
			return err
		}
		return w.Flush()
	}
	hello, err := json.Marshal(helloMsg{Version: version, Files: n.files.on()})
	if err != nil {
		return err
	}
	if err := send(frameHello, hello, handshakeTimeout); err != nil {
		return err
	}
	for {
		// Text, images and control frames go ahead of file data.
		var clip Snapshot
		f := outFrame{typ: frameClip}
		select {
		case clip = <-p.out:
		case f = <-p.ctl:
		default:
			select {
			case <-ctx.Done():
				return nil
			case clip = <-p.out:
			case f = <-p.ctl:
			case f = <-p.files:
			case <-ping.C:
				f.typ = framePing
			}
		}
		if f.typ == frameClip {
			f.payload = encodeSnapshot(clip)
		}
		if err := send(f.typ, f.payload, transferTimeout); err != nil {
			return err
		}
	}
}

func (n *Node) readLoop(ctx context.Context, p *peer) error {
	r := bufio.NewReaderSize(p.conn, 64<<10)
	var chunk []byte // reused for file data, which is used up at once
	for {
		p.conn.SetReadDeadline(time.Now().Add(idleTimeout))
		typ, size, err := readFrameHeader(r, n.maxSize+8)
		if err != nil {
			return err
		}
		p.conn.SetReadDeadline(time.Now().Add(transferTimeout))
		var payload []byte
		if typ == frameFileData {
			if cap(chunk) < size {
				chunk = make([]byte, size)
			}
			payload = chunk[:size]
		} else {
			payload = make([]byte, size)
		}
		if _, err := io.ReadFull(r, payload); err != nil {
			return err
		}
		switch typ {
		case frameClip:
			snap, err := decodeSnapshot(payload)
			if err != nil {
				return err
			}
			n.received(ctx, snap, p)
		case framePing:
		case frameHello, frameFileBegin, frameFileData, frameFileEnd, frameFileAbort, frameFileResult:
			if err := n.handleFileFrame(p, typ, payload); err != nil {
				return err
			}
		default:
			// Unknown frame from a newer version: ignore it.
		}
	}
}

// Serve accepts peers on ln until ctx is done.
func (n *Node) Serve(ctx context.Context, ln net.Listener, secret []byte) error {
	cfg, err := serverTLSConfig()
	if err != nil {
		return err
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	serverStatus := func(count int) {
		switch count {
		case 0:
			n.status(HealthDown, "Listening on port %s · waiting for a client", port)
		case 1:
			n.status(HealthOK, "Listening on port %s · 1 client connected", port)
		default:
			n.status(HealthOK, "Listening on port %s · %d clients connected", port, count)
		}
	}
	if hook := n.onPeers; hook != nil {
		n.onPeers = func(c int) { serverStatus(c); hook(c) }
	} else {
		n.onPeers = serverStatus
	}
	serverStatus(0)
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	for {
		raw, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			n.logf("accept: %v", err)
			time.Sleep(200 * time.Millisecond)
			continue
		}
		go func() {
			addr := raw.RemoteAddr().String()
			c := tls.Server(raw, cfg)
			if err := authServer(c, secret); err != nil {
				n.logf("rejected %s: %v", addr, err)
				if errors.Is(err, errAuth) && n.peerCount() == 0 {
					n.status(HealthDown, "Rejected %s: it has a different secret", hostOf(addr))
				}
				time.Sleep(time.Second) // slow down guessing
				c.Close()
				return
			}
			n.logf("%s connected", addr)
			err := n.servePeer(ctx, c, addr)
			n.logf("%s disconnected%s", addr, reason(err))
		}()
	}
}

// Connect keeps a connection to the server at addr, reconnecting with backoff,
// until ctx is done.
func (n *Node) Connect(ctx context.Context, addr string, secret []byte) {
	backoff := time.Second
	for {
		start := time.Now()
		n.status(HealthDown, "Connecting to %s…", addr)
		err := n.connectOnce(ctx, addr, secret)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second // it was up for a while: retry promptly
		}
		n.logf("%s: %v; retrying in %s", addr, describe(err), backoff)
		if errors.Is(err, errAuth) {
			n.status(HealthDown, "Wrong secret: %s has a different one", addr)
		} else {
			n.status(HealthDown, "Can't reach %s (%v) · retrying", addr, shortErr(describe(err)))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

func (n *Node) connectOnce(ctx context.Context, addr string, secret []byte) error {
	d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	c := tls.Client(raw, clientTLSConfig())
	if err := authClient(c, secret); err != nil {
		c.Close()
		return err
	}
	n.logf("connected to %s", addr)
	n.status(HealthOK, "Connected to %s", addr)
	err = n.servePeer(ctx, c, addr)
	if err == nil {
		err = errors.New("disconnected")
	}
	return err
}

func reason(err error) string {
	if err == nil || errors.Is(err, io.EOF) {
		return ""
	}
	return ": " + err.Error()
}

func hostOf(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

// shortErr trims Go's "dial tcp 1.2.3.4:7878: connect: " prefixes, which
// repeat what the status line already says.
func shortErr(err error) string {
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		err = op.Err
		for {
			u := errors.Unwrap(err)
			if u == nil {
				break
			}
			err = u
		}
	}
	return err.Error()
}

func describe(err error) error {
	if errors.Is(err, io.EOF) {
		return errors.New("connection closed")
	}
	return err
}
