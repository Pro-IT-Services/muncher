// Package manager changes media folders on request: renaming and organising
// files, exporting NFO files and artwork, downloading subtitles.
//
// Every change is a batch of steps planned in advance and shown before it
// runs. The steps are kept in the database as a journal and applied one at a
// time; each step can be repeated safely, so a batch interrupted by a crash
// carries on where it stopped, and an applied batch can be undone. Nothing is
// deleted: replaced and removed files go to a trash folder inside the
// library (".muncher-trash", which scans ignore).
package manager

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// TrashDir is the folder inside a library root that holds replaced files.
const TrashDir = ".muncher-trash"

// Errors.
var (
	ErrNotManaged = errors.New("this library is read-only; set it to managed to let Muncher change its folders")
	ErrBusy       = errors.New("another change to this library is running")
	ErrState      = errors.New("the batch is not in a state that allows this")
	ErrOutside    = errors.New("a path lies outside the library's folders")
)

// Journal applies and undoes batches.
type Journal struct {
	Store db.Store
	Log   *slog.Logger

	mu      sync.Mutex
	running map[string]bool // library ids with a batch in progress

	// crash is a test hook: called at "fs" (after a step changed the disk,
	// before it is recorded) and "recorded" (after it is recorded).
	crash func(stage string, op *domain.FileOp)
}

func (j *Journal) lock(libraryID string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.running == nil {
		j.running = map[string]bool{}
	}
	if j.running[libraryID] {
		return false
	}
	j.running[libraryID] = true
	return true
}

func (j *Journal) unlock(libraryID string) {
	j.mu.Lock()
	delete(j.running, libraryID)
	j.mu.Unlock()
}

func (j *Journal) hook(stage string, op *domain.FileOp) {
	if j.crash != nil {
		j.crash(stage, op)
	}
}

// roots returns the library's folders with symlinks resolved.
func (j *Journal) roots(ctx context.Context, libraryID string) ([]string, error) {
	lib, err := j.Store.Libraries().Get(ctx, libraryID)
	if err != nil {
		return nil, err
	}
	if lib.WriteMode != "managed" {
		return nil, ErrNotManaged
	}
	var out []string
	for _, r := range lib.Paths {
		if rr, err := filepath.EvalSymlinks(r); err == nil {
			out = append(out, rr)
		}
	}
	return out, nil
}

// inside checks that p (which may not exist yet) is in one of the roots:
// its nearest existing parent, symlinks resolved, must be.
func inside(roots []string, p string) bool {
	if p == "" || !filepath.IsAbs(p) {
		return false
	}
	p = filepath.Clean(p)
	probe := p
	rest := ""
	for {
		if real, err := filepath.EvalSymlinks(probe); err == nil {
			full := filepath.Join(real, rest)
			for _, r := range roots {
				if full == r || strings.HasPrefix(full, r+string(filepath.Separator)) {
					return full != r // never the root itself
				}
			}
			return false
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return false
		}
		rest = filepath.Join(filepath.Base(probe), rest)
		probe = parent
	}
}

func checkPaths(roots []string, ops []*domain.FileOp) error {
	for _, o := range ops {
		if err := checkOp(roots, o); err != nil {
			return err
		}
	}
	return nil
}

// checkOp checks one step's paths. It runs for the whole batch up front, so
// nothing starts on a bad plan, and again right before each step, so a folder
// swapped for a symlink while the batch runs is not followed.
func checkOp(roots []string, o *domain.FileOp) error {
	for _, p := range []string{o.Src, o.Dst, o.Backup} {
		if p != "" && !inside(roots, p) {
			return fmt.Errorf("%w: %s", ErrOutside, p)
		}
	}
	return nil
}

