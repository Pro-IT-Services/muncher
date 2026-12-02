package metadata

import (
	"context"
	"errors"

	"muncher/internal/domain"
)

// addFanart adds fanart.tv artwork to freshly fetched TMDb metadata. When
// fanart.tv cannot be reached the images it gave before are kept, so an
// outage does not strip logos from the library.
func (r *Refresher) addFanart(ctx context.Context, it *domain.Item, m *ItemMeta, s Settings) {
	if m == nil || s.FanartKey == "" {
		return
	}
	f := NewFanart(s.FanartKey, r.Cache)
	var imgs []ImageMeta
	var err error
	switch it.Kind {
	case domain.ItemMovie:
		if id := m.IDs[domain.ProviderTMDb]; id != "" {
			imgs, err = f.MovieImages(ctx, id, s.LanguageCode())
		}
	case domain.ItemShow:
		if id := m.IDs[domain.ProviderTVDB]; id != "" {
			imgs, err = f.ShowImages(ctx, id, s.LanguageCode())
		}
	}
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			r.Log.Warn("fanart.tv artwork", "item", it.ID, "err", err)
		}
		prev, perr := r.Store.Metadata().ItemImages(ctx, it.ID)
		if perr != nil {
			return
		}
		for _, p := range prev {
			if p.Provider == domain.ProviderFanart {
				imgs = append(imgs, ImageMeta{Kind: p.Kind, URL: p.URL, Language: p.Language, Provider: domain.ProviderFanart})
			}
		}
	}
	m.Images = append(m.Images, imgs...)
}

// saveRatings stores what OMDb knows about the item. Failures are logged:
// ratings are a nice extra, never a reason for a refresh to fail.
func (r *Refresher) saveRatings(ctx context.Context, itemID string, s Settings) {
	if s.OMDbKey == "" {
		return
	}
	ids, err := r.Store.Metadata().ExternalIDs(ctx, itemID)
	if err != nil || ids[domain.ProviderIMDb] == "" {
		return
	}
	ratings, err := NewOMDb(s.OMDbKey, r.Cache).Ratings(ctx, ids[domain.ProviderIMDb])
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			r.Log.Warn("OMDb ratings", "item", itemID, "err", err)
		}
		return
	}
	if err := r.Store.Metadata().SetRatings(ctx, itemID, ratings); err != nil {
		r.Log.Warn("saving ratings", "item", itemID, "err", err)
	}
}
