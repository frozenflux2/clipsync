package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Sending copied files
//
//	sender → receiver: begin, data, data, ..., end   (or abort)
//	receiver → sender: result                        (any time: refused, failed or done)
//
// Every frame starts with the transfer's ID (8 bytes). Data frames carry a tar
// stream in pieces, so that text and images copied meanwhile can go in between.
// Each side says hello first; ClipSync 1.1 and older don't, and ignore these
// frames, so files are only sent to a side that has said it takes them.
//
// A clipboard holds one thing, so a node has at most one transfer at a time:
// whatever is copied last, on either side, cancels the one before.

const (
	frameHello      byte = 3
	frameFileBegin  byte = 4
	frameFileData   byte = 5
	frameFileEnd    byte = 6
	frameFileAbort  byte = 7
	frameFileResult byte = 8

	fileChunk        = 256 << 10
	progressInterval = 250 * time.Millisecond
	resultTimeout    = 5 * time.Minute // for the other side to finish writing
	nameEchoTime     = 10 * time.Second
	spareDisk        = 200 << 20 // left free on the disk
	maxEcho          = 4 << 10   // of text that came with copied files

	// How often copied files are put back after another app replaced them.
	putBackLimit = 5
	putBackTime  = 30 * time.Second
)

type helloMsg struct {
	Version string `json:"version"`
	Files   bool   `json:"files"` // takes files
}

type beginMsg struct {
	Names []string `json:"names"` // the copied items, cut off if there are very many
	Items int      `json:"items"`
	Files int      `json:"files"`
	Bytes int64    `json:"bytes"`
	// Echo is text that came with the copied files, if it is not their names.
	// A remote desktop app may send it across; see isNameEcho.
	Echo []string `json:"echo,omitempty"`
}

// FileOptions says whether and how a Node syncs files. The zero value turns
// them off.
type FileOptions struct {
	Enabled  bool
	MaxBytes int64
	Store    *fileStore
}

func (o FileOptions) on() bool { return o.Enabled && o.Store != nil }

type TransferState int

const (
	TransferRunning TransferState = iota
	TransferDone
	TransferFailed
	TransferCancelled
)

// TransferEvent tells the app how a file transfer is going.
type TransferEvent struct {
	ID          uint64
	Sending     bool
	Peer        string // the other computer, or "2 computers"
	What        string // the item's name, or "3 items"
	Done, Total int64  // bytes
	State       TransferState
	Msg         string // why it failed or was cancelled
}

// Why a transfer ends early. These are causes of transfer.ctx.
var (
	errSuperseded = errors.New("something else was copied")
	errStopped    = errors.New("cancelled")
	errPaused     = errors.New("syncing was paused")
	errPeerLost   = errors.New("the connection was lost; copy again to retry")
)

// remoteError is a reason given by the other computer.
type remoteError struct {
	peer, msg string
	cancelled bool
}

func (e remoteError) Error() string {
	if e.cancelled {
		return e.msg
	}
	return e.peer + ": " + e.msg
}

func isCancel(err error) bool {
	var re remoteError
	return errors.Is(err, errSuperseded) || errors.Is(err, errStopped) || errors.Is(err, errPaused) ||
		errors.Is(err, context.Canceled) || (errors.As(err, &re) && re.cancelled)
}

type transfer struct {
	id     uint64
	ev     TransferEvent // the constant parts
	names  []string
	done   atomic.Int64
	ctx    context.Context
	cancel context.CancelCauseFunc

	emu      sync.Mutex // orders events; guards finished
	finished bool
	ended    chan struct{}
}

type outFrame struct {
	typ     byte
	payload []byte
}

func fileFrame(typ byte, id uint64, body []byte) outFrame {
	b := make([]byte, 0, 8+len(body))
	b = binary.BigEndian.AppendUint64(b, id)
	return outFrame{typ, append(b, body...)}
}

func splitFileFrame(b []byte) (id uint64, body []byte, err error) {
	if len(b) < 8 {
		return 0, nil, errors.New("malformed file frame")
	}
	return binary.BigEndian.Uint64(b), b[8:], nil
}

// A result or abort is JSON; an empty Msg in a result means success.
type endMsg struct {
	Msg       string `json:"msg"`
	Cancelled bool   `json:"cancelled,omitempty"`
}

func endFrame(typ byte, id uint64, err error) outFrame {
	var m endMsg
	if err != nil {
		m = endMsg{Msg: explain(err), Cancelled: isCancel(err)}
	}
	b, _ := json.Marshal(m)
	return fileFrame(typ, id, b)
}

