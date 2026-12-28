package main

import (
	"archive/tar"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Copying files puts only their locations on the clipboard, and those mean
// nothing on another computer. So ClipSync sends the files themselves, as a
// tar stream; the other side unpacks it into its fileStore and puts the
// unpacked copies on its clipboard. This file has everything about files that
// does not involve the network; transfer.go has the rest.

// fileEntry is one file or folder to send.
type fileEntry struct {
	Rel     string // slash-separated path as the other side will see it
	Abs     string
	Dir     bool
	Size    int64
	ModTime time.Time
}

// fileSet is everything one file copy covers, subfolders included.
type fileSet struct {
	Entries []fileEntry
	Names   []string // the copied items themselves, in order
	Files   int      // regular files, at any depth
	Bytes   int64
	Skipped int      // links, sockets and other things that are not sent
	Echo    []string // text copied along with them, see beginMsg

	// Hash identifies the copy: what was copied, and the size and time of
	// every file in it, so that copying an edited file again counts as new.
	Hash [32]byte
}

// tooBigError says a copy is over the size limit.
type tooBigError struct{ limit int64 }

func (e tooBigError) Error() string {
	return fmt.Sprintf("over the %s limit", humanSize(e.limit))
}

// scanFiles lists the files and folders at paths. It stops with a tooBigError
// as soon as they add up to more than limit.
func scanFiles(ctx context.Context, paths []string, limit int64) (*fileSet, error) {
	set := &fileSet{}
	hash := sha256.New()
	used := map[string]bool{}
	for _, p := range paths {
		p = filepath.Clean(p)
		name := uniqueName(topName(p), func(s string) bool { return used[strings.ToLower(s)] })
		sent := false
		err := filepath.WalkDir(p, func(abs string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !d.IsDir() && !d.Type().IsRegular() {
				set.Skipped++
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			rel := name
			if abs != p {
				r, err := filepath.Rel(p, abs)
				if err != nil {
					return err
				}
				rel = name + "/" + filepath.ToSlash(r)
			}
			e := fileEntry{Rel: rel, Abs: abs, Dir: d.IsDir(), ModTime: info.ModTime()}
			if !e.Dir {
				e.Size = info.Size()
				set.Files++
				set.Bytes += e.Size
				if set.Bytes > limit {
					return tooBigError{limit}
				}
			}
			set.Entries = append(set.Entries, e)
			sent = true
			fmt.Fprintf(hash, "%q %q %v %d %d\n", abs, rel, e.Dir, e.Size, e.ModTime.UnixNano())
			return nil
		})
		if err != nil {
			return nil, err
		}
		if sent {
			used[strings.ToLower(name)] = true
			set.Names = append(set.Names, name)
		}
	}
	copy(set.Hash[:], hash.Sum(nil))
	return set, nil
}

func topNames(paths []string) []string {
	names := make([]string, len(paths))
	for i, p := range paths {
		names[i] = topName(p)
	}
	return names
}

// topName is what a copied item is called on the other side: its own name, or
// something usable for a whole drive.
func topName(p string) string {
	name := filepath.Base(p)
	if name == string(filepath.Separator) || name == "." || name == "/" {
		if name = strings.TrimSuffix(filepath.VolumeName(p), ":"); name == "" {
			return "disk"
		}
	}
	return name
}

// uniqueName returns name, or "name (2)", "name (3)"... if it is taken.
func uniqueName(name string, taken func(string) bool) string {
	if !taken(name) {
		return name
	}
	ext := path.Ext(name)
	if ext == name { // ".bashrc" has no extension
		ext = ""
	}
	stem := strings.TrimSuffix(name, ext)
	for i := 2; ; i++ {
		if s := fmt.Sprintf("%s (%d)%s", stem, i, ext); !taken(s) {
			return s
		}
	}
}

// errFileChanged reports a file that shrank between listing and sending it.
var errFileChanged = errors.New("it changed while it was being sent")

// writeTar writes the files in set to w. sent is called with the number of
// file bytes as they go out.
func writeTar(ctx context.Context, w io.Writer, set *fileSet, sent func(int)) error {
	tw := tar.NewWriter(w)
	buf := make([]byte, 256<<10)
	for _, e := range set.Entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.Dir {
			h := &tar.Header{Typeflag: tar.TypeDir, Name: e.Rel + "/", Mode: 0o755, ModTime: e.ModTime}
			if err := tw.WriteHeader(h); err != nil {
				return err
			}
			continue
		}
		if err := writeTarFile(tw, e, buf, sent); err != nil {
			return err
		}
	}
	return tw.Close()
}

func writeTarFile(tw *tar.Writer, e fileEntry, buf []byte, sent func(int)) error {
	f, err := os.Open(e.Abs)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() < e.Size {
		return &fs.PathError{Op: "send", Path: e.Abs, Err: errFileChanged}
	}
	mode := int64(0o644)
	if st.Mode()&0o111 != 0 {
		mode = 0o755
	}
	h := &tar.Header{Typeflag: tar.TypeReg, Name: e.Rel, Mode: mode, Size: e.Size, ModTime: e.ModTime}
	if err := tw.WriteHeader(h); err != nil {
		return err
	}
	// Exactly the size announced: a log file may have grown since.
	n, err := io.CopyBuffer(countingWriter{tw, sent}, io.LimitReader(f, e.Size), buf)
	if err != nil {
		return err
	}
	if n < e.Size {
		return &fs.PathError{Op: "send", Path: e.Abs, Err: errFileChanged}
	}
	return nil
}

type countingWriter struct {
	w     io.Writer
	count func(int)
}

func (c countingWriter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.count(n)
	return n, err
}

// unpacked is what readTar wrote.
type unpacked struct {
	Paths []string // absolute paths of the copied items themselves
	Files int
	Bytes int64
}

// readTar unpacks r into dir, which must be new and empty. The names in r come
// from the other computer, so they are not trusted: each is made safe for this
// system, and os.Root guarantees that nothing lands outside dir. It fails if
// the files add up to more than limit bytes.
func readTar(r io.Reader, dir string, limit int64, got func(int)) (unpacked, error) {
	var out unpacked
	root, err := os.OpenRoot(dir)
	if err != nil {
		return out, err
	}
	defer root.Close()

	tops := map[string]bool{}
	tr := tar.NewReader(r)
	buf := make([]byte, 256<<10)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			// Let the sender's last padding bytes through.
			_, err := io.Copy(io.Discard, r)
			return out, err
		}
		if err != nil {
			return out, err
		}
		rel, err := safePath(h.Name, runtime.GOOS)
		if err != nil {
			return out, err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(rel, 0o755); err != nil {
				return out, err
			}
		case tar.TypeReg:
			if h.Size < 0 || h.Size > limit-out.Bytes {
				return out, errors.New("more data arrived than was announced")
			}
			if parent := filepath.Dir(rel); parent != "." {
				if err := root.MkdirAll(parent, 0o755); err != nil {
					return out, err
				}
			}
			if rel, err = unpackFile(root, rel, h, tr, buf, got); err != nil {
				return out, err
			}
			out.Files++
			out.Bytes += h.Size
		default:
			return out, fmt.Errorf("unexpected kind of file %q", h.Typeflag)
		}
		top, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		if !tops[top] {
			tops[top] = true
			out.Paths = append(out.Paths, filepath.Join(dir, top))
		}
	}
}

