package library

import (
	"context"
	"io/fs"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"muncher/internal/db"
	"muncher/internal/library/naming"
	"muncher/internal/probe"
)

// Watcher queues a scan when files change in a library folder. It complements
// the periodic scan: inotify does not see changes made on network shares or,
// under WSL, from the Windows side, so the periodic scan stays the safety net.
type Watcher struct {
	Store    db.Store
	Service  *Service
	Log      *slog.Logger
	Debounce time.Duration // quiet period before scanning (default 30 s)
	MaxDirs  int           // watch limit (default 20000)

	mu      sync.Mutex
	fw      *fsnotify.Watcher
	roots   map[string]string // root path → library id
	timers  map[string]*time.Timer
	reload  chan struct{}
	stopped chan struct{}
}

// Start begins watching until ctx ends.
func (w *Watcher) Start(ctx context.Context) {
	if w.Debounce == 0 {
		w.Debounce = 30 * time.Second
	}
	if w.MaxDirs == 0 {
		w.MaxDirs = 20000
	}
	w.reload = make(chan struct{}, 1)
	w.stopped = make(chan struct{})
	w.timers = map[string]*time.Timer{}
	go w.run(ctx)
	w.Reload()
}

// Reload re-reads library folders (call after they change).
func (w *Watcher) Reload() {
	if w.reload == nil {
		return
	}
	select {
	case w.reload <- struct{}{}:
	default:
	}
}

// Done is closed when the watcher has stopped.
func (w *Watcher) Done() <-chan struct{} { return w.stopped }

func (w *Watcher) run(ctx context.Context) {
	defer close(w.stopped)
	defer w.closeWatcher()
	for {
		var events <-chan fsnotify.Event
		var errs <-chan error
		w.mu.Lock()
		if w.fw != nil {
			events, errs = w.fw.Events, w.fw.Errors
		}
		w.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-w.reload:
			w.rebuild(ctx)
		case ev, ok := <-events:
			if ok {
				w.handle(ev)
			}
		case err, ok := <-errs:
			if ok {
				w.Log.Warn("file watcher error; periodic scans still run", "err", err)
			}
		}
	}
}

func (w *Watcher) closeWatcher() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fw != nil {
		w.fw.Close()
		w.fw = nil
	}
	for _, t := range w.timers {
		t.Stop()
	}
}

func (w *Watcher) rebuild(ctx context.Context) {
	w.closeWatcher()
	paths, err := w.Store.Libraries().AllPaths(ctx)
	if err != nil {
		w.Log.Warn("file watcher: cannot list library folders", "err", err)
		return
	}
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		w.Log.Warn("file watcher unavailable; relying on periodic scans", "err", err)
		return
	}
	roots := map[string]string{}
	count := 0
	for _, p := range paths {
		roots[p.Path] = p.LibraryID
		_ = filepath.WalkDir(p.Path, func(dir string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			if dir != p.Path && naming.IgnoredDir(d.Name()) {
				return filepath.SkipDir
			}
			if count >= w.MaxDirs {
				return filepath.SkipAll
			}
			if err := fw.Add(dir); err != nil {
				w.Log.Warn("file watcher: cannot watch folder; periodic scans cover it", "path", dir, "err", err)
				return filepath.SkipDir
			}
			count++
			return nil
		})
	}
	if count >= w.MaxDirs {
		w.Log.Warn("file watcher: folder limit reached; periodic scans cover the rest", "limit", w.MaxDirs)
	}
	w.mu.Lock()
	w.fw, w.roots, w.timers = fw, roots, map[string]*time.Timer{}
	w.mu.Unlock()
	w.Log.Info("watching library folders", "folders", count)
}

func (w *Watcher) handle(ev fsnotify.Event) {
	if ev.Op == fsnotify.Chmod {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	libID := ""
	for root, id := range w.roots {
		if under(ev.Name, []string{root}) {
			libID = id
			break
		}
	}
	if libID == "" {
		return
	}
	// New folders are watched right away so files copied into them are seen.
	if ev.Op&fsnotify.Create != 0 && w.fw != nil {
		_ = filepath.WalkDir(ev.Name, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = w.fw.Add(p)
			}
			return nil
		})
	}
	name := filepath.Base(ev.Name)
	if !naming.IsVideo(name) && !naming.IsSubtitle(name) && !naming.IsAudio(name) && !naming.IsLyrics(name) &&
		!probe.IsDiscImage(name) && filepath.Ext(name) != "" {
		return // .nfo, .jpg, partial downloads: not interesting
	}
	if t, ok := w.timers[libID]; ok {
		t.Reset(w.Debounce)
		return
	}
	w.timers[libID] = time.AfterFunc(w.Debounce, func() {
		w.mu.Lock()
		delete(w.timers, libID)
		w.mu.Unlock()
		if _, err := w.Service.Scan(context.Background(), libID); err != nil {
			w.Log.Warn("file watcher: queue scan", "err", err)
		}
	})
}