// ---------------------------------------------------------------- the node's one transfer

// supersede cancels the transfer in progress, if any, because of cause.
func (n *Node) supersede(cause error) {
	n.xmu.Lock()
	defer n.xmu.Unlock()
	n.supersedeLocked(cause)
}

func (n *Node) supersedeLocked(cause error) {
	if n.scanStop != nil {
		n.scanStop()
		n.scanStop = nil
	}
	if n.cur != nil {
		n.cur.cancel(cause)
		n.cur = nil
	}
}

// CancelTransfer is the popup's Cancel button.
func (n *Node) CancelTransfer() { n.supersede(errStopped) }

// newTransfer makes t the node's current transfer, cancelling the one before.
func (n *Node) newTransfer(ctx context.Context, id uint64, ev TransferEvent, names []string) *transfer {
	t := &transfer{id: id, ev: ev, names: names, ended: make(chan struct{})}
	t.ev.ID = rand.Uint64() // unique here, even when relaying under the same id
	t.ctx, t.cancel = context.WithCancelCause(ctx)
	n.xmu.Lock()
	n.supersedeLocked(errSuperseded)
	n.cur = t
	n.noteNamesLocked(names)
	n.xmu.Unlock()
	go n.reportProgress(t)
	return t
}

// finishTransfer ends t and reports how. A nil err means it worked.
func (n *Node) finishTransfer(t *transfer, err error) {
	n.xmu.Lock()
	if n.cur == t {
		n.cur = nil
	}
	n.noteNamesLocked(t.names)
	n.xmu.Unlock()
	t.cancel(nil)

	t.emu.Lock()
	defer t.emu.Unlock()
	t.finished = true
	close(t.ended)
	ev := t.ev
	ev.Done = t.done.Load()
	switch {
	case err == nil:
		ev.State = TransferDone
	case isCancel(err):
		ev.State, ev.Msg = TransferCancelled, explain(err)
	default:
		ev.State, ev.Msg = TransferFailed, explain(err)
	}
	n.emit(ev)
}

func (n *Node) emit(ev TransferEvent) {
	if n.onTransfer != nil {
		n.onTransfer(ev)
	}
}

func (n *Node) reportProgress(t *transfer) {
	tick := time.NewTicker(progressInterval)
	defer tick.Stop()
	for {
		t.emu.Lock()
		if t.finished {
			t.emu.Unlock()
			return
		}
		ev := t.ev
		ev.Done = t.done.Load()
		n.emit(ev)
		t.emu.Unlock()
		select {
		case <-t.ended:
			return
		case <-tick.C:
		}
	}
}

// failFiles reports a copy that never became a transfer.
func (n *Node) failFiles(what, msg string) {
	n.logf("not syncing the copied files: %s", msg)
	n.emit(TransferEvent{ID: rand.Uint64(), Sending: true, What: what, State: TransferFailed, Msg: msg})
}

// noteNamesLocked remembers what was just copied, for nameEcho.
func (n *Node) noteNamesLocked(names []string) {
	n.echoNames, n.echoUntil = names, time.Now().Add(nameEchoTime)
}

// nameEcho reports whether snap is only the names of files being synced, put
// on the clipboard as text by a remote desktop app (see isNameEcho).
func (n *Node) nameEcho(snap Snapshot) bool {
	if len(snap.Image) > 0 || len(snap.Files) > 0 {
		return false
	}
	n.xmu.Lock()
	defer n.xmu.Unlock()
	return (n.cur != nil || time.Now().Before(n.echoUntil)) && isNameEcho(snap.Text, n.echoNames)
}

// fileClip is a file copy that was put on the clipboard here.
type fileClip struct {
	paths    []string
	names    []string // what a remote desktop app may turn it into, see isNameEcho
	received bool     // rather than copied on this computer
}

// localEcho reports whether snap, which has just appeared on the clipboard
// here, is not a copy the user made but the names of files being synced, sent
// over by a remote desktop app. If it took the place of those files, replaced
// is what to put back. The caller holds mu.
func (n *Node) localEcho(snap Snapshot) (echo bool, replaced *fileClip) {
	if len(snap.Image) > 0 {
		return false, nil
	}
	paths := arePaths(snap.Text)
	if paths && n.anyExists(snap.Text) {
		return false, nil // the user copied the path of a file on this computer
	}
	recent := n.nameEcho(snap)
	if n.clip == nil || !isNameEcho(snap.Text, n.clip.names) {
		return recent, nil
	}
	// Nobody copies the path of a file on another computer by hand, so that is
	// an echo however late it comes: some apps send it when their window is next
	// used. A bare name is one only shortly after the files arrived.
	if paths || (recent && n.clip.received) {
		return true, n.clip
	}
	return recent, nil
}

