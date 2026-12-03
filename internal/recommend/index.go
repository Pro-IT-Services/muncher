// Package recommend ranks a server's own movies and shows for each person,
// from what they watched and how. It needs no outside service and no
// training: everything is computed in process from the catalogue and the
// watch state the server already stores.
//
// The model has four parts:
//
//   - Item vectors: every movie and show becomes a sparse TF-IDF vector over
//     its genres, keywords, studios, countries, main people, collections,
//     decade, original language and library kind (anime, documentaries).
//     Cosine similarity of two vectors says how alike two titles are.
//   - Taste: a person's engagement with each title they touched (finished,
//     re-watched, binged, favourite: positive; abandoned early, not
//     interested: negative), decayed by age, sums the vectors into a taste
//     profile, and keeps the strongest titles for "because you watched".
//   - Co-watching: on servers with several people, those whose engagement
//     looks alike lend each other titles (user-based collaborative
//     filtering), and titles watched by the same people are related.
//   - A prior for new and light viewers: popularity on the server, community
//     rating and how recently a title was added.
//
// Candidates are retrieved from the profile through an inverted index,
// re-scored with all parts, and re-ranked for diversity (maximal marginal
// relevance). Every pick carries a reason that can be shown.
package recommend

import (
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"muncher/internal/domain"
)

// Feature kinds, also used in reasons.
const (
	fGenre      = 'g'
	fKeyword    = 'k'
	fStudio     = 's' // studios and networks
	fCountry    = 'c'
	fPerson     = 'p'
	fCollection = 'C'
	fDecade     = 'd'
	fLanguage   = 'l'
	fLibrary    = 'L' // anime, documentaries
	fKind       = 'K' // movie or show
)

type feature struct {
	id int32
	w  float32
}

// vector is sparse, sorted by feature id, and of unit length.
type vector []feature

func dot(a, b vector) float64 {
	var s float64
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i].id == b[j].id:
			s += float64(a[i].w) * float64(b[j].w)
			i++
			j++
		case a[i].id < b[j].id:
			i++
		default:
			j++
		}
	}
	return s
}

type posting struct {
	item int32
	w    float32
}

type featInfo struct {
	kind byte
	name string // shown in reasons: genre, person or collection name
	role string // people: the role that gave the feature its weight
}

type itemInfo struct {
	id       string
	title    string
	kind     domain.ItemKind
	libKind  domain.LibraryKind
	year     int
	rating   float64
	added    time.Time
	episodes int
}

// index is the catalogue as vectors. It is built in one go and never
// changed afterwards, so readers need no lock.
type index struct {
	built time.Time
	seq   uint64
	items []itemInfo
	pos   map[string]int32
	vecs  []vector
	post  [][]posting // feature id → items that have it
	feats []featInfo
	// settled: when the bulk of the catalogue had arrived (the median added
	// time). Only titles added after it are new; a library imported last
	// week is not all new.
	settled time.Time
}

// fullFeatures: titles with fewer features get shorter vectors.
const fullFeatures = 8

func (ix *index) n() int { return len(ix.items) }

// Base weights before IDF. People and collections say most about a title;
// countries and the kind of title least.
func roleWeight(role string, order int) float64 {
	switch role {
	case "director", "creator":
		return 1.0
	case "writer":
		return 0.5
	case "actor":
		if order < 3 {
			return 0.6
		}
		return 0.35
	}
	return 0
}

