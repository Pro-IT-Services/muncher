package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// ExportOptions choose what an export writes.
type ExportOptions struct {
	NFO       bool `json:"nfo"`
	Artwork   bool `json:"artwork"`
	Overwrite bool `json:"overwrite"` // replace files that are there (kept in the trash for undo)
}

// ImageFiles resolves artwork to a file on disk (the images cache).
type ImageFiles interface {
	File(ctx context.Context, img *domain.Image) (string, error)
}

type exporter struct {
	ctx     context.Context
	store   db.Store
	images  ImageFiles
	opts    ExportOptions
	roots   []string
	stage   string
	batchID string
	ops     []*domain.FileOp
	plan    *Plan
	planned map[string]bool
}

// PlanExport plans writing NFO files and artwork next to the media, in the
// Kodi layout that Plex, Jellyfin and Emby also read. Content is prepared
// now (in stageDir) so the preview is exactly what gets written.
func PlanExport(ctx context.Context, store db.Store, images ImageFiles, libraryID, userID, stageDir string, opts ExportOptions) (*Plan, error) {
	lib, err := store.Libraries().Get(ctx, libraryID)
	if err != nil {
		return nil, err
	}
	e := &exporter{ctx: ctx, store: store, images: images, opts: opts, batchID: db.NewID(), planned: map[string]bool{},
		plan: &Plan{Conflicts: []Conflict{}}}
	for _, r := range lib.Paths {
		if rr, err := filepath.EvalSymlinks(r); err == nil {
			e.roots = append(e.roots, rr)
		}
	}
	e.stage = filepath.Join(stageDir, e.batchID)
	if err := os.MkdirAll(e.stage, 0o700); err != nil {
		return nil, err
	}
	for off := 0; ; off += 200 {
		page, err := store.Items().TopCards(ctx, userID, lib.ID, db.SortTitle, "", 200, off)
		if err != nil {
			return nil, err
		}
		for _, c := range page {
			it, err := store.Items().Get(ctx, c.ID)
			if err != nil {
				return nil, err
			}
			before := len(e.ops)
			if it.Kind == domain.ItemMovie {
				err = e.movie(it)
			} else {
				err = e.show(it)
			}
			if err != nil {
				return nil, err
			}
			if len(e.ops) > before {
				e.plan.Changes++
			} else {
				e.plan.Unchanged++
			}
		}
		if len(page) < 200 {
			break
		}
	}
	e.plan.Ops = e.ops
	e.plan.Batch = &domain.Batch{ID: e.batchID, LibraryID: lib.ID, Kind: domain.BatchExport, State: domain.BatchPlanned, CreatedBy: userID}
	sum, _ := json.Marshal(map[string]any{"changes": e.plan.Changes, "unchanged": e.plan.Unchanged, "files": len(e.ops),
		"conflicts": e.plan.Conflicts, "options": opts})
	e.plan.Batch.Summary = string(sum)
	if len(e.ops) == 0 {
		_ = os.RemoveAll(e.stage)
	}
	return e.plan, nil
}