// anyExists reports whether text has the path of a file on this computer, other
// than those we received.
func (n *Node) anyExists(text []byte) bool {
	for _, p := range pathLines(text) {
		if _, err := os.Lstat(p); err == nil && (n.files.Store == nil || !n.files.Store.owns([]string{p})) {
			return true
		}
	}
	return false
}

// putFilesBack puts c on the clipboard again after another app replaced it. If
// an app insists, it gives up rather than fight over the clipboard forever. The
// caller holds mu.
func (n *Node) putFilesBack(ctx context.Context, c *fileClip) {
	now := time.Now()
	n.putBacks = slices.DeleteFunc(n.putBacks, func(t time.Time) bool { return now.Sub(t) > putBackTime })
	if len(n.putBacks) >= putBackLimit {
		n.debugf("not putting the copied files back: another app keeps replacing them")
		return
	}
	if _, err := os.Lstat(c.paths[0]); err != nil {
		return
	}
	n.putBacks = append(n.putBacks, now)
	if err := n.board.Write(ctx, Snapshot{Files: c.paths}); err != nil {
		n.logf("could not put the copied files back on the clipboard: %v", err)
		return
	}
	n.putBack = c.paths
	if back, _, err := n.board.Read(ctx); err == nil && len(back.Files) > 0 {
		n.putBack = back.Files
	}
	n.logf("put the copied files back on the clipboard: another app had replaced them with their names")
}

// alreadyHere reports whether text from another computer only repeats what is
// on the clipboard here. A remote desktop app can take a copy across, and
// ClipSync there send it back, before the copy has been noticed here. Writing
// it would lose what the text leaves out: the files, an image, formatting. The
// caller holds mu.
func (n *Node) alreadyHere(ctx context.Context, text string) bool {
	here, files := n.board.Glance(ctx)
	if n.clip != nil && slices.Equal(files, n.clip.paths) || n.files.Store != nil && n.files.Store.owns(files) {
		return false // files that have been noticed; nameEcho knows about them
	}
	return here != "" && sameText(here, text) || isNameEcho([]byte(text), topNames(files))
}

// ---------------------------------------------------------------- sending

// filesCopied sends files the user copied on this computer. Listing a big
// folder can take a while, so it returns at once.
func (n *Node) filesCopied(ctx context.Context, paths []string) {
	if !n.files.on() {
		n.debugf("not syncing copied files: turned off")
		return
	}
	if n.files.Store.owns(paths) {
		return // files we received and put there ourselves
	}
	names := topNames(paths)
	what := describeFiles(names)
	var echo []string
	if text, files := n.board.Glance(ctx); slices.Equal(files, paths) && len(text) <= maxEcho && !isNameEcho([]byte(text), names) {
		echo = textLines(text)
	}

	sctx, stop := context.WithCancel(ctx)
	n.xmu.Lock()
	if n.scanStop != nil {
		n.scanStop()
	}
	n.scanStop = stop
	n.noteNamesLocked(slices.Concat(names, echo))
	n.xmu.Unlock()

	peers, outdated := n.filePeers(nil)
	if len(peers) == 0 {
		if outdated != "" {
			n.failFiles(what, "Update ClipSync on "+outdated+" to 1.2.0 or later to sync files.")
		} else {
			n.debugf("copied files, but no connected computer takes them")
		}
		return
	}

	go func() {
		defer stop()
		set, err := scanFiles(sctx, paths, n.files.MaxBytes)
		if sctx.Err() != nil {
			return // something else was copied meanwhile
		}
		if err != nil {
			n.failFiles(what, explain(err))
			return
		}
		if len(set.Entries) == 0 {
			n.failFiles(what, "Links and special files can't be synced.")
			return
		}
		n.mu.Lock()
		if sctx.Err() != nil || n.isKnown(set.Hash) {
			n.mu.Unlock()
			return
		}
		n.known = [2][32]byte{set.Hash, set.Hash}
		n.releaseFiles()
		set.Echo = echo
		n.clip = &fileClip{paths: paths, names: slices.Concat(names, echo)}
		t := n.newSend(ctx, set, peers)
		n.mu.Unlock()
		n.sendFiles(t, set, peers)
	}()
}

