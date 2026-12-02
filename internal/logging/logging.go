// Package logging sets up structured logs on stdout and in a size-rotated
// file in the data directory.
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
)

// Defaults for the log file.
const (
	FileName = "muncher.log"
	MaxBytes = 10 << 20 // rotate at 10 MiB
	Keep     = 5        // muncher.log.1 … muncher.log.5
)

// Setup returns a logger writing to stdout and <dir>/muncher.log.
func Setup(dir string, level slog.Level) (*slog.Logger, io.Closer, error) {
	f, err := OpenRotating(filepath.Join(dir, FileName), MaxBytes, Keep)
	if err != nil {
		return nil, nil, err
	}
	h := slog.NewTextHandler(fileFirst{f}, &slog.HandlerOptions{Level: level})
	return slog.New(h), f, nil
}

// RotatingFile is an io.Writer that starts a new file when the current one
// reaches the size limit, keeping a fixed number of old files.
type RotatingFile struct {
	mu   sync.Mutex
	path string
	max  int64
	keep int
	f    *os.File
	size int64
}

// OpenRotating opens (appending to) the log file at path.
func OpenRotating(path string, maxBytes int64, keep int) (*RotatingFile, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	r := &RotatingFile{path: path, max: maxBytes, keep: keep}
	if err := r.open(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *RotatingFile) open() error {
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	r.f, r.size = f, st.Size()
	return nil
}

// Write implements io.Writer.
func (r *RotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return 0, os.ErrClosed
	}
	if r.size > 0 && r.size+int64(len(p)) > r.max {
		if err := r.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

func (r *RotatingFile) rotate() error {
	if err := r.f.Close(); err != nil {
		return err
	}
	r.f = nil
	_ = os.Remove(fmt.Sprintf("%s.%d", r.path, r.keep))
	for i := r.keep - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", r.path, i), fmt.Sprintf("%s.%d", r.path, i+1))
	}
	if r.keep > 0 {
		if err := os.Rename(r.path, r.path+".1"); err != nil {
			return err
		}
	} else {
		_ = os.Remove(r.path)
	}
	return r.open()
}

// Close closes the current file.
func (r *RotatingFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}

// fileFirst writes to the log file, then to standard output if there is one.
// A Windows service has no console: its failing stdout must not stop the
// file from being written (io.MultiWriter would stop at the first error).
type fileFirst struct{ f io.Writer }

func (w fileFirst) Write(p []byte) (int, error) {
	n, err := w.f.Write(p)
	_, _ = os.Stdout.Write(p)
	return n, err
}
