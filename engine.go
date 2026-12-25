package main

import (
	"context"
	"net"
	"sync"
	"time"
)

// Engine runs one Node for the current Config and replaces it when the
// settings change. The app talks only to the Engine.
type Engine struct {
	board  Board
	logf   func(string, ...any)
	debugf func(string, ...any)

	// Hooks for the app; called from background goroutines.
	OnStatus  func(Health, string)
	OnReceive func(snap Snapshot, from string, cfg Config)
	// OnTransfer reports how a file transfer is going.
	OnTransfer func(TransferEvent)

	// Store keeps received files; without one, files are not synced.
	Store *fileStore

	mu     sync.Mutex
	cfg    Config
	node   *Node
	cancel context.CancelFunc
	done   chan struct{}
	paused bool
}

func newEngine(b Board, logf, debugf func(string, ...any)) *Engine {
	return &Engine{board: b, logf: logf, debugf: debugf}
}

// Apply stops whatever is running and starts syncing with cfg, which must be
// valid.
func (e *Engine) Apply(cfg Config) {
	e.Stop()

	e.mu.Lock()
	defer e.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	node := newNode(e.board, cfg.MaxMB<<20, e.logf, e.debugf)
	node.paused.Store(e.paused)
	node.onStatus = e.status
	node.onReceive = func(s Snapshot, from string) {
		if e.OnReceive != nil {
			e.OnReceive(s, hostOf(from), cfg)
		}
	}
	node.files = FileOptions{Enabled: cfg.SyncFiles, MaxBytes: int64(cfg.MaxFileMB) << 20, Store: e.Store}
	node.onTransfer = func(ev TransferEvent) {
		if e.OnTransfer != nil {
			e.OnTransfer(ev)
		}
	}
	done := make(chan struct{})
	e.cfg, e.node, e.cancel, e.done = cfg, node, cancel, done

	secret := []byte(cfg.Secret)
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			node.WatchLocal(ctx)
		}()
		defer wg.Wait()
		defer cancel()
		if e.Store != nil {
			go e.Store.keepClean(ctx)
		}

		if cfg.Mode == ModeServer {
			// The port may be busy for a while (another copy of clipsync
			// still shutting down, say), so keep trying.
			for {
				ln, err := net.Listen("tcp", cfg.addr())
				if err == nil {
					e.logf("listening on %s", ln.Addr())
					if err := node.Serve(ctx, ln, secret); err != nil {
						e.logf("server stopped: %v", err)
					}
					return
				}
				e.logf("cannot listen on %s: %v", cfg.addr(), err)
				node.status(HealthDown, "Can't use port %d (%s) · retrying", cfg.Port, shortErr(err))
				select {
				case <-ctx.Done():
					return
				case <-time.After(5 * time.Second):
				}
			}
		}
		node.Connect(ctx, cfg.addr(), secret)
	}()
}

// Stop ends syncing and waits until the listening port, if any, is released.
func (e *Engine) Stop() {
	e.mu.Lock()
	cancel, done := e.cancel, e.done
	e.cancel, e.done, e.node = nil, nil, nil
	e.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

// SetPaused pauses or resumes syncing; it lasts across Apply.
func (e *Engine) SetPaused(p bool) {
	e.mu.Lock()
	e.paused = p
	if e.node != nil {
		e.node.paused.Store(p)
		if p {
			e.node.supersede(errPaused)
		}
	}
	e.mu.Unlock()
	if p {
		e.logf("paused")
	} else {
		e.logf("resumed")
	}
}

func (e *Engine) status(h Health, s string) {
	if e.OnStatus != nil {
		e.OnStatus(h, s)
	}
}

// CancelTransfer stops the file transfer in progress, if any.
func (e *Engine) CancelTransfer() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.node != nil {
		e.node.CancelTransfer()
	}
}

// serving reports whether this engine is the server listening on port.
func (e *Engine) serving(port int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.node != nil && e.cfg.Mode == ModeServer && e.cfg.Port == port
}
