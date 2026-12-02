package metadata

import (
	"context"
	"sort"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/lang"
)

// wanted lists the languages metadata is kept in besides the server's own
// (server is its two-letter code): the languages users chose, Czech or
// Slovak next to the other, and English.
func (r *Refresher) wanted(ctx context.Context, server string) []string {
	users, err := r.Store.Users().Languages(ctx)
	if err != nil {
		r.Log.Warn("users' languages", "err", err)
	}
	return lang.Wanted(lang.Of(server), users)
}

// keepTranslations picks the translations of the languages kept, in a
// stable order.
func keepTranslations(all map[string]domain.Translation, wanted []string) []domain.Translation {
	var out []domain.Translation
	for _, code := range wanted {
		if t, ok := all[code]; ok {
			t.Language = code
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Language < out[j].Language })
	return out
}

// translateGenres stores TMDb's genre names in every wanted language, matched
// to the genres kept in the server's language by TMDb's genre ids. Genres from
// elsewhere (AniList, NFO files, music) keep their own name where TMDb's list
// in the server's language does not have it.
func (r *Refresher) translateGenres(ctx context.Context) {
	client, s, err := r.Client(ctx)
	if err != nil || client == nil {
		return
	}
	wanted := r.wanted(ctx, s.Language)
	if len(wanted) == 0 {
		return
	}
	own, err := client.Genres(ctx, s.Language)
	if err != nil {
		r.Log.Warn("genre names", "language", s.Language, "err", err)
		return
	}
	for _, code := range wanted {
		names, err := client.Genres(ctx, lang.TMDb(code))
		if err != nil {
			r.Log.Warn("genre names", "language", code, "err", err)
			continue
		}
		m := map[string]string{}
		for id, name := range own {
			if n := names[id]; n != "" && n != name {
				m[name] = n
			}
		}
		err = r.Store.InTx(ctx, func(tx db.Repos) error { return tx.Metadata().SetTagTranslations(ctx, "genre", code, m) })
		if err != nil {
			r.Log.Warn("saving genre names", "language", code, "err", err)
		}
	}
}
