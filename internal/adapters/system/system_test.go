package system

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/ports"
	"github.com/lukislp/voice-bridge/internal/rotationports"
)

var (
	_ ports.Clock           = Clock{}
	_ ports.Resolver        = Resolver{}
	_ rotationports.Sleeper = Sleeper{}
)

func TestClockIsUTCAndCurrent(t *testing.T) {
	before := time.Now()
	got := Clock{}.Now()
	after := time.Now()
	if got.Location() != time.UTC {
		t.Errorf("location = %v, want UTC", got.Location())
	}
	if got.Before(before.Add(-time.Second)) || got.After(after.Add(time.Second)) {
		t.Errorf("Now() = %v, not within [%v, %v]", got, before, after)
	}
}

func TestSleeperWaitsAndHonoursTheContext(t *testing.T) {
	start := time.Now()
	if err := (Sleeper{}).Sleep(context.Background(), 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 15*time.Millisecond {
		t.Errorf("returned after %v", time.Since(start))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := (Sleeper{}).Sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestRandomReads32Bytes(t *testing.T) {
	r := Random()
	a := make([]byte, 32)
	b := make([]byte, 32)
	if _, err := io.ReadFull(r, a); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(Random(), b); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a, b) {
		t.Errorf("two reads returned the same 32 bytes")
	}
	if bytes.Equal(a, make([]byte, 32)) {
		t.Errorf("read returned all zero bytes")
	}
}

func TestResolverResolvesLocalhost(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	addrs, err := Resolver{}.LookupNetIP(ctx, "localhost")
	if err != nil {
		t.Skipf("the environment cannot resolve localhost: %v", err)
	}
	if len(addrs) == 0 {
		t.Fatal("no addresses for localhost")
	}
	for _, a := range addrs {
		if !a.IsLoopback() {
			t.Errorf("localhost resolved to non-loopback %v", a)
		}
	}
}

func TestResolverHonoursCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Resolver{}).LookupNetIP(ctx, "localhost.invalid"); err == nil {
		t.Errorf("a cancelled lookup succeeded")
	}
}
