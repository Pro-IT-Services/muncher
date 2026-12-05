package api

import (
	"context"
	"strings"

	"muncher/internal/domain"
	"muncher/internal/lang"
)

// localizer gives one viewer each item's text in their language: their
// language first, then its neighbour (Slovak and Czech stand in for each
// other), then English, and finally the item's own text, which is in the
// server's default language.
type localizer struct {
	chain  []string
	server string
	tr     map[string][]domain.Translation
}

// localizer loads the translations of the given items for a viewer. It is
// nil (and every lookup returns the item's own text) when the viewer reads
// the server's own language.
func (s *server) localizer(ctx context.Context, u *domain.User, ids ...string) *localizer {
	server := s.serverLanguage(ctx)
	code := u.Language
	if code == "" {
		code = server
	}
	if code == server {
		return nil
	}
	var want []string
	for _, id := range ids {
		if id != "" {
			want = append(want, id)
		}
	}
	tr, err := s.Store.Metadata().Translations(ctx, want)
	if err != nil {
		s.Log.Warn("translations", "err", err)
		return nil
	}
	return &localizer{chain: lang.Chain(code), server: server, tr: tr}
}

func (l *localizer) pick(id, own string, field func(domain.Translation) string) string {
	if l == nil || id == "" {
		return own
	}
	for _, code := range l.chain {
		if code == l.server {
			if own != "" {
				return own
			}
			continue
		}
		for _, t := range l.tr[id] {
			if t.Language == code {
				if v := field(t); v != "" {
					return v
				}
			}
		}
	}
	return own
}

func (l *localizer) title(id, own string) string {
	return l.pick(id, own, func(t domain.Translation) string { return t.Title })
}

func (l *localizer) overview(id, own string) string {
	return l.pick(id, own, func(t domain.Translation) string { return t.Overview })
}

func (l *localizer) tagline(id, own string) string {
	return l.pick(id, own, func(t domain.Translation) string { return t.Tagline })
}

// cards turns item cards into JSON with titles in the viewer's language.
func (s *server) cards(ctx context.Context, u *domain.User, cs []*domain.ItemCard) []cardJSON {
	out := s.localCards(ctx, u, cs)
	// Hide spoilers: unwatched episodes keep only their number.
	if p := watchPrefsOf(u); p.HideSpoilers {
		for i, c := range cs {
			if hideSpoiler(p, c.Kind, c.Played) {
				redactCard(&out[i])
			}
		}
	}
	return out
}

func (s *server) localCards(ctx context.Context, u *domain.User, cs []*domain.ItemCard) []cardJSON {
	out := toCards(cs)
	ids := make([]string, 0, 2*len(cs))
	for _, c := range cs {
		ids = append(ids, c.ID, c.ShowID)
	}
	l := s.localizer(ctx, u, ids...)
	if l == nil {
		return out
	}
	for i, c := range cs {
		out[i].Title = l.title(c.ID, out[i].Title)
		out[i].ShowTitle = l.title(c.ShowID, out[i].ShowTitle)
	}
	return out
}

// genreNames gives genres in one viewer's language, with the same fallback as
// item text. Genres are stored (and filtered) by their name in the server's
// language; only what is shown changes.
type genreNames struct {
	chain  []string
	server string
	names  map[string]map[string]string // stored name → language → name
}

// genreNames is nil (every name shown as stored) when the viewer reads the
// server's own language.
func (s *server) genreNames(ctx context.Context, u *domain.User) *genreNames {
	server := s.serverLanguage(ctx)
	code := u.Language
	if code == "" || code == server {
		return nil
	}
	names, err := s.Store.Metadata().TagTranslations(ctx, "genre")
	if err != nil {
		s.Log.Warn("genre names", "err", err)
		return nil
	}
	return &genreNames{chain: lang.Chain(code), server: server, names: names}
}

// name is a stored genre's name for the viewer.
func (g *genreNames) name(stored string) string {
	if g == nil {
		return stored
	}
	for _, code := range g.chain {
		if code == g.server {
			return stored
		}
		if n := g.names[stored][code]; n != "" {
			return n
		}
	}
	return stored
}

// stored finds the stored name of a genre given as the viewer sees it (apps
// filter by the names they were shown); other names are returned as given.
func (g *genreNames) stored(shown string) string {
	if g == nil {
		return shown
	}
	for stored := range g.names {
		if strings.EqualFold(g.name(stored), shown) {
			return stored
		}
	}
	return shown
}
