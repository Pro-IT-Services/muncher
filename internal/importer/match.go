package importer

import (
	"sort"
	"strconv"
	"strings"

	"muncher/internal/domain"
	"muncher/internal/library/naming"
)

// Rules that matched a title, and reasons one was not matched.
const (
	RuleID    = "id"    // an id on another site
	RulePath  = "path"  // the file path, after rewrites
	RuleTitle = "title" // title and year, or show and episode number

	ReasonNoMatch     = "no_match"    // nothing in the catalogue fits
	ReasonAmbiguous   = "ambiguous"   // more than one title fits and nothing tells them apart
	ReasonUnsupported = "unsupported" // a kind of title that is not imported
	ReasonNoShow      = "no_show"     // an episode whose show was not found
)

// maxEpisodeSpan caps how many numbers one file of several episodes covers.
const maxEpisodeSpan = 50

// Result is what matching found for one source title.
type Result struct {
	ItemID string
	Rule   string
	Reason string // set when ItemID is ""
}

// Matcher finds the catalogue title for a source title: by ids on other
// sites, then by file path after rewrites, then by title and year (movies,
// shows) or show, season and episode (episodes). Each rule counts only
// when exactly one title fits; there is no fuzzier guessing.
type Matcher struct {
	kinds    map[string]domain.ItemKind
	ext      map[string][]string
	path     map[string][]string
	title    map[string][]string
	episode  map[string][]string
	rewrites []Rewrite
	cache    map[string]Result
	runtime  map[string]int64 // ms, where known
}

func key(parts ...string) string { return strings.Join(parts, "\x00") }

// NewMatcher indexes the catalogue.
func NewMatcher(cat *domain.ImportCatalog, rewrites []Rewrite) *Matcher {
	m := &Matcher{kinds: map[string]domain.ItemKind{}, ext: map[string][]string{}, path: map[string][]string{},
		title: map[string][]string{}, episode: map[string][]string{}, cache: map[string]Result{}, runtime: map[string]int64{}}
	for _, it := range cat.Items {
		m.kinds[it.ID] = it.Kind
		if it.RuntimeMs != nil && *it.RuntimeMs > 0 {
			m.runtime[it.ID] = *it.RuntimeMs
		}
		switch it.Kind {
		case domain.ItemMovie, domain.ItemShow:
			if it.Year == nil {
				continue
			}
			names := map[string]bool{naming.Normalize(it.Title): true}
			if it.OriginalTitle != "" {
				names[naming.Normalize(it.OriginalTitle)] = true
			}
			for n := range names {
				if n != "" {
					k := key(string(it.Kind), n, strconv.Itoa(*it.Year))
					m.title[k] = append(m.title[k], it.ID)
				}
			}
		case domain.ItemEpisode:
			if it.ShowID == "" || it.Season == nil || it.Episode == nil {
				continue
			}
			last := *it.Episode
			if it.EpisodeEnd != nil && *it.EpisodeEnd > last && *it.EpisodeEnd-last < maxEpisodeSpan {
				last = *it.EpisodeEnd
			}
			for e := *it.Episode; e <= last; e++ {
				k := key(it.ShowID, strconv.Itoa(*it.Season), strconv.Itoa(e))
				m.episode[k] = append(m.episode[k], it.ID)
			}
		}
	}
	for _, e := range cat.ExternalIDs {
		kind, ok := m.kinds[e.ItemID]
		if v := providerValue(e.Provider, e.Value); ok && v != "" {
			k := key(string(kind), e.Provider, v)
			m.ext[k] = append(m.ext[k], e.ItemID)
		}
	}
	for _, p := range cat.Paths {
		k := normPath(p.Path)
		m.path[k] = appendOnce(m.path[k], p.ItemID)
	}
	for _, r := range rewrites {
		m.rewrites = append(m.rewrites, Rewrite{From: strings.TrimSuffix(normPath(r.From), "/"), To: strings.TrimSuffix(normPath(r.To), "/")})
	}
	// The longest prefix wins.
	sort.SliceStable(m.rewrites, func(i, j int) bool { return len(m.rewrites[i].From) > len(m.rewrites[j].From) })
	return m
}

