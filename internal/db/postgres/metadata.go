package postgres

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
	"muncher/internal/library/naming"
)

func (x repos) Metadata() db.MetadataRepo  { return metadataRepo(x) }
func (s *Store) Metadata() db.MetadataRepo { return s.rp().Metadata() }

type metadataRepo repos

func (x metadataRepo) UpdateItem(ctx context.Context, it *domain.Item) error {
	id, err := mustID(it.ID)
	if err != nil {
		return err
	}
	if it.LockedFields == "" {
		it.LockedFields = "[]"
	}
	return mapErr(x.q.UpdateItemMetadata(ctx, gen.UpdateItemMetadataParams{
		Title: it.Title, SortTitle: it.SortTitle, OriginalTitle: it.OriginalTitle, Year: i32(it.Year),
		PremiereDate: it.PremiereDate, Overview: it.Overview, Tagline: it.Tagline, ContentRating: it.ContentRating, ContentAge: i32(db.ItemContentAge(it.Kind, it.ContentRating)),
		CommunityRating: it.CommunityRating, Status: it.Status, OriginalLanguage: it.OriginalLanguage,
		RuntimeMs: it.RuntimeMs, LockedFields: it.LockedFields, MatchState: it.MatchState,
		SearchText: it.SearchText, MetadataRefreshedAt: optMs(it.MetadataRefreshedAt),
		UpdatedAt: db.Millis(it.UpdatedAt), ID: id,
	}))
}

func (x metadataRepo) SetSearchText(ctx context.Context, itemID, text string) error {
	id, err := mustID(itemID)
	if err != nil {
		return err
	}
	return mapErr(x.q.SetItemSearchText(ctx, gen.SetItemSearchTextParams{SearchText: text, ID: id}))
}

func (x metadataRepo) ItemsMissingSearchText(ctx context.Context, limit int) ([]*domain.Item, error) {
	rows, err := x.q.ListItemsMissingSearchText(ctx, int32(limit))
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Item, len(rows))
	for i, r := range rows {
		out[i] = &domain.Item{ID: r.ID.String(), Title: r.Title, OriginalTitle: r.OriginalTitle}
	}
	return out, nil
}

func (x metadataRepo) ItemsNeedingRefresh(ctx context.Context, libraryID string, before time.Time, limit int) ([]string, error) {
	lid, err := mustID(libraryID)
	if err != nil {
		return []string{}, nil
	}
	rows, err := x.q.ListItemsNeedingMetadata(ctx, gen.ListItemsNeedingMetadataParams{
		LibraryID: lid, Before: msPtr(before), RowLimit: int32(limit),
	})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.String()
	}
	return out, nil
}

func (x metadataRepo) Children(ctx context.Context, parentID string) ([]*domain.Item, error) {
	pidv, err := mustID(parentID)
	if err != nil {
		return []*domain.Item{}, nil
	}
	rows, err := x.q.ListItemChildrenByKind(ctx, &pidv)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Item, len(rows))
	for i, r := range rows {
		out[i] = toItem(r)
	}
	return out, nil
}

func (x metadataRepo) ShowEpisodes(ctx context.Context, showID string) ([]*domain.Item, error) {
	sid, err := mustID(showID)
	if err != nil {
		return []*domain.Item{}, nil
	}
	rows, err := x.q.ListShowEpisodes(ctx, &sid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Item, len(rows))
	for i, r := range rows {
		out[i] = toItem(r)
	}
	return out, nil
}

// ── external ids ─────────────────────────────────────────────────────────

