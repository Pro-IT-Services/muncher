package manager

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/library/naming"
)

// Duplicate kinds.
const (
	// DuplicateVersions: one movie or episode with several files on disk.
	DuplicateVersions = "versions"
	// DuplicateTitles: one movie or show catalogued more than once (two
	// libraries, or two folders the scan could not join).
	DuplicateTitles = "titles"
)

// DuplicateGroup is one title found more than once, with every copy and
// what differs between them. Nothing here changes or removes a file: it is
// for a person to look at and decide.
type DuplicateGroup struct {
	Kind     string          `json:"kind"`
	ItemKind domain.ItemKind `json:"itemKind"` // movie, episode or show
	Title    string          `json:"title"`
	ItemID   string          `json:"itemId"`
	// Reason is what joins titles: "tmdb", "imdb", "tvdb", "anilist" (the
	// same id there) or "name" (the same name and year). Empty for versions.
	Reason string `json:"reason,omitempty"`
	// Identical: every copy is the same file, byte for byte as far as the
	// fingerprint tells (same size and content hash).
	Identical bool `json:"identical"`
	// Differences names the copies' fields that are not the same: edition,
	// container, duration, resolution, videoCodec, hdr, bitrate, audio,
	// subtitles, size, episodes.
	Differences []string        `json:"differences"`
	Copies      []DuplicateCopy `json:"copies"`
	// Newest is when the latest copy arrived.
	Newest time.Time `json:"newest"`
}

// DuplicateCopy is one copy: a version of a movie or episode, or a whole
// show (its folder, episodes and what they are like).
type DuplicateCopy struct {
	ItemID     string   `json:"itemId"`
	VersionID  string   `json:"versionId,omitempty"`
	LibraryID  string   `json:"libraryId"`
	Library    string   `json:"library"`
	Title      string   `json:"title"`
	Paths      []string `json:"paths"`
	Size       int64    `json:"size"`
	Container  string   `json:"container,omitempty"`
	DurationMs *int64   `json:"durationMs,omitempty"`
	Resolution string   `json:"resolution,omitempty"` // "1920×1080", for shows "1080p ×20, 720p ×4"
	VideoCodec string   `json:"videoCodec,omitempty"`
	HDR        string   `json:"hdr,omitempty"`
	Bitrate    *int64   `json:"bitrate,omitempty"`
	Edition    string   `json:"edition,omitempty"`
	Audio      []string `json:"audio"`     // "eng · AAC · 5.1"
	Subtitles  []string `json:"subtitles"` // "eng", "slk (forced)", "eng (file)"
	// Shows: how many episodes, which seasons, and the episodes only this
	// copy has (at most 60).
	Episodes int       `json:"episodes,omitempty"`
	Seasons  []int     `json:"seasons,omitempty"`
	Only     []string  `json:"only,omitempty"`
	Modified time.Time `json:"modified"`
	Added    time.Time `json:"added"`
	Missing  bool      `json:"missing"`

	hash string
	eps  map[string]bool
}

