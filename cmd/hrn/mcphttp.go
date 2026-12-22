package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/cristiangirlea/harness/internal/mcp"
)

// readMCPToken takes the file's one line; a trailing line break is allowed, inner space is not.
func readMCPToken(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("--token-file: %w", err)
	}
	token := strings.TrimRight(string(data), "\r\n")
	if len(token) < 32 || strings.IndexFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) >= 0 {
		return "", errors.New("--token-file must hold one token of at least 32 visible ASCII characters")
	}
	return token, nil
}

// listenLoopback refuses any address another machine could reach; localhost binds 127.0.0.1, never a resolved name.
func listenLoopback(addr string) (net.Listener, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("--http %s: want HOST:PORT", addr)
	}
	if strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" || !ip.Unmap().IsLoopback() {
		return nil, fmt.Errorf("--http %s: hrn mcp serves loopback only (127.0.0.1, ::1 or localhost)", addr)
	}
	return net.Listen("tcp", net.JoinHostPort(ip.Unmap().String(), port))
}

func serveMCPHTTP(ctx context.Context, server *mcp.Server, ln net.Listener, token, workspace string) error {
	h, err := mcp.NewHTTPHandler(server, token)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	fmt.Fprintf(os.Stderr, "hrn mcp: serving on http://%s%s, workspace %s\n", ln.Addr(), mcp.HTTPPath, workspace)
	select {
	case err := <-done:
		h.Close()
		return err
	case <-ctx.Done():
	case <-h.Stopping():
		fmt.Fprintln(os.Stderr, "hrn mcp: stopping, as asked by a client with the token")
	}
	h.Close()
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		_ = srv.Close()
	}
	return nil
}