func appendOnce(list []string, id string) []string {
	for _, x := range list {
		if x == id {
			return list
		}
	}
	return append(list, id)
}

// Kind returns the kind of a catalogue title.
func (m *Matcher) Kind(itemID string) domain.ItemKind { return m.kinds[itemID] }

// Runtime returns a catalogue title's length in milliseconds, 0 when not known.
func (m *Matcher) Runtime(itemID string) int64 { return m.runtime[itemID] }

// normPath compares paths with forward slashes, whatever system wrote them.
func normPath(p string) string { return strings.ReplaceAll(p, `\`, "/") }

// Rewrite returns a source path as it would be on this server.
func (m *Matcher) Rewrite(p string) string {
	p = normPath(p)
	for _, r := range m.rewrites {
		if r.From == "" {
			continue
		}
		if p == r.From {
			return r.To
		}
		if rest, ok := strings.CutPrefix(p, r.From+"/"); ok {
			return r.To + "/" + rest
		}
	}
	return p
}

// providers are tried in this order; musicbrainz only for songs.
var providers = []string{domain.ProviderTMDb, domain.ProviderIMDb, domain.ProviderTVDB, domain.ProviderMusicBrainz}

// byIDs finds a title of kind by ids on other sites.
func (m *Matcher) byIDs(kind domain.ItemKind, ids map[string]string) (string, bool) {
	ambiguous := false
	for _, p := range providers {
		v := providerValue(p, ids[p])
		if v == "" {
			continue
		}
		switch hits := m.ext[key(string(kind), p, v)]; len(hits) {
		case 0:
		case 1:
			return hits[0], false
		default:
			ambiguous = true
		}
	}
	return "", ambiguous
}

// Match finds the catalogue title for a source title; items holds the
// other titles read from the source (an episode's show).
func (m *Matcher) Match(it *Item, items map[string]*Item) Result {
	if r, ok := m.cache[it.ID]; ok {
		return r
	}
	// Taken while matching, so a title reached again through itself (a
	// source whose shows point back at their episodes) ends there.
	m.cache[it.ID] = Result{Reason: ReasonNoMatch}
	r := m.match(it, items)
	m.cache[it.ID] = r
	return r
}

func (m *Matcher) match(it *Item, items map[string]*Item) Result {
	switch it.Kind {
	case domain.ItemMovie, domain.ItemShow, domain.ItemEpisode, domain.ItemTrack:
	default:
		return Result{Reason: ReasonUnsupported}
	}
	id, ambiguous := m.byIDs(it.Kind, it.IDs)
	if id != "" {
		return Result{ItemID: id, Rule: RuleID}
	}
	if it.Kind != domain.ItemShow {
		var hits []string
		for _, p := range it.Paths {
			for _, h := range m.path[m.Rewrite(p)] {
				if m.kinds[h] == it.Kind {
					hits = appendOnce(hits, h)
				}
			}
		}
		switch len(hits) {
		case 0:
		case 1:
			return Result{ItemID: hits[0], Rule: RulePath}
		default:
			ambiguous = true
		}
	}
	var hits []string
	switch it.Kind {
	case domain.ItemMovie, domain.ItemShow:
		if n := naming.Normalize(it.Title); n != "" && it.Year > 0 {
			hits = m.title[key(string(it.Kind), n, strconv.Itoa(it.Year))]
		}
	case domain.ItemEpisode:
		if !it.HasNumbers {
			break
		}
		show := ""
		if s := items[it.SeriesID]; s != nil && s.Kind == domain.ItemShow && it.SeriesID != it.ID {
			show = m.Match(s, items).ItemID
		}
		if show == "" && len(it.ShowIDs) > 0 {
			show, _ = m.byIDs(domain.ItemShow, it.ShowIDs)
		}
		if show == "" {
			if !ambiguous {
				return Result{Reason: ReasonNoShow}
			}
			break
		}
		hits = m.episode[key(show, strconv.Itoa(it.Season), strconv.Itoa(it.Episode))]
	}
	switch len(hits) {
	case 0:
	case 1:
		return Result{ItemID: hits[0], Rule: RuleTitle}
	default:
		ambiguous = true
	}
	if ambiguous {
		return Result{Reason: ReasonAmbiguous}
	}
	return Result{Reason: ReasonNoMatch}
}
