package sqlite_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"muncher/internal/db"
	"muncher/internal/db/sqlite"
	"muncher/internal/db/storetest"
)

func TestConformance(t *testing.T) {
	storetest.Run(t, func(t *testing.T) db.Store {
		s, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "muncher.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	})
}

func TestBackupTo(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlite.Open(context.Background(), filepath.Join(dir, "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Settings().Set(ctx, "k", `"v"`); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "backup.db")
	if err := s.BackupTo(ctx, dst); err != nil {
		t.Fatal(err)
	}
	if err := s.BackupTo(ctx, dst); err == nil {
		t.Fatal("backup over an existing file should fail")
	}
	if st, err := os.Stat(dst); err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Fatalf("backup file mode: %v %v", st.Mode().Perm(), err)
	}
	b, err := sqlite.Open(ctx, dst)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	v, err := b.Settings().Get(ctx, "k")
	if err != nil || v != `"v"` {
		t.Fatalf("backup content: %q, %v", v, err)
	}
}
