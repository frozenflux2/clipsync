// Command clipsync syncs the clipboard, text and images, between computers:
// typically your own Mac or PC and a remote machine you reach with a remote
// desktop app whose clipboard sync drops images.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
)

const defaultPort = "7878"

const usage = `clipsync - sync clipboard text and images between computers

Usage:
  clipsync                           start the ClipSync app (menu bar / system tray)
  clipsync version                   print the version
  clipsync keygen [-force]           make a shared secret, save it, and print it
  clipsync set-secret [-force]       save a secret made on the other machine (reads stdin)
  clipsync serve   [-listen :7878]   wait for connections (run on the remote machine)
  clipsync connect -server HOST[:7878]  connect to it (run on your own machine)

Flags for serve and connect:
  -secret-file PATH  where the secret is (default: the file keygen writes;
                     the CLIPSYNC_SECRET environment variable also works)
  -max-mb N          largest clip to sync, in MB (default 50)
  -files=false       don't sync copied files and folders
  -max-file-mb N     largest file copy to sync, in MB (default 1024)
  -v                 also log what is skipped and why
`

func main() {
	log.SetFlags(log.Ltime)
	// No command: start the app. (Old macOS versions pass -psn_… when an app
	// is opened from Finder.)
	if len(os.Args) < 2 || strings.HasPrefix(os.Args[1], "-psn_") {
		if err := runApp(); err != nil {
			log.Print(err)
			fmt.Fprint(os.Stderr, "\n"+usage)
			os.Exit(1)
		}
		return
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "keygen":
		err = cmdKeygen(args)
	case "set-secret":
		err = cmdSetSecret(args)
	case "serve":
		err = cmdRun(args, true)
	case "connect":
		err = cmdRun(args, false)
	case "version", "-version", "--version":
		fmt.Println("ClipSync", version)
	case "help", "-h", "-help", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func cmdKeygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ExitOnError)
	force := fs.Bool("force", false, "replace an existing secret")
	fs.Parse(args)
	path, err := defaultSecretPath()
	if err != nil {
		return err
	}
	secret, err := generateSecret()
	if err != nil {
		return err
	}
	if err := saveSecret(path, secret, *force); err != nil {
		return err
	}
	fmt.Printf("Saved a new secret to %s\n\n  %s\n\nOn the other machine, run `clipsync set-secret` and paste it.\n", path, secret)
	return nil
}

func cmdSetSecret(args []string) error {
	fs := flag.NewFlagSet("set-secret", flag.ExitOnError)
	force := fs.Bool("force", false, "replace an existing secret")
	fs.Parse(args)
	path, err := defaultSecretPath()
	if err != nil {
		return err
	}
	fmt.Fprint(os.Stderr, "Paste the secret from `clipsync keygen` and press Enter: ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return err
	}
	if err := saveSecret(path, strings.TrimSpace(line), *force); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Saved to %s\n", path)
	return nil
}

func cmdRun(args []string, server bool) error {
	name := "connect"
	if server {
		name = "serve"
	}
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	listen := fs.String("listen", ":"+defaultPort, "address to listen on (serve)")
	remote := fs.String("server", "", "HOST or HOST:PORT of the machine running `clipsync serve` (connect)")
	secretFile := fs.String("secret-file", "", "file holding the shared secret")
	maxMB := fs.Int("max-mb", 50, "largest clip to sync, in MB")
	files := fs.Bool("files", true, "also sync copied files and folders")
	maxFileMB := fs.Int("max-file-mb", 1024, "largest file copy to sync, in MB")
	verbose := fs.Bool("v", false, "log what is skipped and why")
	fs.Parse(args)

	if !server && *remote == "" {
		return fmt.Errorf("connect needs -server HOST[:PORT]")
	}
	if *maxMB < 1 || *maxMB > 1024 {
		return fmt.Errorf("-max-mb must be between 1 and 1024")
	}
	if *maxFileMB < 1 || *maxFileMB > 1<<20 {
		return fmt.Errorf("-max-file-mb must be between 1 and 1048576")
	}
	secret, err := loadSecret(*secretFile)
	if err != nil {
		return err
	}
	board, err := newSystemBoard()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	debugf := func(string, ...any) {}
	if *verbose {
		debugf = log.Printf
	}
	node := newNode(board, *maxMB<<20, log.Printf, debugf)
	if *files {
		store, err := newFileStore()
		if err != nil {
			return err
		}
		node.files = FileOptions{Enabled: true, MaxBytes: int64(*maxFileMB) << 20, Store: store}
		go store.keepClean(ctx)
	}
	go node.WatchLocal(ctx)

	if server {
		ln, err := net.Listen("tcp", *listen)
		if err != nil {
			return err
		}
		log.Printf("listening on %s; press Ctrl+C to stop", ln.Addr())
		return node.Serve(ctx, ln, secret)
	}

	addr := *remote
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(addr, defaultPort)
	}
	log.Printf("connecting to %s; press Ctrl+C to stop", addr)
	node.Connect(ctx, addr, secret)
	return nil
}
