package sqlite

import (
	"context"
	"database/sql"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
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

func nint(v *int) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*v), Valid: true}
}

func nint64(v *int64) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *v, Valid: true}
}

func nfloat(v *float64) sql.NullFloat64 {
	if v == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *v, Valid: true}
}

func intp(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}

func int64p(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}

func floatp(n sql.NullFloat64) *float64 {
	if !n.Valid {
		return nil
	}
	v := n.Float64
	return &v
}

// ── libraries ────────────────────────────────────────────────────────────

type libraryRepo repos

func toLibrary(l gen.Library) *domain.Library {
	return &domain.Library{
		ID: l.ID, Name: l.Name, Kind: domain.LibraryKind(l.Kind), WriteMode: l.WriteMode,
		Settings: l.Settings, SortOrder: int(l.SortOrder), CreatedAt: db.FromMillis(l.CreatedAt),
		UpdatedAt: db.FromMillis(l.UpdatedAt), LastScanAt: tptr(l.LastScanAt), Paths: []string{},
	}
}

func (x libraryRepo) Insert(ctx context.Context, l *domain.Library) error {
	if l.Settings == "" {
		l.Settings = "{}"
	}
	if l.WriteMode == "" {
		l.WriteMode = "readonly"
	}
	err := x.w.InsertLibrary(ctx, gen.InsertLibraryParams{
		ID: l.ID, Name: l.Name, Kind: string(l.Kind), WriteMode: l.WriteMode, Settings: l.Settings,
		SortOrder: int64(l.SortOrder), CreatedAt: db.Millis(l.CreatedAt), UpdatedAt: db.Millis(l.UpdatedAt),
	})
	if err != nil {
		return mapErr(err)
	}
	return x.SetPaths(ctx, l.ID, l.Paths)
}

func (x libraryRepo) Update(ctx context.Context, l *domain.Library) error {
	return rowsOne(x.w.UpdateLibrary(ctx, gen.UpdateLibraryParams{
		Name: l.Name, Settings: l.Settings, WriteMode: writeMode(l.WriteMode), UpdatedAt: db.Millis(l.UpdatedAt), ID: l.ID,
	}))
}