func (x metadataRepo) SetExternalIDs(ctx context.Context, itemID string, ids map[string]string) error {
	iid, err := mustID(itemID)
	if err != nil {
		return err
	}
	if err := x.q.DeleteExternalIDs(ctx, iid); err != nil {
		return mapErr(err)
	}
	for p, v := range ids {
		if v == "" {
			continue
		}
		if err := x.q.UpsertExternalID(ctx, gen.UpsertExternalIDParams{ItemID: iid, Provider: p, ExternalID: v}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) ExternalIDs(ctx context.Context, itemID string) (map[string]string, error) {
	out := map[string]string{}
	iid, err := mustID(itemID)
	if err != nil {
		return out, nil
	}
	rows, err := x.q.ListExternalIDs(ctx, iid)
	if err != nil {
		return nil, mapErr(err)
	}
	for _, r := range rows {
		out[r.Provider] = r.ExternalID
	}
	return out, nil
}

func (x metadataRepo) FindByExternalID(ctx context.Context, libraryID string, kind domain.ItemKind, provider, id, exclude string) (string, error) {
	lid, err := mustID(libraryID)
	if err != nil {
		return "", err
	}
	ex, _ := pid(exclude)
	found, err := x.q.FindItemByExternalID(ctx, gen.FindItemByExternalIDParams{
		LibraryID: lid, Kind: string(kind), Provider: provider, ExternalID: id, ExcludeID: ex,
	})
	if err != nil {
		return "", mapErr(err)
	}
	return found.String(), nil
}

// ── people ───────────────────────────────────────────────────────────────

func toPerson(p gen.Person) *domain.Person {
	return &domain.Person{
		ID: p.ID.String(), Name: p.Name, TmdbID: deref(p.TmdbID), ImdbID: p.ImdbID, Birthday: p.Birthday,
		Biography: p.Biography, CreatedAt: db.FromMillis(p.CreatedAt), UpdatedAt: db.FromMillis(p.UpdatedAt),
	}
}

func (x metadataRepo) UpsertPerson(ctx context.Context, p *domain.Person) (*domain.Person, error) {
	now := db.Millis(db.Now())
	var existing gen.Person
	var err error
	if p.TmdbID != "" {
		existing, err = x.q.GetPersonByTmdb(ctx, &p.TmdbID)
	} else {
		existing, err = x.q.GetPersonByNameNoTmdb(ctx, naming.Fold(p.Name))
	}
	switch {
	case err == nil:
		cur := toPerson(existing)
		if p.Name != "" {
			cur.Name = p.Name
		}
		if p.ImdbID != "" {
			cur.ImdbID = p.ImdbID
		}
		if p.Birthday != "" {
			cur.Birthday = p.Birthday
		}
		if p.Biography != "" {
			cur.Biography = p.Biography
		}
		err = x.q.UpdatePerson(ctx, gen.UpdatePersonParams{
			Name: cur.Name, NameNorm: naming.Fold(cur.Name), ImdbID: cur.ImdbID, Birthday: cur.Birthday,
			Biography: cur.Biography, UpdatedAt: now, ID: existing.ID,
		})
		return cur, mapErr(err)
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, mapErr(err)
	}
	out := *p
	id := uuid.Must(uuid.NewV7())
	out.ID = id.String()
	err = x.q.InsertPerson(ctx, gen.InsertPersonParams{
		ID: id, Name: p.Name, NameNorm: naming.Fold(p.Name), TmdbID: optStr(p.TmdbID), ImdbID: p.ImdbID,
		Birthday: p.Birthday, Biography: p.Biography, CreatedAt: now, UpdatedAt: now,
	})
	return &out, mapErr(err)
}

func (x metadataRepo) GetPerson(ctx context.Context, id string) (*domain.Person, error) {
	pidv, err := mustID(id)
	if err != nil {
		return nil, err
	}
	p, err := x.q.GetPerson(ctx, pidv)
	if err != nil {
		return nil, mapErr(err)
	}
	return toPerson(p), nil
}

func (x metadataRepo) SetItemCredits(ctx context.Context, itemID string, credits []domain.Credit) error {
	iid, err := mustID(itemID)
	if err != nil {
		return err
	}
	if err := x.q.DeleteItemPeople(ctx, iid); err != nil {
		return mapErr(err)
	}
	for _, c := range credits {
		pidv, err := mustID(c.PersonID)
		if err != nil {
			return err
		}
		err = x.q.InsertItemPerson(ctx, gen.InsertItemPersonParams{
			ItemID: iid, PersonID: pidv, Role: c.Role, Character: c.Character, SortOrder: int32(c.Order),
		})
		if err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) ItemCredits(ctx context.Context, itemID string) ([]domain.Credit, error) {
	iid, err := mustID(itemID)
	if err != nil {
		return []domain.Credit{}, nil
	}
	rows, err := x.q.ListItemPeople(ctx, iid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.Credit, len(rows))
	for i, r := range rows {
		out[i] = domain.Credit{PersonID: r.ID.String(), Name: r.Name, Role: r.Role, Character: r.Character, Order: int(r.SortOrder), ImageID: r.ImageID}
	}
	return out, nil
}

func (x metadataRepo) DeleteOrphanPeople(ctx context.Context) (int64, error) {
	n, err := x.q.DeleteOrphanPeople(ctx)
	return n, mapErr(err)
}

func (x metadataRepo) SearchPeople(ctx context.Context, userID, query string, limit int) ([]domain.PersonHit, error) {
	uid, ok := pid(userID)
	if !ok {
		return []domain.PersonHit{}, nil
	}
	q := naming.Fold(query)
	if q == "" {
		return []domain.PersonHit{}, nil
	}
	q = strings.NewReplacer("%", "", "_", "").Replace(q)
	rows, err := x.q.SearchPeople(ctx, gen.SearchPeopleParams{Pattern: "%" + q + "%", RowLimit: int32(limit), UserID: uid})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.PersonHit, len(rows))
	for i, r := range rows {
		out[i] = domain.PersonHit{ID: r.ID.String(), Name: r.Name, ImageID: r.ImageID, Credits: r.Credits}
	}
	return out, nil
}

func (x metadataRepo) PersonCards(ctx context.Context, userID, personID string) ([]*domain.ItemCard, error) {
	pidv, err := mustID(personID)
	if err != nil {
		return []*domain.ItemCard{}, nil
	}
	uid, _ := pid(userID)
	rows, err := x.q.ListPersonCards(ctx, gen.ListPersonCardsParams{UserID: uid, PersonID: pidv})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.ItemCard, len(rows))
	for i, r := range rows {
		out[i] = cardRow{r.ID, r.Kind, r.Title, r.SortTitle, r.Year, r.IndexNumber, r.ParentIndexNumber,
			r.RuntimeMs, r.AddedAt, r.ShowID, r.Played, r.PositionMs, r.EpisodeCount, r.UnplayedCount,
			r.PosterID, r.BackdropID}.card()
	}
	return out, nil
}

// ── tags ─────────────────────────────────────────────────────────────────

func (x metadataRepo) SetItemTags(ctx context.Context, itemID, kind string, names []string) error {
	iid, err := mustID(itemID)
	if err != nil {
		return err
	}
	if err := x.q.DeleteItemTagsOfKind(ctx, gen.DeleteItemTagsOfKindParams{ItemID: iid, Kind: kind}); err != nil {
		return mapErr(err)
	}
	for _, name := range names {
		name = strings.TrimSpace(name)
		norm := naming.Fold(name)
		if norm == "" {
			continue
		}
		t, err := x.q.GetTag(ctx, gen.GetTagParams{Kind: kind, NameNorm: norm})
		if errors.Is(err, pgx.ErrNoRows) {
			t = gen.Tag{ID: uuid.Must(uuid.NewV7()), Kind: kind, Name: name, NameNorm: norm}
			err = x.q.InsertTag(ctx, gen.InsertTagParams{ID: t.ID, Kind: kind, Name: name, NameNorm: norm})
		}
		if err != nil {
			return mapErr(err)
		}
		if err := x.q.InsertItemTag(ctx, gen.InsertItemTagParams{ItemID: iid, TagID: t.ID}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) ItemTags(ctx context.Context, itemID string) ([]domain.Tag, error) {
	iid, err := mustID(itemID)
	if err != nil {
		return []domain.Tag{}, nil
	}
	rows, err := x.q.ListItemTags(ctx, iid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.Tag, len(rows))
	for i, r := range rows {
		out[i] = domain.Tag{Kind: r.Kind, Name: r.Name}
	}
	return out, nil
}

func (x metadataRepo) LibraryGenres(ctx context.Context, userID, libraryID string) ([]domain.GenreCount, error) {
	uid, ok := pid(userID)
	if !ok {
		return []domain.GenreCount{}, nil
	}
	lid, err := mustID(libraryID)
	if err != nil {
		return []domain.GenreCount{}, nil
	}
	rows, err := x.q.ListLibraryGenres(ctx, gen.ListLibraryGenresParams{LibraryID: lid, UserID: uid})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.GenreCount, len(rows))
	for i, r := range rows {
		out[i] = domain.GenreCount{Name: r.Name, Items: r.Items}
	}
	return out, nil
}

// ── collections ──────────────────────────────────────────────────────────

func toCollection(c gen.Collection) *domain.Collection {
	return &domain.Collection{
		ID: c.ID.String(), LibraryID: c.LibraryID.String(), Title: c.Title, SortTitle: c.SortTitle,
		Overview: c.Overview, TmdbID: c.TmdbID, CreatedAt: db.FromMillis(c.CreatedAt), UpdatedAt: db.FromMillis(c.UpdatedAt),
	}
}

func (x metadataRepo) UpsertCollection(ctx context.Context, c *domain.Collection) (*domain.Collection, error) {
	lid, err := mustID(c.LibraryID)
	if err != nil {
		return nil, err
	}
	now := db.Millis(db.Now())
	sortTitle := naming.SortTitle(c.Title)
	existing, err := x.q.GetCollectionByTmdb(ctx, gen.GetCollectionByTmdbParams{LibraryID: lid, TmdbID: c.TmdbID})
	switch {
	case err == nil:
		err = x.q.UpdateCollection(ctx, gen.UpdateCollectionParams{Title: c.Title, SortTitle: sortTitle, Overview: c.Overview, UpdatedAt: now, ID: existing.ID})
		if err != nil {
			return nil, mapErr(err)
		}
		out := toCollection(existing)
		out.Title, out.SortTitle, out.Overview = c.Title, sortTitle, c.Overview
		return out, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, mapErr(err)
	}
	id := uuid.Must(uuid.NewV7())
	out := *c
	out.ID, out.SortTitle = id.String(), sortTitle
	err = x.q.InsertCollection(ctx, gen.InsertCollectionParams{
		ID: id, LibraryID: lid, Title: c.Title, SortTitle: sortTitle, Overview: c.Overview, TmdbID: c.TmdbID,
		CreatedAt: now, UpdatedAt: now,
	})
	return &out, mapErr(err)
}

func (x metadataRepo) GetCollection(ctx context.Context, id string) (*domain.Collection, error) {
	cid, err := mustID(id)
	if err != nil {
		return nil, err
	}
	c, err := x.q.GetCollection(ctx, cid)
	if err != nil {
		return nil, mapErr(err)
	}
	return toCollection(c), nil
}

func (x metadataRepo) SetItemCollections(ctx context.Context, itemID string, collectionIDs []string) error {
	iid, err := mustID(itemID)
	if err != nil {
		return err
	}
	if err := x.q.DeleteItemCollections(ctx, iid); err != nil {
		return mapErr(err)
	}
	for _, c := range collectionIDs {
		cid, err := mustID(c)
		if err != nil {
			return err
		}
		if err := x.q.InsertCollectionItem(ctx, gen.InsertCollectionItemParams{CollectionID: cid, ItemID: iid}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) ItemCollections(ctx context.Context, itemID string) ([]*domain.Collection, error) {
	iid, err := mustID(itemID)
	if err != nil {
		return []*domain.Collection{}, nil
	}
	rows, err := x.q.ListItemCollections(ctx, iid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Collection, len(rows))
	for i, r := range rows {
		out[i] = toCollection(r)
	}
	return out, nil
}

func (x metadataRepo) CollectionCards(ctx context.Context, userID, collectionID string) ([]*domain.ItemCard, error) {
	cid, err := mustID(collectionID)
	if err != nil {
		return []*domain.ItemCard{}, nil
	}
	uid, _ := pid(userID)
	rows, err := x.q.ListCollectionCards(ctx, gen.ListCollectionCardsParams{UserID: uid, CollectionID: cid})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.ItemCard, len(rows))
	for i, r := range rows {
		out[i] = cardRow{r.ID, r.Kind, r.Title, r.SortTitle, r.Year, r.IndexNumber, r.ParentIndexNumber,
			r.RuntimeMs, r.AddedAt, r.ShowID, r.Played, r.PositionMs, r.EpisodeCount, r.UnplayedCount,
			r.PosterID, r.BackdropID}.card()
	}
	return out, nil
}

func (x metadataRepo) DeleteEmptyCollections(ctx context.Context) (int64, error) {
	n, err := x.q.DeleteEmptyCollections(ctx)
	return n, mapErr(err)
}

// ── images ───────────────────────────────────────────────────────────────

func toImage(m gen.Image) *domain.Image {
	return &domain.Image{
		ID: m.ID.String(), ItemID: idStr(m.ItemID), PersonID: idStr(m.PersonID), CollectionID: idStr(m.CollectionID),
		Kind: m.Kind, Source: m.Source, URL: m.Url, Path: m.Path, Provider: m.Provider, Language: m.Language,
		Width: fromI32(m.Width), Height: fromI32(m.Height), Selected: m.IsSelected, SortOrder: int(m.SortOrder),
		CreatedAt: db.FromMillis(m.CreatedAt),
	}
}

func (x metadataRepo) insertImages(ctx context.Context, item, person, collection *uuid.UUID, images []*domain.Image) error {
	now := db.Millis(db.Now())
	for _, m := range images {
		if m.ID == "" {
			m.ID = db.NewID()
		}
		id, err := mustID(m.ID)
		if err != nil {
			return err
		}
		err = x.q.InsertImage(ctx, gen.InsertImageParams{
			ID: id, ItemID: item, PersonID: person, CollectionID: collection, Kind: m.Kind, Source: m.Source,
			Url: m.URL, Path: m.Path, Provider: m.Provider, Language: m.Language, Width: i32(m.Width),
			Height: i32(m.Height), IsSelected: m.Selected, SortOrder: int32(m.SortOrder), CreatedAt: now,
		})
		if err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) ReplaceItemImages(ctx context.Context, itemID, provider string, images []*domain.Image) error {
	iid, err := mustID(itemID)
	if err != nil {
		return err
	}
	if err := x.q.DeleteItemImagesByProvider(ctx, gen.DeleteItemImagesByProviderParams{ItemID: &iid, Provider: provider}); err != nil {
		return mapErr(err)
	}
	return x.insertImages(ctx, &iid, nil, nil, images)
}

func (x metadataRepo) ReplacePersonImages(ctx context.Context, personID string, images []*domain.Image) error {
	pidv, err := mustID(personID)
	if err != nil {
		return err
	}
	if err := x.q.DeletePersonImages(ctx, &pidv); err != nil {
		return mapErr(err)
	}
	return x.insertImages(ctx, nil, &pidv, nil, images)
}

func (x metadataRepo) ReplaceCollectionImages(ctx context.Context, collectionID string, images []*domain.Image) error {
	cid, err := mustID(collectionID)
	if err != nil {
		return err
	}
	if err := x.q.DeleteCollectionImages(ctx, &cid); err != nil {
		return mapErr(err)
	}
	return x.insertImages(ctx, nil, nil, &cid, images)
}

func (x metadataRepo) GetImage(ctx context.Context, id string) (*domain.Image, error) {
	iid, err := mustID(id)
	if err != nil {
		return nil, err
	}
	m, err := x.q.GetImage(ctx, iid)
	if err != nil {
		return nil, mapErr(err)
	}
	return toImage(m), nil
}

func (x metadataRepo) ItemImages(ctx context.Context, itemID string) ([]*domain.Image, error) {
	iid, err := mustID(itemID)
	if err != nil {
		return []*domain.Image{}, nil
	}
	rows, err := x.q.ListItemImages(ctx, &iid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Image, len(rows))
	for i, r := range rows {
		out[i] = toImage(r)
	}
	return out, nil
}

func (x metadataRepo) PersonImages(ctx context.Context, personID string) ([]*domain.Image, error) {
	id, err := mustID(personID)
	if err != nil {
		return []*domain.Image{}, nil
	}
	rows, err := x.q.ListPersonImages(ctx, &id)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Image, len(rows))
	for i, r := range rows {
		out[i] = toImage(r)
	}
	return out, nil
}

func (x metadataRepo) CollectionImages(ctx context.Context, collectionID string) ([]*domain.Image, error) {
	id, err := mustID(collectionID)
	if err != nil {
		return []*domain.Image{}, nil
	}
	rows, err := x.q.ListCollectionImages(ctx, &id)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Image, len(rows))
	for i, r := range rows {
		out[i] = toImage(r)
	}
	return out, nil
}

func (x metadataRepo) SelectImage(ctx context.Context, itemID, kind, imageID string) error {
	u, err := ids(itemID, imageID)
	if err != nil {
		return err
	}
	if err := x.q.ClearSelectedImages(ctx, gen.ClearSelectedImagesParams{ItemID: &u[0], Kind: kind}); err != nil {
		return mapErr(err)
	}
	return mapErr(x.q.SelectImage(ctx, u[1]))
}

func (x metadataRepo) SetImagePath(ctx context.Context, id, path string) error {
	iid, err := mustID(id)
	if err != nil {
		return err
	}
	return mapErr(x.q.SetImagePath(ctx, gen.SetImagePathParams{Path: path, ID: iid}))
}

// ── search ───────────────────────────────────────────────────────────────

// tsQuery turns user input into a prefix query: every word must start a
// word in the title ("bla run" finds "Blade Runner").
func tsQuery(q string) string {
	words := strings.Fields(naming.Fold(q))
	for i, w := range words {
		words[i] = w + ":*"
	}
	return strings.Join(words, " & ")
}

func (x metadataRepo) Search(ctx context.Context, userID, query string, limit int) ([]*domain.ItemCard, error) {
	return x.search(ctx, userID, nil, query, limit)
}

func (x metadataRepo) SearchLibrary(ctx context.Context, userID, libraryID, query string, limit int) ([]*domain.ItemCard, error) {
	lib, ok := pid(libraryID)
	if !ok {
		return []*domain.ItemCard{}, nil
	}
	return x.search(ctx, userID, &lib, query, limit)
}

// search finds titles in every library, or in one library's own titles.
func (x metadataRepo) search(ctx context.Context, userID string, library *uuid.UUID, query string, limit int) ([]*domain.ItemCard, error) {
	tq := tsQuery(query)
	if tq == "" {
		return []*domain.ItemCard{}, nil
	}
	uid, _ := pid(userID)
	rows, err := x.raw.Query(ctx, `
		SELECT i.id FROM items i
		WHERE i.available AND i.kind IN ('movie', 'show', 'episode', 'artist', 'album', 'track', 'audiobook', 'book', 'photoalbum', 'homevideo')
		  AND to_tsvector('simple', i.search_text) @@ to_tsquery('simple', $1)
		  -- Only what the viewer may see takes part in the ranking and the limit.
		  AND EXISTS (SELECT 1 FROM users v WHERE v.id = $3
		        AND (v.role IN ('owner', 'admin') OR (
		             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
		                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
		             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
		                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))
		  AND ($4::uuid IS NULL OR (i.library_id = $4 AND i.kind NOT IN ('episode', 'track')))
		ORDER BY CASE i.kind WHEN 'episode' THEN 1 WHEN 'track' THEN 1 ELSE 0 END,
		         ts_rank(to_tsvector('simple', i.search_text), to_tsquery('simple', $1)) DESC, i.sort_title
		LIMIT $2`, tq, limit, uid, library)
	if err != nil {
		return nil, mapErr(err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, mapErr(err)
	}
	if len(found) == 0 {
		return []*domain.ItemCard{}, nil
	}
	cards, err := x.q.ListCardsByIDs(ctx, gen.ListCardsByIDsParams{UserID: uid, Ids: found})
	if err != nil {
		return nil, mapErr(err)
	}
	rank := make(map[string]int, len(found))
	for i, id := range found {
		rank[id.String()] = i
	}
	out := make([]*domain.ItemCard, len(cards))
	for i, r := range cards {
		out[i] = cardRow{r.ID, r.Kind, r.Title, r.SortTitle, r.Year, r.IndexNumber, r.ParentIndexNumber,
			r.RuntimeMs, r.AddedAt, r.ShowID, r.Played, r.PositionMs, r.EpisodeCount, r.UnplayedCount,
			r.PosterID, r.BackdropID}.card()
	}
	sort.Slice(out, func(a, b int) bool { return rank[out[a].ID] < rank[out[b].ID] })
	return out, nil
}

func (x metadataRepo) MoveVersions(ctx context.Context, fromItemID, toItemID string) error {
	u, err := ids(fromItemID, toItemID)
	if err != nil {
		return err
	}
	return mapErr(x.q.MoveVersions(ctx, gen.MoveVersionsParams{ToItemID: u[1], FromItemID: u[0]}))
}

func (x metadataRepo) SetTranslations(ctx context.Context, itemID string, ts []domain.Translation) error {
	id, err := mustID(itemID)
	if err != nil {
		return err
	}
	if err := x.q.DeleteItemTranslations(ctx, id); err != nil {
		return mapErr(err)
	}
	for _, t := range ts {
		err := x.q.InsertItemTranslation(ctx, gen.InsertItemTranslationParams{ItemID: id, Language: t.Language,
			Title: t.Title, Overview: t.Overview, Tagline: t.Tagline})
		if err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) Translations(ctx context.Context, itemIDs []string) (map[string][]domain.Translation, error) {
	out := map[string][]domain.Translation{}
	var ids []uuid.UUID
	for _, s := range itemIDs {
		if u, ok := pid(s); ok {
			ids = append(ids, u)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := x.q.ListItemTranslations(ctx, ids)
	if err != nil {
		return nil, mapErr(err)
	}
	for _, t := range rows {
		id := t.ItemID.String()
		out[id] = append(out[id], domain.Translation{Language: t.Language, Title: t.Title, Overview: t.Overview, Tagline: t.Tagline})
	}
	return out, nil
}

func (x metadataRepo) SetTagTranslations(ctx context.Context, kind, language string, names map[string]string) error {
	if err := x.q.DeleteTagTranslations(ctx, gen.DeleteTagTranslationsParams{Language: language, Kind: kind}); err != nil {
		return mapErr(err)
	}
	for tag, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		err := x.q.InsertTagTranslation(ctx, gen.InsertTagTranslationParams{Language: language, Name: name, Kind: kind,
			NameNorm: naming.Fold(tag)})
		if err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) TagTranslations(ctx context.Context, kind string) (map[string]map[string]string, error) {
	rows, err := x.q.ListTagTranslations(ctx, kind)
	if err != nil {
		return nil, mapErr(err)
	}
	out := map[string]map[string]string{}
	for _, t := range rows {
		if out[t.TagName] == nil {
			out[t.TagName] = map[string]string{}
		}
		out[t.TagName][t.Language] = t.Name
	}
	return out, nil
}
