package requests

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/requests/fulfil"
)

// min4K is the smallest picture height counted as a 4K copy (some 4K
// encodes are cropped below 2160 lines).
const min4K = 1600

// inLibrary finds an available catalogue item for a request: for a 4K movie
// request, only a copy that is 4K counts. With a viewer, only items that
// person may see count: titles in libraries they cannot open, or above
// their age limit, are not there for them (and their existence is not
// revealed).
func (s *Service) inLibrary(ctx context.Context, r *domain.Request, viewerID string) (string, bool, error) {
	kind := domain.ItemMovie
	if r.MediaType == domain.MediaShow {
		kind = domain.ItemShow
	}
	ms, err := s.Store.Requests().FindInLibrary(ctx, kind, domain.ProviderTMDb, strconv.Itoa(r.TmdbID))
	if err != nil {
		return "", false, err
	}
	for _, m := range ms {
		if !m.Available {
			continue
		}
		if kind == domain.ItemMovie && r.Is4K && m.MaxHeight < min4K {
			continue
		}
		if viewerID != "" {
			vis, err := s.Store.Items().Visible(ctx, viewerID, m.ItemID)
			if err != nil {
				return "", false, err
			}
			if !vis {
				continue
			}
		}
		return m.ItemID, true, nil
	}
	return "", false, nil
}

// episodesHere counts the available episodes of each season of a show.
func (s *Service) episodesHere(ctx context.Context, showID string) (map[int]int, error) {
	eps, err := s.Store.Metadata().ShowEpisodes(ctx, showID)
	if err != nil {
		return nil, err
	}
	out := map[int]int{}
	for _, e := range eps {
		if !e.Available || e.ParentIndexNumber == nil {
			continue
		}
		n := 1
		if e.IndexNumber != nil && e.IndexNumberEnd != nil && *e.IndexNumberEnd > *e.IndexNumber {
			n = *e.IndexNumberEnd - *e.IndexNumber + 1
		}
		out[*e.ParentIndexNumber] += n
	}
	return out, nil
}

// airedCache remembers, per show, how many episodes each season has aired.
type airedCache map[string]map[int]int

// aired returns how many episodes of a season have aired by TMDb's guide;
// -1 when that is not known (no key, TMDb down).
func (s *Service) aired(ctx context.Context, tmdbID, season int, cache airedCache) int {
	key := strconv.Itoa(tmdbID)
	if c, ok := cache[key]; ok {
		if n, ok := c[season]; ok {
			return n
		}
	} else {
		cache[key] = map[int]int{}
	}
	n := -1
	if client, _, err := s.client(ctx); err == nil {
		if sm, err := client.Season(ctx, key, season); err == nil {
			today := time.Now().UTC().Format("2006-01-02")
			n = 0
			for _, e := range sm.Episodes {
				if e.AirDate != "" && e.AirDate <= today {
					n++
				}
			}
		}
	}
	cache[key][season] = n
	return n
}

// seasonState says whether a season is here: every aired episode
// ("available"), some ("partial") or none (""). Without a guide, any
// episode counts as the season being here.
func seasonState(have, aired int) string {
	switch {
	case have == 0:
		return ""
	case aired <= 0 || have >= aired:
		return domain.RequestAvailable
	}
	return domain.RequestPartial
}

// seasonsHere lists the seasons of a requested show that are complete in
// the library, so they are not asked for again.
func (s *Service) seasonsHere(ctx context.Context, r *domain.Request) (map[int]bool, error) {
	out := map[int]bool{}
	item, ok, err := s.inLibrary(ctx, r, r.RequestedBy)
	if err != nil || !ok {
		return out, err
	}
	count, err := s.episodesHere(ctx, item)
	if err != nil {
		return nil, err
	}
	cache := airedCache{}
	for n, have := range count {
		if seasonState(have, s.aired(ctx, r.TmdbID, n, cache)) == domain.RequestAvailable {
			out[n] = true
		}
	}
	return out, nil
}

// CheckAvailability marks open requests whose titles are now in the library
// as available (shows season by season) and tells the requesters. It runs
// after every scan that found something and on a schedule.
func (s *Service) CheckAvailability(ctx context.Context) (int, error) {
	var open []*domain.Request
	for offset := 0; ; offset += 500 {
		page, err := s.Store.Requests().List(ctx, domain.RequestFilter{Status: "open", Limit: 500, Offset: offset})
		if err != nil {
			return 0, err
		}
		open = append(open, page...)
		if len(page) < 500 {
			break
		}
	}
	changed := 0
	cache := airedCache{}
	for _, r := range open {
		if err := ctx.Err(); err != nil {
			return changed, err
		}
		ok, err := s.checkOne(ctx, r, cache)
		if err != nil {
			s.Log.Warn("checking a request against the library", "request", r.ID, "err", err)
			continue
		}
		if ok {
			changed++
		}
	}
	return changed, nil
}

