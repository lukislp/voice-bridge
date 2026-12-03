// Command studyatrium is the voice-bridge instance of the StudyAtrium skill (ADR 0001): the
// only place that names a skill. It wires the generic core, the adapters, the skill of
// skills/studyatrium and its profile, and serves them over HTTP for the runtime adapter.
//
// It writes no log: the only output is a startup failure on standard error, which names the
// mode and the kind of failure, never a key, a token or an address.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	if err := run(context.Background(), os.Getenv); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "voice-bridge:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, getenv func(string) string) error {
	c, err := configFrom(getenv)
	if err != nil {
		return err
	}
	deps, err := productionDeps()
	if err != nil {
		return err
	}
	handler, err := build(c, deps)
	if err != nil {
		return fmt.Errorf("%s: %w", describe(c), err)
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", c.Addr)
	if err != nil {
		return fmt.Errorf("%s: cannot listen", describe(c))
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serve(ctx, ln, handler)
}

// serve runs the server on ln until ctx ends.
func serve(ctx context.Context, ln net.Listener, handler http.Handler) error {
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    32 << 10,
		ErrorLog:          log.New(io.Discard, "", 0), // no logs, not even the server's own
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
		if err := <-done; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
