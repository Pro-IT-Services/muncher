package manager

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"muncher/internal/db"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
)

var bg = context.Background()

// tree maps each file under root (outside the trash) to a hash of its content.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			if d.Name() == TrashDir {
				return filepath.SkipDir
			}
			if rel != "." {
				out[rel+"/"] = "dir"
			}
			return nil
		}
		b, _ := os.ReadFile(p)
		sum := sha256.Sum256(b)
		out[rel] = hex.EncodeToString(sum[:8])
		return nil
	})
	return out
}

func diff(a, b map[string]string) string {
	var keys []string
	for k := range a {
		keys = append(keys, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		if a[k] != b[k] {
			out = append(out, fmt.Sprintf("%s: %q vs %q", k, a[k], b[k]))
		}
	}
	return strings.Join(out, "\n")
}

type fixture struct {
	dbPath, root string
	store        *sqlite.Store
	lib          *domain.Library
	batch        *domain.Batch
	fileID       string
}

func put(t *testing.T, p, content string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setup makes a small messy library and a batch that tidies it: a new
// folder, the film and its subtitle moved in, an NFO written over an old
// one, a sample moved to the trash and the emptied folder removed.
func setup(t *testing.T) *fixture {
	dir := t.TempDir()
	root := filepath.Join(dir, "Movies")
	old := filepath.Join(root, "alien.1979.1080p")
	put(t, filepath.Join(old, "alien.1979.1080p.mkv"), "VIDEO-BYTES")
	put(t, filepath.Join(old, "alien.1979.1080p.en.srt"), "1\n00:00:01,000 --> 00:00:02,000\nHi\n")
	put(t, filepath.Join(old, "sample.mkv"), "SAMPLE")
	put(t, filepath.Join(root, "Alien (1979)", "Alien (1979).nfo"), "<movie>old</movie>") // already there
	staged := filepath.Join(dir, "staged-nfo")
	put(t, staged, "<movie><title>Alien</title></movie>")

	f := &fixture{dbPath: filepath.Join(dir, "m.db"), root: root}
	store, err := sqlite.Open(bg, f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	must(t, store.Migrate(bg))
	f.store = store
	now := db.Now()
	f.lib = &domain.Library{ID: db.NewID(), Name: "M", Kind: domain.LibraryMovies, WriteMode: "managed", Paths: []string{root}, CreatedAt: now, UpdatedAt: now}
	must(t, store.Libraries().Insert(bg, f.lib))
	it := &domain.Item{ID: db.NewID(), LibraryID: f.lib.ID, Kind: domain.ItemMovie, GroupKey: "a", Title: "Alien", SortTitle: "alien", AddedAt: now, UpdatedAt: now}
	must(t, store.Items().Insert(bg, it))
	v := &domain.Version{ID: db.NewID(), ItemID: it.ID, VersionKey: "v", CreatedAt: now}
	must(t, store.Media().InsertVersion(bg, v))
	f.fileID = db.NewID()
	must(t, store.Media().InsertFile(bg, &domain.MediaFile{ID: f.fileID, VersionID: v.ID, LibraryID: f.lib.ID, PartIndex: 1,
		Path: filepath.Join(old, "alien.1979.1080p.mkv"), Size: 11, Mtime: now, ContentHash: "h", CreatedAt: now, UpdatedAt: now}))

	trash := filepath.Join(root, TrashDir, "b1")
	newDir := filepath.Join(root, "Alien (1979)")
	ops := []*domain.FileOp{
		{Seq: 1, Op: domain.OpMove, Src: filepath.Join(old, "alien.1979.1080p.mkv"), Dst: filepath.Join(newDir, "Alien (1979).mkv"), ItemID: it.ID},
		{Seq: 2, Op: domain.OpMove, Src: filepath.Join(old, "alien.1979.1080p.en.srt"), Dst: filepath.Join(newDir, "Alien (1979).en.srt")},
		{Seq: 3, Op: domain.OpWrite, Dst: filepath.Join(newDir, "Alien (1979).nfo"), Staged: staged, Backup: filepath.Join(trash, "backup", "3_Alien (1979).nfo")},
		{Seq: 4, Op: domain.OpTrash, Src: filepath.Join(old, "sample.mkv"), Dst: filepath.Join(trash, "alien.1979.1080p", "sample.mkv")},
		{Seq: 5, Op: domain.OpMkdir, Dst: filepath.Join(newDir, "extras")},
		{Seq: 6, Op: domain.OpRmdir, Dst: old},
	}
	f.batch = &domain.Batch{LibraryID: f.lib.ID, Kind: domain.BatchRename, State: domain.BatchPlanned}
	must(t, store.InTx(bg, func(r db.Repos) error { return r.Manager().CreateBatch(bg, f.batch, ops) }))
	return f
}

// TestHelperCrash is not a test: the crash test runs it in a child process,
// which applies the batch and dies at the given step.
func TestHelperCrash(t *testing.T) {
	if os.Getenv("MUNCHER_CRASH_DB") == "" {
		t.Skip("helper process only")
	}
	store, err := sqlite.Open(bg, os.Getenv("MUNCHER_CRASH_DB"))
	if err != nil {
		t.Fatal(err)
	}
	seq, _ := strconv.Atoi(os.Getenv("MUNCHER_CRASH_SEQ"))
	stage := os.Getenv("MUNCHER_CRASH_STAGE")
	j := &Journal{Store: store, crash: func(s string, op *domain.FileOp) {
		if s == stage && op.Seq == seq {
			os.Exit(3) // no cleanup, no deferred calls: like a power cut
		}
	}}
	var apply func(context.Context, string) error = j.Apply
	if os.Getenv("MUNCHER_CRASH_UNDO") != "" {
		apply = j.Undo
	}
	_ = apply(bg, os.Getenv("MUNCHER_CRASH_BATCH"))
	os.Exit(0)
}

func crashChild(t *testing.T, f *fixture, stage string, seq int, undo bool) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperCrash$")
	cmd.Env = append(os.Environ(), "MUNCHER_CRASH_DB="+f.dbPath, "MUNCHER_CRASH_BATCH="+f.batch.ID,
		"MUNCHER_CRASH_STAGE="+stage, "MUNCHER_CRASH_SEQ="+strconv.Itoa(seq))
	if undo {
		cmd.Env = append(cmd.Env, "MUNCHER_CRASH_UNDO=1")
	}
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Fatalf("child did not crash as planned: %v\n%s", err, out)
	}
}

func opStates(t *testing.T, f *fixture) string {
	ops, err := f.store.Manager().Ops(bg, f.batch.ID)
	must(t, err)
	var s []string
	for _, o := range ops {
		s = append(s, o.State)
	}
	return strings.Join(s, ",")
}

// TestCrashResumeUndo is Phase 5's exit criterion at the level of the
// journal: a batch survives the process dying mid-way (twice, at both
// awkward moments), finishes, and undoes back to exactly what was there.
func TestCrashResumeUndo(t *testing.T) {
	f := setup(t)
	before := tree(t, f.root)

	// Dies after moving the subtitle but before recording it.
	crashChild(t, f, "fs", 2, false)
	if got := opStates(t, f); got != "done,planned,planned,planned,planned,planned" {
		t.Fatalf("after first crash: %s", got)
	}
	b, _ := f.store.Manager().GetBatch(bg, f.batch.ID)
	if b.State != domain.BatchRunning {
		t.Fatalf("batch %s", b.State)
	}
	// Dies right after recording the NFO write.
	crashChild(t, f, "recorded", 3, false)
	if got := opStates(t, f); got != "done,done,done,planned,planned,planned" {
		t.Fatalf("after second crash: %s", got)
	}

	// The server comes back and resumes.
	j := &Journal{Store: f.store}
	j.Resume(bg)
	b, _ = f.store.Manager().GetBatch(bg, f.batch.ID)
	if b.State != domain.BatchDone {
		t.Fatalf("after resume: %s %s", b.State, b.Error)
	}
	after := tree(t, f.root)
	want := map[string]string{
		"Alien (1979)/":                    "dir",
		"Alien (1979)/extras/":             "dir",
		"Alien (1979)/Alien (1979).mkv":    before["alien.1979.1080p/alien.1979.1080p.mkv"],
		"Alien (1979)/Alien (1979).en.srt": before["alien.1979.1080p/alien.1979.1080p.en.srt"],
	}
	for k, v := range want {
		if after[k] != v {
			t.Fatalf("after apply, %s = %q\n%s", k, after[k], diff(want, after))
		}
	}
	if _, ok := after["alien.1979.1080p/"]; ok {
		t.Fatal("emptied folder still there")
	}
	nfo, _ := os.ReadFile(filepath.Join(f.root, "Alien (1979)", "Alien (1979).nfo"))
	if string(nfo) != "<movie><title>Alien</title></movie>" {
		t.Fatalf("nfo: %s", nfo)
	}
	// The catalogue followed the film.
	mf, _ := f.store.Media().GetFile(bg, f.fileID)
	if mf.Path != filepath.Join(f.root, "Alien (1979)", "Alien (1979).mkv") {
		t.Fatalf("catalogue path %s", mf.Path)
	}

	// Undo, also interrupted once.
	crashChild(t, f, "fs", 4, true)
	j.Resume(bg)
	b, _ = f.store.Manager().GetBatch(bg, f.batch.ID)
	if b.State != domain.BatchUndone {
		t.Fatalf("after undo: %s %s", b.State, b.Error)
	}
	if d := diff(before, tree(t, f.root)); d != "" {
		t.Fatalf("undo did not restore the library:\n%s", d)
	}
	if mf, _ = f.store.Media().GetFile(bg, f.fileID); mf.Path != filepath.Join(f.root, "alien.1979.1080p", "alien.1979.1080p.mkv") {
		t.Fatalf("catalogue path after undo %s", mf.Path)
	}
	// Undone batches cannot run again.
	if err := j.Apply(bg, f.batch.ID); !errors.Is(err, ErrState) {
		t.Fatalf("apply after undo: %v", err)
	}
}

func TestReadOnlyLibraryAndOutsidePaths(t *testing.T) {
	f := setup(t)
	j := &Journal{Store: f.store}
	f.lib.WriteMode = "readonly"
	must(t, f.store.Libraries().Update(bg, f.lib))
	if err := j.Apply(bg, f.batch.ID); !errors.Is(err, ErrNotManaged) {
		t.Fatalf("read-only: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.root, "alien.1979.1080p", "alien.1979.1080p.mkv")); err != nil {
		t.Fatal("a read-only library was changed")
	}
}

func TestPathsMustStayInside(t *testing.T) {
	f := setup(t)
	outside := filepath.Join(t.TempDir(), "elsewhere.mkv")
	b := &domain.Batch{LibraryID: f.lib.ID, Kind: domain.BatchRename, State: domain.BatchPlanned}
	ops := []*domain.FileOp{{Seq: 1, Op: domain.OpMove, Src: filepath.Join(f.root, "alien.1979.1080p", "sample.mkv"), Dst: outside}}
	must(t, f.store.InTx(bg, func(r db.Repos) error { return r.Manager().CreateBatch(bg, b, ops) }))
	j := &Journal{Store: f.store}
	if err := j.Apply(bg, b.ID); !errors.Is(err, ErrOutside) {
		t.Fatalf("outside path: %v", err)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("file was moved outside the library")
	}
	// A symlink inside the library pointing out is outside too.
	link := filepath.Join(f.root, "escape")
	if err := os.Symlink(t.TempDir(), link); err == nil {
		b2 := &domain.Batch{LibraryID: f.lib.ID, Kind: domain.BatchRename, State: domain.BatchPlanned}
		ops := []*domain.FileOp{{Seq: 1, Op: domain.OpMove, Src: filepath.Join(f.root, "alien.1979.1080p", "sample.mkv"), Dst: filepath.Join(link, "x.mkv")}}
		must(t, f.store.InTx(bg, func(r db.Repos) error { return r.Manager().CreateBatch(bg, b2, ops) }))
		if err := j.Apply(bg, b2.ID); !errors.Is(err, ErrOutside) {
			t.Fatalf("symlink escape: %v", err)
		}
	}
}

// A folder swapped for a symlink while a batch runs is caught by the check
// right before each step, not only by the one before the batch starts.
func TestSymlinkSwappedMidBatch(t *testing.T) {
	f := setup(t)
	outside := t.TempDir()
	newDir := filepath.Join(f.root, "Alien (1979)")
	j := &Journal{Store: f.store, crash: func(stage string, op *domain.FileOp) {
		if stage == "recorded" && op.Seq == 1 {
			must(t, os.Rename(newDir, newDir+".real"))
			if err := os.Symlink(outside, newDir); err != nil {
				t.Skip("symlinks not available:", err)
			}
		}
	}}
	if err := j.Apply(bg, f.batch.ID); !errors.Is(err, ErrOutside) {
		t.Fatalf("swapped folder: %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("a file was written outside the library: %v", entries)
	}
	if got := opStates(t, f); got != "done,failed,planned,planned,planned,planned" {
		t.Fatalf("states: %s", got)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
