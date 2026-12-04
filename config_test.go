package main

import (
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestConfigNormalize(t *testing.T) {
	for _, tc := range []struct {
		in         Config
		host       string
		port, size int
	}{
		{Config{Server: " 1.2.3.4 "}, "1.2.3.4", 7878, 50},
		{Config{Server: "1.2.3.4:9000", Port: 7878}, "1.2.3.4", 9000, 50},
		{Config{Server: "[2001:db8::1]:9000"}, "2001:db8::1", 9000, 50},
		{Config{Server: "vps.example.com", Port: 1234, MaxMB: 10}, "vps.example.com", 1234, 10},
	} {
		got := tc.in.Normalize()
		if got.Server != tc.host || got.Port != tc.port || got.MaxMB != tc.size {
			t.Errorf("Normalize(%+v) = %q:%d %dMB, want %q:%d %dMB", tc.in, got.Server, got.Port, got.MaxMB, tc.host, tc.port, tc.size)
		}
	}
}

func TestConfigValidate(t *testing.T) {
	good := Config{Mode: ModeClient, Server: "1.2.3.4", Port: 7878, Secret: string(testSecret), MaxMB: 50}
	if err := good.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	server := good
	server.Mode, server.Server = ModeServer, ""
	if err := server.Validate(); err != nil {
		t.Fatalf("server without address rejected: %v", err)
	}
	for name, mutate := range map[string]func(*Config){
		"no server":     func(c *Config) { c.Server = "" },
		"url as server": func(c *Config) { c.Server = "http://1.2.3.4/" },
		"bad port":      func(c *Config) { c.Port = 70000 },
		"no secret":     func(c *Config) { c.Secret = "" },
		"short secret":  func(c *Config) { c.Secret = "hunter2" },
		"no mode":       func(c *Config) { c.Mode = "" },
	} {
		c := good
		mutate(&c)
		if c.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestConfigSaveLoad(t *testing.T) {
	t.Setenv("HOME", t.TempDir())            // macOS
	t.Setenv("APPDATA", t.TempDir())         // Windows
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // Linux
	if _, found, err := loadConfig(); found || err != nil {
		t.Fatalf("fresh config: found=%v err=%v", found, err)
	}
	want := Config{Mode: ModeServer, Port: 9000, Secret: string(testSecret), MaxMB: 25, Notify: true}
	if err := saveConfig(want); err != nil {
		t.Fatal(err)
	}
	got, found, err := loadConfig()
	if err != nil || !found || got != want {
		t.Fatalf("loaded %+v (found=%v, err=%v), want %+v", got, found, err, want)
	}
	// The command-line tool can use the secret saved by the app.
	if s, err := loadSecret(""); err != nil || string(s) != want.Secret {
		t.Fatalf("loadSecret = %q, %v", s, err)
	}
}

func freePort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestEngineRestartReleasesPortAndSyncs(t *testing.T) {
	port := freePort(t)
	statuses := make(chan string, 100)
	serverBoard, clientBoard := newFakeBoard(), newFakeBoard()

	server := newEngine(serverBoard, quiet, quiet)
	server.OnStatus = func(_ Health, s string) { statuses <- s }
	cfg := Config{Mode: ModeServer, Port: port, Secret: string(testSecret), MaxMB: 10}
	server.Apply(cfg)
	server.Apply(cfg) // a second Apply must free the port and listen again
	defer server.Stop()

	client := newEngine(clientBoard, quiet, quiet)
	client.Apply(Config{Mode: ModeClient, Server: "127.0.0.1", Port: port, Secret: string(testSecret), MaxMB: 10})
	defer client.Stop()

	waitStatus(t, statuses, "1 client connected")
	clientBoard.userCopies(Snapshot{Text: []byte("via engine")}, "")
	waitFor(t, "text on server", func() bool { s, _ := serverBoard.state(); return string(s.Text) == "via engine" })

	// Paused: nothing moves.
	server.SetPaused(true)
	clientBoard.userCopies(Snapshot{Text: []byte("while paused")}, "")
	time.Sleep(400 * time.Millisecond)
	if s, _ := serverBoard.state(); string(s.Text) != "via engine" {
		t.Fatalf("synced while paused: %q", s.Text)
	}
	server.SetPaused(false)
	clientBoard.userCopies(Snapshot{Text: []byte("resumed")}, "")
	waitFor(t, "text after resume", func() bool { s, _ := serverBoard.state(); return string(s.Text) == "resumed" })
}

func TestEngineReportsWrongSecret(t *testing.T) {
	port := freePort(t)
	server := newEngine(newFakeBoard(), quiet, quiet)
	server.Apply(Config{Mode: ModeServer, Port: port, Secret: string(testSecret), MaxMB: 10})
	defer server.Stop()

	statuses := make(chan string, 100)
	client := newEngine(newFakeBoard(), quiet, quiet)
	client.OnStatus = func(_ Health, s string) { statuses <- s }
	client.Apply(Config{Mode: ModeClient, Server: "127.0.0.1", Port: port,
		Secret: strings.Repeat("x", 40), MaxMB: 10})
	defer client.Stop()
	waitStatus(t, statuses, "Wrong secret")
}

func TestEngineReportsBusyPort(t *testing.T) {
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port, _ := strconv.Atoi(strings.TrimPrefix(ln.Addr().String()[strings.LastIndex(ln.Addr().String(), ":"):], ":"))

	statuses := make(chan string, 100)
	e := newEngine(newFakeBoard(), quiet, quiet)
	e.OnStatus = func(_ Health, s string) { statuses <- s }
	e.Apply(Config{Mode: ModeServer, Port: port, Secret: string(testSecret), MaxMB: 10})
	defer e.Stop()
	waitStatus(t, statuses, "Can't use port")
}

func waitStatus(t *testing.T, statuses <-chan string, want string) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	var seen []string
	for {
		select {
		case s := <-statuses:
			if strings.Contains(s, want) {
				return
			}
			seen = append(seen, s)
		case <-timeout:
			t.Fatalf("no status containing %q; saw %q", want, seen)
		}
	}
}