// filePeers returns the peers that take files, except skip, and the name of
// one whose ClipSync is too old to (once per connection, not at every copy).
func (n *Node) filePeers(skip *peer) (peers []*peer, outdated string) {
	n.pmu.Lock()
	defer n.pmu.Unlock()
	for p := range n.peers {
		switch h := p.hello.Load(); {
		case p == skip:
		case h == nil:
			if time.Since(p.since) > 3*time.Second && !p.outdated.Swap(true) {
				outdated = hostOf(p.name)
			}
		case h.Files:
			peers = append(peers, p)
		}
	}
	return peers, outdated
}

func (n *Node) newSend(ctx context.Context, set *fileSet, peers []*peer) *transfer {
	to := hostOf(peers[0].name)
	if len(peers) > 1 {
		to = fmt.Sprintf("%d computers", len(peers))
	}
	return n.newTransfer(ctx, rand.Uint64(), TransferEvent{
		Sending: true, Peer: to, What: describeFiles(set.Names), Total: set.Bytes * int64(len(peers)),
	}, slices.Concat(set.Names, set.Echo))
}

// sendFiles sends set to every peer at once and waits for all of them.
func (n *Node) sendFiles(t *transfer, set *fileSet, peers []*peer) {
	n.logf("sending %s (%s) to %s", plural(set.Files, "file", "files"), humanSize(set.Bytes), t.ev.Peer)
	if set.Skipped > 0 {
		n.logf("%s left out", plural(set.Skipped, "link or special file", "links and special files"))
	}
	errs := make(chan error, len(peers))
	for _, p := range peers {
		go func() { errs <- n.sendFilesTo(t, set, p) }()
	}
	var err error
	for range peers {
		if e := <-errs; e != nil && (err == nil || isCancel(err)) {
			err = e
		}
	}
	if err != nil {
		n.logf("files not sent: %s", logReason(err))
		n.mu.Lock()
		if n.isKnown(set.Hash) {
			n.known = [2][32]byte{} // copying the same files again retries
		}
		n.mu.Unlock()
	} else {
		n.logf("sent %s (%s)", plural(set.Files, "file", "files"), humanSize(set.Bytes))
	}
	n.finishTransfer(t, err)
}

func (n *Node) sendFilesTo(t *transfer, set *fileSet, p *peer) error {
	result := p.expectResult(t.id)
	defer p.forgetResult(t.id)

	push := func(f outFrame) error {
		select {
		case p.files <- f:
			return nil
		case err := <-result: // the other side refused or gave up
			return err
		case <-t.ctx.Done():
			return context.Cause(t.ctx)
		case <-p.gone:
			return errPeerLost
		}
	}
	err := func() error {
		begin := beginMsg{Names: set.Names, Items: len(set.Names), Files: set.Files, Bytes: set.Bytes, Echo: set.Echo}
		if len(begin.Names) > 500 {
			begin.Names = begin.Names[:500]
		}
		b, err := json.Marshal(begin)
		if err != nil {
			return err
		}
		if err := push(fileFrame(frameFileBegin, t.id, b)); err != nil {
			return err
		}
		w := &chunkWriter{id: t.id, push: push}
		if err := writeTar(t.ctx, w, set, func(c int) { t.done.Add(int64(c)) }); err != nil {
			return err
		}
		if err := w.flush(); err != nil {
			return err
		}
		return push(fileFrame(frameFileEnd, t.id, nil))
	}()
	if err != nil {
		if cause := context.Cause(t.ctx); cause != nil {
			err = cause
		}
		var re remoteError
		if !errors.As(err, &re) && !errors.Is(err, errPeerLost) {
			p.control(endFrame(frameFileAbort, t.id, err))
		}
		return err
	}
	select {
	case err := <-result:
		return err
	case <-t.ctx.Done():
		p.control(endFrame(frameFileAbort, t.id, context.Cause(t.ctx)))
		return context.Cause(t.ctx)
	case <-p.gone:
		return errPeerLost
	case <-time.After(resultTimeout):
		return errors.New("the other computer did not confirm that the files arrived")
	}
}

// chunkWriter turns a stream into data frames.
type chunkWriter struct {
	id   uint64
	push func(outFrame) error
	buf  []byte // a frame being filled, ID included
}

func (w *chunkWriter) Write(b []byte) (int, error) {
	total := len(b)
	for len(b) > 0 {
		if w.buf == nil {
			w.buf = binary.BigEndian.AppendUint64(make([]byte, 0, 8+fileChunk), w.id)
		}
		c := min(len(b), cap(w.buf)-len(w.buf))
		w.buf = append(w.buf, b[:c]...)
		b = b[c:]
		if len(w.buf) == cap(w.buf) {
			if err := w.flush(); err != nil {
				return total - len(b), err
			}
		}
	}
	return total, nil
}

