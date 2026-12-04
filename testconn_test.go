package main

import (
	"context"
	"net"
	"strings"
	"testing"
)

func TestTestConnectionClient(t *testing.T) {
	port := freePort(t)
	server := newEngine(newFakeBoard(), quiet, quiet)
	server.Apply(Config{Mode: ModeServer, Port: port, Secret: string(testSecret), MaxMB: 10})
	defer server.Stop()

	ctx := context.Background()
	good := Config{Mode: ModeClient, Server: "127.0.0.1", Port: port, Secret: string(testSecret), MaxMB: 10}
	// The server may still be starting.
	waitFor(t, "server listening", func() bool { return testConnection(ctx, good, nil).OK })
	if r := testConnection(ctx, good, nil); !r.OK || !strings.Contains(r.Msg, "secret matches") {
		t.Fatalf("good config: %+v", r)
	}

	wrong := good
	wrong.Secret = strings.Repeat("y", 40)
	if r := testConnection(ctx, wrong, nil); r.OK || !strings.Contains(r.Msg, "secret is different") {
		t.Fatalf("wrong secret: %+v", r)
	}

	closed := good
	closed.Port = freePort(t)
	if r := testConnection(ctx, closed, nil); r.OK || !strings.Contains(r.Msg, "refused") {
		t.Fatalf("nothing listening: %+v", r)
	}

	invalid := good
	invalid.Server = ""
	if r := testConnection(ctx, invalid, nil); r.OK || !strings.Contains(r.Msg, "server's address") {
		t.Fatalf("invalid config: %+v", r)
	}
}

func TestTestConnectionServer(t *testing.T) {
	ctx := context.Background()
	cfg := Config{Mode: ModeServer, Port: freePort(t), Secret: string(testSecret), MaxMB: 10}
	if r := testConnection(ctx, cfg, nil); !r.OK || !strings.Contains(r.Msg, "is free") {
		t.Fatalf("free port: %+v", r)
	}

	// Our own engine listening on the port is fine...
	eng := newEngine(newFakeBoard(), quiet, quiet)
	eng.Apply(cfg)
	defer eng.Stop()
	waitFor(t, "engine listening", func() bool {
		c, err := net.Dial("tcp", cfg.addr())
		if err == nil {
			c.Close()
		}
		return err == nil
	})
	if r := testConnection(ctx, cfg, eng); !r.OK || !strings.Contains(r.Msg, "is listening") {
		t.Fatalf("own port: %+v", r)
	}
	// ...but another program on it is not.
	if r := testConnection(ctx, cfg, nil); r.OK || !strings.Contains(r.Msg, "can't be used") {
		t.Fatalf("busy port: %+v", r)
	}
}