// unpackFile writes one file and returns the name it got. Two names that
// differ on the sender can be the same here ("a" and "A" on Windows and macOS),
// so an existing file is never overwritten: the new one gets another name.
func unpackFile(root *os.Root, rel string, h *tar.Header, r io.Reader, buf []byte, got func(int)) (string, error) {
	perm := fs.FileMode(0o644)
	if h.Mode&0o111 != 0 {
		perm = 0o755
	}
	dir, name := filepath.Split(rel)
	name = uniqueName(name, func(s string) bool {
		_, err := root.Lstat(filepath.Join(dir, s))
		return err == nil
	})
	rel = filepath.Join(dir, name)
	f, err := root.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return rel, err
	}
	_, err = io.CopyBuffer(countingWriter{f, got}, r, buf)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return rel, err
	}
	if !h.ModTime.IsZero() {
		root.Chtimes(rel, h.ModTime, h.ModTime) // nice to have
	}
	return rel, nil
}

// safePath turns a path from the other computer into a relative path that is
// valid on goos. Paths that try to climb out are refused; characters goos does
// not allow in names become "_".
func safePath(name, goos string) (string, error) {
	parts := strings.Split(strings.TrimSuffix(name, "/"), "/")
	for i, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsRune(part, 0) || !utf8.ValidString(part) {
			return "", fmt.Errorf("refused the unsafe file name %q", name)
		}
		if goos == "windows" {
			parts[i] = windowsName(part)
		}
	}
	return filepath.Join(parts...), nil
}

// windowsName makes a macOS or Linux file name valid on Windows.
func windowsName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, s)
	// Windows drops trailing dots and spaces, and "..." would become "".
	if t := strings.TrimRight(s, ". "); t != s {
		s = t + strings.Repeat("_", len(s)-len(t))
	}
	// CON, NUL, COM1... are devices, with any extension.
	stem, _, _ := strings.Cut(s, ".")
	switch strings.ToUpper(strings.TrimSpace(stem)) {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "COM¹", "COM²", "COM³",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9", "LPT¹", "LPT²", "LPT³":
		s = "_" + s
	}
	return s
}