// Apply runs a planned batch, or carries on with one that was interrupted
// or failed. Steps already done are not repeated.
func (j *Journal) Apply(ctx context.Context, batchID string) error {
	b, err := j.Store.Manager().GetBatch(ctx, batchID)
	if err != nil {
		return err
	}
	switch b.State {
	case domain.BatchPlanned, domain.BatchRunning, domain.BatchFailed:
	default:
		return ErrState
	}
	if !j.lock(b.LibraryID) {
		return ErrBusy
	}
	defer j.unlock(b.LibraryID)
	roots, err := j.roots(ctx, b.LibraryID)
	if err != nil {
		return err
	}
	ops, err := j.Store.Manager().Ops(ctx, b.ID)
	if err != nil {
		return err
	}
	if err := checkPaths(roots, ops); err != nil {
		return j.fail(ctx, b, err)
	}
	if err := j.Store.Manager().SetBatchState(ctx, b.ID, domain.BatchRunning, "", nil); err != nil {
		return err
	}
	for _, op := range ops {
		if op.State != domain.OpPlanned && op.State != domain.OpFailed {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err // left "running": resumed later
		}
		err := checkOp(roots, op)
		state := ""
		if err == nil {
			state, err = do(op)
		}
		j.hook("fs", op)
		if err != nil {
			op.State, op.Error = domain.OpFailed, err.Error()
			_ = j.Store.Manager().SetOpState(ctx, op)
			return j.fail(ctx, b, fmt.Errorf("step %d (%s %s): %w", op.Seq, op.Op, filepath.Base(op.Dst+op.Src), err))
		}
		now := db.Now()
		op.State, op.Error, op.DoneAt = state, "", &now
		err = j.Store.InTx(ctx, func(tx db.Repos) error {
			if state == domain.OpDone && (op.Op == domain.OpMove || op.Op == domain.OpTrash) {
				if err := tx.Manager().Repoint(ctx, op.Src, op.Dst); err != nil {
					return err
				}
			}
			return tx.Manager().SetOpState(ctx, op)
		})
		if err != nil {
			return err
		}
		j.hook("recorded", op)
	}
	now := db.Now()
	return j.Store.Manager().SetBatchState(ctx, b.ID, domain.BatchDone, "", &now)
}

func (j *Journal) fail(ctx context.Context, b *domain.Batch, err error) error {
	now := db.Now()
	_ = j.Store.Manager().SetBatchState(ctx, b.ID, domain.BatchFailed, err.Error(), &now)
	if j.Log != nil {
		j.Log.Warn("manager batch failed", "batch", b.ID, "err", err)
	}
	return err
}

