// Package app wires the modules together and runs the server. It starts in
// setup mode when the server has no configuration or no owner account, and
// switches to normal mode in place when the wizard finishes.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"muncher/internal/activity"
	"muncher/internal/api"
	"muncher/internal/auth"
	"muncher/internal/backup"
	"muncher/internal/buildinfo"
	"muncher/internal/config"
	"muncher/internal/db"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
	"muncher/internal/downloads"
	"muncher/internal/events"
	"muncher/internal/forwarded"
	"muncher/internal/images"
	"muncher/internal/importer"
	"muncher/internal/jobs"
	"muncher/internal/library"
	"muncher/internal/manager"
	"muncher/internal/metadata"
	"muncher/internal/notify"
	"muncher/internal/photos"
	"muncher/internal/playback"
	"muncher/internal/playback/hls"
	"muncher/internal/playback/markers"
	"muncher/internal/playback/trickplay"
	"muncher/internal/probe"
	"muncher/internal/recommend"
	"muncher/internal/requests"
	"muncher/internal/secrets"
	"muncher/internal/setup"
	"muncher/internal/subtitle"
	"muncher/internal/together"
	"muncher/internal/webui"
)

// Options are the command-line settings.
type Options struct {
	DataDir string // empty: MUNCHER_DATA_DIR or the OS default
	Listen  string // empty: from config, then the default
	Log     *slog.Logger
	// Ready, if set, receives the bound address once the server listens.
	Ready chan<- string
	// SetupToken, if set, replaces the random setup token (tests only).
	SetupToken string
}

// App is a running server.
type App struct {
	log     *slog.Logger
	paths   config.Paths
	boot    *config.Bootstrap
	handler atomic.Pointer[http.Handler]
	ctx     context.Context // lives until shutdown starts
	closing chan struct{}   // closed when shutdown starts

	box *secrets.Box // encrypts stored secrets (API keys)

	mu     sync.Mutex
	store  db.Store
	runner *jobs.Runner
	cache  *sqlite.Cache // provider answers (cache.db)
	jf     *jellyfin
	trust  *forwarded.Trust // reverse proxies whose headers are believed
}

// ServeHTTP delegates to the handler for the current mode.
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	(*a.handler.Load()).ServeHTTP(w, r)
}

func (a *App) setHandler(h http.Handler) { a.handler.Store(&h) }

// BackupDir is where backups are written.
func BackupDir(dataDir string) string { return filepath.Join(dataDir, "backups") }