// Duplicates finds every title the server has more than once, in all
// libraries of movies, shows, anime and documentaries.
func Duplicates(ctx context.Context, store db.Store) ([]DuplicateGroup, error) {
	libs, err := store.Libraries().List(ctx)
	if err != nil {
		return nil, err
	}
	libName := map[string]string{}
	for _, l := range libs {
		libName[l.ID] = l.Name
	}
	b := &dupBuilder{ctx: ctx, store: store, libName: libName, items: map[string]*domain.Item{}}
	out := []DuplicateGroup{}

	covered := map[string]bool{}

	// One movie or show catalogued more than once. Items joined by any key
	// (an id at a provider, or the name) form one group.
	shared, err := store.Manager().SharedTitles(ctx)
	if err != nil {
		return nil, err
	}
	parent := map[string]string{}
	var find func(string) string
	find = func(x string) string {
		if p, ok := parent[x]; ok && p != x {
			r := find(p)
			parent[x] = r
			return r
		}
		parent[x] = x
		return x
	}
	reasons := map[string]map[string]bool{} // item → reasons
	keys := make([]string, 0, len(shared))
	for k := range shared {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ids := shared[k]
		reason := "name"
		if p, _, ok := strings.Cut(k, ":"); ok && p != "movie" && p != "show" {
			reason = p
		}
		for _, id := range ids {
			if reasons[id] == nil {
				reasons[id] = map[string]bool{}
			}
			reasons[id][reason] = true
			parent[find(id)] = find(ids[0])
		}
	}
	groups := map[string][]string{}
	var roots []string
	for id := range reasons {
		r := find(id)
		if groups[r] == nil {
			roots = append(roots, r)
		}
		groups[r] = append(groups[r], id)
	}
	sort.Strings(roots)
	for _, r := range roots {
		members := groups[r]
		sort.Strings(members)
		g := DuplicateGroup{Kind: DuplicateTitles}
		why := map[string]bool{}
		for _, id := range members {
			it, err := b.item(id)
			if errors.Is(err, db.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if g.ItemID == "" {
				g.ItemID, g.ItemKind, g.Title = it.ID, it.Kind, it.Title
			}
			for k := range reasons[id] {
				why[k] = true
			}
			var copies []DuplicateCopy
			if it.Kind == domain.ItemShow {
				c, ok, err := b.showCopy(it)
				if err != nil {
					return nil, err
				}
				if ok {
					copies = append(copies, c)
				}
			} else {
				if copies, err = b.versionCopies(it); err != nil {
					return nil, err
				}
			}
			g.Copies = append(g.Copies, copies...)
		}
		with := map[string]bool{}
		for _, c := range g.Copies {
			with[c.ItemID] = true
		}
		if len(with) < 2 {
			continue // the others are gone from disk (several versions of one are below)
		}
		for id := range with {
			covered[id] = true
		}
		g.Reason = strongest(why)
		out = append(out, finish(g))
	}
	// One movie or episode with several versions.
	ids, err := store.Manager().MultiVersionItems(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if covered[id] {
			continue // shown with the titles it is the same as
		}
		it, err := b.item(id)
		if errors.Is(err, db.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		copies, err := b.versionCopies(it)
		if err != nil {
			return nil, err
		}
		if len(copies) < 2 {
			continue
		}
		title, err := b.title(it)
		if err != nil {
			return nil, err
		}
		out = append(out, finish(DuplicateGroup{Kind: DuplicateVersions, ItemKind: it.Kind, Title: title, ItemID: it.ID, Copies: copies}))
	}

	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Newest.Equal(out[j].Newest) {
			return out[i].Newest.After(out[j].Newest)
		}
		return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title)
	})
	return out, nil
}

// strongest names the most telling reason two titles are one.
func strongest(why map[string]bool) string {
	for _, r := range []string{domain.ProviderTMDb, domain.ProviderTVDB, domain.ProviderIMDb, domain.ProviderAniList, "name"} {
		if why[r] {
			return r
		}
	}
	return "name"
}

type dupBuilder struct {
	ctx     context.Context
	store   db.Store
	libName map[string]string
	items   map[string]*domain.Item
}

func (b *dupBuilder) item(id string) (*domain.Item, error) {
	if it, ok := b.items[id]; ok {
		return it, nil
	}
	it, err := b.store.Items().Get(b.ctx, id)
	if err != nil {
		return nil, err
	}
	b.items[id] = it
	return it, nil
}

// title is how a group is named: "Alien", "Naruto S01E02".
func (b *dupBuilder) title(it *domain.Item) (string, error) {
	if it.Kind != domain.ItemEpisode || it.ShowID == "" {
		return it.Title, nil
	}
	show, err := b.item(it.ShowID)
	if err != nil {
		return "", err
	}
	if it.ParentIndexNumber != nil && it.IndexNumber != nil {
		return fmt.Sprintf("%s S%02dE%02d", show.Title, *it.ParentIndexNumber, *it.IndexNumber), nil
	}
	return show.Title + ": " + it.Title, nil
}

