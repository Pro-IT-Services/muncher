package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCache(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cache.db")
	c, err := OpenCache(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := c.Get(ctx, "a"); ok || err != nil {
		t.Fatalf("empty cache: %v %v", ok, err)
	}
	if err := c.Put(ctx, "a", []byte("one"), time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := c.Put(ctx, "a", []byte("two"), time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := c.Put(ctx, "old", []byte("x"), -time.Second); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := c.Get(ctx, "a"); !ok || string(v) != "two" {
		t.Fatalf("a = %q %v", v, ok)
	}
	if _, ok, _ := c.Get(ctx, "old"); ok {
		t.Fatal("expired entry returned")
	}
	if n, err := c.Prune(ctx); err != nil || n != 1 {
		t.Fatalf("prune %d %v", n, err)
	}
	c.Close()

	// A damaged file is replaced, not fatal.
	if err := os.WriteFile(path, []byte("not a database at all, not even close"), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Remove(path + "-wal")
	c, err = OpenCache(ctx, path)
	if err != nil {
		t.Fatalf("damaged cache: %v", err)
	}
	defer c.Close()
	if _, ok, _ := c.Get(ctx, "a"); ok {
		t.Fatal("old entries survived")
	}
}
