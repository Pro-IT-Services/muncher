// Package library manages libraries: scanning folders into the catalogue,
// watching them for changes, and per-user watch state.
//
// Safety rules:
//   - Scans never delete anything. A file that disappears is marked missing;
//     its item, versions and everyone's watch state stay.
//   - A root folder that cannot be read, or that suddenly contains no videos
//     while the catalogue has files there, is treated as an unplugged drive:
//     nothing under it is marked missing.
//   - A file that reappears elsewhere (same size and content fingerprint) is
//     the same file: its row, and so its item and watch state, are kept.
package library

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"muncher/internal/books"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/library/naming"
	"muncher/internal/photos"
	"muncher/internal/probe"
)

// Prober is the part of probe.Prober the scanner needs (replaceable in tests).
type Prober interface {
	Probe(ctx context.Context, file string) (*probe.Result, error)
}

// Scanner brings a library's catalogue in line with its folders.
type Scanner struct {
	Store        db.Store
	Prober       Prober // nil: files are catalogued but not probed
	Log          *slog.Logger
	ProbeWorkers int
	now          func() time.Time
}

// Result summarises a scan.
type Result struct {
	Found       int      `json:"found"`
	Added       int      `json:"added"`
	Changed     int      `json:"changed"`
	Moved       int      `json:"moved"`
	Missing     int      `json:"missing"`
	Restored    int      `json:"restored"`
	Probed      int      `json:"probed"`
	ProbeErrors int      `json:"probeErrors"`
	Unparsed    []string `json:"unparsed,omitempty"`     // files whose names could not be understood
	SkippedRoot []string `json:"skippedRoots,omitempty"` // roots treated as offline
	// Started is when the scan began: items added since then are new.
	Started time.Time `json:"-"`
}

// Changes reports whether the scan changed anything.
func (r Result) Changes() bool {
	return r.Added+r.Changed+r.Moved+r.Missing+r.Restored > 0
}

type found struct {
	path  string
	rel   string // relative to its root, "/" separated
	size  int64
	mtime time.Time
	subs  []extSub // external subtitle files next to it
	disc  bool     // a Blu-ray folder (path is the folder)
	// lyrics: a .lrc or .txt with the song's name lies beside it (music).
	lyrics bool
	// inShow: in a mixed library, the file sits in a show's folder (one
	// with episodes), so a film there is named by its own file, not the
	// show's folder.
	inShow bool
}

// markShowFolders sets inShow on the files of mixed libraries whose top
// folder holds episodes.
func markShowFolders(lib *domain.Library, files []found) {
	if !lib.Kind.Mixed() {
		return
	}
	top := func(rel string) string {
		if i := strings.IndexByte(rel, '/'); i > 0 {
			return rel[:i]
		}
		return ""
	}
	shows := map[string]bool{}
	for _, f := range files {
		if t := top(f.rel); t != "" && !shows[t] {
			if _, ok := naming.ParseEpisode(f.rel); ok {
				shows[t] = true
			}
		}
	}
	for i := range files {
		files[i].inShow = shows[top(files[i].rel)]
	}
}

// extSub is a subtitle file and what its name says relative to the video's.
type extSub struct {
	path string
	info naming.Subtitle
}

func subPaths(subs []extSub) []string {
	out := make([]string, len(subs))
	for i, s := range subs {
		out[i] = s.path
	}
	return out
}

type probeTask struct {
	file   *domain.MediaFile
	subs   []extSub
	itemID string
	// homeVideo: date the item by the recording time the video carries.
	homeVideo bool
}