// versionCopies are a movie's or episode's versions that are on disk.
func (b *dupBuilder) versionCopies(it *domain.Item) ([]DuplicateCopy, error) {
	versions, err := b.store.Media().ListVersions(b.ctx, it.ID)
	if err != nil {
		return nil, err
	}
	var out []DuplicateCopy
	for _, v := range versions {
		files, err := b.store.Media().ListFilesByVersion(b.ctx, v.ID)
		if err != nil {
			return nil, err
		}
		c := DuplicateCopy{ItemID: it.ID, VersionID: v.ID, LibraryID: it.LibraryID, Library: b.libName[it.LibraryID],
			Title: it.Title, Container: v.Container, DurationMs: v.DurationMs, VideoCodec: v.VideoCodec, HDR: v.HDRFormat,
			Bitrate: v.Bitrate, Edition: v.Edition, Added: v.CreatedAt, Audio: []string{}, Subtitles: []string{}, Missing: true}
		if v.Width != nil && v.Height != nil {
			c.Resolution = fmt.Sprintf("%d×%d", *v.Width, *v.Height)
		}
		var hashes []string
		for _, f := range files {
			if f.MissingSince != nil {
				continue
			}
			c.Missing = false
			c.Paths = append(c.Paths, f.Path)
			c.Size += f.Size
			hashes = append(hashes, f.ContentHash)
			if f.Mtime.After(c.Modified) {
				c.Modified = f.Mtime
			}
			if c.Container == "" {
				c.Container = f.Container
			}
			streams, err := b.store.Media().ListStreams(b.ctx, f.ID)
			if err != nil {
				return nil, err
			}
			for _, s := range streams {
				switch s.Kind {
				case "audio":
					c.Audio = appendNew(c.Audio, audioLabel(s))
				case "subtitle":
					c.Subtitles = appendNew(c.Subtitles, subtitleLabel(s))
				}
			}
		}
		if c.Missing {
			continue
		}
		c.hash = strings.Join(hashes, "+")
		out = append(out, c)
	}
	return out, nil
}

// showCopy sums up a show: its folder, size, episodes and what they are
// like. ok is false when none of its episodes is on disk.
func (b *dupBuilder) showCopy(show *domain.Item) (DuplicateCopy, bool, error) {
	c := DuplicateCopy{ItemID: show.ID, LibraryID: show.LibraryID, Library: b.libName[show.LibraryID], Title: show.Title,
		Added: show.AddedAt, Audio: []string{}, Subtitles: []string{}, eps: map[string]bool{}}
	episodes, err := b.store.Metadata().ShowEpisodes(b.ctx, show.ID)
	if err != nil {
		return c, false, err
	}
	heights := map[string]int{}
	codecs := map[string]int{}
	seasons := map[int]bool{}
	var paths []string
	var total int64
	for _, ep := range episodes {
		if !ep.Available {
			continue
		}
		copies, err := b.versionCopies(ep)
		if err != nil {
			return c, false, err
		}
		if len(copies) == 0 {
			continue
		}
		c.Episodes++
		if ep.ParentIndexNumber != nil {
			seasons[*ep.ParentIndexNumber] = true
			if ep.IndexNumber != nil {
				c.eps[fmt.Sprintf("S%02dE%02d", *ep.ParentIndexNumber, *ep.IndexNumber)] = true
			}
		}
		for _, v := range copies {
			paths = append(paths, v.Paths...)
			c.Size += v.Size
			if v.DurationMs != nil {
				total += *v.DurationMs
			}
			if v.Modified.After(c.Modified) {
				c.Modified = v.Modified
			}
			if v.Added.After(c.Added) {
				c.Added = v.Added
			}
			heights[heightLabel(v.Resolution)]++
			if v.VideoCodec != "" {
				codecs[v.VideoCodec]++
			}
			for _, a := range v.Audio {
				c.Audio = appendNew(c.Audio, a)
			}
			for _, s := range v.Subtitles {
				c.Subtitles = appendNew(c.Subtitles, s)
			}
		}
	}
	if c.Episodes == 0 {
		return c, false, nil
	}
	if total > 0 {
		c.DurationMs = &total
	}
	for s := range seasons {
		c.Seasons = append(c.Seasons, s)
	}
	sort.Ints(c.Seasons)
	dir := commonDir(paths)
	if naming.IsSeasonDir(filepath.Base(dir)) {
		dir = filepath.Dir(dir) // a show with one season folder
	}
	c.Paths = []string{dir}
	c.Resolution = tally(heights)
	c.VideoCodec = tally(codecs)
	return c, true, nil
}