// add plans writing content (or a copy of a file) to dst.
func (e *exporter) add(itemID, dst string, content []byte, fromFile string) error {
	if e.planned[dst] || rootOf(e.roots, dst) == "" {
		return nil
	}
	seq := len(e.ops) + 1
	staged := filepath.Join(e.stage, strconv.Itoa(seq))
	if fromFile != "" {
		if err := copyFile(fromFile, staged); err != nil {
			return err
		}
	} else if err := os.WriteFile(staged, content, 0o600); err != nil {
		return err
	}
	if exists(dst) {
		if sameContent(dst, staged) || !e.opts.Overwrite {
			os.Remove(staged)
			return nil
		}
	}
	root := rootOf(e.roots, dst)
	e.planned[dst] = true
	e.ops = append(e.ops, &domain.FileOp{Seq: seq, Op: domain.OpWrite, Dst: dst, Staged: staged, ItemID: itemID,
		Backup: filepath.Join(root, TrashDir, e.batchID, "replaced", strconv.Itoa(seq)+"_"+filepath.Base(dst))})
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// artwork plans the selected image of a kind, unless it already is that file.
func (e *exporter) artwork(it *domain.Item, kind, dst string) error {
	if !e.opts.Artwork {
		return nil
	}
	imgs, err := e.store.Metadata().ItemImages(e.ctx, it.ID)
	if err != nil {
		return err
	}
	for _, img := range imgs {
		if img.Kind != kind || !img.Selected {
			continue
		}
		if img.Source == "local" && img.Path == dst {
			return nil
		}
		path, err := e.images.File(e.ctx, img)
		if err != nil {
			e.plan.Conflicts = append(e.plan.Conflicts, Conflict{ItemID: it.ID, Title: it.Title, Reason: kind + " could not be fetched: " + err.Error()})
			return nil
		}
		return e.add(it.ID, dst, nil, path)
	}
	return nil
}

func (e *exporter) firstFile(it *domain.Item) (string, error) {
	versions, err := e.store.Media().ListVersions(e.ctx, it.ID)
	if err != nil {
		return "", err
	}
	for _, v := range versions {
		files, err := e.store.Media().ListFilesByVersion(e.ctx, v.ID)
		if err != nil {
			return "", err
		}
		for _, f := range files {
			if f.MissingSince == nil && rootOf(e.roots, f.Path) != "" {
				return f.Path, nil
			}
		}
	}
	return "", nil
}

func base(p string) string { return strings.TrimSuffix(p, filepath.Ext(p)) }

func (e *exporter) movie(it *domain.Item) error {
	video, err := e.firstFile(it)
	if err != nil || video == "" {
		return err
	}
	if e.opts.NFO {
		x, err := e.nfo(it, "movie")
		if err != nil {
			return err
		}
		if err := e.add(it.ID, base(video)+".nfo", x, ""); err != nil {
			return err
		}
	}
	// In a folder of its own the plain names are used; else the file's name.
	dir := filepath.Dir(video)
	poster, fanart := base(video)+"-poster.jpg", base(video)+"-fanart.jpg"
	if dir != rootOf(e.roots, video) && ownFolder(dir, rootOf(e.roots, video), map[string]bool{video: true}) {
		poster, fanart = filepath.Join(dir, "poster.jpg"), filepath.Join(dir, "fanart.jpg")
	}
	if err := e.artwork(it, domain.ImagePoster, poster); err != nil {
		return err
	}
	return e.artwork(it, domain.ImageBackdrop, fanart)
}

func (e *exporter) show(show *domain.Item) error {
	episodes, err := e.store.Metadata().ShowEpisodes(e.ctx, show.ID)
	if err != nil {
		return err
	}
	showDir := ""
	for _, ep := range episodes {
		video, err := e.firstFile(ep)
		if err != nil {
			return err
		}
		if video == "" {
			continue
		}
		root := rootOf(e.roots, video)
		rel, _ := filepath.Rel(root, video)
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) > 1 {
			top := filepath.Join(root, parts[0])
			if showDir == "" {
				showDir = top
			} else if showDir != top {
				showDir = "-"
			}
		}
		if e.opts.NFO {
			x, err := e.nfo(ep, "episodedetails")
			if err != nil {
				return err
			}
			if err := e.add(ep.ID, base(video)+".nfo", x, ""); err != nil {
				return err
			}
		}
		if err := e.artwork(ep, domain.ImageStill, base(video)+"-thumb.jpg"); err != nil {
			return err
		}
	}
	if showDir == "" || showDir == "-" {
		return nil // no folder of its own: nowhere to put the show's files
	}
	if e.opts.NFO {
		x, err := e.nfo(show, "tvshow")
		if err != nil {
			return err
		}
		if err := e.add(show.ID, filepath.Join(showDir, "tvshow.nfo"), x, ""); err != nil {
			return err
		}
	}
	if err := e.artwork(show, domain.ImagePoster, filepath.Join(showDir, "poster.jpg")); err != nil {
		return err
	}
	if err := e.artwork(show, domain.ImageBackdrop, filepath.Join(showDir, "fanart.jpg")); err != nil {
		return err
	}
	seasons, err := e.store.Metadata().Children(e.ctx, show.ID)
	if err != nil {
		return err
	}
	for _, s := range seasons {
		if s.IndexNumber == nil {
			continue
		}
		name := fmt.Sprintf("season%02d-poster.jpg", *s.IndexNumber)
		if *s.IndexNumber == 0 {
			name = "season-specials-poster.jpg"
		}
		if err := e.artwork(s, domain.ImagePoster, filepath.Join(showDir, name)); err != nil {
			return err
		}
	}
	return nil
}

// ── NFO writing ──────────────────────────────────────────────────────────

type xmlUniqueID struct {
	Type    string `xml:"type,attr"`
	Default bool   `xml:"default,attr,omitempty"`
	Value   string `xml:",chardata"`
}

type xmlActor struct {
	Name  string `xml:"name"`
	Role  string `xml:"role,omitempty"`
	Order int    `xml:"order"`
}

