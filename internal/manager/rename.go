package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/library/naming"
	"muncher/internal/probe"
)

// Templates name folders and files. {field} is replaced, {field:02} pads
// numbers, and text in [square brackets] is left out when a field in it is
// empty.
type Templates struct {
	MovieFolder  string `json:"movieFolder"`
	MovieFile    string `json:"movieFile"`
	ShowFolder   string `json:"showFolder"`
	SeasonFolder string `json:"seasonFolder"`
	EpisodeFile  string `json:"episodeFile"`
}

// DefaultTemplates follow the layout Plex, Jellyfin, Emby and Kodi all read.
var DefaultTemplates = Templates{
	MovieFolder:  "{title}[ ({year})]",
	MovieFile:    "{title}[ ({year})][ - {edition}]",
	ShowFolder:   "{title}[ ({year})]",
	SeasonFolder: "Season {season:02}",
	EpisodeFile:  "{show} - S{season:02}E{episode:02}[-E{episodeEnd:02}][ - {title}]",
}

// TemplatesOf reads a library's templates from its settings.
func TemplatesOf(lib *domain.Library) Templates {
	var s struct {
		Manager Templates `json:"manager"`
	}
	_ = json.Unmarshal([]byte(lib.Settings), &s)
	return s.Manager.WithDefaults()
}

// WithDefaults fills blank templates with the default ones.
func (t Templates) WithDefaults() Templates {
	d := DefaultTemplates
	for _, p := range []struct {
		v   *string
		def string
	}{
		{&t.MovieFolder, d.MovieFolder}, {&t.MovieFile, d.MovieFile}, {&t.ShowFolder, d.ShowFolder},
		{&t.SeasonFolder, d.SeasonFolder}, {&t.EpisodeFile, d.EpisodeFile},
	} {
		if strings.TrimSpace(*p.v) == "" {
			*p.v = p.def
		}
	}
	return t
}

var fieldRE = regexp.MustCompile(`\{([a-zA-Z]+)(?::(0\d))?\}`)

// Fields a template may use.
var Fields = []string{"title", "year", "edition", "show", "season", "episode", "episodeEnd", "resolution", "tmdb", "imdb"}

// Validate checks a template's syntax and fields.
func (t Templates) Validate() error {
	for name, s := range map[string]string{"movie folder": t.MovieFolder, "movie file": t.MovieFile,
		"show folder": t.ShowFolder, "season folder": t.SeasonFolder, "episode file": t.EpisodeFile} {
		if utf8.RuneCountInString(s) > 300 || strings.ContainsAny(s, "/\\") {
			return fmt.Errorf("%s: no slashes, at most 300 characters", name)
		}
		if strings.Count(s, "[") != strings.Count(s, "]") {
			return fmt.Errorf("%s: unbalanced [ ]", name)
		}
		for _, m := range fieldRE.FindAllStringSubmatch(s, -1) {
			ok := false
			for _, f := range Fields {
				ok = ok || f == m[1]
			}
			if !ok {
				return fmt.Errorf("%s: unknown field {%s}", name, m[1])
			}
		}
		if out := Render(s, map[string]string{"title": "x", "show": "x", "season": "1", "episode": "1"}); strings.TrimSpace(out) == "" {
			return fmt.Errorf("%s: produces an empty name", name)
		}
	}
	return nil
}

// Render fills a template.
func Render(tmpl string, fields map[string]string) string {
	fill := func(s string) (string, bool) {
		complete := true
		out := fieldRE.ReplaceAllStringFunc(s, func(m string) string {
			sub := fieldRE.FindStringSubmatch(m)
			v := fields[sub[1]]
			if v == "" {
				complete = false
				return ""
			}
			if sub[2] != "" {
				if n, err := strconv.Atoi(v); err == nil {
					width, _ := strconv.Atoi(sub[2])
					v = fmt.Sprintf("%0*d", width, n)
				}
			}
			return v
		})
		return out, complete
	}
	var b strings.Builder
	for {
		i := strings.IndexByte(tmpl, '[')
		if i < 0 {
			break
		}
		j := strings.IndexByte(tmpl[i:], ']')
		if j < 0 {
			break
		}
		head, _ := fill(tmpl[:i])
		b.WriteString(head)
		if seg, ok := fill(tmpl[i+1 : i+j]); ok {
			b.WriteString(seg)
		}
		tmpl = tmpl[i+j+1:]
	}
	tail, _ := fill(tmpl)
	b.WriteString(tail)
	return Sanitize(b.String())
}

var reserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "LPT1": true, "LPT2": true, "LPT3": true}

// Sanitize makes a name safe on Windows, macOS, Linux and network shares.
func Sanitize(s string) string {
	s = strings.NewReplacer(": ", " - ", ":", "-", "/", "-", "\\", "-", "?", "", "*", "", "\"", "'",
		"<", "", ">", "", "|", "-").Replace(s)
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	s = strings.TrimRight(s, ". ")
	if reserved[strings.ToUpper(s)] {
		s = "_" + s
	}
	for len(s) > 200 { // leaves room for suffixes within the 255-byte limit
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}

// ── planning ─────────────────────────────────────────────────────────────

// Plan is a proposed batch with what it will do, shown before applying.
type Plan struct {
	Batch     *domain.Batch
	Ops       []*domain.FileOp
	Changes   int        `json:"changes"`   // titles that move
	Unchanged int        `json:"unchanged"` // titles already in place
	Conflicts []Conflict `json:"conflicts"`
}

// Conflict is a title left alone, and why.
type Conflict struct {
	ItemID string `json:"itemId"`
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

// planner collects the moves of one batch.
type planner struct {
	ctx     context.Context
	store   db.Store
	roots   []string
	tmpl    Templates
	trash   map[string]string // root → trash folder of this batch
	moves   map[string]string // src → dst (files and folders)
	targets map[string]string // dst → src, to catch two things aiming at one place
	mkdirs  map[string]bool
	vacated map[string]bool   // folders things move out of
	items   map[string]string // src → item id
	plan    *Plan
}

func rootOf(roots []string, p string) string {
	for _, r := range roots {
		if strings.HasPrefix(p, r+string(filepath.Separator)) {
			return r
		}
	}
	return ""
}

// sidecars returns the files next to video that belong to it: same base
// name followed by "." or "-" ("Alien.en.srt", "Alien-poster.jpg"),
// other videos excluded.
func sidecars(video string) []string {
	dir, base := filepath.Dir(video), strings.TrimSuffix(filepath.Base(video), filepath.Ext(video))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || n == filepath.Base(video) || naming.IsVideo(n) {
			continue
		}
		if strings.HasPrefix(n, base) && len(n) > len(base) && (n[len(base)] == '.' || n[len(base)] == '-') {
			out = append(out, filepath.Join(dir, n))
		}
	}
	return out
}

// addMove plans src → dst, or reports a conflict.
func (p *planner) addMove(itemID, src, dst string) error {
	if src == dst {
		return nil
	}
	if other, ok := p.targets[dst]; ok && other != src {
		return fmt.Errorf("%s would also be named %s", filepath.Base(other), filepath.Base(dst))
	}
	if exists(dst) && p.moves[dst] == "" {
		a, err1 := os.Stat(src)
		b, err2 := os.Stat(dst)
		if err1 != nil || err2 != nil || !os.SameFile(a, b) {
			return fmt.Errorf("%s already exists", filepath.Base(dst))
		}
	}
	p.moves[src], p.targets[dst], p.items[src] = dst, src, itemID
	p.vacated[filepath.Dir(src)] = true
	return nil
}

// ownFolder reports whether every video under dir belongs to the given
// files (so the folder can be renamed as a whole).
func ownFolder(dir, root string, files map[string]bool) bool {
	if dir == root || dir == "." {
		return false
	}
	own := true
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || !own {
			return filepath.SkipDir
		}
		if d.IsDir() && path != dir && naming.IgnoredDir(d.Name()) {
			return filepath.SkipDir
		}
		if !d.IsDir() && naming.IsVideo(d.Name()) && !naming.IsSample(d.Name()) && !files[path] {
			own = false
		}
		return nil
	})
	return own
}

