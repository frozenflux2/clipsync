package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFilesRoundTrip(t *testing.T) {
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "Photos", "2026", "ünï ✓.txt"), "deep")
	writeFile(t, filepath.Join(src, "Photos", "empty.txt"), "")
	os.MkdirAll(filepath.Join(src, "Photos", "empty folder"), 0o755)
	script := writeFile(t, filepath.Join(src, "run.sh"), "#!/bin/sh\n")
	os.Chmod(script, 0o755)
	old := time.Date(2020, 5, 6, 7, 8, 9, 0, time.UTC)
	os.Chtimes(script, old, old)
	other := writeFile(t, filepath.Join(src, "other", "run.sh"), "same name")
	if runtime.GOOS != "windows" {
		os.Symlink("/etc", filepath.Join(src, "Photos", "link"))
	}

	paths := []string{filepath.Join(src, "Photos"), script, other}
	set, err := scanFiles(context.Background(), paths, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Photos", "run.sh", "run (2).sh"}; !slices.Equal(set.Names, want) {
		t.Fatalf("names %q, want %q", set.Names, want)
	}
	if set.Files != 4 || (runtime.GOOS != "windows" && set.Skipped != 1) {
		t.Fatalf("%d files, %d skipped", set.Files, set.Skipped)
	}

	var stream bytes.Buffer
	sent, got := 0, 0
	if err := writeTar(context.Background(), &stream, set, func(n int) { sent += n }); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	out, err := readTar(&stream, dir, set.Bytes, func(n int) { got += n })
	if err != nil {
		t.Fatal(err)
	}
	if out.Files != set.Files || out.Bytes != set.Bytes || int64(sent) != set.Bytes || int64(got) != set.Bytes {
		t.Fatalf("unpacked %+v; set has %d files, %d bytes; sent %d, got %d", out, set.Files, set.Bytes, sent, got)
	}
	if want := []string{filepath.Join(dir, "Photos"), filepath.Join(dir, "run.sh"), filepath.Join(dir, "run (2).sh")}; !slices.Equal(out.Paths, want) {
		t.Fatalf("paths %q", out.Paths)
	}
	if s := readFile(t, filepath.Join(dir, "Photos", "2026", "ünï ✓.txt")); s != "deep" {
		t.Fatalf("content %q", s)
	}
	if s := readFile(t, filepath.Join(dir, "run (2).sh")); s != "same name" {
		t.Fatalf("content %q", s)
	}
	if st, err := os.Stat(filepath.Join(dir, "Photos", "empty folder")); err != nil || !st.IsDir() {
		t.Fatal("empty folder lost")
	}
	if _, err := os.Lstat(filepath.Join(dir, "Photos", "link")); err == nil {
		t.Fatal("the link was sent")
	}
	st, _ := os.Stat(filepath.Join(dir, "run.sh"))
	if !st.ModTime().Equal(old) {
		t.Errorf("time %v, want %v", st.ModTime(), old)
	}
	if runtime.GOOS != "windows" && st.Mode()&0o111 == 0 {
		t.Error("no longer executable")
	}
}

func TestScanLimitAndHash(t *testing.T) {
	p := writeFile(t, filepath.Join(t.TempDir(), "a.bin"), strings.Repeat("x", 1000))
	if _, err := scanFiles(context.Background(), []string{p}, 1000); err != nil {
		t.Fatalf("exactly at the limit: %v", err)
	}
	var big tooBigError
	if _, err := scanFiles(context.Background(), []string{p}, 999); !errors.As(err, &big) {
		t.Fatalf("over the limit: %v", err)
	}
	a, _ := scanFiles(context.Background(), []string{p}, 1<<20)
	b, _ := scanFiles(context.Background(), []string{p}, 1<<20)
	if a.Hash != b.Hash {
		t.Fatal("same files, different hash")
	}
	later := time.Now().Add(time.Minute)
	os.Chtimes(p, later, later)
	if c, _ := scanFiles(context.Background(), []string{p}, 1<<20); c.Hash == a.Hash {
		t.Fatal("an edited file has the same hash")
	}
}