// Run starts the server and blocks until ctx is cancelled.
func Run(ctx context.Context, opts Options) error {
	log := opts.Log
	if log == nil {
		log = slog.Default()
	}
	dataDir, err := config.ResolveDataDir(opts.DataDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("create data directory: %w", err)
	}
	boot, paths, found, err := config.Load(dataDir)
	if err != nil {
		return err
	}
	if opts.Listen != "" {
		boot.Listen = opts.Listen
	}
	for _, d := range []string{paths.CacheDir, paths.TranscodeDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("create %s: %w", d, err)
		}
	}
	box, err := secrets.Load(dataDir)
	if err != nil {
		return fmt.Errorf("load the secret key: %w", err)
	}
	appCtx, cancelApp := context.WithCancel(ctx)
	defer cancelApp()
	// Behind a reverse proxy: the visitor's address, host and HTTPS from
	// the proxies the admin trusts (config.Load has checked the list).
	trust, err := forwarded.Parse(boot.TrustedProxies)
	if err != nil {
		return err
	}
	a := &App{log: log, paths: paths, boot: boot, ctx: appCtx, closing: make(chan struct{}), box: box, trust: trust}
	if !trust.Empty() {
		log.Info("trusting reverse proxies", "networks", trust.String())
	}
	// Web apps from another origin that may use the API with a token.
	api.SetAppOrigins(boot.AppOrigins)
	log.Info("starting Muncher", "version", buildinfo.Version, "data_dir", dataDir)

	var store db.Store
	if found {
		store, err = a.openAndMigrate(ctx)
		if err != nil {
			return err
		}
	}

	needsOwner := true
	if store != nil {
		n, err := store.Users().CountByRole(ctx, domain.RoleOwner)
		if err != nil {
			store.Close()
			return err
		}
		needsOwner = n == 0
	}

	if store != nil && !needsOwner {
		a.enterNormal(store)
	} else {
		token := opts.SetupToken
		if token == "" {
			token = auth.NewSetupToken()
		}
		a.enterSetup(token, store)
	}

	ln, err := net.Listen("tcp", boot.Listen)
	if err != nil {
		a.shutdown()
		return fmt.Errorf("listen on %s: %w", boot.Listen, err)
	}
	srv := &http.Server{
		Handler:           a.trust.Wrap(a),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	// Long-lived streams (live events) end when shutdown starts.
	srv.RegisterOnShutdown(func() { close(a.closing) })
	log.Info("listening", "addr", ln.Addr().String())
	if opts.Ready != nil {
		opts.Ready <- ln.Addr().String()
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		a.shutdown()
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = srv.Shutdown(shutCtx)
	cancelApp()
	a.shutdown()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}

// openAndMigrate opens the configured database and applies migrations,
// backing it up first.
func (a *App) openAndMigrate(ctx context.Context) (db.Store, error) {
	store, err := setup.OpenStore(ctx, a.paths.DataDir, &a.boot.Database)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := a.migrate(ctx, store); err != nil {
		store.Close()
		return nil, err
	}
	ver, _ := store.ServerVersion(ctx)
	a.log.Info("database ready", "driver", store.Dialect(), "version", ver)
	return store, nil
}

func (a *App) migrate(ctx context.Context, store db.Store) error {
	st, err := store.SchemaState(ctx)
	if err != nil {
		return err
	}
	if st == db.SchemaForeign {
		return setup.ErrForeignSchema
	}
	pending, err := store.PendingMigrations(ctx)
	if err != nil || pending == 0 {
		return err
	}
	if st == db.SchemaOurs {
		dir := BackupDir(a.paths.DataDir)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		var dst string
		if s, ok := store.(*sqlite.Store); ok {
			// An exact copy of the file: the safest way back for SQLite.
			dst = filepath.Join(dir, "pre-migrate-"+time.Now().UTC().Format("20060102-150405")+".db")
			err = s.BackupTo(ctx, dst)
		} else {
			dst = filepath.Join(dir, backup.FileName(backup.KindPreMigrate, time.Now()))
			_, err = backup.WriteFile(ctx, store, dst, buildinfo.Version)
			if err == nil {
				_, _ = backup.Prune(dir, backup.KindPreMigrate, keepPreMigrateBackups)
			}
		}
		if err != nil {
			return fmt.Errorf("backup before migration: %w", err)
		}
		a.log.Info("database backed up before migration", "path", dst)
	}
	a.log.Info("applying database migrations", "count", pending)
	return store.Migrate(ctx)
}

func (a *App) enterSetup(token string, store db.Store) {
	a.mu.Lock()
	a.store = store
	a.mu.Unlock()
	w := setup.New(token, a.paths.DataDir, a.boot, store, a.log, a.enterNormal)
	w.SaveMetadata = func(ctx context.Context, s db.Store, m setup.MetadataChoice) error {
		return metadata.SaveSettings(ctx, s, a.box, metadata.Settings{
			Language: m.Language, Country: m.Country, UseBuiltIn: m.UseBuiltIn,
			TMDbKey: m.TMDbKey, FanartKey: m.FanartKey, OMDbKey: m.OMDbKey,
		}, metadata.Keep{})
	}
	a.setHandler(api.NewSetupHandler(api.SetupDeps{
		Wizard: w, DataDir: a.paths.DataDir, Version: buildinfo.Version, Log: a.log, WebUI: webui.Handler(),
	}))
	a.log.Warn("Muncher needs to be set up. Open the web interface and enter this setup token: " + token)
	line := "  Muncher setup token: " + token + "  "
	bar := strings.Repeat("─", utf8.RuneCountInString(line))
	fmt.Fprintf(os.Stderr, "\n  ┌%s┐\n  │%s│\n  └%s┘\n\n", bar, line, bar)
}

func (a *App) enterNormal(store db.Store) {
	bus := events.New()
	act := activity.New(store, bus, a.log)
	authSvc := auth.NewService(store, a.log)
	if a.box != nil {
		authSvc.Secrets = a.box
	}
	authSvc.OnActivity = act.Published

	runner := jobs.NewRunner(store, bus, a.log)
	sched := jobs.NewScheduler(store, runner, a.log)
	backupDir := BackupDir(a.paths.DataDir)
	registerJobs(runner, sched, store, act, backupDir)

	scanner := &library.Scanner{Store: store, Log: a.log}
	ffprobePath, _ := probe.Find("")
	if path, err := probe.Find(""); err != nil {
		a.log.Warn("ffprobe not found: files are catalogued without technical details until FFmpeg is installed", "err", err)
	} else {
		p := probe.New(path)
		if v, err := p.Version(a.ctx); err == nil {
			a.log.Info("using ffprobe", "path", path, "version", v)
		}
		scanner.Prober = p
	}
	libs := &library.Service{Store: store, Runner: runner, Activity: act, Bus: bus, Log: a.log, Scanner: scanner}
	libs.Register(runner, sched)

	notifier := &notify.Service{Store: store, Bus: bus, Log: a.log, Box: a.box, Runner: runner}
	notifier.Register(runner)
	go notifier.Run(a.ctx)
	// Provider answers are kept in cache.db; without it everything still
	// works, only with more calls to TMDb, OMDb and fanart.tv.
	var cache db.Cache
	if c, err := sqlite.OpenCache(a.ctx, filepath.Join(a.paths.CacheDir, "cache.db")); err != nil {
		a.log.Warn("provider cache unavailable", "err", err)
	} else {
		cache = c
		a.mu.Lock()
		a.cache = c
		a.mu.Unlock()
		go pruneCache(a.ctx, c, a.log)
	}
	refresher := &metadata.Refresher{Store: store, Box: a.box, Log: a.log, Bus: bus, Cache: cache}
	reqs := &requests.Service{Store: store, Box: a.box, Log: a.log, Bus: bus, Runner: runner, Meta: refresher, Notify: notifier}
	refresher.Announce = func(ctx context.Context, libraryID string, since time.Time) {
		if err := notifier.NewTitles(ctx, libraryID, since); err != nil {
			a.log.Warn("notifying about new titles", "err", err)
		}
		// Watchlist titles that just arrived are linked and announced.
		if err := notifier.WatchlistArrivals(ctx, ""); err != nil {
			a.log.Warn("checking watchlists against the library", "err", err)
		}
		// Requests for titles that just arrived are fulfilled.
		if _, err := reqs.CheckAvailability(ctx); err != nil {
			a.log.Warn("checking requests against the library", "err", err)
		}
		// Admins hear about titles that are now on the server twice (after
		// the refresh, which joins two folders of one film).
		if groups, err := manager.Duplicates(ctx, store); err != nil {
			a.log.Warn("looking for duplicates", "err", err)
		} else if n, titles := manager.NewDuplicates(groups, since); n > 0 {
			title := "1 title is on the server more than once"
			if n > 1 {
				title = fmt.Sprintf("%d titles are on the server more than once", n)
			}
			body := strings.Join(titles, ", ")
			if n > len(titles) {
				body += fmt.Sprintf(" and %d more", n-len(titles))
			}
			notifier.ToAdminsKind(ctx, notify.KindAdminLibrary, title, body, "/admin/duplicates")
		}
	}
	refresher.Register(runner, sched)
	// New titles get their metadata right after the scan that found them.
	// Playback: decisions, HLS sessions, thumbnails, markers.
	ffmpegPath, err := findFFmpeg()
	if err != nil {
		a.log.Warn("ffmpeg not found: only files the browser plays as they are will work until FFmpeg is installed", "err", err)
	}
	sessions := &hls.Manager{FFmpeg: ffmpegPath, Root: a.paths.TranscodeDir, Log: a.log}
	if err := sessions.CleanRoot(); err != nil {
		a.log.Warn("cleaning the transcode folder", "err", err)
	}
	go sessions.Run(a.ctx)
	pb := &playback.Service{
		Store: store, Log: a.log, FFmpeg: ffmpegPath, FFprobe: ffprobePath, CacheDir: a.paths.CacheDir, HLS: sessions,
		Subs:    &subtitle.Extractor{FFmpeg: ffmpegPath, FFprobe: ffprobePath, CacheDir: a.paths.CacheDir},
		Trick:   &trickplay.Generator{FFmpeg: ffmpegPath, CacheDir: a.paths.CacheDir, Store: store, Log: a.log},
		Markers: &markers.Detector{FFmpeg: ffmpegPath, CacheDir: a.paths.CacheDir, Store: store, Log: a.log},
		// Background analysis pauses while anyone watches: media requests
		// touch it, and so does every stream being converted.
		Activity: &playback.Activity{Streams: func() int { return len(sessions.List()) }},
	}
	if _, err := pb.LoadSettings(a.ctx); err != nil {
		a.log.Warn("playback settings", "err", err)
	}
	pb.Register(runner, sched)
	if ffmpegPath != "" {
		go pb.Detect(a.ctx)
	}

	go func() {
		if n, err := backfillContentAges(a.ctx, store); err != nil {
			a.log.Warn("working out content ages", "err", err)
		} else if n > 0 {
			a.log.Info("content ages worked out", "items", n)
		}
	}()

	imageHost := metadata.NewTMDb("", "", "").ImageHost()
	imageHosts := append(append(append([]string{imageHost}, metadata.FanartHosts()...), metadata.CoverArtHosts()...),
		metadata.AniListHosts()...)
	imgs := &images.Cache{Store: store, Dir: filepath.Join(a.paths.CacheDir, "images"),
		Hosts: func() []string { return imageHosts }, FFmpeg: ffmpegPath}
	// The manager: renames, exports and subtitles as journaled batches.
	mgr := &manager.Service{
		Store: store, Log: a.log, Journal: &manager.Journal{Store: store, Log: a.log}, Box: a.box, Images: imgs,
		Guide: refresher, StageDir: filepath.Join(a.paths.DataDir, "manager"),
		Rescan: func(ctx context.Context, libraryID string) {
			if _, err := libs.Scan(ctx, libraryID); err != nil {
				a.log.Warn("queue scan after a change", "err", err)
			}
		},
	}
	mgr.Register(runner)
	reqs.Rescan = func(ctx context.Context, libraryID string) {
		if _, err := libs.Scan(ctx, libraryID); err != nil {
			a.log.Warn("queue scan after an import", "err", err)
		}
	}
	reqs.Register(runner, sched)
	dls := &downloads.Service{Store: store, FFmpeg: ffmpegPath, Dir: filepath.Join(a.paths.CacheDir, "downloads"), Log: a.log,
		Bus: bus, Runner: runner}
	dls.Register(runner, sched)
	// Personal recommendations (started below); an import drops what they
	// keep about a person whose watching it changed.
	rec := recommend.New(store, a.log)
	imp := &importer.Service{Store: store, Runner: runner, Activity: act, Log: a.log, Forget: rec.Forget}
	imp.Register(runner)
	tog := &together.Service{Bus: bus}
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-t.C:
				tog.Sweep()
			}
		}
	}()
	// Batches a crash interrupted carry on before anything else changes.
	go mgr.Journal.Resume(a.ctx)

	libs.AfterScan = func(ctx context.Context, libraryID string, res library.Result) {
		if res.Added+res.Changed+res.Restored == 0 {
			return
		}
		p := metadata.LibraryPayload{LibraryID: libraryID, NewOnly: true}
		if res.Added > 0 {
			started := res.Started
			p.NotifySince = &started
		}
		if _, err := metadata.QueueLibrary(ctx, runner, p); err != nil {
			a.log.Warn("could not queue a metadata refresh", "library", libraryID, "err", err)
		}
		if ffmpegPath != "" {
			pb.QueueAnalysis(ctx, runner, libraryID)
		}
	}
	go func() {
		if n, err := metadata.BackfillSearchText(a.ctx, store); err != nil {
			a.log.Warn("building the search index", "err", err)
		} else if n > 0 {
			a.log.Info("search index built", "items", n)
		}
	}()
	go func() {
		if n, err := library.BackfillAudio(a.ctx, store); err != nil {
			if a.ctx.Err() == nil {
				a.log.Warn("reading loudness tags of songs", "err", err)
			}
		} else if n > 0 {
			a.log.Info("loudness tags of songs read", "files", n)
		}
	}()
	watcher := &library.Watcher{Store: store, Service: libs, Log: a.log}
	libs.PathsChanged = watcher.Reload
	watcher.Start(a.ctx)
	if err := runner.Start(a.ctx); err != nil {
		a.log.Error("could not start background tasks", "err", err)
	}
	if err := sched.Start(a.ctx); err != nil {
		a.log.Error("could not start the scheduler", "err", err)
	}
	// KOReader's ids for books catalogued before there was KOReader sync.
	if err := libs.QueueBookDigests(a.ctx); err != nil {
		a.log.Warn("could not queue KOReader ids for books", "err", err)
	}

	a.mu.Lock()
	a.store, a.runner = store, runner
	a.mu.Unlock()
	// Personal recommendations: the index is built in the background and
	// rebuilt after library changes.
	rec.Start(a.ctx, bus)
	deps := api.Deps{
		Store: store, Auth: authSvc, Version: buildinfo.Version, Log: a.log, WebUI: webui.Handler(),
		Bus: bus, Runner: runner, Scheduler: sched, Activity: act, BackupDir: backupDir,
		Closing: a.closing, BackupKind: KindBackup, Library: libs, Metadata: refresher, Images: imgs, Playback: pb, Manager: mgr,
		Requests: reqs, Downloads: dls, Together: tog, Recommend: rec, Notify: notifier, Import: imp,
	}
	if ffmpegPath != "" {
		deps.Photos = photos.NewRenderer(ffmpegPath, filepath.Join(a.paths.CacheDir, "photos"))
	}
	// The Jellyfin-compatible API, on its own port when switched on.
	if h, err := api.NewJellyfinHandler(deps); err != nil {
		a.log.Error("Jellyfin-compatible API unavailable", "err", err)
		a.setHandler(api.NewHandler(deps))
	} else {
		jf := &jellyfin{store: store, log: a.log}
		jf.serverID, _ = api.JellyfinServerID(a.ctx, store)
		deps.Jellyfin = jf
		web := api.NewHandler(deps)
		// The official Jellyfin phone app opens the server's web interface:
		// Muncher's, on the same port.
		jf.handler = a.trust.Wrap(api.JellyfinWithWeb(h, web))
		jf.start(a.ctx)
		a.mu.Lock()
		a.jf = jf
		a.mu.Unlock()
		a.setHandler(web)
	}
	a.log.Info("server is ready")
}