func (w *chunkWriter) flush() error {
	if w.buf == nil {
		return nil
	}
	f := outFrame{frameFileData, w.buf}
	w.buf = nil // the frame now belongs to the peer's writeLoop
	return w.push(f)
}

func (p *peer) expectResult(id uint64) <-chan error {
	c := make(chan error, 1)
	p.rmu.Lock()
	p.results[id] = c
	p.rmu.Unlock()
	return c
}

func (p *peer) forgetResult(id uint64) {
	p.rmu.Lock()
	delete(p.results, id)
	p.rmu.Unlock()
}

// control queues a small frame that goes ahead of file data.
func (p *peer) control(f outFrame) {
	select {
	case p.ctl <- f:
	case <-p.gone:
	}
}

// ---------------------------------------------------------------- receiving

// incoming is the read loop's end of a transfer being received.
type incoming struct {
	t  *transfer
	id uint64
	w  *io.PipeWriter
}

// handleFileFrame handles one of the frames above, on p's read loop.
func (n *Node) handleFileFrame(p *peer, typ byte, payload []byte) error {
	if typ == frameHello {
		var h helloMsg
		if err := json.Unmarshal(payload, &h); err != nil {
			return errors.New("malformed hello")
		}
		p.hello.Store(&h)
		return nil
	}
	id, body, err := splitFileFrame(payload)
	if err != nil {
		return err
	}
	in := p.in
	if in != nil && in.id != id {
		in = nil
	}
	switch typ {
	case frameFileBegin:
		var b beginMsg
		if err := json.Unmarshal(body, &b); err != nil || b.Bytes < 0 || b.Files < 0 {
			return errors.New("malformed file frame")
		}
		if p.in != nil { // a sender has one transfer at a time, so the old one is over
			p.in.t.cancel(errSuperseded)
			p.in = nil
		}
		n.receiveFiles(p.nodeCtx, p, id, b)
	case frameFileData:
		if in != nil {
			if _, err := in.w.Write(body); err != nil {
				p.in = nil // failed or cancelled; the sender has been told
			}
		}
	case frameFileEnd:
		if in != nil {
			in.w.Close()
			p.in = nil
		}
	case frameFileAbort, frameFileResult:
		var m endMsg
		if err := json.Unmarshal(body, &m); err != nil {
			return errors.New("malformed file frame")
		}
		var reason error
		if m.Msg != "" {
			reason = remoteError{peer: hostOf(p.name), msg: m.Msg, cancelled: m.Cancelled}
		}
		if typ == frameFileAbort {
			// The end frame may already be in, so look beyond p.in.
			if t := p.lastIn; t != nil && t.id == id && reason != nil {
				t.cancel(reason)
			}
			return nil
		}
		p.rmu.Lock()
		c := p.results[id]
		p.rmu.Unlock()
		if c != nil {
			select {
			case c <- reason:
			default:
			}
		}
	}
	return nil
}

// receiveFiles accepts or refuses a transfer. If it accepts, p.in is set and
// the files are unpacked in the background as data comes in.
func (n *Node) receiveFiles(ctx context.Context, p *peer, id uint64, b beginMsg) {
	from := hostOf(p.name)
	dir, err := n.acceptFiles(b)
	if err != nil {
		n.logf("refused %s (%s) from %s: %s", plural(b.Files, "file", "files"), humanSize(b.Bytes), from, logReason(err))
		p.control(endFrame(frameFileResult, id, err))
		return
	}
	n.logf("receiving %s (%s) from %s", plural(b.Files, "file", "files"), humanSize(b.Bytes), from)

	what := describeFiles(b.Names)
	if b.Items > len(b.Names) {
		what = fmt.Sprintf("%d items", b.Items)
	}
	t := n.newTransfer(ctx, id, TransferEvent{Peer: from, What: what, Total: b.Bytes}, slices.Concat(b.Names, b.Echo))
	r, w := io.Pipe()
	p.in, p.lastIn = &incoming{t: t, id: id, w: w}, t
	context.AfterFunc(t.ctx, func() { // unblock both ends if it is cancelled
		w.CloseWithError(context.Cause(t.ctx))
		r.CloseWithError(context.Cause(t.ctx))
	})

	go func() {
		got, err := readTar(r, dir, b.Bytes, func(c int) { t.done.Add(int64(c)) })
		if err == nil && (got.Files != b.Files || got.Bytes != b.Bytes || len(got.Paths) == 0) {
			err = errors.New("some of the files did not arrive")
		}
		r.CloseWithError(errStopped)
		if err == nil {
			err = n.placeFiles(ctx, t, dir, got.Paths)
		}
		if err != nil {
			if cause := context.Cause(t.ctx); cause != nil {
				err = cause
			}
			os.RemoveAll(dir)
			n.logf("files from %s not received: %s", from, logReason(err))
			p.control(endFrame(frameFileResult, id, err))
			n.finishTransfer(t, err)
			return
		}
		p.control(endFrame(frameFileResult, id, nil))
		n.logf("received %s (%s) from %s", plural(got.Files, "file", "files"), humanSize(got.Bytes), from)
		n.finishTransfer(t, nil)
		if n.onReceive != nil {
			n.onReceive(Snapshot{Files: got.Paths}, p.name)
		}
		n.relayFiles(ctx, p, got.Paths)
		n.files.Store.clean(time.Now())
	}()
}