func (x libraryRepo) SetPaths(ctx context.Context, libraryID string, paths []string) error {
	if err := x.w.DeleteLibraryPaths(ctx, libraryID); err != nil {
		return mapErr(err)
	}
	for _, p := range paths {
		if err := x.w.InsertLibraryPath(ctx, gen.InsertLibraryPathParams{ID: db.NewID(), LibraryID: libraryID, Path: p}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x libraryRepo) Delete(ctx context.Context, id string) error {
	return rowsOne(x.w.DeleteLibrary(ctx, id))
}

func (x libraryRepo) Get(ctx context.Context, id string) (*domain.Library, error) {
	l, err := x.r.GetLibrary(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	out := toLibrary(l)
	paths, err := x.r.ListLibraryPaths(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	for _, p := range paths {
		out.Paths = append(out.Paths, p.Path)
	}
	return out, nil
}

func (x libraryRepo) List(ctx context.Context) ([]*domain.Library, error) {
	rows, err := x.r.ListLibraries(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	paths, err := x.r.ListAllLibraryPaths(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	byID := map[string]*domain.Library{}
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
	rows, err := x.r.ListAllLibraryPaths(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.LibraryPath, len(rows))
	for i, r := range rows {
		out[i] = domain.LibraryPath{ID: r.ID, LibraryID: r.LibraryID, Path: r.Path}
	}
	return out, nil
}

func (x libraryRepo) SetScanned(ctx context.Context, id string, at time.Time) error {
	return mapErr(x.w.SetLibraryScanned(ctx, gen.SetLibraryScannedParams{LastScanAt: ms(at), ID: id}))
}

func (x libraryRepo) Counts(ctx context.Context, id string) (domain.LibraryCounts, error) {
	c, err := x.r.LibraryCounts(ctx, id)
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
		ID: i.ID, LibraryID: i.LibraryID, Kind: domain.ItemKind(i.Kind), ParentID: i.ParentID.String,
		ShowID: i.ShowID.String, GroupKey: i.GroupKey, Title: i.Title, SortTitle: i.SortTitle,
		OriginalTitle: i.OriginalTitle, IndexNumber: intp(i.IndexNumber), IndexNumberEnd: intp(i.IndexNumberEnd),
		ParentIndexNumber: intp(i.ParentIndexNumber), Year: intp(i.Year), PremiereDate: i.PremiereDate,
		RuntimeMs: int64p(i.RuntimeMs), Overview: i.Overview, Extra: i.Extra, LockedFields: i.LockedFields,
		MatchState: i.MatchState, Available: i.Available != 0, AddedAt: db.FromMillis(i.AddedAt),
		UpdatedAt: db.FromMillis(i.UpdatedAt), Tagline: i.Tagline, ContentRating: i.ContentRating,
		CommunityRating: floatp(i.CommunityRating), Status: i.Status, OriginalLanguage: i.OriginalLanguage,
		MetadataRefreshedAt: tptr(i.MetadataRefreshedAt), SearchText: i.SearchText, ContentAge: intp(i.ContentAge),
	}
}

func (x itemRepo) Insert(ctx context.Context, it *domain.Item) error {
	return mapErr(x.w.InsertItem(ctx, gen.InsertItemParams{
		ID: it.ID, LibraryID: it.LibraryID, Kind: string(it.Kind), ParentID: nstr(it.ParentID),
		ShowID: nstr(it.ShowID), GroupKey: it.GroupKey, Title: it.Title, SortTitle: it.SortTitle,
		OriginalTitle: it.OriginalTitle, IndexNumber: nint(it.IndexNumber), IndexNumberEnd: nint(it.IndexNumberEnd),
		ParentIndexNumber: nint(it.ParentIndexNumber), Year: nint(it.Year), PremiereDate: it.PremiereDate,
		RuntimeMs: nint64(it.RuntimeMs), Available: b2i(it.Available), SearchText: it.SearchText, AddedAt: db.Millis(it.AddedAt),
		UpdatedAt: db.Millis(it.UpdatedAt), Extra: jsonOr(it.Extra, "{}"),
		ContentAge: nint(db.ItemContentAge(it.Kind, it.ContentRating)),
	}))
}

func (x itemRepo) SetExtra(ctx context.Context, id, extra string, now time.Time) error {
	return mapErr(x.w.SetItemExtra(ctx, gen.SetItemExtraParams{Extra: jsonOr(extra, "{}"), UpdatedAt: db.Millis(now), ID: id}))
}

func jsonOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func (x itemRepo) Get(ctx context.Context, id string) (*domain.Item, error) {
	i, err := x.r.GetItem(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return toItem(i), nil
}

func (x itemRepo) GetByGroupKey(ctx context.Context, libraryID, key string) (*domain.Item, error) {
	i, err := x.r.GetItemByGroupKey(ctx, gen.GetItemByGroupKeyParams{LibraryID: libraryID, GroupKey: key})
	if err != nil {
		return nil, mapErr(err)
	}
	return toItem(i), nil
}

func (x itemRepo) UpdateNaming(ctx context.Context, it *domain.Item) error {
	return mapErr(x.w.UpdateItemNaming(ctx, gen.UpdateItemNamingParams{
		Title: it.Title, SortTitle: it.SortTitle, IndexNumber: nint(it.IndexNumber),
		IndexNumberEnd: nint(it.IndexNumberEnd), ParentIndexNumber: nint(it.ParentIndexNumber),
		Year: nint(it.Year), PremiereDate: it.PremiereDate, SearchText: it.SearchText,
		UpdatedAt: db.Millis(it.UpdatedAt), ID: it.ID,
	}))
}

func (x itemRepo) SetRuntime(ctx context.Context, id string, runtimeMs *int64) error {
	return mapErr(x.w.SetItemRuntime(ctx, gen.SetItemRuntimeParams{RuntimeMs: nint64(runtimeMs), ID: id}))
}

func (x itemRepo) Delete(ctx context.Context, id string) error {
	// Watchlist entries that name a TMDb title go back to waiting for it.
	if err := x.w.DetachWatchlistItem(ctx, nstr(id)); err != nil {
		return mapErr(err)
	}
	return mapErr(x.w.DeleteItem(ctx, id))
}

func (x itemRepo) CountChildren(ctx context.Context, parentID string) (int64, error) {
	n, err := x.r.CountItemChildren(ctx, nstr(parentID))
	return n, mapErr(err)
}

func (x itemRepo) RefreshAvailability(ctx context.Context, libraryID string) error {
	if err := x.w.RefreshLeafAvailability(ctx, libraryID); err != nil {
		return mapErr(err)
	}
	for _, kind := range []string{"season", "show", "album", "artist", "photoalbum", "photoalbum", "photoalbum", "photoalbum", "photoalbum", "photoalbum"} {
		if err := x.w.RefreshContainerAvailability(ctx, gen.RefreshContainerAvailabilityParams{LibraryID: libraryID, Kind: kind}); err != nil {
			return mapErr(err)
		}
	}
	if err := x.w.RefreshAlbumRuntimes(ctx, libraryID); err != nil {
		return mapErr(err)
	}
	return nil
}

func (x itemRepo) DeleteUnavailable(ctx context.Context, libraryID string) (int64, error) {
	if err := x.w.DetachWatchlistUnavailable(ctx, libraryID); err != nil {
		return 0, mapErr(err)
	}
	n, err := x.w.DeleteUnavailableLeaves(ctx, libraryID)
	if err != nil {
		return 0, mapErr(err)
	}
	for _, kind := range []string{"season", "show", "album", "artist", "photoalbum", "photoalbum", "photoalbum", "photoalbum", "photoalbum", "photoalbum"} {
		m, err := x.w.DeleteEmptyContainers(ctx, gen.DeleteEmptyContainersParams{LibraryID: libraryID, Kind: kind})
		if err != nil {
			return n, mapErr(err)
		}
		n += m
	}
	return n, nil
}

type cardRow struct {
	ID, Kind, Title, SortTitle             string
	Year, RuntimeMs, Index, ParentIndex    sql.NullInt64
	AddedAt                                int64
	ShowID                                 sql.NullString
	Played, PositionMs, Episodes, Unplayed int64
	Poster, Backdrop                       string
}

func (c cardRow) card() *domain.ItemCard {
	return &domain.ItemCard{
		ID: c.ID, Kind: domain.ItemKind(c.Kind), Title: c.Title, SortTitle: c.SortTitle, Year: intp(c.Year),
		IndexNumber: intp(c.Index), ParentIndexNumber: intp(c.ParentIndex), RuntimeMs: int64p(c.RuntimeMs),
		AddedAt: db.FromMillis(c.AddedAt), ShowID: c.ShowID.String, Played: c.Played != 0,
		PositionMs: c.PositionMs, EpisodeCount: c.Episodes, UnplayedCount: c.Unplayed,
		PosterID: c.Poster, BackdropID: c.Backdrop,
	}
}

func (x itemRepo) TopCards(ctx context.Context, userID, libraryID, sort, genre string, limit, offset int) ([]*domain.ItemCard, error) {
	return x.TopCardsOfKind(ctx, userID, libraryID, "", sort, genre, limit, offset)
}

func (x itemRepo) TopCardsOfKind(ctx context.Context, userID, libraryID string, kind domain.ItemKind, sort, genre string, limit, offset int) ([]*domain.ItemCard, error) {
	rows, err := x.r.ListTopCards(ctx, gen.ListTopCardsParams{
		UserID: userID, Sort: sort, LibraryID: libraryID, OnlyKind: string(kind), Genre: genre, RowLimit: int64(limit), RowOffset: int64(offset),
	})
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

func (x itemRepo) CountTop(ctx context.Context, userID, libraryID, genre string) (int64, error) {
	return x.CountTopOfKind(ctx, userID, libraryID, "", genre)
}

func (x itemRepo) CountTopOfKind(ctx context.Context, userID, libraryID string, kind domain.ItemKind, genre string) (int64, error) {
	n, err := x.r.CountTopCards(ctx, gen.CountTopCardsParams{LibraryID: libraryID, OnlyKind: string(kind), Genre: genre, UserID: userID})
	return n, mapErr(err)
}

func (x itemRepo) ChildCards(ctx context.Context, userID, parentID string) ([]*domain.ItemCard, error) {
	rows, err := x.r.ListChildCards(ctx, gen.ListChildCardsParams{UserID: userID, ParentID: nstr(parentID)})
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

func (x itemRepo) ContinueWatching(ctx context.Context, userID string, limit int) ([]*domain.ItemCard, error) {
	rows, err := x.r.ListContinueWatching(ctx, gen.ListContinueWatchingParams{UserID: userID, RowLimit: int64(limit)})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.ItemCard, len(rows))
	for i, r := range rows {
		out[i] = &domain.ItemCard{
			ID: r.ID, Kind: domain.ItemKind(r.Kind), Title: r.Title, Year: intp(r.Year), RuntimeMs: int64p(r.RuntimeMs),
			IndexNumber: intp(r.IndexNumber), ParentIndexNumber: intp(r.ParentIndexNumber), ShowID: r.ShowID.String,
			ShowTitle: r.ShowTitle, PositionMs: r.PositionMs, LastPlayedAt: tptr(r.LastPlayedAt),
			PosterID: r.PosterID, BackdropID: r.BackdropID,
		}
	}
	return out, nil
}

func (x itemRepo) RecentlyAdded(ctx context.Context, userID string, limit int) ([]*domain.ItemCard, error) {
	rows, err := x.r.ListRecentlyAdded(ctx, gen.ListRecentlyAddedParams{UserID: userID, RowLimit: int64(limit)})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.ItemCard, len(rows))
	for i, r := range rows {
		out[i] = &domain.ItemCard{
			ID: r.ID, Kind: domain.ItemKind(r.Kind), Title: r.Title, Year: intp(r.Year), RuntimeMs: int64p(r.RuntimeMs),
			IndexNumber: intp(r.IndexNumber), ParentIndexNumber: intp(r.ParentIndexNumber), ShowID: r.ShowID.String,
			ShowTitle: r.ShowTitle, AddedAt: db.FromMillis(r.AddedAt), PosterID: r.PosterID, BackdropID: r.BackdropID,
		}
	}
	return out, nil
}

// ── media ────────────────────────────────────────────────────────────────

type mediaRepo repos

func toVersion(v gen.MediaVersion) *domain.Version {
	return &domain.Version{
		ID: v.ID, ItemID: v.ItemID, VersionKey: v.VersionKey, Edition: v.Edition, Label: v.Label,
		Container: v.Container, DurationMs: int64p(v.DurationMs), Bitrate: int64p(v.Bitrate), Width: intp(v.Width),
		Height: intp(v.Height), VideoCodec: v.VideoCodec, AudioCodec: v.AudioCodec, HDRFormat: v.HdrFormat,
		CreatedAt: db.FromMillis(v.CreatedAt),
	}
}

func toFile(f gen.MediaFile) *domain.MediaFile {
	return &domain.MediaFile{
		ID: f.ID, VersionID: f.VersionID, LibraryID: f.LibraryID, PartIndex: int(f.PartIndex), Path: f.Path,
		Size: f.Size, Mtime: db.FromMillis(f.Mtime), ContentHash: f.ContentHash, Container: f.Container,
		DurationMs: int64p(f.DurationMs), Bitrate: int64p(f.Bitrate), Probe: f.Probe, ProbeError: f.ProbeError,
		ProbedAt: tptr(f.ProbedAt), MissingSince: tptr(f.MissingSince), CreatedAt: db.FromMillis(f.CreatedAt),
		UpdatedAt: db.FromMillis(f.UpdatedAt),
	}
}

func toStream(s gen.MediaStream) *domain.Stream {
	return &domain.Stream{
		ID: s.ID, FileID: s.FileID, Index: int(s.StreamIndex), Kind: s.Kind, Codec: s.Codec, Profile: s.Profile,
		Level: intp(s.Level), Language: s.Language, Title: s.Title, Default: s.IsDefault != 0,
		Forced: s.IsForced != 0, External: s.IsExternal != 0, ExternalPath: s.ExternalPath, Width: intp(s.Width),
		Height: intp(s.Height), FrameRate: floatp(s.FrameRate), PixFmt: s.PixFmt, BitDepth: intp(s.BitDepth),
		ColorTransfer: s.ColorTransfer, ColorPrimaries: s.ColorPrimaries, HDRFormat: s.HdrFormat,
		DVProfile: intp(s.DvProfile), Channels: intp(s.Channels), ChannelLayout: s.ChannelLayout,
		SampleRate: intp(s.SampleRate), Bitrate: int64p(s.Bitrate),
	}
}

func (x mediaRepo) InsertVersion(ctx context.Context, v *domain.Version) error {
	return mapErr(x.w.InsertVersion(ctx, gen.InsertVersionParams{
		ID: v.ID, ItemID: v.ItemID, VersionKey: v.VersionKey, Edition: v.Edition, Label: v.Label,
		CreatedAt: db.Millis(v.CreatedAt),
	}))
}

func (x mediaRepo) GetVersion(ctx context.Context, id string) (*domain.Version, error) {
	v, err := x.r.GetVersion(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return toVersion(v), nil
}

func (x mediaRepo) GetVersionByKey(ctx context.Context, itemID, key string) (*domain.Version, error) {
	v, err := x.r.GetVersionByKey(ctx, gen.GetVersionByKeyParams{ItemID: itemID, VersionKey: key})
	if err != nil {
		return nil, mapErr(err)
	}
	return toVersion(v), nil
}

func (x mediaRepo) UpdateVersionMedia(ctx context.Context, v *domain.Version) error {
	return mapErr(x.w.UpdateVersionMedia(ctx, gen.UpdateVersionMediaParams{
		Label: v.Label, Container: v.Container, DurationMs: nint64(v.DurationMs), Bitrate: nint64(v.Bitrate),
		Width: nint(v.Width), Height: nint(v.Height), VideoCodec: v.VideoCodec, AudioCodec: v.AudioCodec,
		HdrFormat: v.HDRFormat, ID: v.ID,
	}))
}

func (x mediaRepo) ListVersions(ctx context.Context, itemID string) ([]*domain.Version, error) {
	rows, err := x.r.ListVersionsByItem(ctx, itemID)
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
	return mapErr(x.w.DeleteVersion(ctx, id))
}

func (x mediaRepo) CountFilesInVersion(ctx context.Context, versionID string) (int64, error) {
	n, err := x.r.CountFilesInVersion(ctx, versionID)
	return n, mapErr(err)
}

func (x mediaRepo) CountVersions(ctx context.Context, itemID string) (int64, error) {
	n, err := x.r.CountVersionsInItem(ctx, itemID)
	return n, mapErr(err)
}

func (x mediaRepo) InsertFile(ctx context.Context, f *domain.MediaFile) error {
	return mapErr(x.w.InsertFile(ctx, gen.InsertFileParams{
		ID: f.ID, VersionID: f.VersionID, LibraryID: f.LibraryID, PartIndex: int64(f.PartIndex), Path: f.Path,
		Size: f.Size, Mtime: db.Millis(f.Mtime), ContentHash: f.ContentHash, CreatedAt: db.Millis(f.CreatedAt),
		UpdatedAt: db.Millis(f.UpdatedAt),
	}))
}

func (x mediaRepo) GetFile(ctx context.Context, id string) (*domain.MediaFile, error) {
	f, err := x.r.GetFile(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return toFile(f), nil
}

func (x mediaRepo) ListFilesByLibrary(ctx context.Context, libraryID string) ([]*domain.MediaFile, error) {
	rows, err := x.r.ListFilesByLibrary(ctx, libraryID)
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
	rows, err := x.r.ListFilesByVersion(ctx, versionID)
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
	f, err := x.r.FindMissingFileByHash(ctx, gen.FindMissingFileByHashParams{LibraryID: libraryID, ContentHash: hash, Size: size})
	if err != nil {
		return nil, mapErr(err)
	}
	return toFile(f), nil
}

func (x mediaRepo) UpdateFileStat(ctx context.Context, id string, size int64, mtime time.Time, hash string) error {
	return mapErr(x.w.UpdateFileStat(ctx, gen.UpdateFileStatParams{
		Size: size, Mtime: db.Millis(mtime), ContentHash: hash, UpdatedAt: db.Millis(db.Now()), ID: id,
	}))
}

func (x mediaRepo) UpdateFileProbe(ctx context.Context, f *domain.MediaFile) error {
	if f.Probe == "" {
		f.Probe = "{}"
	}
	return mapErr(x.w.UpdateFileProbe(ctx, gen.UpdateFileProbeParams{
		Container: f.Container, DurationMs: nint64(f.DurationMs), Bitrate: nint64(f.Bitrate), Probe: f.Probe,
		ProbeError: f.ProbeError, ProbedAt: nms(f.ProbedAt), UpdatedAt: db.Millis(db.Now()), ID: f.ID,
	}))
}

func (x mediaRepo) MoveFile(ctx context.Context, id, path, versionID string, part int, mtime time.Time) error {
	return mapErr(x.w.MoveFile(ctx, gen.MoveFileParams{
		Path: path, VersionID: versionID, PartIndex: int64(part), Mtime: db.Millis(mtime),
		UpdatedAt: db.Millis(db.Now()), ID: id,
	}))
}

func (x mediaRepo) MarkFileMissing(ctx context.Context, id string, at time.Time) error {
	return mapErr(x.w.MarkFileMissing(ctx, gen.MarkFileMissingParams{MissingSince: ms(at), ID: id}))
}

func (x mediaRepo) ClearFileMissing(ctx context.Context, id string) error {
	return mapErr(x.w.ClearFileMissing(ctx, gen.ClearFileMissingParams{UpdatedAt: db.Millis(db.Now()), ID: id}))
}

func (x mediaRepo) ReplaceStreams(ctx context.Context, fileID string, streams []*domain.Stream) error {
	if err := x.w.DeleteStreamsByFile(ctx, fileID); err != nil {
		return mapErr(err)
	}
	for _, s := range streams {
		if s.ID == "" {
			s.ID = db.NewID()
		}
		s.FileID = fileID
		err := x.w.InsertStream(ctx, gen.InsertStreamParams{
			ID: s.ID, FileID: fileID, StreamIndex: int64(s.Index), Kind: s.Kind, Codec: s.Codec, Profile: s.Profile,
			Level: nint(s.Level), Language: s.Language, Title: s.Title, IsDefault: b2i(s.Default),
			IsForced: b2i(s.Forced), IsExternal: b2i(s.External), ExternalPath: s.ExternalPath, Width: nint(s.Width),
			Height: nint(s.Height), FrameRate: nfloat(s.FrameRate), PixFmt: s.PixFmt, BitDepth: nint(s.BitDepth),
			ColorTransfer: s.ColorTransfer, ColorPrimaries: s.ColorPrimaries, HdrFormat: s.HDRFormat,
			DvProfile: nint(s.DVProfile), Channels: nint(s.Channels), ChannelLayout: s.ChannelLayout,
			SampleRate: nint(s.SampleRate), Bitrate: nint64(s.Bitrate),
		})
		if err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x mediaRepo) GetStream(ctx context.Context, id string) (*domain.Stream, error) {
	s, err := x.r.GetStream(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return toStream(s), nil
}

func (x mediaRepo) ListStreams(ctx context.Context, fileID string) ([]*domain.Stream, error) {
	rows, err := x.r.ListStreamsByFile(ctx, fileID)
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
	if err := x.w.DeleteChaptersByFile(ctx, fileID); err != nil {
		return mapErr(err)
	}
	for _, c := range chapters {
		if c.ID == "" {
			c.ID = db.NewID()
		}
		c.FileID = fileID
		err := x.w.InsertChapter(ctx, gen.InsertChapterParams{
			ID: c.ID, FileID: fileID, Idx: int64(c.Index), StartMs: c.StartMs, EndMs: c.EndMs, Title: c.Title,
		})
		if err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x mediaRepo) ListChapters(ctx context.Context, fileID string) ([]*domain.Chapter, error) {
	rows, err := x.r.ListChaptersByFile(ctx, fileID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.Chapter, len(rows))
	for i, r := range rows {
		out[i] = &domain.Chapter{ID: r.ID, FileID: r.FileID, Index: int(r.Idx), StartMs: r.StartMs, EndMs: r.EndMs, Title: r.Title}
	}
	return out, nil
}

// ── user data ────────────────────────────────────────────────────────────

type userDataRepo repos

func (x userDataRepo) Get(ctx context.Context, userID, itemID string) (*domain.UserItemData, error) {
	d, err := x.r.GetUserItemData(ctx, gen.GetUserItemDataParams{UserID: userID, ItemID: itemID})
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.UserItemData{
		UserID: d.UserID, ItemID: d.ItemID, Played: d.Played != 0, PlayCount: int(d.PlayCount),
		PositionMs: d.PositionMs, LastPlayedAt: tptr(d.LastPlayedAt), Favorite: d.IsFavorite != 0,
		UpdatedAt: db.FromMillis(d.UpdatedAt), Locator: d.Locator,
	}, nil
}

func (x userDataRepo) Upsert(ctx context.Context, d *domain.UserItemData) error {
	return mapErr(x.w.UpsertUserItemData(ctx, gen.UpsertUserItemDataParams{
		UserID: d.UserID, ItemID: d.ItemID, Played: b2i(d.Played), PlayCount: int64(d.PlayCount),
		PositionMs: d.PositionMs, LastPlayedAt: nms(d.LastPlayedAt), IsFavorite: b2i(d.Favorite),
		UpdatedAt: db.Millis(d.UpdatedAt), Locator: d.Locator,
	}))
}

// Copy moves what people keep about one item to another (a title that moved
// to a new item): watch state, thumbs, hidden flags and watchlist entries.
func (x userDataRepo) Copy(ctx context.Context, fromItemID, toItemID string) error {
	if err := x.w.CopyUserItemData(ctx, gen.CopyUserItemDataParams{ToItemID: toItemID, FromItemID: fromItemID}); err != nil {
		return mapErr(err)
	}
	if err := x.w.CopyUserRatings(ctx, gen.CopyUserRatingsParams{ToItemID: toItemID, FromItemID: fromItemID}); err != nil {
		return mapErr(err)
	}
	if err := x.w.CopyHiddenWatching(ctx, gen.CopyHiddenWatchingParams{ToItemID: toItemID, FromItemID: fromItemID}); err != nil {
		return mapErr(err)
	}
	return mapErr(x.w.MoveWatchlistItem(ctx, gen.MoveWatchlistItemParams{ToItemID: nstr(toItemID), FromItemID: nstr(fromItemID)}))
}

func (x mediaRepo) ExternalSubtitlePaths(ctx context.Context, libraryID string) (map[string][]string, error) {
	rows, err := x.r.ListExternalSubtitlePaths(ctx, libraryID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := map[string][]string{}
	for _, r := range rows {
		out[r.FileID] = append(out[r.FileID], r.ExternalPath)
	}
	return out, nil
}

func (x mediaRepo) DeleteMissingFiles(ctx context.Context, libraryID string) (int64, error) {
	n, err := x.w.DeleteMissingFiles(ctx, libraryID)
	return n, mapErr(err)
}

func (x mediaRepo) DeleteEmptyVersions(ctx context.Context, libraryID string) (int64, error) {
	n, err := x.w.DeleteEmptyVersions(ctx, libraryID)
	return n, mapErr(err)
}

func writeMode(m string) string { return db.WriteModeOrDefault(m) }