func norm(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// buildIndex turns the catalogue into item vectors and an inverted index.
func buildIndex(cat *domain.RecCatalog, now time.Time, seq uint64) *index {
	ix := &index{built: now, seq: seq, pos: make(map[string]int32, len(cat.Items))}
	for _, it := range cat.Items {
		if _, dup := ix.pos[it.ID]; dup {
			continue
		}
		ix.pos[it.ID] = int32(len(ix.items))
		ix.items = append(ix.items, itemInfo{id: it.ID, title: it.Title, kind: it.Kind, libKind: it.LibraryKind,
			year: it.Year, rating: it.Rating, added: it.AddedAt, episodes: it.Episodes})
	}
	n := len(ix.items)
	if n > 0 {
		added := make([]int64, n)
		for i, it := range ix.items {
			added[i] = it.added.UnixNano()
		}
		slices.Sort(added)
		ix.settled = time.Unix(0, added[n/2]).UTC()
	}
	type rawFeat struct {
		w    float64
		info featInfo
	}
	raw := make([]map[string]rawFeat, n)
	for i := range raw {
		raw[i] = map[string]rawFeat{}
	}
	add := func(item string, key string, w float64, info featInfo) {
		i, ok := ix.pos[item]
		if !ok || w <= 0 {
			return
		}
		if old, ok := raw[i][key]; ok && old.w >= w {
			return
		}
		raw[i][key] = rawFeat{w, info}
	}
	for _, it := range cat.Items {
		if it.Year > 0 {
			d := it.Year / 10 * 10
			add(it.ID, "d:"+strconv.Itoa(d), 0.35, featInfo{kind: fDecade, name: strconv.Itoa(d)})
		}
		if l := norm(it.Language); l != "" {
			add(it.ID, "l:"+l, 0.6, featInfo{kind: fLanguage, name: l})
		}
		if it.LibraryKind.Mixed() {
			add(it.ID, "L:"+string(it.LibraryKind), 0.8, featInfo{kind: fLibrary, name: string(it.LibraryKind)})
		}
		add(it.ID, "K:"+string(it.Kind), 0.15, featInfo{kind: fKind, name: string(it.Kind)})
	}
	for _, t := range cat.Tags {
		k := norm(t.Name)
		if k == "" {
			continue
		}
		switch t.Kind {
		case "genre":
			add(t.ItemID, "g:"+k, 1.0, featInfo{kind: fGenre, name: t.Name})
		case "keyword":
			add(t.ItemID, "k:"+k, 0.5, featInfo{kind: fKeyword, name: t.Name})
		case "studio", "network":
			add(t.ItemID, "s:"+k, 0.4, featInfo{kind: fStudio, name: t.Name})
		case "country":
			add(t.ItemID, "c:"+k, 0.2, featInfo{kind: fCountry, name: t.Name})
		}
	}
	for _, c := range cat.Credits {
		add(c.ItemID, "p:"+c.PersonID, roleWeight(c.Role, c.Order), featInfo{kind: fPerson, name: c.Name, role: c.Role})
	}
	for _, c := range cat.Collections {
		add(c.ItemID, "C:"+c.CollectionID, 2.0, featInfo{kind: fCollection, name: c.Title})
	}

	// Document frequency. A feature only one title has relates nothing, so
	// it is dropped; IDF is capped so one rare keyword cannot outweigh
	// everything else a title shares.
	df := map[string]int{}
	for _, m := range raw {
		for k := range m {
			df[k]++
		}
	}
	keys := make([]string, 0, len(df))
	for k, c := range df {
		if c >= 2 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys) // stable ids between builds of the same catalogue
	fid := make(map[string]int32, len(keys))
	ix.feats = make([]featInfo, len(keys))
	for i, k := range keys {
		fid[k] = int32(i)
	}
	idf := func(k string) float64 { return math.Min(math.Log(1+float64(n)/float64(df[k])), 4) }

	ix.vecs = make([]vector, n)
	ix.post = make([][]posting, len(keys))
	for i, m := range raw {
		v := make(vector, 0, len(m))
		var ss float64
		for k, f := range m {
			id, ok := fid[k]
			if !ok {
				continue
			}
			if ix.feats[id].kind == 0 || (f.info.kind == fPerson && roleRank(f.info.role) > roleRank(ix.feats[id].role)) {
				ix.feats[id] = f.info
			}
			w := f.w * idf(k)
			ss += w * w
			v = append(v, feature{id, float32(w)})
		}
		if ss > 0 {
			// Unit length, shortened for titles we know little about: a
			// title tagged only "anime" is not a perfect match for every
			// anime fan.
			l := float32(math.Sqrt(math.Min(1, float64(len(v))/fullFeatures)) / math.Sqrt(ss))
			for j := range v {
				v[j].w *= l
			}
		}
		sort.Slice(v, func(a, b int) bool { return v[a].id < v[b].id })
		ix.vecs[i] = v
		for _, f := range v {
			ix.post[f.id] = append(ix.post[f.id], posting{int32(i), f.w})
		}
	}
	return ix
}

// roleRank orders roles for reasons: "directed by" says more than "with".
func roleRank(role string) int {
	switch role {
	case "director", "creator":
		return 3
	case "writer":
		return 2
	case "actor":
		return 1
	}
	return 0
}

// scoreAgainst adds weight × similarity to scores for every item sharing a
// feature with the sparse query q (feature id → weight).
func (ix *index) scoreAgainst(q map[int32]float32, scores []float32) {
	for f, qw := range q {
		for _, p := range ix.post[f] {
			scores[p.item] += qw * p.w
		}
	}
}

// similarTo scores every item by cosine similarity to item i.
func (ix *index) similarTo(i int32, scores []float32) {
	for _, f := range ix.vecs[i] {
		for _, p := range ix.post[f.id] {
			scores[p.item] += f.w * p.w
		}
	}
}
