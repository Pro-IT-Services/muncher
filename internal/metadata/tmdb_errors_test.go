package metadata

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

// Transport errors must not carry the request URL: a v3 key is in it, and
// these errors reach logs and job records.
func TestTMDbErrorsHideTheKey(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // nothing listens there now: connection refused

	t.Setenv("MUNCHER_TMDB_URL", "http://"+addr+"/3")
	const key = "v3-secret-key-1234567890"
	c := NewTMDb(key, "en-US", "US")
	c.retries = 0
	err = c.Check(context.Background())
	if err == nil {
		t.Fatal("expected a connection error")
	}
	if strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "api_key") {
		t.Fatalf("error leaks the key: %v", err)
	}
	if !strings.Contains(err.Error(), "/configuration") {
		t.Fatalf("error should still say what failed: %v", err)
	}

	// Timeouts keep their meaning for callers.
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	time.Sleep(time.Millisecond)
	if err := c.Check(ctx); !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), key) {
		t.Fatalf("deadline error: %v", err)
	}
}
