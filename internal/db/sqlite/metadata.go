package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
	"muncher/internal/library/naming"
)

func (x repos) Metadata() db.MetadataRepo  { return metadataRepo(x) }
func (s *Store) Metadata() db.MetadataRepo { return s.rp().Metadata() }

type metadataRepo repos

func (x metadataRepo) UpdateItem(ctx context.Context, it *domain.Item) error {
	if it.LockedFields == "" {
		it.LockedFields = "[]"
	}
	return mapErr(x.w.UpdateItemMetadata(ctx, gen.UpdateItemMetadataParams{
		Title: it.Title, SortTitle: it.SortTitle, OriginalTitle: it.OriginalTitle, Year: nint(it.Year),
		PremiereDate: it.PremiereDate, Overview: it.Overview, Tagline: it.Tagline, ContentRating: it.ContentRating,
		ContentAge:      nint(db.ItemContentAge(it.Kind, it.ContentRating)),
		CommunityRating: nfloat(it.CommunityRating), Status: it.Status, OriginalLanguage: it.OriginalLanguage,
		RuntimeMs: nint64(it.RuntimeMs), LockedFields: it.LockedFields, MatchState: it.MatchState,
		SearchText: it.SearchText, MetadataRefreshedAt: nms(it.MetadataRefreshedAt),
		UpdatedAt: db.Millis(it.UpdatedAt), ID: it.ID,
	}))
}

func (x metadataRepo) SetSearchText(ctx context.Context, itemID, text string) error {
	return mapErr(x.w.SetItemSearchText(ctx, gen.SetItemSearchTextParams{SearchText: text, ID: itemID}))
}

func (x metadataRepo) ItemsMissingSearchText(ctx context.Context, limit int) ([]*domain.Item, error) {
	rows, err := x.r.ListItemsMissingSearchText(ctx, int64(limit))
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Item, len(rows))
	for i, r := range rows {
		out[i] = &domain.Item{ID: r.ID, Title: r.Title, OriginalTitle: r.OriginalTitle}
	}
	return out, nil
}

func (x metadataRepo) ItemsNeedingRefresh(ctx context.Context, libraryID string, before time.Time, limit int) ([]string, error) {
	ids, err := x.r.ListItemsNeedingMetadata(ctx, gen.ListItemsNeedingMetadataParams{
		LibraryID: libraryID, Before: ms(before), RowLimit: int64(limit),
	})
	return ids, mapErr(err)
}