// checkOne updates one request from the library; it reports whether
// anything changed.
func (s *Service) checkOne(ctx context.Context, r *domain.Request, cache airedCache) (bool, error) {
	if !domain.RequestOpen(r.Status) {
		return false, nil
	}
	// Here for the requester: a copy they cannot see does not fulfil it.
	item, ok, err := s.inLibrary(ctx, r, r.RequestedBy)
	if err != nil || !ok {
		return false, err
	}
	now := db.Now()
	link := "/item/" + item
	if r.MediaType == domain.MediaMovie {
		if err := s.Store.Requests().SetStatus(ctx, r.ID, domain.RequestAvailable, item, &now); err != nil {
			return false, err
		}
		r.Status, r.ItemID = domain.RequestAvailable, item
		s.Log.Info("requested title arrived", "request", r.ID, "title", r.Title)
		s.tell(ctx, r.RequestedBy, "request.available", "Now available: "+displayTitle(r), "The title you asked for is here.", link)
		s.publish(r)
		return true, nil
	}

	count, err := s.episodesHere(ctx, item)
	if err != nil {
		return false, err
	}
	var arrived []domain.RequestSeason
	all, some, wanted := true, false, false
	for i, se := range r.Seasons {
		if se.Status == domain.RequestDeclined {
			continue
		}
		wanted = true
		st := seasonState(count[se.Number], s.aired(ctx, r.TmdbID, se.Number, cache))
		switch st {
		case domain.RequestAvailable:
			some = true
			if se.Status != domain.RequestAvailable {
				if err := s.Store.Requests().SetSeasonStatus(ctx, r.ID, se.Number, st); err != nil {
					return false, err
				}
				r.Seasons[i].Status = st
				arrived = append(arrived, se)
			}
		case domain.RequestPartial:
			some, all = true, false
			if se.Status != domain.RequestPartial && se.Status != domain.RequestAvailable {
				if err := s.Store.Requests().SetSeasonStatus(ctx, r.ID, se.Number, st); err != nil {
					return false, err
				}
				r.Seasons[i].Status = st
			}
		default:
			all = false
		}
	}
	next := r.Status
	switch {
	case wanted && all:
		next = domain.RequestAvailable
	case some:
		next = domain.RequestPartial
	}
	changed := len(arrived) > 0
	if next != r.Status || r.ItemID != item {
		var at *time.Time
		if next == domain.RequestAvailable {
			at = &now
		}
		if err := s.Store.Requests().SetStatus(ctx, r.ID, next, item, at); err != nil {
			return false, err
		}
		r.Status, r.ItemID, changed = next, item, true
	}
	if len(arrived) > 0 {
		title := r.Title + ": " + seasonList(arrived) + " now available"
		if next == domain.RequestAvailable {
			title = "Now available: " + displayTitle(r)
		}
		s.tell(ctx, r.RequestedBy, "request.available", title, "", link)
	}
	if changed {
		s.publish(r)
	}
	return changed, nil
}

// SyncFulfilments asks Radarr and Sonarr how the requests they were given
// are getting on, so requesters can see downloads progress.
func (s *Service) SyncFulfilments(ctx context.Context) error {
	var reqs []*domain.Request
	for _, st := range []string{domain.RequestProcessing, domain.RequestPartial} {
		page, err := s.Store.Requests().List(ctx, domain.RequestFilter{Status: st, Limit: 1000})
		if err != nil {
			return err
		}
		reqs = append(reqs, page...)
	}
	targets := map[string]fulfil.Target{}
	var errs []error
	for _, r := range reqs {
		if err := ctx.Err(); err != nil {
			return err
		}
		fs, err := s.Store.Requests().Fulfilments(ctx, r.ID)
		if err != nil {
			return err
		}
		var f *domain.Fulfilment
		for i := len(fs) - 1; i >= 0; i-- {
			if fs[i].State != domain.FulfilFailed {
				f = fs[i]
				break
			}
		}
		if f == nil || f.ExternalRef == "" || f.TargetID == "" {
			continue
		}
		tg, ok := targets[f.TargetID]
		if !ok {
			t, err := s.Store.Requests().GetTarget(ctx, f.TargetID)
			if err == nil && t.Enabled && t.Kind != domain.TargetWebhook {
				if cfg, _, err := s.TargetConfig(t); err == nil {
					tg, _ = fulfil.New(cfg)
				}
			} else if err != nil && !errors.Is(err, db.ErrNotFound) {
				return err
			}
			targets[f.TargetID] = tg
		}
		if tg == nil {
			continue
		}
		st, err := tg.Status(ctx, f.ExternalRef, toFulfil(r))
		now := db.Now()
		f.LastCheckedAt = &now
		if err != nil {
			f.LastError = err.Error()
			errs = append(errs, fmt.Errorf("%s: %w", r.Title, err))
		} else {
			changed := st.State != f.State || st.Detail != f.Detail
			f.State, f.Detail, f.LastError = st.State, st.Detail, ""
			if err := s.Store.Requests().UpdateFulfilment(ctx, f); err != nil {
				return err
			}
			if changed {
				s.publish(r)
			}
			continue
		}
		if err := s.Store.Requests().UpdateFulfilment(ctx, f); err != nil {
			return err
		}
	}
	return errors.Join(errs...)
}