type xmlRating struct {
	Name    string  `xml:"name,attr"`
	Default bool    `xml:"default,attr"`
	Max     int     `xml:"max,attr"`
	Value   float64 `xml:"value"`
}

type xmlSet struct {
	Name string `xml:"name"`
}

type xmlNFO struct {
	XMLName       xml.Name
	Title         string        `xml:"title"`
	OriginalTitle string        `xml:"originaltitle,omitempty"`
	SortTitle     string        `xml:"sorttitle,omitempty"`
	ShowTitle     string        `xml:"showtitle,omitempty"`
	Season        *int          `xml:"season,omitempty"`
	Episode       *int          `xml:"episode,omitempty"`
	Year          *int          `xml:"year,omitempty"`
	Premiered     string        `xml:"premiered,omitempty"`
	Aired         string        `xml:"aired,omitempty"`
	Plot          string        `xml:"plot,omitempty"`
	Tagline       string        `xml:"tagline,omitempty"`
	Runtime       int64         `xml:"runtime,omitempty"`
	MPAA          string        `xml:"mpaa,omitempty"`
	Status        string        `xml:"status,omitempty"`
	Ratings       []xmlRating   `xml:"ratings>rating,omitempty"`
	UniqueIDs     []xmlUniqueID `xml:"uniqueid"`
	Genres        []string      `xml:"genre"`
	Studios       []string      `xml:"studio"`
	Countries     []string      `xml:"country"`
	Directors     []string      `xml:"director"`
	Writers       []string      `xml:"credits"`
	Set           *xmlSet       `xml:"set,omitempty"`
	Actors        []xmlActor    `xml:"actor"`
}

// nfo renders an item's metadata as a Kodi NFO document.
func (e *exporter) nfo(it *domain.Item, root string) ([]byte, error) {
	md := e.store.Metadata()
	n := xmlNFO{XMLName: xml.Name{Local: root}, Title: it.Title, Plot: it.Overview, Tagline: it.Tagline, MPAA: it.ContentRating, Status: it.Status}
	if it.OriginalTitle != it.Title {
		n.OriginalTitle = it.OriginalTitle
	}
	if it.SortTitle != "" && !strings.EqualFold(it.SortTitle, it.Title) {
		n.SortTitle = it.SortTitle
	}
	if root == "episodedetails" {
		n.Season, n.Episode, n.Aired = it.ParentIndexNumber, it.IndexNumber, it.PremiereDate
		if it.ShowID != "" {
			if show, err := e.store.Items().Get(e.ctx, it.ShowID); err == nil {
				n.ShowTitle = show.Title
			}
		}
	} else {
		n.Year, n.Premiered = it.Year, it.PremiereDate
	}
	if it.RuntimeMs != nil {
		n.Runtime = *it.RuntimeMs / 60000
	}
	if it.CommunityRating != nil {
		n.Ratings = []xmlRating{{Name: "themoviedb", Default: true, Max: 10, Value: *it.CommunityRating}}
	}
	ids, err := md.ExternalIDs(e.ctx, it.ID)
	if err != nil {
		return nil, err
	}
	for _, k := range []string{"tmdb", "imdb", "tvdb"} {
		if ids[k] != "" {
			n.UniqueIDs = append(n.UniqueIDs, xmlUniqueID{Type: k, Default: k == "tmdb", Value: ids[k]})
		}
	}
	tags, err := md.ItemTags(e.ctx, it.ID)
	if err != nil {
		return nil, err
	}
	for _, t := range tags {
		switch t.Kind {
		case "genre":
			n.Genres = append(n.Genres, t.Name)
		case "studio", "network":
			n.Studios = append(n.Studios, t.Name)
		case "country":
			n.Countries = append(n.Countries, t.Name)
		}
	}
	credits, err := md.ItemCredits(e.ctx, it.ID)
	if err != nil {
		return nil, err
	}
	for _, c := range credits {
		switch c.Role {
		case "actor", "guest":
			n.Actors = append(n.Actors, xmlActor{Name: c.Name, Role: c.Character, Order: len(n.Actors)})
		case "director":
			n.Directors = append(n.Directors, c.Name)
		case "writer":
			n.Writers = append(n.Writers, c.Name)
		}
	}
	if colls, err := md.ItemCollections(e.ctx, it.ID); err == nil && len(colls) > 0 {
		n.Set = &xmlSet{Name: colls[0].Title}
	}
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString("<!-- Written by Muncher -->\n")
	enc := xml.NewEncoder(&b)
	enc.Indent("", "  ")
	if err := enc.Encode(n); err != nil {
		return nil, err
	}
	b.WriteString("\n")
	return b.Bytes(), nil
}
