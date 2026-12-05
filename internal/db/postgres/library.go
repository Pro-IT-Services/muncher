package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x repos) Libraries() db.LibraryRepo { return libraryRepo(x) }
func (x repos) Items() db.ItemRepo        { return itemRepo(x) }
func (x repos) Media() db.MediaRepo       { return mediaRepo(x) }
func (x repos) UserData() db.UserDataRepo { return userDataRepo(x) }

func (s *Store) Libraries() db.LibraryRepo { return s.rp().Libraries() }
func (s *Store) Items() db.ItemRepo        { return s.rp().Items() }
func (s *Store) Media() db.MediaRepo       { return s.rp().Media() }
func (s *Store) UserData() db.UserDataRepo { return s.rp().UserData() }

// ── nullable helpers ─────────────────────────────────────────────────────

func i32(v *int) *int32 {
	if v == nil {
		return nil
	}
	n := int32(*v)
	return &n
}

func fromI32(v *int32) *int {
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

// ids parses several ids at once; any malformed id means "not found".
func ids(s ...string) ([]uuid.UUID, error) {
	out := make([]uuid.UUID, len(s))
	for i, v := range s {
		u, err := mustID(v)
		if err != nil {
			return nil, err
		}
		out[i] = u
	}
	return out, nil
}

// ── libraries ────────────────────────────────────────────────────────────

type libraryRepo repos

func toLibrary(l gen.Library) *domain.Library {
	return &domain.Library{
		ID: l.ID.String(), Name: l.Name, Kind: domain.LibraryKind(l.Kind), WriteMode: l.WriteMode,
		Settings: l.Settings, SortOrder: int(l.SortOrder), CreatedAt: db.FromMillis(l.CreatedAt),
		UpdatedAt: db.FromMillis(l.UpdatedAt), LastScanAt: tptr(l.LastScanAt), Paths: []string{},
	}
}

func (x libraryRepo) Insert(ctx context.Context, l *domain.Library) error {
	id, err := mustID(l.ID)
	if err != nil {
		return err
	}
	if l.Settings == "" {
		l.Settings = "{}"
	}
	if l.WriteMode == "" {
		l.WriteMode = "readonly"
	}
	err = x.q.InsertLibrary(ctx, gen.InsertLibraryParams{
		ID: id, Name: l.Name, Kind: string(l.Kind), WriteMode: l.WriteMode, Settings: l.Settings,
		SortOrder: int32(l.SortOrder), CreatedAt: db.Millis(l.CreatedAt), UpdatedAt: db.Millis(l.UpdatedAt),
	})
	if err != nil {
		return mapErr(err)
	}
	return x.SetPaths(ctx, l.ID, l.Paths)
}

func (x libraryRepo) Update(ctx context.Context, l *domain.Library) error {
	id, err := mustID(l.ID)
	if err != nil {
		return err
	}
	return rowsOne(x.q.UpdateLibrary(ctx, gen.UpdateLibraryParams{
		Name: l.Name, Settings: l.Settings, WriteMode: writeMode(l.WriteMode), UpdatedAt: db.Millis(l.UpdatedAt), ID: id,
	}))
}

func (x libraryRepo) SetPaths(ctx context.Context, libraryID string, paths []string) error {
	lid, err := mustID(libraryID)
	if err != nil {
		return err
	}
	if err := x.q.DeleteLibraryPaths(ctx, lid); err != nil {
		return mapErr(err)
	}
	for _, p := range paths {
		if err := x.q.InsertLibraryPath(ctx, gen.InsertLibraryPathParams{ID: uuid.Must(uuid.NewV7()), LibraryID: lid, Path: p}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x libraryRepo) Delete(ctx context.Context, id string) error {
	lid, err := mustID(id)
	if err != nil {
		return err
	}
	return rowsOne(x.q.DeleteLibrary(ctx, lid))
}

func (x libraryRepo) Get(ctx context.Context, id string) (*domain.Library, error) {
	lid, err := mustID(id)
	if err != nil {
		return nil, err
	}
	l, err := x.q.GetLibrary(ctx, lid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := toLibrary(l)
	paths, err := x.q.ListLibraryPaths(ctx, lid)
	if err != nil {
		return nil, mapErr(err)
	}
	for _, p := range paths {
		out.Paths = append(out.Paths, p.Path)
	}
	return out, nil
}

func (x libraryRepo) List(ctx context.Context) ([]*domain.Library, error) {
	rows, err := x.q.ListLibraries(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	paths, err := x.q.ListAllLibraryPaths(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	byID := map[uuid.UUID]*domain.Library{}
	out := make([]*domain.Library, len(rows))
	for i, r := range rows {
		out[i] = toLibrary(r)
		byID[r.ID] = out[i]
	}
	for _, p := range paths {
		if l := byID[p.LibraryID]; l != nil {
			l.Paths = append(l.Paths, p.Path)
		}
	}
	return out, nil
}

func (x libraryRepo) AllPaths(ctx context.Context) ([]domain.LibraryPath, error) {
	rows, err := x.q.ListAllLibraryPaths(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.LibraryPath, len(rows))
	for i, r := range rows {
		out[i] = domain.LibraryPath{ID: r.ID.String(), LibraryID: r.LibraryID.String(), Path: r.Path}
	}
	return out, nil
}

func (x libraryRepo) SetScanned(ctx context.Context, id string, at time.Time) error {
	lid, err := mustID(id)
	if err != nil {
		return err
	}
	return mapErr(x.q.SetLibraryScanned(ctx, gen.SetLibraryScannedParams{LastScanAt: msPtr(at), ID: lid}))
}

func (x libraryRepo) Counts(ctx context.Context, id string) (domain.LibraryCounts, error) {
	lid, err := mustID(id)
	if err != nil {
		return domain.LibraryCounts{}, err
	}
	c, err := x.q.LibraryCounts(ctx, lid)
	if err != nil {
		return domain.LibraryCounts{}, mapErr(err)
	}
	return domain.LibraryCounts{Movies: c.Movies, Shows: c.Shows, Episodes: c.Episodes, Artists: c.Artists, Albums: c.Albums,
		Tracks: c.Tracks, Photos: c.Photos, HomeVideos: c.HomeVideos, Files: c.Files, MissingFiles: c.MissingFiles}, nil
}

// ── items ────────────────────────────────────────────────────────────────

type itemRepo repos

func toItem(i gen.Item) *domain.Item {
	return &domain.Item{
		ID: i.ID.String(), LibraryID: i.LibraryID.String(), Kind: domain.ItemKind(i.Kind), ParentID: idStr(i.ParentID),
		ShowID: idStr(i.ShowID), GroupKey: i.GroupKey, Title: i.Title, SortTitle: i.SortTitle,
		OriginalTitle: i.OriginalTitle, IndexNumber: fromI32(i.IndexNumber), IndexNumberEnd: fromI32(i.IndexNumberEnd),
		ParentIndexNumber: fromI32(i.ParentIndexNumber), Year: fromI32(i.Year), PremiereDate: i.PremiereDate,
		RuntimeMs: i.RuntimeMs, Overview: i.Overview, Extra: i.Extra, LockedFields: i.LockedFields,
		MatchState: i.MatchState, Available: i.Available, AddedAt: db.FromMillis(i.AddedAt),
		UpdatedAt: db.FromMillis(i.UpdatedAt), Tagline: i.Tagline, ContentRating: i.ContentRating,
		CommunityRating: i.CommunityRating, Status: i.Status, OriginalLanguage: i.OriginalLanguage,
		MetadataRefreshedAt: tptr(i.MetadataRefreshedAt), SearchText: i.SearchText, ContentAge: fromI32(i.ContentAge),
	}
}

func (x itemRepo) Insert(ctx context.Context, it *domain.Item) error {
	u, err := ids(it.ID, it.LibraryID)
	if err != nil {
		return err
	}
	parent, err := optID(it.ParentID)
	if err != nil {
		return err
	}
	show, err := optID(it.ShowID)
	if err != nil {
		return err
	}
	return mapErr(x.q.InsertItem(ctx, gen.InsertItemParams{
		ID: u[0], LibraryID: u[1], Kind: string(it.Kind), ParentID: parent, ShowID: show, GroupKey: it.GroupKey,
		Title: it.Title, SortTitle: it.SortTitle, OriginalTitle: it.OriginalTitle, IndexNumber: i32(it.IndexNumber),
		IndexNumberEnd: i32(it.IndexNumberEnd), ParentIndexNumber: i32(it.ParentIndexNumber), Year: i32(it.Year),
		PremiereDate: it.PremiereDate, RuntimeMs: it.RuntimeMs, Available: it.Available, SearchText: it.SearchText,
		AddedAt: db.Millis(it.AddedAt), UpdatedAt: db.Millis(it.UpdatedAt), Extra: jsonOr(it.Extra, "{}"),
		ContentAge: i32(db.ItemContentAge(it.Kind, it.ContentRating)),
	}))
}

func (x itemRepo) SetExtra(ctx context.Context, id, extra string, now time.Time) error {
	iid, err := mustID(id)
	if err != nil {
		return err
	}
	return mapErr(x.q.SetItemExtra(ctx, gen.SetItemExtraParams{Extra: jsonOr(extra, "{}"), UpdatedAt: db.Millis(now), ID: iid}))
}

func jsonOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func (x itemRepo) Get(ctx context.Context, id string) (*domain.Item, error) {
	iid, err := mustID(id)
	if err != nil {
		return nil, err
	}
	i, err := x.q.GetItem(ctx, iid)
	if err != nil {
		return nil, mapErr(err)
	}
	return toItem(i), nil
}

func (x itemRepo) GetByGroupKey(ctx context.Context, libraryID, key string) (*domain.Item, error) {
	lid, err := mustID(libraryID)
	if err != nil {
		return nil, err
	}
	i, err := x.q.GetItemByGroupKey(ctx, gen.GetItemByGroupKeyParams{LibraryID: lid, GroupKey: key})
	if err != nil {
		return nil, mapErr(err)
	}
	return toItem(i), nil
}

func (x itemRepo) UpdateNaming(ctx context.Context, it *domain.Item) error {
	iid, err := mustID(it.ID)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpdateItemNaming(ctx, gen.UpdateItemNamingParams{
		Title: it.Title, SortTitle: it.SortTitle, IndexNumber: i32(it.IndexNumber),
		IndexNumberEnd: i32(it.IndexNumberEnd), ParentIndexNumber: i32(it.ParentIndexNumber),
		Year: i32(it.Year), PremiereDate: it.PremiereDate, SearchText: it.SearchText, UpdatedAt: db.Millis(it.UpdatedAt), ID: iid,
	}))
}

func (x itemRepo) SetRuntime(ctx context.Context, id string, runtimeMs *int64) error {
	iid, err := mustID(id)
	if err != nil {
		return err
	}
	return mapErr(x.q.SetItemRuntime(ctx, gen.SetItemRuntimeParams{RuntimeMs: runtimeMs, ID: iid}))
}

func (x itemRepo) Delete(ctx context.Context, id string) error {
	iid, err := mustID(id)
	if err != nil {
		return err
	}
	// Watchlist entries that name a TMDb title go back to waiting for it.
	if err := x.q.DetachWatchlistItem(ctx, &iid); err != nil {
		return mapErr(err)
	}
	return mapErr(x.q.DeleteItem(ctx, iid))
}

func (x itemRepo) CountChildren(ctx context.Context, parentID string) (int64, error) {
	pid, err := mustID(parentID)
	if err != nil {
		return 0, nil
	}
	n, err := x.q.CountItemChildren(ctx, &pid)
	return n, mapErr(err)
}

func (x itemRepo) RefreshAvailability(ctx context.Context, libraryID string) error {
	lid, err := mustID(libraryID)
	if err != nil {
		return err
	}
	if err := x.q.RefreshLeafAvailability(ctx, lid); err != nil {
		return mapErr(err)
	}
	for _, kind := range []string{"season", "show", "album", "artist", "photoalbum", "photoalbum", "photoalbum", "photoalbum", "photoalbum", "photoalbum"} {
		if err := x.q.RefreshContainerAvailability(ctx, gen.RefreshContainerAvailabilityParams{LibraryID: lid, Kind: kind}); err != nil {
			return mapErr(err)
		}
	}
	if err := x.q.RefreshAlbumRuntimes(ctx, lid); err != nil {
		return mapErr(err)
	}
	return nil
}

func (x itemRepo) DeleteUnavailable(ctx context.Context, libraryID string) (int64, error) {
	lid, err := mustID(libraryID)
	if err != nil {
		return 0, err
	}
	if err := x.q.DetachWatchlistUnavailable(ctx, lid); err != nil {
		return 0, mapErr(err)
	}
	n, err := x.q.DeleteUnavailableLeaves(ctx, lid)
	if err != nil {
		return 0, mapErr(err)
	}
	for _, kind := range []string{"season", "show", "album", "artist", "photoalbum", "photoalbum", "photoalbum", "photoalbum", "photoalbum", "photoalbum"} {
		m, err := x.q.DeleteEmptyContainers(ctx, gen.DeleteEmptyContainersParams{LibraryID: lid, Kind: kind})
		if err != nil {
			return n, mapErr(err)
		}
		n += m
	}
	return n, nil
}

type cardRow struct {
	ID                             uuid.UUID
	Kind, Title, SortTitle         string
	Year, Index, ParentIndex       *int32
	RuntimeMs                      *int64
	AddedAt                        int64
	ShowID                         *uuid.UUID
	Played                         bool
	PositionMs, Episodes, Unplayed int64
	Poster, Backdrop               string
}

func (c cardRow) card() *domain.ItemCard {
	return &domain.ItemCard{
		ID: c.ID.String(), Kind: domain.ItemKind(c.Kind), Title: c.Title, SortTitle: c.SortTitle,
		Year: fromI32(c.Year), IndexNumber: fromI32(c.Index), ParentIndexNumber: fromI32(c.ParentIndex),
		RuntimeMs: c.RuntimeMs, AddedAt: db.FromMillis(c.AddedAt), ShowID: idStr(c.ShowID), Played: c.Played,
		PositionMs: c.PositionMs, EpisodeCount: c.Episodes, UnplayedCount: c.Unplayed,
		PosterID: c.Poster, BackdropID: c.Backdrop,
	}
}

func (x itemRepo) TopCards(ctx context.Context, userID, libraryID, sort, genre string, limit, offset int) ([]*domain.ItemCard, error) {
	return x.TopCardsOfKind(ctx, userID, libraryID, "", sort, genre, limit, offset)
}

func (x itemRepo) TopCardsOfKind(ctx context.Context, userID, libraryID string, kind domain.ItemKind, sort, genre string, limit, offset int) ([]*domain.ItemCard, error) {
	lid, err := mustID(libraryID)
	if err != nil {
		return []*domain.ItemCard{}, nil
	}
	uid, _ := pid(userID)
	rows, err := x.q.ListTopCards(ctx, gen.ListTopCardsParams{
		UserID: uid, Sort: sort, LibraryID: lid, OnlyKind: string(kind), Genre: genre, RowLimit: int32(limit), RowOffset: int32(offset),
	})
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

func (x itemRepo) CountTop(ctx context.Context, userID, libraryID, genre string) (int64, error) {
	return x.CountTopOfKind(ctx, userID, libraryID, "", genre)
}

func (x itemRepo) CountTopOfKind(ctx context.Context, userID, libraryID string, kind domain.ItemKind, genre string) (int64, error) {
	lid, err := mustID(libraryID)
	if err != nil {
		return 0, nil
	}
	uid, ok := pid(userID)
	if !ok {
		return 0, nil
	}
	n, err := x.q.CountTopCards(ctx, gen.CountTopCardsParams{LibraryID: lid, OnlyKind: string(kind), Genre: genre, UserID: uid})
	return n, mapErr(err)
}

func (x itemRepo) ChildCards(ctx context.Context, userID, parentID string) ([]*domain.ItemCard, error) {
	pidv, err := mustID(parentID)
	if err != nil {
		return []*domain.ItemCard{}, nil
	}
	uid, _ := pid(userID)
	rows, err := x.q.ListChildCards(ctx, gen.ListChildCardsParams{UserID: uid, ParentID: &pidv})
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

func (x itemRepo) ContinueWatching(ctx context.Context, userID string, limit int) ([]*domain.ItemCard, error) {
	uid, err := mustID(userID)
	if err != nil {
		return []*domain.ItemCard{}, nil
	}
	rows, err := x.q.ListContinueWatching(ctx, gen.ListContinueWatchingParams{UserID: uid, RowLimit: int32(limit)})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.ItemCard, len(rows))
	for i, r := range rows {
		out[i] = &domain.ItemCard{
			ID: r.ID.String(), Kind: domain.ItemKind(r.Kind), Title: r.Title, Year: fromI32(r.Year),
			RuntimeMs: r.RuntimeMs, IndexNumber: fromI32(r.IndexNumber), ParentIndexNumber: fromI32(r.ParentIndexNumber),
			ShowID: idStr(r.ShowID), ShowTitle: r.ShowTitle, PositionMs: r.PositionMs, LastPlayedAt: tptr(r.LastPlayedAt),
			PosterID: r.PosterID, BackdropID: r.BackdropID,
		}
	}
	return out, nil
}

func (x itemRepo) RecentlyAdded(ctx context.Context, userID string, limit int) ([]*domain.ItemCard, error) {
	uid, ok := pid(userID)
	if !ok {
		return []*domain.ItemCard{}, nil
	}
	rows, err := x.q.ListRecentlyAdded(ctx, gen.ListRecentlyAddedParams{UserID: uid, RowLimit: int32(limit)})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.ItemCard, len(rows))
	for i, r := range rows {
		out[i] = &domain.ItemCard{
			ID: r.ID.String(), Kind: domain.ItemKind(r.Kind), Title: r.Title, Year: fromI32(r.Year),
			RuntimeMs: r.RuntimeMs, IndexNumber: fromI32(r.IndexNumber), ParentIndexNumber: fromI32(r.ParentIndexNumber),
			ShowID: idStr(r.ShowID), ShowTitle: r.ShowTitle, AddedAt: db.FromMillis(r.AddedAt),
			PosterID: r.PosterID, BackdropID: r.BackdropID,
		}
	}
	return out, nil
}

// ── media ────────────────────────────────────────────────────────────────

type mediaRepo repos

func toVersion(v gen.MediaVersion) *domain.Version {
	return &domain.Version{
		ID: v.ID.String(), ItemID: v.ItemID.String(), VersionKey: v.VersionKey, Edition: v.Edition, Label: v.Label,
		Container: v.Container, DurationMs: v.DurationMs, Bitrate: v.Bitrate, Width: fromI32(v.Width),
		Height: fromI32(v.Height), VideoCodec: v.VideoCodec, AudioCodec: v.AudioCodec, HDRFormat: v.HdrFormat,
		CreatedAt: db.FromMillis(v.CreatedAt),
	}
}

func toFile(f gen.MediaFile) *domain.MediaFile {
	return &domain.MediaFile{
		ID: f.ID.String(), VersionID: f.VersionID.String(), LibraryID: f.LibraryID.String(), PartIndex: int(f.PartIndex),
		Path: f.Path, Size: f.Size, Mtime: db.FromMillis(f.Mtime), ContentHash: f.ContentHash, Container: f.Container,
		DurationMs: f.DurationMs, Bitrate: f.Bitrate, Probe: f.Probe, ProbeError: f.ProbeError,
		ProbedAt: tptr(f.ProbedAt), MissingSince: tptr(f.MissingSince), CreatedAt: db.FromMillis(f.CreatedAt),
		UpdatedAt: db.FromMillis(f.UpdatedAt),
	}
}

func toStream(s gen.MediaStream) *domain.Stream {
	return &domain.Stream{
		ID: s.ID.String(), FileID: s.FileID.String(), Index: int(s.StreamIndex), Kind: s.Kind, Codec: s.Codec,
		Profile: s.Profile, Level: fromI32(s.Level), Language: s.Language, Title: s.Title, Default: s.IsDefault,
		Forced: s.IsForced, External: s.IsExternal, ExternalPath: s.ExternalPath, Width: fromI32(s.Width),
		Height: fromI32(s.Height), FrameRate: s.FrameRate, PixFmt: s.PixFmt, BitDepth: fromI32(s.BitDepth),
		ColorTransfer: s.ColorTransfer, ColorPrimaries: s.ColorPrimaries, HDRFormat: s.HdrFormat,
		DVProfile: fromI32(s.DvProfile), Channels: fromI32(s.Channels), ChannelLayout: s.ChannelLayout,
		SampleRate: fromI32(s.SampleRate), Bitrate: s.Bitrate,
	}
}

func (x mediaRepo) InsertVersion(ctx context.Context, v *domain.Version) error {
	u, err := ids(v.ID, v.ItemID)
	if err != nil {
		return err
	}
	return mapErr(x.q.InsertVersion(ctx, gen.InsertVersionParams{
		ID: u[0], ItemID: u[1], VersionKey: v.VersionKey, Edition: v.Edition, Label: v.Label,
		CreatedAt: db.Millis(v.CreatedAt),
	}))
}

func (x mediaRepo) GetVersion(ctx context.Context, id string) (*domain.Version, error) {
	vid, err := mustID(id)
	if err != nil {
		return nil, err
	}
	v, err := x.q.GetVersion(ctx, vid)
	if err != nil {
		return nil, mapErr(err)
	}
	return toVersion(v), nil
}

func (x mediaRepo) GetVersionByKey(ctx context.Context, itemID, key string) (*domain.Version, error) {
	iid, err := mustID(itemID)
	if err != nil {
		return nil, err
	}
	v, err := x.q.GetVersionByKey(ctx, gen.GetVersionByKeyParams{ItemID: iid, VersionKey: key})
	if err != nil {
		return nil, mapErr(err)
	}
	return toVersion(v), nil
}

func (x mediaRepo) UpdateVersionMedia(ctx context.Context, v *domain.Version) error {
	vid, err := mustID(v.ID)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpdateVersionMedia(ctx, gen.UpdateVersionMediaParams{
		Label: v.Label, Container: v.Container, DurationMs: v.DurationMs, Bitrate: v.Bitrate,
		Width: i32(v.Width), Height: i32(v.Height), VideoCodec: v.VideoCodec, AudioCodec: v.AudioCodec,
		HdrFormat: v.HDRFormat, ID: vid,
	}))
}

func (x mediaRepo) ListVersions(ctx context.Context, itemID string) ([]*domain.Version, error) {
	iid, err := mustID(itemID)
	if err != nil {
		return []*domain.Version{}, nil
	}
	rows, err := x.q.ListVersionsByItem(ctx, iid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Version, len(rows))
	for i, r := range rows {
		out[i] = toVersion(r)
	}
	return out, nil
}

func (x mediaRepo) DeleteVersion(ctx context.Context, id string) error {
	vid, err := mustID(id)
	if err != nil {
		return err
	}
	return mapErr(x.q.DeleteVersion(ctx, vid))
}

func (x mediaRepo) CountFilesInVersion(ctx context.Context, versionID string) (int64, error) {
	vid, err := mustID(versionID)
	if err != nil {
		return 0, nil
	}
	n, err := x.q.CountFilesInVersion(ctx, vid)
	return n, mapErr(err)
}

func (x mediaRepo) CountVersions(ctx context.Context, itemID string) (int64, error) {
	iid, err := mustID(itemID)
	if err != nil {
		return 0, nil
	}
	n, err := x.q.CountVersionsInItem(ctx, iid)
	return n, mapErr(err)
}

func (x mediaRepo) InsertFile(ctx context.Context, f *domain.MediaFile) error {
	u, err := ids(f.ID, f.VersionID, f.LibraryID)
	if err != nil {
		return err
	}
	return mapErr(x.q.InsertFile(ctx, gen.InsertFileParams{
		ID: u[0], VersionID: u[1], LibraryID: u[2], PartIndex: int32(f.PartIndex), Path: f.Path, Size: f.Size,
		Mtime: db.Millis(f.Mtime), ContentHash: f.ContentHash, CreatedAt: db.Millis(f.CreatedAt),
		UpdatedAt: db.Millis(f.UpdatedAt),
	}))
}

func (x mediaRepo) GetFile(ctx context.Context, id string) (*domain.MediaFile, error) {
	fid, err := mustID(id)
	if err != nil {
		return nil, err
	}
	f, err := x.q.GetFile(ctx, fid)
	if err != nil {
		return nil, mapErr(err)
	}
	return toFile(f), nil
}

func (x mediaRepo) ListFilesByLibrary(ctx context.Context, libraryID string) ([]*domain.MediaFile, error) {
	lid, err := mustID(libraryID)
	if err != nil {
		return []*domain.MediaFile{}, nil
	}
	rows, err := x.q.ListFilesByLibrary(ctx, lid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.MediaFile, len(rows))
	for i, r := range rows {
		out[i] = toFile(r)
	}
	return out, nil
}

func (x mediaRepo) ListFilesByVersion(ctx context.Context, versionID string) ([]*domain.MediaFile, error) {
	vid, err := mustID(versionID)
	if err != nil {
		return []*domain.MediaFile{}, nil
	}
	rows, err := x.q.ListFilesByVersion(ctx, vid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.MediaFile, len(rows))
	for i, r := range rows {
		out[i] = toFile(r)
	}
	return out, nil
}

func (x mediaRepo) FindMissingByHash(ctx context.Context, libraryID, hash string, size int64) (*domain.MediaFile, error) {
	lid, err := mustID(libraryID)
	if err != nil {
		return nil, err
	}
	f, err := x.q.FindMissingFileByHash(ctx, gen.FindMissingFileByHashParams{LibraryID: lid, ContentHash: hash, Size: size})
	if err != nil {
		return nil, mapErr(err)
	}
	return toFile(f), nil
}

func (x mediaRepo) UpdateFileStat(ctx context.Context, id string, size int64, mtime time.Time, hash string) error {
	fid, err := mustID(id)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpdateFileStat(ctx, gen.UpdateFileStatParams{
		Size: size, Mtime: db.Millis(mtime), ContentHash: hash, UpdatedAt: db.Millis(db.Now()), ID: fid,
	}))
}

func (x mediaRepo) UpdateFileProbe(ctx context.Context, f *domain.MediaFile) error {
	fid, err := mustID(f.ID)
	if err != nil {
		return err
	}
	if f.Probe == "" {
		f.Probe = "{}"
	}
	return mapErr(x.q.UpdateFileProbe(ctx, gen.UpdateFileProbeParams{
		Container: f.Container, DurationMs: f.DurationMs, Bitrate: f.Bitrate, Probe: f.Probe,
		ProbeError: f.ProbeError, ProbedAt: optMs(f.ProbedAt), UpdatedAt: db.Millis(db.Now()), ID: fid,
	}))
}

func (x mediaRepo) MoveFile(ctx context.Context, id, path, versionID string, part int, mtime time.Time) error {
	u, err := ids(id, versionID)
	if err != nil {
		return err
	}
	return mapErr(x.q.MoveFile(ctx, gen.MoveFileParams{
		Path: path, VersionID: u[1], PartIndex: int32(part), Mtime: db.Millis(mtime),
		UpdatedAt: db.Millis(db.Now()), ID: u[0],
	}))
}

func (x mediaRepo) MarkFileMissing(ctx context.Context, id string, at time.Time) error {
	fid, err := mustID(id)
	if err != nil {
		return err
	}
	return mapErr(x.q.MarkFileMissing(ctx, gen.MarkFileMissingParams{MissingSince: msPtr(at), ID: fid}))
}

func (x mediaRepo) ClearFileMissing(ctx context.Context, id string) error {
	fid, err := mustID(id)
	if err != nil {
		return err
	}
	return mapErr(x.q.ClearFileMissing(ctx, gen.ClearFileMissingParams{UpdatedAt: db.Millis(db.Now()), ID: fid}))
}

func (x mediaRepo) ReplaceStreams(ctx context.Context, fileID string, streams []*domain.Stream) error {
	fid, err := mustID(fileID)
	if err != nil {
		return err
	}
	if err := x.q.DeleteStreamsByFile(ctx, fid); err != nil {
		return mapErr(err)
	}
	for _, s := range streams {
		if s.ID == "" {
			s.ID = db.NewID()
		}
		s.FileID = fileID
		sid, err := mustID(s.ID)
		if err != nil {
			return err
		}
		err = x.q.InsertStream(ctx, gen.InsertStreamParams{
			ID: sid, FileID: fid, StreamIndex: int32(s.Index), Kind: s.Kind, Codec: s.Codec, Profile: s.Profile,
			Level: i32(s.Level), Language: s.Language, Title: s.Title, IsDefault: s.Default, IsForced: s.Forced,
			IsExternal: s.External, ExternalPath: s.ExternalPath, Width: i32(s.Width), Height: i32(s.Height),
			FrameRate: s.FrameRate, PixFmt: s.PixFmt, BitDepth: i32(s.BitDepth), ColorTransfer: s.ColorTransfer,
			ColorPrimaries: s.ColorPrimaries, HdrFormat: s.HDRFormat, DvProfile: i32(s.DVProfile),
			Channels: i32(s.Channels), ChannelLayout: s.ChannelLayout, SampleRate: i32(s.SampleRate), Bitrate: s.Bitrate,
		})
		if err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x mediaRepo) GetStream(ctx context.Context, id string) (*domain.Stream, error) {
	sid, err := mustID(id)
	if err != nil {
		return nil, err
	}
	s, err := x.q.GetStream(ctx, sid)
	if err != nil {
		return nil, mapErr(err)
	}
	return toStream(s), nil
}

func (x mediaRepo) ListStreams(ctx context.Context, fileID string) ([]*domain.Stream, error) {
	fid, err := mustID(fileID)
	if err != nil {
		return []*domain.Stream{}, nil
	}
	rows, err := x.q.ListStreamsByFile(ctx, fid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Stream, len(rows))
	for i, r := range rows {
		out[i] = toStream(r)
	}
	return out, nil
}

func (x mediaRepo) ReplaceChapters(ctx context.Context, fileID string, chapters []*domain.Chapter) error {
	fid, err := mustID(fileID)
	if err != nil {
		return err
	}
	if err := x.q.DeleteChaptersByFile(ctx, fid); err != nil {
		return mapErr(err)
	}
	for _, c := range chapters {
		if c.ID == "" {
			c.ID = db.NewID()
		}
		c.FileID = fileID
		cid, err := mustID(c.ID)
		if err != nil {
			return err
		}
		err = x.q.InsertChapter(ctx, gen.InsertChapterParams{
			ID: cid, FileID: fid, Idx: int32(c.Index), StartMs: c.StartMs, EndMs: c.EndMs, Title: c.Title,
		})
		if err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x mediaRepo) ListChapters(ctx context.Context, fileID string) ([]*domain.Chapter, error) {
	fid, err := mustID(fileID)
	if err != nil {
		return []*domain.Chapter{}, nil
	}
	rows, err := x.q.ListChaptersByFile(ctx, fid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Chapter, len(rows))
	for i, r := range rows {
		out[i] = &domain.Chapter{ID: r.ID.String(), FileID: r.FileID.String(), Index: int(r.Idx), StartMs: r.StartMs, EndMs: r.EndMs, Title: r.Title}
	}
	return out, nil
}

// ── user data ────────────────────────────────────────────────────────────

type userDataRepo repos

func (x userDataRepo) Get(ctx context.Context, userID, itemID string) (*domain.UserItemData, error) {
	u, err := ids(userID, itemID)
	if err != nil {
		return nil, err
	}
	d, err := x.q.GetUserItemData(ctx, gen.GetUserItemDataParams{UserID: u[0], ItemID: u[1]})
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.UserItemData{
		UserID: d.UserID.String(), ItemID: d.ItemID.String(), Played: d.Played, PlayCount: int(d.PlayCount),
		PositionMs: d.PositionMs, LastPlayedAt: tptr(d.LastPlayedAt), Favorite: d.IsFavorite,
		UpdatedAt: db.FromMillis(d.UpdatedAt), Locator: d.Locator,
	}, nil
}

func (x userDataRepo) Upsert(ctx context.Context, d *domain.UserItemData) error {
	u, err := ids(d.UserID, d.ItemID)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpsertUserItemData(ctx, gen.UpsertUserItemDataParams{
		UserID: u[0], ItemID: u[1], Played: d.Played, PlayCount: int32(d.PlayCount), PositionMs: d.PositionMs,
		LastPlayedAt: optMs(d.LastPlayedAt), IsFavorite: d.Favorite, UpdatedAt: db.Millis(d.UpdatedAt), Locator: d.Locator,
	}))
}

func (x userDataRepo) Copy(ctx context.Context, fromItemID, toItemID string) error {
	u, err := ids(fromItemID, toItemID)
	if err != nil {
		return err
	}
	// Watch state, thumbs, hidden flags and watchlist entries all go along.
	if err := x.q.CopyUserItemData(ctx, gen.CopyUserItemDataParams{ToItemID: u[1], FromItemID: u[0]}); err != nil {
		return mapErr(err)
	}
	if err := x.q.CopyUserRatings(ctx, gen.CopyUserRatingsParams{ToItemID: u[1], FromItemID: u[0]}); err != nil {
		return mapErr(err)
	}
	if err := x.q.CopyHiddenWatching(ctx, gen.CopyHiddenWatchingParams{ToItemID: u[1], FromItemID: u[0]}); err != nil {
		return mapErr(err)
	}
	return mapErr(x.q.MoveWatchlistItem(ctx, gen.MoveWatchlistItemParams{ToItemID: &u[1], FromItemID: &u[0]}))
}

func (x mediaRepo) ExternalSubtitlePaths(ctx context.Context, libraryID string) (map[string][]string, error) {
	lid, err := mustID(libraryID)
	if err != nil {
		return map[string][]string{}, nil
	}
	rows, err := x.q.ListExternalSubtitlePaths(ctx, lid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := map[string][]string{}
	for _, r := range rows {
		k := r.FileID.String()
		out[k] = append(out[k], r.ExternalPath)
	}
	return out, nil
}

func (x mediaRepo) DeleteMissingFiles(ctx context.Context, libraryID string) (int64, error) {
	lid, err := mustID(libraryID)
	if err != nil {
		return 0, err
	}
	n, err := x.q.DeleteMissingFiles(ctx, lid)
	return n, mapErr(err)
}

func (x mediaRepo) DeleteEmptyVersions(ctx context.Context, libraryID string) (int64, error) {
	lid, err := mustID(libraryID)
	if err != nil {
		return 0, err
	}
	n, err := x.q.DeleteEmptyVersions(ctx, lid)
	return n, mapErr(err)
}

func writeMode(m string) string { return db.WriteModeOrDefault(m) }
