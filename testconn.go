package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"syscall"
	"time"
)

// TestResult is the outcome of Settings → Test connection.
type TestResult struct {
	OK  bool
	Msg string // one or two sentences for the settings window
}

const testTimeout = 8 * time.Second

// testConnection checks cfg without saving it. As a client it connects to
// the server and checks that both have the same secret; as a server it checks
// that the port can be used. eng, if not nil, is the running engine: a port
// it is already listening on counts as usable.
func testConnection(ctx context.Context, cfg Config, eng *Engine) TestResult {
	if err := cfg.Validate(); err != nil {
		return TestResult{Msg: err.Error()}
	}
	if cfg.Mode == ModeServer {
		return testServer(cfg, eng)
	}
	return testClient(ctx, cfg)
}

func testClient(ctx context.Context, cfg Config) TestResult {
	addr := cfg.addr()
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()

	d := net.Dialer{}
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return TestResult{Msg: dialAdvice(addr, cfg.Port, err)}
	}
	defer raw.Close()
	if dl, ok := ctx.Deadline(); ok {
		raw.SetDeadline(dl)
	}
	c := tls.Client(raw, clientTLSConfig())
	switch err := authClient(c, []byte(cfg.Secret)); {
	case err == nil:
		return TestResult{OK: true, Msg: fmt.Sprintf("Connected to %s, and the secret matches.", addr)}
	case errors.Is(err, errAuth):
		return TestResult{Msg: fmt.Sprintf("Reached %s, but the secret is different from the server's. Copy it from the server's settings again.", addr)}
	default:
		return TestResult{Msg: fmt.Sprintf("Reached %s, but it did not answer like ClipSync (%s). Is the port right?", addr, shortErr(err))}
	}
}

func dialAdvice(addr string, port int, err error) string {
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr):
		return fmt.Sprintf("Can't find %q. Check the server address.", dnsErr.Name)
	case errors.Is(err, syscall.ECONNREFUSED):
		return fmt.Sprintf("%s refused the connection. Is ClipSync running there as the server, on port %d?", addr, port)
	case errors.Is(err, context.DeadlineExceeded), isTimeout(err):
		return fmt.Sprintf("No answer from %s. Check the address, and that port %d is open in the server's firewall.", addr, port)
	}
	return fmt.Sprintf("Can't connect to %s: %s.", addr, shortErr(err))
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func testServer(cfg Config, eng *Engine) TestResult {
	ips := localIPs()
	where := ""
	if len(ips) > 0 {
		where = " Clients connect to one of this computer's addresses: " + strings.Join(ips, ", ") + " (or its public IP)."
	}
	if eng != nil && eng.serving(cfg.Port) {
		return TestResult{OK: true, Msg: fmt.Sprintf("ClipSync is listening on port %d.%s", cfg.Port, where)}
	}
	ln, err := net.Listen("tcp", cfg.addr())
	if err != nil {
		return TestResult{Msg: fmt.Sprintf("Port %d can't be used: %s. Another program may be using it; try another port.", cfg.Port, shortErr(err))}
	}
	ln.Close()
	return TestResult{OK: true, Msg: fmt.Sprintf("Port %d is free.%s", cfg.Port, where)}
}

// localIPs lists this computer's IPv4 addresses, to tell the user what to
// type on the client.
func localIPs() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() || ipnet.IP.IsLinkLocalUnicast() {
			continue
		}
		if ip4 := ipnet.IP.To4(); ip4 != nil {
			out = append(out, ip4.String())
		}
	}
	return out
}