// A hostile or broken peer must not be able to write outside the folder.
func TestReadTarRefusesUnsafe(t *testing.T) {
	outside := writeFile(t, filepath.Join(t.TempDir(), "victim.txt"), "safe")
	for name, h := range map[string]tar.Header{
		"climbs out":  {Name: "../evil.txt", Typeflag: tar.TypeReg},
		"nested dots": {Name: "a/../../evil.txt", Typeflag: tar.TypeReg},
		"absolute":    {Name: outside, Typeflag: tar.TypeReg},
		"dot dot":     {Name: "..", Typeflag: tar.TypeDir},
		"symlink":     {Name: "link", Linkname: filepath.Dir(outside), Typeflag: tar.TypeSymlink},
		"hard link":   {Name: "link", Linkname: outside, Typeflag: tar.TypeLink},
		"too much":    {Name: "big", Typeflag: tar.TypeReg, Size: 101},
	} {
		var b bytes.Buffer
		tw := tar.NewWriter(&b)
		h.Mode = 0o644
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		tw.Write(make([]byte, h.Size))
		tw.Close()
		dir := filepath.Join(t.TempDir(), "in")
		os.Mkdir(dir, 0o700)
		if _, err := readTar(&b, dir, 100, func(int) {}); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if left, _ := os.ReadDir(filepath.Dir(dir)); len(left) != 1 {
			t.Errorf("%s: wrote outside the folder", name)
		}
	}
	if readFile(t, outside) != "safe" {
		t.Error("a file outside was changed")
	}
}

func TestSafePath(t *testing.T) {
	for in, want := range map[string]string{
		"a/b.txt":          "a/b.txt",
		"dir/":             "dir",
		"what?.txt":        "what_.txt",
		`..\..\evil.exe`:   ".._.._evil.exe",
		"x/notes: today":   "x/notes_ today",
		"trailing. ":       "trailing__",
		"...":              "___",
		"nul.txt":          "_nul.txt",
		"COM1":             "_COM1",
		"console.txt":      "console.txt",
		"file.txt:hidden":  "file.txt_hidden",
		"ünïcødé ✓/图片.png": "ünïcødé ✓/图片.png",
	} {
		got, err := safePath(in, "windows")
		if err != nil || filepath.ToSlash(got) != want {
			t.Errorf("safePath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "/", "/etc/passwd", "a//b", "..", "a/..", "./a", "a\x00b", "\xff"} {
		if got, err := safePath(bad, "linux"); err == nil {
			t.Errorf("safePath(%q) = %q, want an error", bad, got)
		}
	}
}

func TestIsNameEcho(t *testing.T) {
	names := []string{"photo.png", "My Folder"}
	for text, want := range map[string]bool{
		"photo.png":                            true,
		"photo.png\rMy Folder":                 true,
		"/Users/me/photo.png\n/x/My Folder/\n": true,
		"file:///Users/me/My%20Folder":         true,
		`C:\Users\me\photo.png`:                true,
		"file:///C:/Users/me/My Folder":        true, // unescaped, as Jump Desktop sends it
		"photo.png is the one":                 false,
		"photo.png\nand something else":        false,
		"hello":                                false,
		"":                                     false,
		"\n":                                   false,
	} {
		if got := isNameEcho([]byte(text), names); got != want {
			t.Errorf("isNameEcho(%q) = %v", text, got)
		}
	}
	if !isNameEcho([]byte("file:///C:/x/a_b 100%.txt"), []string{"a:b 100%.txt"}) {
		t.Error("a name changed for Windows was not recognized")
	}
	if isNameEcho([]byte("x"), nil) {
		t.Error("echo without files")
	}
}

func TestFileStoreClean(t *testing.T) {
	s := &fileStore{dir: filepath.Join(t.TempDir(), "files")}
	mk := func(age time.Duration) string {
		dir, err := s.create()
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, "f"), "x")
		at := time.Now().Add(-age)
		os.Chtimes(dir, at, at)
		return dir
	}
	old, held, fresh := mk(25*time.Hour), mk(48*time.Hour), mk(time.Hour)
	s.hold(held)
	s.clean(time.Now())
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	if exists(old) || !exists(held) || !exists(fresh) {
		t.Fatalf("old %v held %v fresh %v", exists(old), exists(held), exists(fresh))
	}
	s.hold("")
	s.clean(time.Now())
	if exists(held) {
		t.Fatal("released folder kept")
	}
	if !s.owns([]string{filepath.Join(fresh, "f")}) || s.owns([]string{filepath.Join(fresh, "f"), "/etc/hosts"}) || s.owns(nil) || s.owns([]string{s.dir + "-other/x"}) {
		t.Fatal("owns is wrong")
	}
}