func (x metadataRepo) Children(ctx context.Context, parentID string) ([]*domain.Item, error) {
	rows, err := x.r.ListItemChildrenByKind(ctx, nstr(parentID))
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
	rows, err := x.r.ListShowEpisodes(ctx, nstr(showID))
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
	if err := x.w.DeleteExternalIDs(ctx, itemID); err != nil {
		return mapErr(err)
	}
	for p, v := range ids {
		if v == "" {
			continue
		}
		if err := x.w.UpsertExternalID(ctx, gen.UpsertExternalIDParams{ItemID: itemID, Provider: p, ExternalID: v}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) ExternalIDs(ctx context.Context, itemID string) (map[string]string, error) {
	rows, err := x.r.ListExternalIDs(ctx, itemID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := map[string]string{}
	for _, r := range rows {
		out[r.Provider] = r.ExternalID
	}
	return out, nil
}

func (x metadataRepo) FindByExternalID(ctx context.Context, libraryID string, kind domain.ItemKind, provider, id, exclude string) (string, error) {
	found, err := x.r.FindItemByExternalID(ctx, gen.FindItemByExternalIDParams{
		LibraryID: libraryID, Kind: string(kind), Provider: provider, ExternalID: id, ExcludeID: exclude,
	})
	return found, mapErr(err)
}

// ── people ───────────────────────────────────────────────────────────────

func toPerson(p gen.Person) *domain.Person {
	return &domain.Person{
		ID: p.ID, Name: p.Name, TmdbID: p.TmdbID.String, ImdbID: p.ImdbID, Birthday: p.Birthday,
		Biography: p.Biography, CreatedAt: db.FromMillis(p.CreatedAt), UpdatedAt: db.FromMillis(p.UpdatedAt),
	}
}

func (x metadataRepo) UpsertPerson(ctx context.Context, p *domain.Person) (*domain.Person, error) {
	now := db.Millis(db.Now())
	var existing gen.Person
	var err error
	if p.TmdbID != "" {
		existing, err = x.w.GetPersonByTmdb(ctx, nstr(p.TmdbID))
	} else {
		existing, err = x.w.GetPersonByNameNoTmdb(ctx, naming.Fold(p.Name))
	}
	switch {
	case err == nil:
		cur := toPerson(existing)
		// Keep what we know; take new details when supplied.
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
		err = x.w.UpdatePerson(ctx, gen.UpdatePersonParams{
			Name: cur.Name, NameNorm: naming.Fold(cur.Name), ImdbID: cur.ImdbID, Birthday: cur.Birthday,
			Biography: cur.Biography, UpdatedAt: now, ID: cur.ID,
		})
		return cur, mapErr(err)
	case !errors.Is(err, sql.ErrNoRows):
		return nil, mapErr(err)
	}
	out := *p
	out.ID = db.NewID()
	err = x.w.InsertPerson(ctx, gen.InsertPersonParams{
		ID: out.ID, Name: p.Name, NameNorm: naming.Fold(p.Name), TmdbID: nstr(p.TmdbID), ImdbID: p.ImdbID,
		Birthday: p.Birthday, Biography: p.Biography, CreatedAt: now, UpdatedAt: now,
	})
	return &out, mapErr(err)
}

func (x metadataRepo) GetPerson(ctx context.Context, id string) (*domain.Person, error) {
	p, err := x.r.GetPerson(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return toPerson(p), nil
}

func (x metadataRepo) SetItemCredits(ctx context.Context, itemID string, credits []domain.Credit) error {
	if err := x.w.DeleteItemPeople(ctx, itemID); err != nil {
		return mapErr(err)
	}
	for _, c := range credits {
		err := x.w.InsertItemPerson(ctx, gen.InsertItemPersonParams{
			ItemID: itemID, PersonID: c.PersonID, Role: c.Role, Character: c.Character, SortOrder: int64(c.Order),
		})
		if err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) ItemCredits(ctx context.Context, itemID string) ([]domain.Credit, error) {
	rows, err := x.r.ListItemPeople(ctx, itemID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.Credit, len(rows))
	for i, r := range rows {
		out[i] = domain.Credit{PersonID: r.ID, Name: r.Name, Role: r.Role, Character: r.Character, Order: int(r.SortOrder), ImageID: r.ImageID}
	}
	return out, nil
}

func (x metadataRepo) DeleteOrphanPeople(ctx context.Context) (int64, error) {
	n, err := x.w.DeleteOrphanPeople(ctx)
	return n, mapErr(err)
}

func (x metadataRepo) SearchPeople(ctx context.Context, userID, query string, limit int) ([]domain.PersonHit, error) {
	q := naming.Fold(query)
	if q == "" {
		return []domain.PersonHit{}, nil
	}
	rows, err := x.r.SearchPeople(ctx, gen.SearchPeopleParams{Pattern: "%" + likeEscape(q) + "%", RowLimit: int64(limit), UserID: userID})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.PersonHit, len(rows))
	for i, r := range rows {
		out[i] = domain.PersonHit{ID: r.ID, Name: r.Name, ImageID: r.ImageID, Credits: r.Credits}
	}
	return out, nil
}

// likeEscape neutralises LIKE wildcards (folded text has none, but be safe).
func likeEscape(s string) string {
	return strings.NewReplacer("%", "", "_", "").Replace(s)
}

func (x metadataRepo) PersonCards(ctx context.Context, userID, personID string) ([]*domain.ItemCard, error) {
	rows, err := x.r.ListPersonCards(ctx, gen.ListPersonCardsParams{UserID: userID, PersonID: personID})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.ItemCard, len(rows))
	for i, r := range rows {
		out[i] = cardRow{r.ID, r.Kind, r.Title, r.SortTitle, r.Year, r.RuntimeMs, r.IndexNumber,
			r.ParentIndexNumber, r.AddedAt, r.ShowID, r.Played, r.PositionMs, r.EpisodeCount, r.UnplayedCount,
			r.PosterID, r.BackdropID}.card()
	}
	return out, nil
}

// ── tags ─────────────────────────────────────────────────────────────────

func (x metadataRepo) SetItemTags(ctx context.Context, itemID, kind string, names []string) error {
	if err := x.w.DeleteItemTagsOfKind(ctx, gen.DeleteItemTagsOfKindParams{ItemID: itemID, Kind: kind}); err != nil {
		return mapErr(err)
	}
	for _, name := range names {
		name = strings.TrimSpace(name)
		norm := naming.Fold(name)
		if norm == "" {
			continue
		}
		t, err := x.w.GetTag(ctx, gen.GetTagParams{Kind: kind, NameNorm: norm})
		if errors.Is(err, sql.ErrNoRows) {
			t = gen.Tag{ID: db.NewID(), Kind: kind, Name: name, NameNorm: norm}
			err = x.w.InsertTag(ctx, gen.InsertTagParams{ID: t.ID, Kind: kind, Name: name, NameNorm: norm})
		}
		if err != nil {
			return mapErr(err)
		}
		if err := x.w.InsertItemTag(ctx, gen.InsertItemTagParams{ItemID: itemID, TagID: t.ID}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) ItemTags(ctx context.Context, itemID string) ([]domain.Tag, error) {
	rows, err := x.r.ListItemTags(ctx, itemID)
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
	rows, err := x.r.ListLibraryGenres(ctx, gen.ListLibraryGenresParams{LibraryID: libraryID, UserID: userID})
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
		ID: c.ID, LibraryID: c.LibraryID, Title: c.Title, SortTitle: c.SortTitle, Overview: c.Overview,
		TmdbID: c.TmdbID, CreatedAt: db.FromMillis(c.CreatedAt), UpdatedAt: db.FromMillis(c.UpdatedAt),
	}
}

func (x metadataRepo) UpsertCollection(ctx context.Context, c *domain.Collection) (*domain.Collection, error) {
	now := db.Millis(db.Now())
	sortTitle := naming.SortTitle(c.Title)
	existing, err := x.w.GetCollectionByTmdb(ctx, gen.GetCollectionByTmdbParams{LibraryID: c.LibraryID, TmdbID: c.TmdbID})
	switch {
	case err == nil:
		err = x.w.UpdateCollection(ctx, gen.UpdateCollectionParams{Title: c.Title, SortTitle: sortTitle, Overview: c.Overview, UpdatedAt: now, ID: existing.ID})
		if err != nil {
			return nil, mapErr(err)
		}
		out := toCollection(existing)
		out.Title, out.SortTitle, out.Overview = c.Title, sortTitle, c.Overview
		return out, nil
	case !errors.Is(err, sql.ErrNoRows):
		return nil, mapErr(err)
	}
	out := *c
	out.ID, out.SortTitle = db.NewID(), sortTitle
	err = x.w.InsertCollection(ctx, gen.InsertCollectionParams{
		ID: out.ID, LibraryID: c.LibraryID, Title: c.Title, SortTitle: sortTitle, Overview: c.Overview,
		TmdbID: c.TmdbID, CreatedAt: now, UpdatedAt: now,
	})
	return &out, mapErr(err)
}

func (x metadataRepo) GetCollection(ctx context.Context, id string) (*domain.Collection, error) {
	c, err := x.r.GetCollection(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return toCollection(c), nil
}

func (x metadataRepo) SetItemCollections(ctx context.Context, itemID string, ids []string) error {
	if err := x.w.DeleteItemCollections(ctx, itemID); err != nil {
		return mapErr(err)
	}
	for _, id := range ids {
		if err := x.w.InsertCollectionItem(ctx, gen.InsertCollectionItemParams{CollectionID: id, ItemID: itemID}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) ItemCollections(ctx context.Context, itemID string) ([]*domain.Collection, error) {
	rows, err := x.r.ListItemCollections(ctx, itemID)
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
	rows, err := x.r.ListCollectionCards(ctx, gen.ListCollectionCardsParams{UserID: userID, CollectionID: collectionID})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.ItemCard, len(rows))
	for i, r := range rows {
		out[i] = cardRow{r.ID, r.Kind, r.Title, r.SortTitle, r.Year, r.RuntimeMs, r.IndexNumber,
			r.ParentIndexNumber, r.AddedAt, r.ShowID, r.Played, r.PositionMs, r.EpisodeCount, r.UnplayedCount,
			r.PosterID, r.BackdropID}.card()
	}
	return out, nil
}

func (x metadataRepo) DeleteEmptyCollections(ctx context.Context) (int64, error) {
	n, err := x.w.DeleteEmptyCollections(ctx)
	return n, mapErr(err)
}

// ── images ───────────────────────────────────────────────────────────────

func toImage(m gen.Image) *domain.Image {
	return &domain.Image{
		ID: m.ID, ItemID: m.ItemID.String, PersonID: m.PersonID.String, CollectionID: m.CollectionID.String,
		Kind: m.Kind, Source: m.Source, URL: m.Url, Path: m.Path, Provider: m.Provider, Language: m.Language,
		Width: intp(m.Width), Height: intp(m.Height), Selected: m.IsSelected != 0, SortOrder: int(m.SortOrder),
		CreatedAt: db.FromMillis(m.CreatedAt),
	}
}

func (x metadataRepo) insertImages(ctx context.Context, item, person, collection string, images []*domain.Image) error {
	now := db.Millis(db.Now())
	for _, m := range images {
		if m.ID == "" {
			m.ID = db.NewID()
		}
		err := x.w.InsertImage(ctx, gen.InsertImageParams{
			ID: m.ID, ItemID: nstr(item), PersonID: nstr(person), CollectionID: nstr(collection), Kind: m.Kind,
			Source: m.Source, Url: m.URL, Path: m.Path, Provider: m.Provider, Language: m.Language,
			Width: nint(m.Width), Height: nint(m.Height), IsSelected: b2i(m.Selected), SortOrder: int64(m.SortOrder),
			CreatedAt: now,
		})
		if err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) ReplaceItemImages(ctx context.Context, itemID, provider string, images []*domain.Image) error {
	if err := x.w.DeleteItemImagesByProvider(ctx, gen.DeleteItemImagesByProviderParams{ItemID: nstr(itemID), Provider: provider}); err != nil {
		return mapErr(err)
	}
	return x.insertImages(ctx, itemID, "", "", images)
}

func (x metadataRepo) ReplacePersonImages(ctx context.Context, personID string, images []*domain.Image) error {
	if err := x.w.DeletePersonImages(ctx, nstr(personID)); err != nil {
		return mapErr(err)
	}
	return x.insertImages(ctx, "", personID, "", images)
}

func (x metadataRepo) ReplaceCollectionImages(ctx context.Context, collectionID string, images []*domain.Image) error {
	if err := x.w.DeleteCollectionImages(ctx, nstr(collectionID)); err != nil {
		return mapErr(err)
	}
	return x.insertImages(ctx, "", "", collectionID, images)
}

func (x metadataRepo) GetImage(ctx context.Context, id string) (*domain.Image, error) {
	m, err := x.r.GetImage(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return toImage(m), nil
}

func (x metadataRepo) ItemImages(ctx context.Context, itemID string) ([]*domain.Image, error) {
	rows, err := x.r.ListItemImages(ctx, nstr(itemID))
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
	rows, err := x.r.ListPersonImages(ctx, nstr(personID))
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
	rows, err := x.r.ListCollectionImages(ctx, nstr(collectionID))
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
	if err := x.w.ClearSelectedImages(ctx, gen.ClearSelectedImagesParams{ItemID: nstr(itemID), Kind: kind}); err != nil {
		return mapErr(err)
	}
	return mapErr(x.w.SelectImage(ctx, imageID))
}

func (x metadataRepo) SetImagePath(ctx context.Context, id, path string) error {
	return mapErr(x.w.SetImagePath(ctx, gen.SetImagePathParams{Path: path, ID: id}))
}

// ── search ───────────────────────────────────────────────────────────────

// ftsQuery turns user input into an FTS5 query: every word must match the
// start of a word ("bla run" finds "Blade Runner").
func ftsQuery(q string) string {
	words := strings.Fields(naming.Fold(q))
	for i, w := range words {
		words[i] = `"` + w + `"*`
	}
	return strings.Join(words, " ")
}

func (x metadataRepo) Search(ctx context.Context, userID, query string, limit int) ([]*domain.ItemCard, error) {
	return x.search(ctx, userID, "", query, limit)
}

func (x metadataRepo) SearchLibrary(ctx context.Context, userID, libraryID, query string, limit int) ([]*domain.ItemCard, error) {
	if libraryID == "" {
		return []*domain.ItemCard{}, nil
	}
	return x.search(ctx, userID, libraryID, query, limit)
}

// search finds titles in every library, or in one library's own titles.
func (x metadataRepo) search(ctx context.Context, userID, libraryID, query string, limit int) ([]*domain.ItemCard, error) {
	fq := ftsQuery(query)
	if fq == "" {
		return []*domain.ItemCard{}, nil
	}
	where, args := "", []any{fq, userID}
	if libraryID != "" {
		where = "AND i.library_id = ? AND i.kind NOT IN ('episode', 'track')"
		args = append(args, libraryID)
	}
	rows, err := x.raw.QueryContext(ctx, `
		SELECT f.item_id FROM items_fts f JOIN items i ON i.id = f.item_id
		WHERE items_fts MATCH ? AND i.available = 1 AND i.kind IN ('movie', 'show', 'episode', 'artist', 'album', 'track', 'audiobook', 'book', 'photoalbum', 'homevideo')
		  -- Only what the viewer may see takes part in the ranking and the limit.
		  AND EXISTS (SELECT 1 FROM users v WHERE v.id = ?
		        AND (v.role IN ('owner', 'admin') OR (
		             (v.all_libraries = 1 OR EXISTS (SELECT 1 FROM user_libraries vl
		                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
		             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
		                    CASE WHEN v.block_unrated = 1 THEN 1000 ELSE 0 END) <= v.max_age))))
		  `+where+`
		ORDER BY CASE i.kind WHEN 'episode' THEN 1 WHEN 'track' THEN 1 ELSE 0 END, bm25(items_fts), i.sort_title
		LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, mapErr(err)
	}
	ids, err := scanStrings(rows)
	if err != nil {
		return nil, err
	}
	return x.cardsInOrder(ctx, userID, ids)
}

func scanStrings(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (x metadataRepo) cardsInOrder(ctx context.Context, userID string, ids []string) ([]*domain.ItemCard, error) {
	if len(ids) == 0 {
		return []*domain.ItemCard{}, nil
	}
	rows, err := x.r.ListCardsByIDs(ctx, gen.ListCardsByIDsParams{UserID: userID, Ids: ids})
	if err != nil {
		return nil, mapErr(err)
	}
	rank := make(map[string]int, len(ids))
	for i, id := range ids {
		rank[id] = i
	}
	out := make([]*domain.ItemCard, len(rows))
	for i, r := range rows {
		out[i] = cardRow{r.ID, r.Kind, r.Title, r.SortTitle, r.Year, r.RuntimeMs, r.IndexNumber,
			r.ParentIndexNumber, r.AddedAt, r.ShowID, r.Played, r.PositionMs, r.EpisodeCount, r.UnplayedCount,
			r.PosterID, r.BackdropID}.card()
	}
	sort.Slice(out, func(a, b int) bool { return rank[out[a].ID] < rank[out[b].ID] })
	return out, nil
}

func (x metadataRepo) MoveVersions(ctx context.Context, fromItemID, toItemID string) error {
	return mapErr(x.w.MoveVersions(ctx, gen.MoveVersionsParams{ToItemID: toItemID, FromItemID: fromItemID}))
}

func (x metadataRepo) SetTranslations(ctx context.Context, itemID string, ts []domain.Translation) error {
	if err := x.w.DeleteItemTranslations(ctx, itemID); err != nil {
		return mapErr(err)
	}
	for _, t := range ts {
		err := x.w.InsertItemTranslation(ctx, gen.InsertItemTranslationParams{ItemID: itemID, Language: t.Language,
			Title: t.Title, Overview: t.Overview, Tagline: t.Tagline})
		if err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) Translations(ctx context.Context, itemIDs []string) (map[string][]domain.Translation, error) {
	out := map[string][]domain.Translation{}
	for start := 0; start < len(itemIDs); start += 500 { // SQLite's limit on query parameters
		end := min(start+500, len(itemIDs))
		rows, err := x.r.ListItemTranslations(ctx, itemIDs[start:end])
		if err != nil {
			return nil, mapErr(err)
		}
		for _, t := range rows {
			out[t.ItemID] = append(out[t.ItemID], domain.Translation{Language: t.Language, Title: t.Title,
				Overview: t.Overview, Tagline: t.Tagline})
		}
	}
	return out, nil
}

func (x metadataRepo) SetTagTranslations(ctx context.Context, kind, language string, names map[string]string) error {
	if err := x.w.DeleteTagTranslations(ctx, gen.DeleteTagTranslationsParams{Language: language, Kind: kind}); err != nil {
		return mapErr(err)
	}
	for tag, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		err := x.w.InsertTagTranslation(ctx, gen.InsertTagTranslationParams{Language: language, Name: name, Kind: kind,
			NameNorm: naming.Fold(tag)})
		if err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x metadataRepo) TagTranslations(ctx context.Context, kind string) (map[string]map[string]string, error) {
	rows, err := x.r.ListTagTranslations(ctx, kind)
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