// finish works out what differs between a group's copies.
func finish(g DuplicateGroup) DuplicateGroup {
	cs := g.Copies
	for _, c := range cs {
		if c.Added.After(g.Newest) {
			g.Newest = c.Added
		}
	}
	// Episodes only one show has.
	if g.ItemKind == domain.ItemShow {
		for i := range cs {
			for code := range cs[i].eps {
				elsewhere := false
				for j := range cs {
					if j != i && cs[j].eps[code] {
						elsewhere = true
						break
					}
				}
				if !elsewhere {
					cs[i].Only = append(cs[i].Only, code)
				}
			}
			sort.Strings(cs[i].Only)
			if len(cs[i].Only) > 60 {
				cs[i].Only = cs[i].Only[:60]
			}
		}
	}
	g.Identical = g.ItemKind != domain.ItemShow
	for _, c := range cs[1:] {
		if c.hash == "" || c.hash != cs[0].hash || c.Size != cs[0].Size {
			g.Identical = false
		}
	}
	differs := func(key string, f func(DuplicateCopy) string) {
		for _, c := range cs[1:] {
			if f(c) != f(cs[0]) {
				g.Differences = append(g.Differences, key)
				return
			}
		}
	}
	differs("edition", func(c DuplicateCopy) string { return strings.ToLower(c.Edition) })
	differs("container", func(c DuplicateCopy) string { return strings.ToLower(c.Container) })
	differs("resolution", func(c DuplicateCopy) string { return c.Resolution })
	differs("videoCodec", func(c DuplicateCopy) string { return strings.ToLower(c.VideoCodec) })
	differs("hdr", func(c DuplicateCopy) string { return c.HDR })
	differs("audio", func(c DuplicateCopy) string { return strings.Join(c.Audio, "|") })
	differs("subtitles", func(c DuplicateCopy) string { return strings.Join(c.Subtitles, "|") })
	differs("size", func(c DuplicateCopy) string { return fmt.Sprint(c.Size) })
	differs("episodes", func(c DuplicateCopy) string { return fmt.Sprint(c.Episodes, c.Seasons, len(c.Only)) })
	// Running times within a minute and 5% of each other, and bitrates
	// within 5%, count as the same.
	if spread(cs, func(c DuplicateCopy) *int64 { return c.DurationMs }, func(lo, hi int64) bool { return hi-lo > 60_000 || hi-lo > hi/20 }) {
		g.Differences = append(g.Differences, "duration")
	}
	if spread(cs, func(c DuplicateCopy) *int64 { return c.Bitrate }, func(lo, hi int64) bool { return hi-lo > hi/20 }) {
		g.Differences = append(g.Differences, "bitrate")
	}
	if g.Differences == nil {
		g.Differences = []string{}
	}
	g.Copies = cs
	return g
}