// placeGroup plans one title: its files, their sidecars and, when it has a
// folder of its own, that folder.
func (p *planner) placeGroup(it *domain.Item, folder string, files map[string]string) {
	title := it.Title
	// A folder of its own is renamed as a whole; its files then move inside it.
	set := map[string]bool{}
	var dirs []string
	for src := range files {
		set[src] = true
		dirs = append(dirs, filepath.Dir(src))
	}
	sort.Strings(dirs)
	var anyRoot string
	for src := range files {
		anyRoot = rootOf(p.roots, src)
	}
	cur := dirs[0]
	for _, d := range dirs {
		if d != cur {
			cur = ""
		}
	}
	rebase := func(s string) string { return s }
	if cur != "" && cur != folder && ownFolder(cur, anyRoot, set) && !exists(folder) &&
		filepath.Dir(cur) == filepath.Dir(folder) {
		if err := p.addMove(it.ID, cur, folder); err != nil {
			p.conflict(it, title, err)
			return
		}
		rebase = func(s string) string {
			return filepath.Join(folder, strings.TrimPrefix(s, cur+string(filepath.Separator)))
		}
		delete(p.vacated, filepath.Dir(cur))
	} else if !exists(folder) {
		p.mkdir(folder)
	}
	for src, dst := range files {
		from := rebase(src)
		if err := p.addMove(it.ID, from, dst); err != nil {
			p.conflict(it, title, err)
			return
		}
		oldBase := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
		newBase := strings.TrimSuffix(filepath.Base(dst), filepath.Ext(dst))
		for _, sc := range sidecars(src) {
			suffix := strings.TrimPrefix(filepath.Base(sc), oldBase)
			if err := p.addMove(it.ID, rebase(sc), filepath.Join(filepath.Dir(dst), newBase+suffix)); err != nil {
				p.conflict(it, title, err)
				return
			}
		}
	}
}

func (p *planner) mkdir(dir string) {
	root := rootOf(p.roots, dir)
	for d := dir; d != root && d != filepath.Dir(d) && !exists(d); d = filepath.Dir(d) {
		p.mkdirs[d] = true
	}
}

func (p *planner) conflict(it *domain.Item, title string, err error) {
	p.plan.Conflicts = append(p.plan.Conflicts, Conflict{ItemID: it.ID, Title: title, Reason: err.Error()})
	// Undo this title's planned moves.
	for src, id := range p.items {
		if id == it.ID {
			delete(p.targets, p.moves[src])
			delete(p.moves, src)
			delete(p.items, src)
		}
	}
}

func resolution(v *domain.Version) string {
	if v.Height == nil {
		return ""
	}
	h := *v.Height
	switch {
	case h >= 2000:
		return "2160p"
	case h >= 1000:
		return "1080p"
	case h >= 700:
		return "720p"
	}
	return strconv.Itoa(h) + "p"
}