// shutdown stops background work and closes the database.
func (a *App) shutdown() {
	a.mu.Lock()
	runner, store, cache, jf := a.runner, a.store, a.cache, a.jf
	a.runner, a.store, a.cache, a.jf = nil, nil, nil, nil
	a.mu.Unlock()
	if jf != nil {
		jf.stop()
	}
	if runner != nil {
		runner.Stop(15 * time.Second)
	}
	if store != nil {
		store.Close()
	}
	if cache != nil {
		cache.Close()
	}
}

// pruneCache keeps cache.db small: expired answers go every few hours.
func pruneCache(ctx context.Context, c db.Cache, log *slog.Logger) {
	t := time.NewTicker(6 * time.Hour)
	defer t.Stop()
	for {
		if n, err := c.Prune(ctx); err != nil {
			log.Warn("pruning the provider cache", "err", err)
		} else if n > 0 {
			log.Debug("provider cache pruned", "entries", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// findFFmpeg locates ffmpeg: MUNCHER_FFMPEG, then next to MUNCHER_FFPROBE,
// then the copy shipped with Muncher (release downloads), then PATH.
func findFFmpeg() (string, error) {
	if p := os.Getenv("MUNCHER_FFMPEG"); p != "" {
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("ffmpeg at %s: %w", p, err)
		}
		return p, nil
	}
	if fp := os.Getenv("MUNCHER_FFPROBE"); fp != "" {
		name := "ffmpeg"
		if strings.HasSuffix(strings.ToLower(fp), ".exe") {
			name = "ffmpeg.exe"
		}
		if p := filepath.Join(filepath.Dir(fp), name); fileExists(p) {
			return p, nil
		}
	}
	if p := probe.Bundled("ffmpeg"); p != "" {
		return p, nil
	}
	return exec.LookPath("ffmpeg")
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// backfillContentAges works out the minimum age of items rated before ages
// were kept (or rated in a format understood only since).
func backfillContentAges(ctx context.Context, store db.Store) (int, error) {
	n, after := 0, ""
	for {
		items, err := store.Metadata().ItemsMissingContentAge(ctx, after, 500)
		if err != nil || len(items) == 0 {
			return n, err
		}
		for _, it := range items {
			after = it.ID
			if age := db.ContentAge(it.ContentRating); age != nil {
				if err := store.Metadata().SetContentAge(ctx, it.ID, age); err != nil {
					return n, err
				}
				n++
			}
		}
	}
}