// Undo reverses the steps of an applied (or failed) batch, newest first. A
// file changed by someone after the batch wrote it is left alone and noted.
func (j *Journal) Undo(ctx context.Context, batchID string) error {
	b, err := j.Store.Manager().GetBatch(ctx, batchID)
	if err != nil {
		return err
	}
	switch b.State {
	case domain.BatchDone, domain.BatchFailed, domain.BatchUndoing:
	default:
		return ErrState
	}
	if !j.lock(b.LibraryID) {
		return ErrBusy
	}
	defer j.unlock(b.LibraryID)
	roots, err := j.roots(ctx, b.LibraryID)
	if err != nil {
		return err
	}
	ops, err := j.Store.Manager().Ops(ctx, b.ID)
	if err != nil {
		return err
	}
	if err := checkPaths(roots, ops); err != nil {
		return err
	}
	if err := j.Store.Manager().SetBatchState(ctx, b.ID, domain.BatchUndoing, "", nil); err != nil {
		return err
	}
	var notes []string
	for i := len(ops) - 1; i >= 0; i-- {
		op := ops[i]
		if op.State != domain.OpDone {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		err := checkOp(roots, op)
		note := ""
		if err == nil {
			note, err = undo(op)
		}
		j.hook("fs", op)
		if err != nil {
			op.Error = "undo: " + err.Error()
			_ = j.Store.Manager().SetOpState(ctx, op)
			now := db.Now()
			_ = j.Store.Manager().SetBatchState(ctx, b.ID, domain.BatchFailed, op.Error, &now)
			return fmt.Errorf("undo step %d: %w", op.Seq, err)
		}
		if note != "" {
			notes = append(notes, note)
		}
		op.State, op.Error = domain.OpUndone, note
		err = j.Store.InTx(ctx, func(tx db.Repos) error {
			if op.Op == domain.OpMove || op.Op == domain.OpTrash {
				if err := tx.Manager().Repoint(ctx, op.Dst, op.Src); err != nil {
					return err
				}
			}
			return tx.Manager().SetOpState(ctx, op)
		})
		if err != nil {
			return err
		}
		j.hook("recorded", op)
	}
	now := db.Now()
	return j.Store.Manager().SetBatchState(ctx, b.ID, domain.BatchUndone, strings.Join(notes, "; "), &now)
}

// ── steps ────────────────────────────────────────────────────────────────

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// do performs a step and returns its state (done or skipped). Repeating a
// step that already happened is harmless: it is recognised and reported done.
func do(op *domain.FileOp) (string, error) {
	switch op.Op {
	case domain.OpMkdir:
		// A folder that is already there is not ours: undo must not remove it.
		if st, err := os.Stat(op.Dst); err == nil && st.IsDir() {
			return domain.OpSkipped, nil
		}
		return domain.OpDone, os.Mkdir(op.Dst, 0o755)
	case domain.OpMove, domain.OpTrash:
		return domain.OpDone, move(op.Src, op.Dst)
	case domain.OpWrite:
		return write(op)
	case domain.OpRmdir:
		entries, err := os.ReadDir(op.Dst)
		if errors.Is(err, os.ErrNotExist) {
			return domain.OpSkipped, nil
		}
		if err != nil {
			return "", err
		}
		if len(entries) > 0 {
			return domain.OpSkipped, nil // something else lives there: keep it
		}
		return domain.OpDone, os.Remove(op.Dst)
	}
	return "", fmt.Errorf("unknown step %q", op.Op)
}

// move renames src to dst, creating dst's folder for trash steps.
func move(src, dst string) error {
	srcOK, dstOK := exists(src), exists(dst)
	switch {
	case srcOK && dstOK:
		// Only a change of letter case on a case-insensitive disk.
		a, err1 := os.Stat(src)
		b, err2 := os.Stat(dst)
		if err1 == nil && err2 == nil && os.SameFile(a, b) {
			return os.Rename(src, dst)
		}
		return fmt.Errorf("%s already exists", dst)
	case !srcOK && dstOK:
		return nil // done before a crash
	case !srcOK && !dstOK:
		return fmt.Errorf("%s is gone", src)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

func sameContent(path, staged string) bool {
	a, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	b, err := os.ReadFile(staged)
	return err == nil && bytes.Equal(a, b)
}

// write puts the staged content at dst; a different file already there is
// first moved to the backup path (fixed in advance, so a crash in between
// is recognised).
func write(op *domain.FileOp) (string, error) {
	if exists(op.Dst) {
		if sameContent(op.Dst, op.Staged) {
			return domain.OpDone, nil
		}
		if err := move(op.Dst, op.Backup); err != nil {
			return "", err
		}
	}
	in, err := os.Open(op.Staged)
	if err != nil {
		return "", err
	}
	defer in.Close()
	// A fresh, randomly named file (O_EXCL), so nothing planted in the
	// folder, such as a symlink, is ever followed.
	out, err := os.CreateTemp(filepath.Dir(op.Dst), "."+filepath.Base(op.Dst)+".muncher-tmp-*")
	if err != nil {
		return "", err
	}
	tmp := out.Name()
	if err := out.Chmod(0o644); err != nil {
		out.Close()
		os.Remove(tmp)
		return "", err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return "", err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		os.Remove(tmp)
		return "", err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return domain.OpDone, os.Rename(tmp, op.Dst)
}

// undo reverses a done step. It returns a note when something was left as
// it is on purpose.
func undo(op *domain.FileOp) (string, error) {
	switch op.Op {
	case domain.OpMkdir:
		entries, err := os.ReadDir(op.Dst)
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		if len(entries) > 0 {
			return "kept " + op.Dst + ": it holds other files", nil
		}
		return "", os.Remove(op.Dst)
	case domain.OpMove, domain.OpTrash:
		return "", move(op.Dst, op.Src)
	case domain.OpWrite:
		if exists(op.Dst) {
			if !sameContent(op.Dst, op.Staged) {
				return "kept " + op.Dst + ": it was changed after being written", nil
			}
			if err := move(op.Dst, op.Backup+".written"); err != nil {
				return "", err
			}
		}
		if exists(op.Backup) {
			return "", move(op.Backup, op.Dst)
		}
		return "", nil
	case domain.OpRmdir:
		return "", os.MkdirAll(op.Dst, 0o755)
	}
	return "", fmt.Errorf("unknown step %q", op.Op)
}

// Resume carries on with batches a crash left running or undoing. It runs
// once at startup.
func (j *Journal) Resume(ctx context.Context) {
	for _, state := range []string{domain.BatchRunning, domain.BatchUndoing} {
		list, err := j.Store.Manager().BatchesInState(ctx, state)
		if err != nil {
			if j.Log != nil {
				j.Log.Warn("listing interrupted batches", "err", err)
			}
			continue
		}
		for _, b := range list {
			if j.Log != nil {
				j.Log.Info("resuming an interrupted change", "batch", b.ID, "state", state)
			}
			if state == domain.BatchRunning {
				err = j.Apply(ctx, b.ID)
			} else {
				err = j.Undo(ctx, b.ID)
			}
			if err != nil && j.Log != nil {
				j.Log.Warn("resuming a change failed", "batch", b.ID, "err", err)
			}
		}
	}
}