// PlanRename plans renaming and organising a library by its templates.
func PlanRename(ctx context.Context, store db.Store, libraryID, userID string) (*Plan, error) {
	lib, err := store.Libraries().Get(ctx, libraryID)
	if err != nil {
		return nil, err
	}
	var roots []string
	for _, r := range lib.Paths {
		if rr, err := filepath.EvalSymlinks(r); err == nil {
			roots = append(roots, rr)
		}
	}
	p := &planner{ctx: ctx, store: store, roots: roots, tmpl: TemplatesOf(lib), trash: map[string]string{},
		moves: map[string]string{}, targets: map[string]string{}, mkdirs: map[string]bool{}, vacated: map[string]bool{},
		items: map[string]string{}, plan: &Plan{Conflicts: []Conflict{}}}

	var top []*domain.ItemCard
	for off := 0; ; off += 200 {
		page, err := store.Items().TopCards(ctx, userID, lib.ID, db.SortTitle, "", 200, off)
		if err != nil {
			return nil, err
		}
		top = append(top, page...)
		if len(page) < 200 {
			break
		}
	}
	for _, c := range top {
		it, err := store.Items().Get(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		before := len(p.moves)
		if it.Kind == domain.ItemMovie {
			err = p.movie(it)
		} else {
			err = p.show(it)
		}
		if err != nil {
			return nil, err
		}
		if len(p.moves) > before {
			p.plan.Changes++
		} else {
			p.plan.Unchanged++
		}
	}
	p.plan.Unchanged -= len(p.plan.Conflicts)
	p.plan.Batch = &domain.Batch{LibraryID: lib.ID, Kind: domain.BatchRename, State: domain.BatchPlanned, CreatedBy: userID}
	p.plan.Ops = p.ops()
	sum, _ := json.Marshal(map[string]any{"changes": p.plan.Changes, "unchanged": p.plan.Unchanged, "conflicts": p.plan.Conflicts})
	p.plan.Batch.Summary = string(sum)
	return p.plan, nil
}

func (p *planner) presentFiles(it *domain.Item) ([]*domain.Version, map[string][]*domain.MediaFile, error) {
	versions, err := p.store.Media().ListVersions(p.ctx, it.ID)
	if err != nil {
		return nil, nil, err
	}
	files := map[string][]*domain.MediaFile{}
	for _, v := range versions {
		fs, err := p.store.Media().ListFilesByVersion(p.ctx, v.ID)
		if err != nil {
			return nil, nil, err
		}
		for _, f := range fs {
			// Blu-ray folders stay as they are: their structure is the disc.
			if f.MissingSince == nil && rootOf(p.roots, f.Path) != "" && !probe.IsDiscFolder(f.Path) {
				files[v.ID] = append(files[v.ID], f)
			}
		}
	}
	return versions, files, nil
}

func (p *planner) movie(it *domain.Item) error {
	versions, files, err := p.presentFiles(it)
	if err != nil || len(files) == 0 {
		return err
	}
	fields := map[string]string{"title": it.Title}
	if it.Year != nil {
		fields["year"] = strconv.Itoa(*it.Year)
	}
	if ids, err := p.store.Metadata().ExternalIDs(p.ctx, it.ID); err == nil {
		fields["tmdb"], fields["imdb"] = ids["tmdb"], ids["imdb"]
	}
	var root string
	for _, fs := range files {
		root = rootOf(p.roots, fs[0].Path)
		break
	}
	folder := filepath.Join(root, Render(p.tmpl.MovieFolder, fields))
	targets := map[string]string{}
	names := map[string]bool{}
	for _, v := range versions {
		fs := files[v.ID]
		if len(fs) == 0 {
			continue
		}
		vf := map[string]string{}
		for k, val := range fields {
			vf[k] = val
		}
		vf["edition"], vf["resolution"] = v.Edition, resolution(v)
		base := Render(p.tmpl.MovieFile, vf)
		// Several versions need names of their own.
		if names[base] && vf["resolution"] != "" {
			base = Sanitize(base + " - " + vf["resolution"])
		}
		for n := 2; names[base]; n++ {
			base = Sanitize(fmt.Sprintf("%s - %d", Render(p.tmpl.MovieFile, vf), n))
		}
		names[base] = true
		for _, f := range fs {
			name := base
			if len(fs) > 1 {
				name = fmt.Sprintf("%s - part%d", base, f.PartIndex)
			}
			targets[f.Path] = filepath.Join(folder, name+strings.ToLower(filepath.Ext(f.Path)))
		}
	}
	p.placeGroup(it, folder, targets)
	return nil
}

func (p *planner) show(show *domain.Item) error {
	episodes, err := p.store.Metadata().ShowEpisodes(p.ctx, show.ID)
	if err != nil {
		return err
	}
	fields := map[string]string{"title": show.Title}
	if show.Year != nil {
		fields["year"] = strconv.Itoa(*show.Year)
	}
	var root string
	all := map[string]string{}
	for _, ep := range episodes {
		_, files, err := p.presentFiles(ep)
		if err != nil {
			return err
		}
		for _, fs := range files {
			for _, f := range fs {
				if root == "" {
					root = rootOf(p.roots, f.Path)
				}
				all[f.Path] = ""
			}
		}
	}
	if root == "" {
		return nil
	}
	showFolder := filepath.Join(root, Render(p.tmpl.ShowFolder, fields))
	// The show folder as a whole, when the show has one of its own.
	set := map[string]bool{}
	for path := range all {
		set[path] = true
	}
	common := ""
	for path := range all {
		rel, _ := filepath.Rel(root, path)
		top := filepath.Join(root, strings.Split(rel, string(filepath.Separator))[0])
		if common == "" {
			common = top
		} else if common != top {
			common = "-"
		}
	}
	rebase := func(s string) string { return s }
	isDir := false
	if st, err := os.Stat(common); err == nil && st.IsDir() {
		isDir = true
	}
	if isDir && common != showFolder && !exists(showFolder) && ownFolder(common, root, set) {
		if err := p.addMove(show.ID, common, showFolder); err != nil {
			p.conflict(show, show.Title, err)
			return nil
		}
		old := common
		rebase = func(s string) string {
			if strings.HasPrefix(s, old+string(filepath.Separator)) {
				return filepath.Join(showFolder, strings.TrimPrefix(s, old+string(filepath.Separator)))
			}
			return s
		}
	} else if !exists(showFolder) {
		p.mkdir(showFolder)
	}
	for _, ep := range episodes {
		if ep.IndexNumber == nil || ep.ParentIndexNumber == nil {
			continue // not numbered: leave it where it is
		}
		ef := map[string]string{"show": show.Title, "title": ep.Title, "season": strconv.Itoa(*ep.ParentIndexNumber),
			"episode": strconv.Itoa(*ep.IndexNumber), "year": fields["year"]}
		if ep.IndexNumberEnd != nil {
			ef["episodeEnd"] = strconv.Itoa(*ep.IndexNumberEnd)
		}
		if strings.EqualFold(strings.TrimSpace(ep.Title), fmt.Sprintf("Episode %d", *ep.IndexNumber)) {
			ef["title"] = "" // a placeholder title says nothing
		}
		seasonFolder := filepath.Join(showFolder, Render(p.tmpl.SeasonFolder, ef))
		if *ep.ParentIndexNumber == 0 {
			seasonFolder = filepath.Join(showFolder, "Specials")
		}
		if !exists(seasonFolder) {
			p.mkdir(seasonFolder)
		}
		_, files, err := p.presentFiles(ep)
		if err != nil {
			return err
		}
		base := Render(p.tmpl.EpisodeFile, ef)
		for _, fs := range files {
			for i, f := range fs {
				name := base
				if len(fs) > 1 {
					name = fmt.Sprintf("%s - part%d", base, i+1)
				}
				dst := filepath.Join(seasonFolder, name+strings.ToLower(filepath.Ext(f.Path)))
				src := rebase(f.Path)
				if err := p.addMove(show.ID, src, dst); err != nil {
					p.conflict(show, show.Title, err)
					return nil
				}
				oldBase := strings.TrimSuffix(filepath.Base(f.Path), filepath.Ext(f.Path))
				for _, sc := range sidecars(f.Path) {
					suffix := strings.TrimPrefix(filepath.Base(sc), oldBase)
					if err := p.addMove(show.ID, rebase(sc), filepath.Join(seasonFolder, name+suffix)); err != nil {
						p.conflict(show, show.Title, err)
						return nil
					}
				}
			}
		}
	}
	return nil
}

// ops orders the plan: folders to create (parents first), folder renames,
// file moves, then emptied folders removed (deepest first; at apply time a
// folder that still holds anything is kept).
func (p *planner) ops() []*domain.FileOp {
	var ops []*domain.FileOp
	add := func(o *domain.FileOp) {
		o.Seq = len(ops) + 1
		ops = append(ops, o)
	}
	// Folder renames first (they stay in their parent folder), then new
	// folders (some inside renamed ones), then files.
	var folderMoves, fileMoves []string
	for src := range p.moves {
		if st, err := os.Stat(src); err == nil && st.IsDir() {
			folderMoves = append(folderMoves, src)
		} else {
			fileMoves = append(fileMoves, src)
		}
	}
	sort.Strings(folderMoves)
	sort.Strings(fileMoves)
	for _, src := range folderMoves {
		add(&domain.FileOp{Op: domain.OpMove, Src: src, Dst: p.moves[src], ItemID: p.items[src]})
	}
	var dirs []string
	for d := range p.mkdirs {
		if _, moved := p.targets[d]; !moved {
			dirs = append(dirs, d)
		}
	}
	sort.Slice(dirs, func(i, j int) bool {
		return len(dirs[i]) < len(dirs[j]) || (len(dirs[i]) == len(dirs[j]) && dirs[i] < dirs[j])
	})
	for _, d := range dirs {
		add(&domain.FileOp{Op: domain.OpMkdir, Dst: d})
	}
	for _, src := range fileMoves {
		add(&domain.FileOp{Op: domain.OpMove, Src: src, Dst: p.moves[src], ItemID: p.items[src]})
	}
	// Folders left behind, and their parents, up to the library folder.
	empty := map[string]bool{}
	for d := range p.vacated {
		root := rootOf(p.roots, d+string(filepath.Separator)+"x")
		for ; d != root && rootOf(p.roots, d) != "" && !p.mkdirs[d]; d = filepath.Dir(d) {
			if _, isTarget := p.targets[d]; isTarget {
				break
			}
			empty[d] = true
		}
	}
	var rm []string
	for d := range empty {
		if _, moved := p.moves[d]; !moved {
			rm = append(rm, d)
		}
	}
	sort.Slice(rm, func(i, j int) bool { return len(rm[i]) > len(rm[j]) || (len(rm[i]) == len(rm[j]) && rm[i] < rm[j]) })
	for _, d := range rm {
		add(&domain.FileOp{Op: domain.OpRmdir, Dst: d})
	}
	return ops
}

// Save stores a plan as a batch ready to apply.
func (pl *Plan) Save(ctx context.Context, store db.Store) error {
	return store.InTx(ctx, func(r db.Repos) error { return r.Manager().CreateBatch(ctx, pl.Batch, pl.Ops) })
}