// Scan runs one full scan. progress receives values from 0 to 1.
func (s *Scanner) Scan(ctx context.Context, libraryID string, progress func(float64)) (Result, error) {
	if s.now == nil {
		s.now = db.Now
	}
	if progress == nil {
		progress = func(float64) {}
	}
	var res Result
	lib, err := s.Store.Libraries().Get(ctx, libraryID)
	if err != nil {
		return res, err
	}
	existing, err := s.Store.Media().ListFilesByLibrary(ctx, lib.ID)
	if err != nil {
		return res, err
	}
	extSubs, err := s.Store.Media().ExternalSubtitlePaths(ctx, lib.ID)
	if err != nil {
		return res, err
	}
	var sidecars map[string]bool // music: lyrics files seen beside songs at the last scan
	if lib.Kind == domain.LibraryMusic {
		if sidecars, err = s.Store.Audio().Sidecars(ctx, lib.ID); err != nil {
			return res, err
		}
	}
	byPath := make(map[string]*domain.MediaFile, len(existing))
	for _, f := range existing {
		byPath[f.Path] = f
	}

	// 1. Walk every root. Roots that look offline are recorded and left alone.
	var files []found
	safeRoots := []string{}
	for _, root := range lib.Paths {
		got, err := walkRoot(ctx, root, lib.Kind)
		if err != nil {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			s.Log.Warn("library folder unavailable; leaving its files untouched", "library", lib.Name, "path", root, "err", err)
			res.SkippedRoot = append(res.SkippedRoot, root)
			continue
		}
		if len(got) == 0 && hasPresentFilesUnder(existing, root) {
			s.Log.Warn("library folder is empty but the catalogue has files there; treating it as offline",
				"library", lib.Name, "path", root)
			res.SkippedRoot = append(res.SkippedRoot, root)
			continue
		}
		safeRoots = append(safeRoots, root)
		files = append(files, got...)
	}
	res.Found = len(files)
	markShowFolders(lib, files)
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		seen[f.path] = true
	}

	// 2. Mark files that vanished from a reachable root as missing. This runs
	// before new files are handled so that moves can be recognised.
	now := s.now()
	for _, ex := range existing {
		if seen[ex.Path] || ex.MissingSince != nil {
			continue
		}
		if under(ex.Path, res.SkippedRoot) {
			continue // offline drive: leave as is
		}
		// Files under a reachable root, or under a folder no longer in the
		// library, are missing.
		if err := s.Store.Media().MarkFileMissing(ctx, ex.ID, now); err != nil {
			return res, err
		}
		ex.MissingSince = &now
		res.Missing++
	}

	// 3. New, changed and returning files.
	var probes []probeTask
	var tracks []musicTask // music: probed before they are filed
	for i, f := range files {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		progress(0.5 * float64(i) / float64(max(1, len(files))))
		ex := byPath[f.path]
		switch {
		case ex != nil && ex.Size == f.size && db.Millis(ex.Mtime) == db.Millis(f.mtime):
			if ex.MissingSince != nil && !now.Equal(*ex.MissingSince) {
				if err := s.Store.Media().ClearFileMissing(ctx, ex.ID); err != nil {
					return res, err
				}
				res.Restored++
			}
			if have, ok := sidecars[ex.ID]; ok && have != f.lyrics {
				if err := s.Store.Audio().SetSidecar(ctx, ex.ID, f.lyrics); err != nil {
					return res, err
				}
			}
			if ex.ProbedAt == nil && ex.ProbeError == "" {
				probes = append(probes, probeTask{file: ex, subs: f.subs})
			} else if !sameStrings(extSubs[ex.ID], subPaths(f.subs)) {
				if err := s.updateExternalSubs(ctx, ex.ID, f.subs); err != nil {
					return res, err
				}
			}
		case ex != nil:
			hash, err := ContentHash(f.path, f.size)
			if err != nil {
				s.Log.Warn("cannot read file", "path", f.path, "err", err)
				continue
			}
			wasMissing := ex.MissingSince != nil
			if err := s.Store.Media().UpdateFileStat(ctx, ex.ID, f.size, f.mtime, hash); err != nil {
				return res, err
			}
			if hash == ex.ContentHash && f.size == ex.Size {
				// Same content, new timestamp (copied back, touched): no re-probe.
				ex.Mtime = f.mtime
				if wasMissing {
					res.Restored++
				}
				if have, ok := sidecars[ex.ID]; ok && have != f.lyrics {
					if err := s.Store.Audio().SetSidecar(ctx, ex.ID, f.lyrics); err != nil {
						return res, err
					}
				}
				if !sameStrings(extSubs[ex.ID], subPaths(f.subs)) {
					if err := s.updateExternalSubs(ctx, ex.ID, f.subs); err != nil {
						return res, err
					}
				}
				continue
			}
			ex.Size, ex.Mtime, ex.ContentHash = f.size, f.mtime, hash
			if lib.Kind == domain.LibraryPhotos && photos.Format(f.path) != "" {
				if err := s.rereadPhoto(ctx, ex); err != nil {
					s.Log.Warn("cannot read photo", "path", f.path, "err", err)
				}
				res.Changed++
				continue
			}
			if filedByTags(lib.Kind) {
				tracks = append(tracks, musicTask{f: f, ex: ex})
				continue
			}
			probes = append(probes, probeTask{file: ex, subs: f.subs})
			res.Changed++
		case filedByTags(lib.Kind):
			tracks = append(tracks, musicTask{f: f})
		case lib.Kind == domain.LibraryPhotos:
			task, err := s.addPhoto(ctx, lib, f, &res)
			if err != nil {
				return res, err
			}
			if task != nil {
				probes = append(probes, *task)
			}
		default:
			task, moved, err := s.addOrMove(ctx, lib, f)
			if err != nil {
				return res, err
			}
			if task == nil {
				res.Unparsed = append(res.Unparsed, f.rel)
				continue
			}
			if moved {
				res.Moved++
				if !sameStrings(extSubs[task.file.ID], subPaths(f.subs)) {
					if err := s.updateExternalSubs(ctx, task.file.ID, f.subs); err != nil {
						return res, err
					}
				}
				if task.file.ProbedAt != nil {
					continue
				}
			} else {
				res.Added++
			}
			probes = append(probes, *task)
		}
	}

	// 4. Probe new and changed files.
	if len(tracks) > 0 {
		if err := s.scanMusic(ctx, lib, tracks, &res, func(p float64) { progress(0.5 + 0.5*p) }); err != nil {
			return res, err
		}
	}
	if s.Prober != nil && len(probes) > 0 {
		s.probeAll(ctx, probes, &res, func(done int) {
			progress(0.5 + 0.5*float64(done)/float64(len(probes)))
		})
		if err := ctx.Err(); err != nil {
			return res, err
		}
	}

	if lib.Kind == domain.LibraryBooks {
		if err := s.digestBooks(ctx, lib); err != nil {
			return res, err
		}
	}
	if err := s.Store.Items().RefreshAvailability(ctx, lib.ID); err != nil {
		return res, err
	}
	if err := s.Store.Libraries().SetScanned(ctx, lib.ID, s.now()); err != nil {
		return res, err
	}
	progress(1)
	return res, nil
}