// describeFiles names a copy for messages: the item's name, or how many.
func describeFiles(names []string) string {
	if len(names) == 1 {
		name := []rune(names[0])
		if len(name) > 36 { // keep both ends: the extension matters
			name = slices.Concat(name[:22], []rune("…"), name[len(name)-12:])
		}
		return string(name)
	}
	return fmt.Sprintf("%d items", len(names))
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// isNameEcho reports whether text is nothing but the names (or paths) of the
// files in names. Copying files in Finder also puts their names on the
// clipboard as text, and a remote desktop app that syncs text sends those to
// the other computer. That text must not be taken for a new copy: it would
// replace the files.
func isNameEcho(text []byte, names []string) bool {
	if len(names) == 0 || len(text) == 0 || len(text) > 1<<20 {
		return false
	}
	known := map[string]bool{}
	for _, n := range names {
		known[n] = true
		known[windowsName(n)] = true // as it may have been saved on Windows
	}
	isKnown := func(line string) bool {
		line = strings.TrimRight(line, `/\`)
		return known[line] || known[line[strings.LastIndexAny(line, `/\`)+1:]]
	}
	lines := textLines(string(text))
	for _, line := range lines {
		// Some apps escape the names in links and some don't.
		if !isKnown(line) && !isKnown(unescapeLink(line)) {
			return false
		}
	}
	return len(lines) > 0
}

// textLines returns the lines of text that aren't blank. A Mac separates the
// names of copied files with \r.
func textLines(text string) []string {
	var lines []string
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func sameText(a, b string) bool {
	return strings.ReplaceAll(a, "\r\n", "\n") == strings.ReplaceAll(b, "\r\n", "\n")
}

func unescapeLink(s string) string {
	if strings.HasPrefix(s, "file://") {
		if u, err := url.PathUnescape(s); err == nil {
			return u
		}
	}
	return s
}

var windowsPath = regexp.MustCompile(`^([A-Za-z]:[/\\]|\\\\)`)

// arePaths reports whether every line of text is a file:// link or a full path,
// of any system.
func arePaths(text []byte) bool {
	lines := textLines(string(text))
	for _, line := range lines {
		if !strings.HasPrefix(line, "file://") && !strings.HasPrefix(line, "/") && !windowsPath.MatchString(line) {
			return false
		}
	}
	return len(lines) > 0
}

// pathLines returns the lines of text as paths on this computer.
func pathLines(text []byte) []string {
	lines := textLines(string(text))
	for i, line := range lines {
		if link, ok := strings.CutPrefix(unescapeLink(line), "file://"); ok {
			if line = link; windowsPath.MatchString(strings.TrimPrefix(link, "/")) {
				line = strings.TrimPrefix(link, "/")
			}
		}
		lines[i] = line
	}
	return lines
}

// fileStore is the hidden folder received files are kept in until they are
// pasted. Pasting copies them from there, so they have to stay for a while.
type fileStore struct {
	dir string

	mu   sync.Mutex
	held string // the folder whose files are on the clipboard now
}

const (
	storeMaxAge   = 24 * time.Hour
	storeMaxBytes = 5 << 30          // beyond this, the oldest go early...
	storeMinAge   = 10 * time.Minute // ...but not while a paste may be running
)

func newFileStore() (*fileStore, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	return &fileStore{dir: filepath.Join(dir, "clipsync", "files")}, nil
}

// create makes a new, empty folder for one transfer.
func (s *fileStore) create() (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	dir := filepath.Join(s.dir, time.Now().Format("20060102-150405-")+hex.EncodeToString(b[:]))
	return dir, os.MkdirAll(dir, 0o700)
}

// owns reports whether paths are files ClipSync itself received, which are
// never sent back.
func (s *fileStore) owns(paths []string) bool {
	root := realPath(s.dir)
	for _, p := range paths {
		rel, err := filepath.Rel(root, realPath(p))
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return false
		}
	}
	return len(paths) > 0
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// hold protects dir, now on the clipboard, from clean; "" releases it.
func (s *fileStore) hold(dir string) {
	s.mu.Lock()
	s.held = dir
	s.mu.Unlock()
}

// clean deletes received files that are over a day old, and the oldest ones
// sooner if they take up too much space.
func (s *fileStore) clean(now time.Time) {
	s.mu.Lock()
	held := s.held
	s.mu.Unlock()

	type item struct {
		dir  string
		age  time.Duration
		size int64
	}
	var items []item
	var total int64
	entries, _ := os.ReadDir(s.dir) // oldest first: the names start with the time
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		it := item{dir: filepath.Join(s.dir, e.Name()), age: now.Sub(info.ModTime())}
		filepath.WalkDir(it.dir, func(_ string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				if fi, err := d.Info(); err == nil {
					it.size += fi.Size()
				}
			}
			return nil
		})
		total += it.size
		items = append(items, it)
	}
	for _, it := range items {
		if it.dir == held {
			continue
		}
		if it.age > storeMaxAge || (total > storeMaxBytes && it.age > storeMinAge) {
			if os.RemoveAll(it.dir) == nil {
				total -= it.size
			}
		}
	}
}

// keepClean runs clean now and every hour until ctx is done.
func (s *fileStore) keepClean(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		s.clean(time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// receivedHash stands for received files in Node.known; it never matches
// anything copied by the user.
func receivedHash(id uint64) [32]byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], id)
	return sha256.Sum256(append([]byte("clipsync received files "), b[:]...))
}