func spread(cs []DuplicateCopy, get func(DuplicateCopy) *int64, far func(lo, hi int64) bool) bool {
	var lo, hi int64
	seen, unknown := 0, 0
	for _, c := range cs {
		v := get(c)
		if v == nil {
			unknown++
			continue
		}
		if seen == 0 || *v < lo {
			lo = *v
		}
		if seen == 0 || *v > hi {
			hi = *v
		}
		seen++
	}
	return (seen > 0 && unknown > 0) || (seen > 1 && far(lo, hi))
}

func appendNew(list []string, s string) []string {
	if s == "" {
		return list
	}
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

func audioLabel(s *domain.Stream) string {
	parts := []string{firstNonEmpty(s.Language, "und"), strings.ToUpper(s.Codec)}
	if s.Channels != nil {
		parts = append(parts, channels(*s.Channels))
	}
	return strings.Join(parts, " · ")
}

func channels(n int) string {
	switch n {
	case 1:
		return "mono"
	case 2:
		return "stereo"
	case 6:
		return "5.1"
	case 8:
		return "7.1"
	}
	return fmt.Sprintf("%d ch", n)
}

func subtitleLabel(s *domain.Stream) string {
	l := firstNonEmpty(s.Language, "und")
	var notes []string
	if s.Forced {
		notes = append(notes, "forced")
	}
	if s.External {
		notes = append(notes, "file")
	}
	if len(notes) > 0 {
		l += " (" + strings.Join(notes, ", ") + ")"
	}
	return l
}

// heightLabel turns "1920×1080" into "1080p".
func heightLabel(res string) string {
	_, h, ok := strings.Cut(res, "×")
	if !ok {
		return "?"
	}
	return h + "p"
}

// tally sums up counts, most first: "1080p ×20, 720p ×4"; a single value
// has no count.
func tally(m map[string]int) string {
	type kv struct {
		k string
		n int
	}
	var list []kv
	for k, n := range m {
		list = append(list, kv{k, n})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].n != list[j].n {
			return list[i].n > list[j].n
		}
		return list[i].k < list[j].k
	})
	if len(list) == 1 {
		return list[0].k
	}
	var parts []string
	for _, x := range list {
		parts = append(parts, fmt.Sprintf("%s ×%d", x.k, x.n))
	}
	return strings.Join(parts, ", ")
}

// commonDir is the deepest folder holding every path.
func commonDir(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	dir := filepath.Dir(paths[0])
	for _, p := range paths[1:] {
		for dir != "" && !within(p, dir) {
			parent := filepath.Dir(dir)
			if parent == dir {
				return dir
			}
			dir = parent
		}
	}
	return dir
}

func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ItemCopies compares the versions of one movie or episode that are on
// disk; ok is false when it has fewer than two.
func ItemCopies(ctx context.Context, store db.Store, itemID string) (DuplicateGroup, bool, error) {
	libs, err := store.Libraries().List(ctx)
	if err != nil {
		return DuplicateGroup{}, false, err
	}
	libName := map[string]string{}
	for _, l := range libs {
		libName[l.ID] = l.Name
	}
	b := &dupBuilder{ctx: ctx, store: store, libName: libName, items: map[string]*domain.Item{}}
	it, err := b.item(itemID)
	if err != nil {
		return DuplicateGroup{}, false, err
	}
	copies, err := b.versionCopies(it)
	if err != nil || len(copies) < 2 {
		return DuplicateGroup{}, false, err
	}
	title, err := b.title(it)
	if err != nil {
		return DuplicateGroup{}, false, err
	}
	return finish(DuplicateGroup{Kind: DuplicateVersions, ItemKind: it.Kind, Title: title, ItemID: it.ID, Copies: copies}), true, nil
}

// NewDuplicates sums up, for a notification, the duplicates with a copy
// that arrived since a time: how many, and the first few titles.
func NewDuplicates(groups []DuplicateGroup, since time.Time) (int, []string) {
	n := 0
	var titles []string
	for _, g := range groups {
		if g.Newest.Before(since) {
			continue
		}
		n++
		if len(titles) < 5 {
			titles = append(titles, g.Title)
		}
	}
	return n, titles
}