// filedByTags reports whether a library's files are filed by what they say
// (tags, book metadata), read before filing, rather than by their names.
func filedByTags(k domain.LibraryKind) bool {
	return k == domain.LibraryMusic || k == domain.LibraryBooks
}

// walkRoot lists the video files under root with their subtitle neighbours,
// for music the audio files, for books the book and audio files.
func walkRoot(ctx context.Context, root string, kind domain.LibraryKind) ([]found, error) {
	audio := filedByTags(kind)
	photo := kind == domain.LibraryPhotos
	st, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", root)
	}
	if _, err := os.ReadDir(root); err != nil {
		return nil, err
	}
	var out []found
	subsByDir := map[string][]string{}
	lyricFiles := map[string]bool{}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if p == root {
				return err
			}
			return nil // unreadable subfolder: skip it, keep going
		}
		name := d.Name()
		// A name that is not UTF-8 cannot be stored (PostgreSQL refuses it)
		// nor shown: skip it rather than stop the whole scan.
		if !utf8.ValidString(name) {
			slog.Warn("skipping a file or folder whose name is not UTF-8", "dir", filepath.Dir(strings.ToValidUTF8(p, "?")))
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			// Music keeps "Bonus" and "Extras" folders: they hold real tracks.
			if p != root && (((audio || photo) && naming.SystemDir(name)) || (!audio && !photo && naming.IgnoredDir(name))) {
				return filepath.SkipDir
			}
			// A copied Blu-ray disc is one title; its streams are not
			// separate files. Its rel gets an extension of its own, so a
			// dotted folder name ("Film.2009.BluRay") keeps its last part.
			if p != root && !audio && !photo && probe.IsDiscFolder(p) {
				rel, err := filepath.Rel(root, p)
				if err != nil {
					return filepath.SkipDir
				}
				size, mtime, _ := probe.DiscFolder(p)
				out = append(out, found{path: p, rel: filepath.ToSlash(rel) + ".bdmv", size: size, mtime: mtime, disc: true})
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		switch {
		case photo:
			if strings.HasPrefix(name, ".") || (photos.Format(name) == "" && !naming.IsVideo(name)) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return nil
			}
			out = append(out, found{path: p, rel: filepath.ToSlash(rel), size: info.Size(), mtime: info.ModTime()})
		case audio && kind == domain.LibraryMusic && naming.IsLyrics(name):
			lyricFiles[p] = true // lyrics beside a song (the same names LoadLyrics tries)
		case audio:
			if strings.HasPrefix(name, ".") || !(naming.IsAudio(name) || (kind == domain.LibraryBooks && books.Format(name) != "")) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return nil
			}
			out = append(out, found{path: p, rel: filepath.ToSlash(rel), size: info.Size(), mtime: info.ModTime()})
		case naming.IsSubtitle(name):
			subsByDir[filepath.Dir(p)] = append(subsByDir[filepath.Dir(p)], name)
		case (naming.IsVideo(name) || probe.IsDiscImage(name)) && !strings.HasPrefix(name, "."):
			info, err := d.Info()
			if err != nil {
				return nil
			}
			if naming.IsSample(name) && info.Size() < 1<<30 {
				return nil
			}
			if naming.IsExtra(name) && info.Size() < 4<<30 {
				return nil // a trailer or featurette, not a title of its own
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return nil
			}
			out = append(out, found{path: p, rel: filepath.ToSlash(rel), size: info.Size(), mtime: info.ModTime()})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i := range out {
		if len(lyricFiles) > 0 {
			base := strings.TrimSuffix(out[i].path, filepath.Ext(out[i].path))
			for _, e := range lyricExts {
				if lyricFiles[base+e] {
					out[i].lyrics = true
				}
			}
		}
		dir := filepath.Dir(out[i].path)
		stem := strings.TrimSuffix(filepath.Base(out[i].path), filepath.Ext(out[i].path))
		if out[i].disc {
			stem = filepath.Base(out[i].path) // a folder: its whole name
		}
		for _, sub := range subsByDir[dir] {
			if info, ok := naming.MatchSubtitle(stem, sub); ok {
				out[i].subs = append(out[i].subs, extSub{path: filepath.Join(dir, sub), info: info})
			}
		}
		sort.Slice(out[i].subs, func(a, b int) bool { return out[i].subs[a].path < out[i].subs[b].path })
	}
	return out, nil
}