// acceptFiles decides whether to take a transfer and makes a folder for it.
func (n *Node) acceptFiles(b beginMsg) (dir string, err error) {
	switch {
	case !n.files.on():
		return "", errors.New("syncing files is turned off there")
	case n.paused.Load():
		return "", errors.New("syncing is paused there")
	case b.Bytes > n.files.MaxBytes:
		return "", fmt.Errorf("%s is over the %s limit set there", humanSize(b.Bytes), humanSize(n.files.MaxBytes))
	}
	if dir, err = n.files.Store.create(); err != nil {
		return "", err
	}
	if free, ok := freeSpace(dir); ok && free < b.Bytes+spareDisk {
		os.RemoveAll(dir)
		return "", syscall.ENOSPC
	}
	return dir, nil
}

// placeFiles puts received files on the clipboard, unless something else was
// copied in the meantime.
func (n *Node) placeFiles(ctx context.Context, t *transfer, dir string, paths []string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if t.ctx.Err() != nil {
		return context.Cause(t.ctx)
	}
	n.files.Store.hold(dir)
	if err := n.board.Write(ctx, Snapshot{Files: paths}); err != nil {
		n.files.Store.hold("")
		return fmt.Errorf("could not write to the clipboard: %w", err)
	}
	h := receivedHash(t.id)
	n.known = [2][32]byte{h, h}
	n.clip = &fileClip{paths: paths, names: slices.Concat(topNames(paths), t.names), received: true}
	n.putBack = nil
	return nil
}

// relayFiles passes received files on to the server's other clients.
func (n *Node) relayFiles(ctx context.Context, from *peer, paths []string) {
	peers, _ := n.filePeers(from)
	if len(peers) == 0 {
		return
	}
	set, err := scanFiles(ctx, paths, n.files.MaxBytes)
	if err != nil {
		n.logf("could not pass the files on: %v", err)
		return
	}
	n.sendFiles(n.newSend(ctx, set, peers), set, peers)
}

// ---------------------------------------------------------------- messages

// explain words an error for the person at the computer.
func explain(err error) string {
	var pe *fs.PathError
	name := ""
	if errors.As(err, &pe) {
		name = describeFiles([]string{filepath.Base(pe.Path)})
	}
	var big tooBigError
	switch {
	case errors.Is(err, context.Canceled):
		return errStopped.Error()
	case errors.As(err, &big):
		return fmt.Sprintf("Bigger than the %s limit. You can raise it in Settings.", humanSize(big.limit))
	case errors.Is(err, syscall.ENOSPC), isDiskFull(err):
		return "not enough disk space"
	case errors.Is(err, fs.ErrPermission) && runtime.GOOS == "darwin":
		return fmt.Sprintf("macOS did not let ClipSync read %q. Allow it in System Settings → Privacy & Security → Files & Folders, then copy again.", name)
	case errors.Is(err, fs.ErrPermission) && name != "":
		return fmt.Sprintf("No permission to read %q.", name)
	case errors.Is(err, errFileChanged) && name != "":
		return fmt.Sprintf("%q changed while it was being sent. Copy again to retry.", name)
	case errors.Is(err, fs.ErrNotExist) && name != "":
		return fmt.Sprintf("%q is no longer there.", name)
	}
	return err.Error()
}

// logReason is explain without file names, which don't belong in the log.
func logReason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return explain(err)
}