func under(p string, roots []string) bool {
	for _, r := range roots {
		if p == r || strings.HasPrefix(p, strings.TrimSuffix(r, string(filepath.Separator))+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func hasPresentFilesUnder(files []*domain.MediaFile, root string) bool {
	for _, f := range files {
		if f.MissingSince == nil && under(f.Path, []string{root}) {
			return true
		}
	}
	return false
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	a, b = append([]string(nil), a...), append([]string(nil), b...)
	sort.Strings(a)
	sort.Strings(b)
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ── identity ─────────────────────────────────────────────────────────────

// identity is where a file belongs in the catalogue.
type identity struct {
	kind       domain.ItemKind
	key        string
	title      string
	year       *int
	edition    string
	part       int
	versionKey string
	// episodes only
	show      *naming.Episode
	showKey   string
	seasonNum int
	episode   int
	episodeTo int
	airDate   string
}

func intPtr(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

// identify works out a file's item from its path. ok is false when a show
// library file cannot be understood as an episode. In mixed libraries
// (anime, documentaries) a file is an episode when its name says so
// ("S01E02", "- 05", a season folder) and a movie otherwise, so a film can
// sit next to a series, even inside the series' folder.
func identify(lib *domain.Library, f found) (identity, bool) {
	relNoExt := strings.TrimSuffix(f.rel, path.Ext(f.rel))
	movie := lib.Kind == domain.LibraryMovies
	if lib.Kind.Mixed() {
		if _, ok := naming.ParseEpisode(f.rel); !ok {
			movie = true
		}
	}
	if movie {
		m, ok := naming.ParseMovie(f.rel)
		if f.inShow {
			// A film in a show's folder ("Naruto/Naruto the Movie.mkv"): its
			// own name, unless that says nothing ("movie.mkv").
			own, ownOK := naming.ParseMovie(path.Base(f.rel))
			if ownOK && len(naming.Normalize(own.Title)) > 3 && naming.Normalize(own.Title) != "movie" {
				m, ok = own, true
			}
		}
		if !ok {
			m = naming.Movie{Title: path.Base(relNoExt)}
		}
		id := identity{
			kind: domain.ItemMovie, title: m.Title, year: intPtr(m.Year), edition: m.Edition, part: max(1, m.Part),
			key:        "movie:" + naming.Normalize(m.Title) + ":" + strconv.Itoa(m.Year),
			versionKey: relNoExt,
		}
		if m.Part > 0 {
			// All parts of one version share a key: the name without "cd1".
			id.versionKey = path.Join(path.Dir(relNoExt), "parts:"+naming.Normalize(m.Title)+":"+m.Edition)
		}
		return id, true
	}
	e, ok := naming.ParseEpisode(f.rel)
	if !ok {
		return identity{}, false
	}
	showKey := "show:" + naming.Normalize(e.ShowTitle)
	if e.ShowYear != 0 {
		showKey += ":" + strconv.Itoa(e.ShowYear)
	}
	id := identity{
		kind: domain.ItemEpisode, show: &e, showKey: showKey, seasonNum: e.Season, episode: e.Episode,
		episodeTo: e.EpisodeEnd, airDate: e.AirDate, part: 1, versionKey: relNoExt, title: e.Title,
	}
	return id, true
}

func seasonTitle(n int) string {
	if n == 0 {
		return "Specials"
	}
	return "Season " + strconv.Itoa(n)
}

// ensureItem finds or creates the item (and for episodes its show and season)
// that a file belongs to. Call inside a transaction.
func ensureItem(ctx context.Context, r db.Repos, lib *domain.Library, id identity, now time.Time) (*domain.Item, error) {
	get := func(key string) (*domain.Item, error) { return r.Items().GetByGroupKey(ctx, lib.ID, key) }
	insert := func(it *domain.Item) (*domain.Item, error) {
		it.ID, it.LibraryID, it.AddedAt, it.UpdatedAt = db.NewID(), lib.ID, now, now
		if it.SortTitle == "" {
			it.SortTitle = naming.SortTitle(it.Title)
		}
		it.SearchText = naming.SearchText(it.Title)
		return it, r.Items().Insert(ctx, it)
	}
	if id.kind == domain.ItemMovie {
		it, err := get(id.key)
		if errors.Is(err, db.ErrNotFound) {
			return insert(&domain.Item{Kind: domain.ItemMovie, GroupKey: id.key, Title: id.title, Year: id.year})
		}
		return it, err
	}

	show, err := get(id.showKey)
	if errors.Is(err, db.ErrNotFound) {
		show, err = insert(&domain.Item{Kind: domain.ItemShow, GroupKey: id.showKey, Title: id.show.ShowTitle, Year: intPtr(id.show.ShowYear)})
	}
	if err != nil {
		return nil, err
	}
	seasonKey := "season:" + show.ID + ":" + strconv.Itoa(id.seasonNum)
	season, err := get(seasonKey)
	if errors.Is(err, db.ErrNotFound) {
		n := id.seasonNum
		season, err = insert(&domain.Item{Kind: domain.ItemSeason, GroupKey: seasonKey, ParentID: show.ID, ShowID: show.ID,
			Title: seasonTitle(n), SortTitle: fmt.Sprintf("%06d", n), IndexNumber: &n})
	}
	if err != nil {
		return nil, err
	}
	epKey := "episode:" + show.ID + ":" + strconv.Itoa(id.seasonNum) + ":" + strconv.Itoa(id.episode)
	title := id.title
	if id.airDate != "" {
		epKey = "episode:" + show.ID + ":" + id.airDate
		if title == "" {
			title = id.airDate
		}
	}
	if title == "" {
		title = "Episode " + strconv.Itoa(id.episode)
	}
	ep, err := get(epKey)
	if errors.Is(err, db.ErrNotFound) {
		sn := id.seasonNum
		ep, err = insert(&domain.Item{Kind: domain.ItemEpisode, GroupKey: epKey, ParentID: season.ID, ShowID: show.ID,
			Title: title, SortTitle: fmt.Sprintf("%06d %s", id.episode, id.airDate), IndexNumber: intPtr(id.episode),
			IndexNumberEnd: intPtr(id.episodeTo), ParentIndexNumber: &sn, PremiereDate: id.airDate})
	}
	return ep, err
}

func ensureVersion(ctx context.Context, r db.Repos, itemID string, id identity, now time.Time) (*domain.Version, error) {
	v, err := r.Media().GetVersionByKey(ctx, itemID, id.versionKey)
	if errors.Is(err, db.ErrNotFound) {
		v = &domain.Version{ID: db.NewID(), ItemID: itemID, VersionKey: id.versionKey, Edition: id.edition, CreatedAt: now}
		err = r.Media().InsertVersion(ctx, v)
	}
	return v, err
}

// addOrMove handles a path the catalogue has not seen: either a moved file
// (same fingerprint as a missing one) or a new file. It returns nil when the
// name cannot be understood.
func (s *Scanner) addOrMove(ctx context.Context, lib *domain.Library, f found) (*probeTask, bool, error) {
	id, ok := identify(lib, f)
	if !ok {
		return nil, false, nil
	}
	hash, err := ContentHash(f.path, f.size)
	if err != nil {
		s.Log.Warn("cannot read file", "path", f.path, "err", err)
		return nil, false, nil
	}
	now := s.now()
	var task *probeTask
	moved := false
	err = s.Store.InTx(ctx, func(r db.Repos) error {
		item, err := ensureItem(ctx, r, lib, id, now)
		if err != nil {
			return err
		}
		v, err := ensureVersion(ctx, r, item.ID, id, now)
		if err != nil {
			return err
		}
		old, err := r.Media().FindMissingByHash(ctx, lib.ID, hash, f.size)
		switch {
		case err == nil:
			if err := relocate(ctx, r, old, f, v, id.part, item.ID); err != nil {
				return err
			}
			old.Path, old.VersionID, old.MissingSince = f.path, v.ID, nil
			task, moved = &probeTask{file: old, subs: f.subs, itemID: item.ID}, true
			return nil
		case !errors.Is(err, db.ErrNotFound):
			return err
		}
		mf := &domain.MediaFile{
			ID: db.NewID(), VersionID: v.ID, LibraryID: lib.ID, PartIndex: id.part, Path: f.path, Size: f.size,
			Mtime: f.mtime, ContentHash: hash, CreatedAt: now, UpdatedAt: now,
		}
		if err := r.Media().InsertFile(ctx, mf); err != nil {
			return err
		}
		task = &probeTask{file: mf, subs: f.subs, itemID: item.ID}
		return nil
	})
	return task, moved, err
}

// relocate moves a file row to its new path and version. If that empties the
// old version and item, the watch state goes with the file to the new item
// and the empty rows are removed.
func relocate(ctx context.Context, r db.Repos, old *domain.MediaFile, f found, v *domain.Version, part int, newItemID string) error {
	if err := r.Media().MoveFile(ctx, old.ID, f.path, v.ID, part, f.mtime); err != nil {
		return err
	}
	if old.VersionID == v.ID {
		return nil
	}
	oldVersion, err := r.Media().GetVersion(ctx, old.VersionID)
	if err != nil {
		return err
	}
	if n, err := r.Media().CountFilesInVersion(ctx, oldVersion.ID); err != nil || n > 0 {
		return err
	}
	if err := r.Media().DeleteVersion(ctx, oldVersion.ID); err != nil {
		return err
	}
	if oldVersion.ItemID == newItemID {
		return nil
	}
	if n, err := r.Media().CountVersions(ctx, oldVersion.ItemID); err != nil || n > 0 {
		return err
	}
	if err := r.UserData().Copy(ctx, oldVersion.ItemID, newItemID); err != nil {
		return err
	}
	oldItem, err := r.Items().Get(ctx, oldVersion.ItemID)
	if err != nil {
		return err
	}
	if err := r.Items().Delete(ctx, oldItem.ID); err != nil {
		return err
	}
	// Remove a season and show left with nothing in them.
	for parent := oldItem.ParentID; parent != ""; {
		n, err := r.Items().CountChildren(ctx, parent)
		if err != nil || n > 0 {
			return err
		}
		p, err := r.Items().Get(ctx, parent)
		if err != nil {
			return err
		}
		if err := r.Items().Delete(ctx, parent); err != nil {
			return err
		}
		parent = p.ParentID
	}
	return nil
}

// ── probing ──────────────────────────────────────────────────────────────

func (s *Scanner) probeAll(ctx context.Context, tasks []probeTask, res *Result, progress func(int)) {
	workers := s.ProbeWorkers
	if workers <= 0 {
		workers = 2
	}
	ch := make(chan probeTask)
	var mu sync.Mutex
	done := 0
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range ch {
				err := s.probeOne(ctx, t)
				mu.Lock()
				if err != nil {
					res.ProbeErrors++
				} else {
					res.Probed++
				}
				done++
				progress(done)
				mu.Unlock()
			}
		}()
	}
	for _, t := range tasks {
		if ctx.Err() != nil {
			break
		}
		ch <- t
	}
	close(ch)
	wg.Wait()
}

// probeOne runs ffprobe (outside any transaction) and stores the result.
func (s *Scanner) probeOne(ctx context.Context, t probeTask) error {
	result, perr := s.Prober.Probe(ctx, t.file.Path)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	now := s.now()
	f := t.file
	f.ProbedAt = &now
	if perr != nil {
		s.Log.Warn("probe failed", "path", f.Path, "err", perr)
		f.ProbeError, f.Probe = perr.Error(), "{}"
		if err := s.Store.Media().UpdateFileProbe(ctx, f); err != nil {
			return err
		}
		return perr // recorded; retried when the file changes
	}
	f.ProbeError, f.Probe, f.Container, f.DurationMs, f.Bitrate = "", result.Raw, result.Container, result.DurationMs, result.Bitrate
	streams := append(result.Streams, externalStreams(t.subs)...)
	return s.Store.InTx(ctx, func(r db.Repos) error {
		if err := r.Media().UpdateFileProbe(ctx, f); err != nil {
			return err
		}
		if t.homeVideo && t.itemID != "" {
			if err := dateHomeVideo(ctx, r, t.itemID, result.Tags); err != nil {
				return err
			}
		}
		if err := r.Media().ReplaceStreams(ctx, f.ID, streams); err != nil {
			return err
		}
		if err := r.Media().ReplaceChapters(ctx, f.ID, result.Chapters); err != nil {
			return err
		}
		return updateVersionFromFiles(ctx, r, f.VersionID, result)
	})
}

// updateVersionFromFiles sets a version's summary from its first part and the
// total duration of all parts, and the item's runtime to match.
func updateVersionFromFiles(ctx context.Context, r db.Repos, versionID string, latest *probe.Result) error {
	v, err := r.Media().GetVersion(ctx, versionID)
	if err != nil {
		return err
	}
	files, err := r.Media().ListFilesByVersion(ctx, versionID)
	if err != nil {
		return err
	}
	var total int64
	for _, f := range files {
		if f.DurationMs != nil {
			total += *f.DurationMs
		}
	}
	streams := latest.Streams
	if len(files) > 0 && files[0].ID != "" {
		if first, err := r.Media().ListStreams(ctx, files[0].ID); err == nil && len(first) > 0 {
			streams = first
		}
		v.Container, v.Bitrate = files[0].Container, files[0].Bitrate
	}
	video, audio := probe.MainVideo(streams), probe.MainAudio(streams)
	v.Label = probe.Label(video)
	if video != nil {
		v.Width, v.Height, v.VideoCodec, v.HDRFormat = video.Width, video.Height, video.Codec, video.HDRFormat
	}
	if audio != nil {
		v.AudioCodec = audio.Codec
	}
	if total > 0 {
		v.DurationMs = &total
	}
	if err := r.Media().UpdateVersionMedia(ctx, v); err != nil {
		return err
	}
	if v.DurationMs != nil {
		return r.Items().SetRuntime(ctx, v.ItemID, v.DurationMs)
	}
	return nil
}

var subtitleCodecs = map[string]string{
	".srt": "subrip", ".vtt": "webvtt", ".ass": "ass", ".ssa": "ssa", ".sub": "microdvd", ".sup": "hdmv_pgs_subtitle",
}

// externalStreams describes subtitle files next to a video.
func externalStreams(subs []extSub) []*domain.Stream {
	out := make([]*domain.Stream, 0, len(subs))
	for i, sub := range subs {
		out = append(out, &domain.Stream{
			Index: 1000 + i, Kind: "subtitle", Codec: subtitleCodecs[strings.ToLower(filepath.Ext(sub.path))],
			Language: strings.ToLower(sub.info.Language), Forced: sub.info.Forced, Default: sub.info.Default,
			External: true, ExternalPath: sub.path,
		})
	}
	return out
}

func (s *Scanner) updateExternalSubs(ctx context.Context, fileID string, subs []extSub) error {
	return s.Store.InTx(ctx, func(r db.Repos) error {
		cur, err := r.Media().ListStreams(ctx, fileID)
		if err != nil {
			return err
		}
		keep := make([]*domain.Stream, 0, len(cur))
		for _, st := range cur {
			if !st.External {
				st.ID = ""
				keep = append(keep, st)
			}
		}
		return r.Media().ReplaceStreams(ctx, fileID, append(keep, externalStreams(subs)...))
	})
}
