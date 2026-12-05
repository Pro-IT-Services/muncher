package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/images"
	"muncher/internal/library"
	"muncher/internal/library/naming"
)

type jfItemsResult struct {
	Items            []*jfItemDto `json:"Items"`
	TotalRecordCount int          `json:"TotalRecordCount"`
	StartIndex       int          `json:"StartIndex"`
}

type jfUserData struct {
	PlaybackPositionTicks int64    `json:"PlaybackPositionTicks"`
	PlayCount             int      `json:"PlayCount"`
	IsFavorite            bool     `json:"IsFavorite"`
	Played                bool     `json:"Played"`
	Key                   string   `json:"Key"`
	ItemID                string   `json:"ItemId"`
	LastPlayedDate        string   `json:"LastPlayedDate,omitempty"`
	PlayedPercentage      *float64 `json:"PlayedPercentage,omitempty"`
	UnplayedItemCount     *int     `json:"UnplayedItemCount,omitempty"`
	// Rating and Likes are the person's thumbs: up is 10 and true, down 0
	// and false; left out when they have not rated the title.
	Rating *float64 `json:"Rating,omitempty"`
	Likes  *bool    `json:"Likes,omitempty"`
}

type jfNameID struct {
	Name string `json:"Name"`
	ID   string `json:"Id"`
}

type jfPerson struct {
	Name            string `json:"Name"`
	ID              string `json:"Id"`
	Role            string `json:"Role,omitempty"`
	Type            string `json:"Type"`
	PrimaryImageTag string `json:"PrimaryImageTag,omitempty"`
}

// jfItemDto is Jellyfin's BaseItemDto, with the fields apps use.
type jfItemDto struct {
	Name                    string            `json:"Name"`
	OriginalTitle           string            `json:"OriginalTitle,omitempty"`
	ServerID                string            `json:"ServerId"`
	ID                      string            `json:"Id"`
	Etag                    string            `json:"Etag,omitempty"`
	DateCreated             string            `json:"DateCreated,omitempty"`
	CanDelete               bool              `json:"CanDelete"`
	CanDownload             bool              `json:"CanDownload"`
	SortName                string            `json:"SortName,omitempty"`
	PremiereDate            string            `json:"PremiereDate,omitempty"`
	OfficialRating          string            `json:"OfficialRating,omitempty"`
	Overview                string            `json:"Overview,omitempty"`
	Taglines                []string          `json:"Taglines,omitempty"`
	Genres                  []string          `json:"Genres,omitempty"`
	CommunityRating         *float64          `json:"CommunityRating,omitempty"`
	CriticRating            *float64          `json:"CriticRating,omitempty"`
	RunTimeTicks            *int64            `json:"RunTimeTicks,omitempty"`
	ProductionYear          *int              `json:"ProductionYear,omitempty"`
	IndexNumber             *int              `json:"IndexNumber,omitempty"`
	IndexNumberEnd          *int              `json:"IndexNumberEnd,omitempty"`
	ParentIndexNumber       *int              `json:"ParentIndexNumber,omitempty"`
	ProviderIds             map[string]string `json:"ProviderIds"`
	IsFolder                bool              `json:"IsFolder"`
	ParentID                string            `json:"ParentId,omitempty"`
	Type                    string            `json:"Type"`
	People                  []jfPerson        `json:"People,omitempty"`
	Studios                 []jfNameID        `json:"Studios,omitempty"`
	GenreItems              []jfNameID        `json:"GenreItems,omitempty"`
	UserData                *jfUserData       `json:"UserData,omitempty"`
	ChildCount              *int              `json:"ChildCount,omitempty"`
	RecursiveItemCount      *int              `json:"RecursiveItemCount,omitempty"`
	SeriesName              string            `json:"SeriesName,omitempty"`
	SeriesID                string            `json:"SeriesId,omitempty"`
	SeasonID                string            `json:"SeasonId,omitempty"`
	SeasonName              string            `json:"SeasonName,omitempty"`
	PrimaryImageAspectRatio *float64          `json:"PrimaryImageAspectRatio,omitempty"`
	ImageTags               map[string]string `json:"ImageTags"`
	BackdropImageTags       []string          `json:"BackdropImageTags"`
	ParentBackdropItemID    string            `json:"ParentBackdropItemId,omitempty"`
	ParentBackdropImageTags []string          `json:"ParentBackdropImageTags,omitempty"`
	SeriesPrimaryImageTag   string            `json:"SeriesPrimaryImageTag,omitempty"`
	ParentLogoItemID        string            `json:"ParentLogoItemId,omitempty"`
	ParentLogoImageTag      string            `json:"ParentLogoImageTag,omitempty"`
	ParentThumbItemID       string            `json:"ParentThumbItemId,omitempty"`
	ParentThumbImageTag     string            `json:"ParentThumbImageTag,omitempty"`
	LocationType            string            `json:"LocationType"`
	MediaType               string            `json:"MediaType"`
	VideoType               string            `json:"VideoType,omitempty"`
	CollectionType          string            `json:"CollectionType,omitempty"`
	Status                  string            `json:"Status,omitempty"`
	Container               string            `json:"Container,omitempty"`
	Width                   int               `json:"Width,omitempty"`
	Height                  int               `json:"Height,omitempty"`
	HasSubtitles            bool              `json:"HasSubtitles,omitempty"`
	MediaSources            []*jfMediaSource  `json:"MediaSources,omitempty"`
	MediaStreams            []*jfMediaStream  `json:"MediaStreams,omitempty"`
	Chapters                []any             `json:"Chapters,omitempty"`
	LockData                bool              `json:"LockData"`

	// Music.
	Album                string     `json:"Album,omitempty"`
	AlbumID              string     `json:"AlbumId,omitempty"`
	AlbumPrimaryImageTag string     `json:"AlbumPrimaryImageTag,omitempty"`
	NormalizationGain    *float64   `json:"NormalizationGain,omitempty"` // dB, from ReplayGain tags
	HasLyrics            bool       `json:"HasLyrics,omitempty"`
	AlbumArtist          string     `json:"AlbumArtist,omitempty"`
	AlbumArtists         []jfNameID `json:"AlbumArtists,omitempty"`
	Artists              []string   `json:"Artists,omitempty"`
	ArtistItems          []jfNameID `json:"ArtistItems,omitempty"`
	AlbumCount           *int       `json:"AlbumCount,omitempty"`
	SongCount            *int       `json:"SongCount,omitempty"`
	PlaylistItemID       string     `json:"PlaylistItemId,omitempty"`
}

var jfTypes = map[domain.ItemKind]string{
	domain.ItemMovie: "Movie", domain.ItemShow: "Series", domain.ItemSeason: "Season", domain.ItemEpisode: "Episode",
	domain.ItemArtist: "MusicArtist", domain.ItemAlbum: "MusicAlbum", domain.ItemTrack: "Audio",
	domain.ItemAudiobook: "AudioBook", domain.ItemBook: "Book",
	domain.ItemPhotoAlbum: "PhotoAlbum", domain.ItemPhoto: "Photo", domain.ItemHomeVideo: "Video",
}

// jfKinds turns IncludeItemTypes into item kinds; ok is false when only
// kinds Muncher does not have were asked for.
func jfKinds(types []string) (kinds []domain.ItemKind, ok bool) {
	if len(types) == 0 {
		return nil, true
	}
	for _, t := range types {
		switch strings.ToLower(t) {
		case "movie":
			kinds = append(kinds, domain.ItemMovie)
		case "series":
			kinds = append(kinds, domain.ItemShow)
		case "season":
			kinds = append(kinds, domain.ItemSeason)
		case "episode", "video":
			kinds = append(kinds, domain.ItemEpisode)
			if strings.EqualFold(t, "video") {
				kinds = append(kinds, domain.ItemMovie, domain.ItemHomeVideo)
			}
		case "musicartist":
			kinds = append(kinds, domain.ItemArtist)
		case "musicalbum":
			kinds = append(kinds, domain.ItemAlbum)
		case "audio":
			kinds = append(kinds, domain.ItemTrack)
		case "audiobook":
			kinds = append(kinds, domain.ItemAudiobook)
		case "book":
			kinds = append(kinds, domain.ItemBook)
		case "photo":
			kinds = append(kinds, domain.ItemPhoto)
		case "photoalbum", "folder":
			kinds = append(kinds, domain.ItemPhotoAlbum)
		}
	}
	return kinds, len(kinds) > 0
}

// genreID is a stable id for a genre name (Jellyfin apps expect UUIDs).
var genreSpace = uuid.MustParse("6f1c6d4e-3c1f-4e7b-9c49-1d7f0a8d2e55")

func genreID(name string) string {
	return jfID(uuid.NewSHA1(genreSpace, []byte(naming.Fold(name))).String())
}

// jfCtx caches lookups while one answer is built.
type jfCtx struct {
	ctx   context.Context
	user  *domain.User
	items map[string]*domain.Item
	imgs  map[string][]*domain.Image
	// Translations in the viewer's language, loaded once per answer for all
	// the items in it (tr stays nil when the viewer reads the server's language).
	tr       *localizer
	trLoaded map[string]bool
	trOff    bool
	// The viewer's thumbs, loaded once per answer.
	thumbs       map[string]int
	thumbsLoaded bool
	// Genre names in the viewer's language, loaded on first use.
	genres       *genreNames
	genresLoaded bool
}

// genre is a stored genre's name for the viewer.
func (c *jfCtx) genre(s *jfServer, stored string) string {
	return c.genreNames(s).name(stored)
}

func (c *jfCtx) genreNames(s *jfServer) *genreNames {
	if !c.genresLoaded {
		c.genres, c.genresLoaded = s.server.genreNames(c.ctx, c.user), true
	}
	return c.genres
}

// preload loads the translations of items not loaded yet.
func (c *jfCtx) preload(s *jfServer, ids ...string) {
	if c.trOff {
		return
	}
	if c.trLoaded == nil {
		c.trLoaded = map[string]bool{}
	}
	var need []string
	for _, id := range ids {
		if id != "" && !c.trLoaded[id] {
			c.trLoaded[id] = true
			need = append(need, id)
		}
	}
	if len(need) == 0 {
		return
	}
	l := s.localizer(c.ctx, c.user, need...)
	if l == nil {
		c.trOff = true
		return
	}
	if c.tr == nil {
		c.tr = l
		return
	}
	for k, v := range l.tr {
		c.tr.tr[k] = v
	}
}

func (s *jfServer) newCtx(r *http.Request) *jfCtx {
	return &jfCtx{ctx: r.Context(), user: s.user(r), items: map[string]*domain.Item{}, imgs: map[string][]*domain.Image{}}
}

func (c *jfCtx) item(s *jfServer, id string) *domain.Item {
	if it, ok := c.items[id]; ok {
		return it
	}
	it, err := s.Store.Items().Get(c.ctx, id)
	if err != nil {
		it = nil
	}
	c.items[id] = it
	return it
}

func (c *jfCtx) images(s *jfServer, id string) []*domain.Image {
	if im, ok := c.imgs[id]; ok {
		return im
	}
	im, _ := s.Store.Metadata().ItemImages(c.ctx, id)
	c.imgs[id] = im
	return im
}

// imageSet picks the image per Jellyfin image type: the selected one of
// each kind, and every backdrop.
type imageSet struct {
	primary, logo, thumb, banner string
	backdrops                    []string
}

func pickImages(list []*domain.Image, kind domain.ItemKind) imageSet {
	var out imageSet
	sel := selectedImages(list)
	switch kind {
	case domain.ItemEpisode:
		out.primary = sel[domain.ImageStill]
	default:
		out.primary = sel[domain.ImagePoster]
	}
	out.logo, out.thumb, out.banner = sel[domain.ImageLogo], sel["thumb"], sel["banner"]
	var backs []*domain.Image
	for _, m := range list {
		if m.Kind == domain.ImageBackdrop {
			backs = append(backs, m)
		}
	}
	sort.SliceStable(backs, func(i, j int) bool { return backs[i].Selected && !backs[j].Selected })
	for _, m := range backs {
		out.backdrops = append(out.backdrops, m.ID)
	}
	return out
}

func tagMap(set imageSet) map[string]string {
	m := map[string]string{}
	if set.primary != "" {
		m["Primary"] = set.primary
	}
	if set.logo != "" {
		m["Logo"] = set.logo
	}
	if set.thumb != "" {
		m["Thumb"] = set.thumb
	}
	if set.banner != "" {
		m["Banner"] = set.banner
	}
	return m
}

func nonNilTags(t []string) []string {
	if t == nil {
		return []string{}
	}
	return t
}

// dto builds an item's answer. card carries the viewer's watch state and
// counts; full adds people, studios and media sources.
func (s *jfServer) dto(c *jfCtx, it *domain.Item, card *domain.ItemCard, full bool) *jfItemDto {
	c.preload(s, it.ID, it.ShowID, it.ParentID)
	d := &jfItemDto{Name: c.tr.title(it.ID, it.Title), ServerID: s.serverID, ID: jfID(it.ID), Etag: jfID(it.ID)[:16],
		DateCreated: jfTime(it.AddedAt), SortName: it.SortTitle, OfficialRating: it.ContentRating, Overview: c.tr.overview(it.ID, it.Overview),
		CommunityRating: it.CommunityRating, ProductionYear: it.Year, IndexNumber: it.IndexNumber,
		IndexNumberEnd: it.IndexNumberEnd, ParentIndexNumber: it.ParentIndexNumber, Type: jfTypes[it.Kind],
		ProviderIds: map[string]string{}, LocationType: "FileSystem", MediaType: "Unknown", Status: it.Status,
		BackdropImageTags: []string{}}
	if it.OriginalTitle != it.Title {
		d.OriginalTitle = it.OriginalTitle
	}
	if t := c.tr.tagline(it.ID, it.Tagline); t != "" {
		d.Taglines = []string{t}
	}
	if it.PremiereDate != "" {
		d.PremiereDate = it.PremiereDate + "T00:00:00.0000000Z"
	}
	if it.RuntimeMs != nil {
		t := msToTicks(*it.RuntimeMs)
		d.RunTimeTicks = &t
	}
	switch it.Kind {
	case domain.ItemMovie, domain.ItemEpisode:
		d.MediaType, d.VideoType = "Video", "VideoFile"
	case domain.ItemTrack, domain.ItemAudiobook:
		d.MediaType = "Audio"
	case domain.ItemBook:
		d.MediaType = "Book"
	case domain.ItemPhoto:
		d.MediaType = "Photo"
	default:
		d.IsFolder = true
	}
	md := s.Store.Metadata()
	if ids, err := md.ExternalIDs(c.ctx, it.ID); err == nil {
		for k, v := range ids {
			switch k {
			case domain.ProviderTMDb:
				d.ProviderIds["Tmdb"] = v
			case domain.ProviderIMDb:
				d.ProviderIds["Imdb"] = v
			case domain.ProviderTVDB:
				d.ProviderIds["Tvdb"] = v
			case domain.ProviderMusicBrainz:
				switch it.Kind {
				case domain.ItemArtist:
					d.ProviderIds["MusicBrainzArtist"] = v
				case domain.ItemTrack:
					d.ProviderIds["MusicBrainzRecording"] = v
				}
			case domain.ProviderMusicBrainzAlbum:
				d.ProviderIds["MusicBrainzAlbum"] = v
			case domain.ProviderMusicBrainzGroup:
				d.ProviderIds["MusicBrainzReleaseGroup"] = v
			case domain.ProviderMusicBrainzAlbumArt:
				d.ProviderIds["MusicBrainzAlbumArtist"] = v
			}
		}
	}
	if rs, err := md.Ratings(c.ctx, it.ID); err == nil {
		for _, r := range rs {
			if r.Source == domain.RatingRottenTomatoes {
				v := r.Value
				d.CriticRating = &v
			}
		}
	}
	if tags, err := md.ItemTags(c.ctx, it.ID); err == nil {
		for _, t := range tags {
			switch t.Kind {
			case "genre":
				d.Genres = append(d.Genres, c.genre(s, t.Name))
				d.GenreItems = append(d.GenreItems, jfNameID{c.genre(s, t.Name), genreID(t.Name)})
			case "studio", "network":
				if full {
					d.Studios = append(d.Studios, jfNameID{t.Name, jfID(uuid.NewSHA1(genreSpace, []byte("studio:"+t.Name)).String())})
				}
			}
		}
	}

	// Artwork, borrowing from the season and show where Jellyfin does.
	own := pickImages(c.images(s, it.ID), it.Kind)
	d.ImageTags = tagMap(own)
	d.BackdropImageTags = nonNilTags(own.backdrops)
	if own.primary != "" {
		ratio := 2.0 / 3.0
		if it.Kind == domain.ItemEpisode {
			ratio = 16.0 / 9.0
		}
		if it.Kind.Music() {
			ratio = 1
		}
		d.PrimaryImageAspectRatio = &ratio
	}
	if it.Kind.Music() {
		s.musicFields(c, it, d)
	} else if it.ShowID != "" {
		show := c.item(s, it.ShowID)
		d.SeriesID = jfID(it.ShowID)
		if show != nil {
			d.SeriesName = c.tr.title(show.ID, show.Title)
			si := pickImages(c.images(s, show.ID), show.Kind)
			d.SeriesPrimaryImageTag = si.primary
			if len(own.backdrops) == 0 && len(si.backdrops) > 0 {
				d.ParentBackdropItemID, d.ParentBackdropImageTags = jfID(show.ID), si.backdrops
			}
			if si.logo != "" {
				d.ParentLogoItemID, d.ParentLogoImageTag = jfID(show.ID), si.logo
			}
			if si.thumb != "" {
				d.ParentThumbItemID, d.ParentThumbImageTag = jfID(show.ID), si.thumb
			}
		}
	}
	switch it.Kind {
	case domain.ItemEpisode:
		d.SeasonID, d.ParentID = jfID(it.ParentID), jfID(it.ParentID)
		if season := c.item(s, it.ParentID); season != nil {
			d.SeasonName = c.tr.title(season.ID, season.Title)
		}
	case domain.ItemSeason:
		d.ParentID = jfID(it.ShowID)
		if d.ImageTags["Primary"] == "" && d.SeriesPrimaryImageTag != "" {
			d.ImageTags["Primary"] = d.SeriesPrimaryImageTag
		}
	case domain.ItemAlbum, domain.ItemTrack:
		d.ParentID = jfID(it.ParentID)
	case domain.ItemPhotoAlbum, domain.ItemPhoto, domain.ItemHomeVideo:
		d.ParentID = jfID(it.LibraryID)
		if it.ParentID != "" {
			d.ParentID = jfID(it.ParentID)
		}
		if it.Kind != domain.ItemPhotoAlbum {
			if tag := s.photoTag(c, it); tag != "" {
				d.ImageTags["Primary"] = tag
			}
		}
	default:
		d.ParentID = jfID(it.LibraryID)
	}

	// Watch state.
	ud := &jfUserData{Key: jfID(it.ID), ItemID: jfID(it.ID)}
	if data, err := s.Store.UserData().Get(c.ctx, c.user.ID, it.ID); err == nil {
		ud.PlaybackPositionTicks, ud.PlayCount, ud.IsFavorite, ud.Played =
			msToTicks(data.PositionMs), data.PlayCount, data.Favorite, data.Played
		if data.LastPlayedAt != nil {
			ud.LastPlayedDate = jfTime(*data.LastPlayedAt)
		}
		if it.RuntimeMs != nil && *it.RuntimeMs > 0 && data.PositionMs > 0 {
			p := 100 * float64(data.PositionMs) / float64(*it.RuntimeMs)
			ud.PlayedPercentage = &p
		}
	}
	if ratable(it.Kind) {
		if !c.thumbsLoaded {
			c.thumbsLoaded, c.thumbs = true, map[string]int{}
			if rs, err := s.Store.Recommend().Ratings(c.ctx, c.user.ID); err == nil {
				for _, r := range rs {
					c.thumbs[r.ItemID] = r.Rating
				}
			}
		}
		if n := c.thumbs[it.ID]; n != 0 {
			rating, likes := 0.0, n > 0
			if likes {
				rating = 10
			}
			ud.Rating, ud.Likes = &rating, &likes
		}
	}
	if it.Kind == domain.ItemShow || it.Kind == domain.ItemSeason {
		total, unplayed := s.episodeCounts(c, it.ID)
		ud.UnplayedItemCount = &unplayed
		ud.Played = total > 0 && unplayed == 0
		d.RecursiveItemCount = &total
		if it.Kind == domain.ItemSeason {
			d.ChildCount = &total
		}
	}
	d.UserData = ud
	if it.Kind == domain.ItemShow {
		if n, err := s.Store.Items().CountChildren(c.ctx, it.ID); err == nil {
			cnt := int(n)
			d.ChildCount = &cnt
		}
	}

	if full {
		if credits, err := md.ItemCredits(c.ctx, it.ID); err == nil {
			for _, cr := range credits {
				d.People = append(d.People, jfPerson{Name: cr.Name, ID: jfID(cr.PersonID), Role: cr.Character,
					Type: jfPersonType(cr.Role), PrimaryImageTag: cr.ImageID})
			}
		}
	}
	if full && it.Kind == domain.ItemAudiobook {
		d.Chapters = s.bookChapters(c, it)
	}
	if full && it.Kind.HasFiles() {
		srcs, err := s.mediaSources(c.ctx, it, nil)
		if err == nil && len(srcs) > 0 {
			d.MediaSources = srcs
			d.MediaStreams = srcs[0].MediaStreams
			d.Container = srcs[0].Container
			for _, st := range srcs[0].MediaStreams {
				switch st.Type {
				case "Video":
					if d.Width == 0 {
						d.Width, d.Height = st.Width, st.Height
					}
				case "Subtitle":
					d.HasSubtitles = true
				}
			}
		}
	}
	return d
}

// episodeCounts counts the available episodes under a show or season, and
// those the viewer has not watched.
func (s *jfServer) episodeCounts(c *jfCtx, parentID string) (total, unplayed int) {
	q := domain.ItemQuery{UserID: c.user.ID, ParentID: parentID, Recursive: true, Kinds: []domain.ItemKind{domain.ItemEpisode}, Limit: 1}
	if _, n, err := s.Store.Items().Query(c.ctx, q); err == nil {
		total = int(n)
	}
	no := false
	q.Played = &no
	if _, n, err := s.Store.Items().Query(c.ctx, q); err == nil {
		unplayed = int(n)
	}
	return total, unplayed
}

func jfPersonType(role string) string {
	switch role {
	case "director":
		return "Director"
	case "writer":
		return "Writer"
	case "producer":
		return "Producer"
	case "composer":
		return "Composer"
	case "guest":
		return "GuestStar"
	case "creator":
		return "Creator"
	case "author":
		return "Author"
	case "narrator":
		return "Actor" // Jellyfin has no narrators; apps show them with the cast
	}
	return "Actor"
}

// dtos builds answers for ids, keeping only those the user may see.
func (s *jfServer) dtos(c *jfCtx, ids []string, full bool) []*jfItemDto {
	cards, err := s.Store.Items().Cards(c.ctx, c.user.ID, ids)
	if err != nil {
		s.Log.Warn("item cards", "err", err)
		return []*jfItemDto{}
	}
	out := make([]*jfItemDto, 0, len(cards))
	all := make([]string, 0, 2*len(cards))
	for _, card := range cards {
		all = append(all, card.ID, card.ShowID)
	}
	c.preload(s, all...)
	for _, card := range cards {
		it := c.item(s, card.ID)
		if it == nil {
			continue
		}
		out = append(out, s.dto(c, it, card, full))
	}
	return out
}

// visibleItem loads an item the user may see; ok is false after answering.
func (s *jfServer) visibleItem(w http.ResponseWriter, r *http.Request, rawID string) (*domain.Item, bool) {
	id := fromJFID(rawID)
	vis, err := s.Store.Items().Visible(r.Context(), s.user(r).ID, id)
	if err != nil || !vis {
		jfError(w, http.StatusNotFound, "Item not found")
		return nil, false
	}
	it, err := s.Store.Items().Get(r.Context(), id)
	if err != nil {
		jfError(w, http.StatusNotFound, "Item not found")
		return nil, false
	}
	return it, true
}

// ── libraries ────────────────────────────────────────────────────────────

func (s *jfServer) views(ctx context.Context, u *domain.User) ([]*domain.Library, error) {
	libs, err := s.Store.Libraries().List(ctx)
	if err != nil {
		return nil, err
	}
	var out []*domain.Library
	for _, l := range libs {
		if ok, err := s.Store.Users().LibraryVisible(ctx, u.ID, l.ID); err == nil && ok {
			out = append(out, l)
		}
	}
	return out, nil
}

func (s *jfServer) viewDto(l *domain.Library) *jfItemDto {
	ct := "movies"
	switch l.Kind {
	case domain.LibraryShows:
		ct = "tvshows"
	case domain.LibraryMusic:
		ct = "music"
	case domain.LibraryBooks:
		ct = "books"
	case domain.LibraryPhotos:
		ct = "homevideos"
	case domain.LibraryAnime, domain.LibraryDocumentaries:
		ct = "mixed" // movies and shows together
	}
	return &jfItemDto{Name: l.Name, ServerID: s.serverID, ID: jfID(l.ID), Etag: jfID(l.ID)[:16], DateCreated: jfTime(l.CreatedAt),
		SortName: strings.ToLower(l.Name), ProviderIds: map[string]string{}, IsFolder: true, Type: "CollectionFolder",
		CollectionType: ct, LocationType: "FileSystem", MediaType: "Unknown", ImageTags: map[string]string{},
		BackdropImageTags: []string{}, UserData: &jfUserData{Key: jfID(l.ID), ItemID: jfID(l.ID)}}
}

func (s *jfServer) jfViews(w http.ResponseWriter, r *http.Request) {
	libs, err := s.views(r.Context(), s.user(r))
	if err != nil {
		s.Log.Error("views", "err", err)
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	out := jfItemsResult{Items: []*jfItemDto{}}
	music := false
	for _, l := range libs {
		out.Items = append(out.Items, s.viewDto(l))
		music = music || l.Kind == domain.LibraryMusic
	}
	if music {
		out.Items = append(out.Items, s.playlistsViewDto())
	}
	out.TotalRecordCount = len(out.Items)
	jfJSON(w, http.StatusOK, out)
}

// libraryOf finds a library the user may see by id.
func (s *jfServer) libraryOf(ctx context.Context, u *domain.User, id string) *domain.Library {
	l, err := s.Store.Libraries().Get(ctx, id)
	if err != nil {
		return nil
	}
	if ok, err := s.Store.Users().LibraryVisible(ctx, u.ID, l.ID); err != nil || !ok {
		return nil
	}
	return l
}

// genres lists the genres of one library, or of every library the user sees.
func (s *jfServer) genres(c *jfCtx, libraryID string) []domain.GenreCount {
	libs := []string{libraryID}
	if libraryID == "" {
		libs = nil
		views, _ := s.views(c.ctx, c.user)
		for _, l := range views {
			libs = append(libs, l.ID)
		}
	}
	seen := map[string]bool{}
	var out []domain.GenreCount
	for _, id := range libs {
		gs, err := s.Store.Metadata().LibraryGenres(c.ctx, c.user.ID, id)
		if err != nil {
			s.Log.Warn("genres", "err", err)
			continue
		}
		for _, g := range gs {
			if !seen[g.Name] {
				seen[g.Name] = true
				out = append(out, g)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ── item lists ───────────────────────────────────────────────────────────

var jfSorts = map[string]string{
	"sortname": domain.QuerySortTitle, "name": domain.QuerySortTitle, "seriessortname": domain.QuerySortTitle,
	"datecreated": domain.QuerySortAdded, "datelastcontentadded": domain.QuerySortAdded,
	"premieredate": domain.QuerySortPremiere, "productionyear": domain.QuerySortYear,
	"communityrating": domain.QuerySortRating, "criticrating": domain.QuerySortRating,
	"dateplayed": domain.QuerySortPlayed, "random": domain.QuerySortRandom,
	"indexnumber": domain.QuerySortIndex, "parentindexnumber": domain.QuerySortIndex, "airedepisodeorder": domain.QuerySortIndex,
}

// itemQuery reads Jellyfin's list parameters. empty is true when the
// answer is known to be empty (only item types Muncher lacks).
func (s *jfServer) itemQuery(r *http.Request, c *jfCtx) (q domain.ItemQuery, empty bool, viewsOnly bool) {
	q.UserID = c.user.ID
	kinds, ok := jfKinds(jfList(r, "IncludeItemTypes"))
	if !ok {
		return q, true, false
	}
	q.Kinds = kinds
	if ex, _ := jfKinds(jfList(r, "ExcludeItemTypes")); len(ex) > 0 {
		if len(q.Kinds) == 0 {
			q.Kinds = []domain.ItemKind{domain.ItemMovie, domain.ItemShow, domain.ItemSeason, domain.ItemEpisode}
		}
		q.Kinds = slices.DeleteFunc(q.Kinds, func(k domain.ItemKind) bool { return slices.Contains(ex, k) })
		if len(q.Kinds) == 0 {
			return q, true, false
		}
	}
	rec := jfQueryBool(r, "Recursive")
	q.Recursive = rec != nil && *rec
	if parent := jfQuery(r, "ParentId"); parent != "" {
		pid := fromJFID(parent)
		if l := s.libraryOf(c.ctx, c.user, pid); l != nil {
			q.LibraryIDs = []string{l.ID}
			if !q.Recursive || len(q.Kinds) == 0 {
				q.TopLevel = len(q.Kinds) == 0
			}
		} else if it := c.item(s, pid); it != nil {
			q.ParentID = it.ID
		} else {
			return q, true, false
		}
	} else if !q.Recursive && len(q.Kinds) == 0 && jfQuery(r, "Ids") == "" && jfQuery(r, "SearchTerm") == "" {
		return q, false, true
	}
	if s.musicFilters(r, c, &q) {
		return q, true, false
	}
	if ids := jfList(r, "Ids"); len(ids) > 0 {
		q.IDs = make([]string, len(ids))
		for i, id := range ids {
			q.IDs[i] = fromJFID(id)
		}
	}
	if term := strings.TrimSpace(jfQuery(r, "SearchTerm")); term != "" {
		cards, err := s.Store.Metadata().Search(c.ctx, c.user.ID, term, 200)
		if err != nil {
			return q, true, false
		}
		found := []string{}
		for _, cd := range cards {
			if q.IDs == nil || slices.Contains(q.IDs, cd.ID) {
				found = append(found, cd.ID)
			}
		}
		q.IDs = found
	}
	for _, f := range jfList(r, "Filters") {
		yes, no := true, false
		switch strings.ToLower(f) {
		case "isfavorite":
			q.Favorite = &yes
		case "isplayed":
			q.Played = &yes
		case "isunplayed":
			q.Played = &no
		case "isresumable":
			q.Resumable = true
		}
	}
	if b := jfQueryBool(r, "IsFavorite"); b != nil {
		q.Favorite = b
	}
	if b := jfQueryBool(r, "IsPlayed"); b != nil {
		q.Played = b
	}
	if g := jfQuery(r, "Genres"); g != "" {
		name, _, _ := strings.Cut(g, "|")
		q.Genre = naming.Fold(c.genreNames(s).stored(name))
	} else if gid := jfQuery(r, "GenreIds"); gid != "" {
		want, _, _ := strings.Cut(gid, ",")
		want = jfID(fromJFID(want))
		for _, g := range s.genres(c, "") {
			if genreID(g.Name) == want {
				q.Genre = naming.Fold(g.Name)
			}
		}
		if q.Genre == "" {
			return q, true, false
		}
	}
	if p := jfQuery(r, "PersonIds"); p != "" {
		first, _, _ := strings.Cut(p, ",")
		q.PersonID = fromJFID(first)
	}
	for _, y := range jfList(r, "Years") {
		if n, err := strconv.Atoi(y); err == nil {
			q.Years = append(q.Years, n)
		}
	}
	if n := jfQuery(r, "NameStartsWith"); n != "" {
		q.NameStartsWith = strings.ToLower(n)
	}
	sortBy := jfList(r, "SortBy")
	if len(sortBy) > 0 {
		q.Sort = jfSorts[strings.ToLower(sortBy[0])]
	}
	if order := jfList(r, "SortOrder"); len(order) > 0 && strings.EqualFold(order[0], "Descending") {
		q.Desc = true
	}
	q.Offset = max(0, jfQueryInt(r, "StartIndex", 0))
	q.Limit = jfQueryInt(r, "Limit", 0)
	if q.Limit < 0 || q.Limit > 1000 {
		q.Limit = 1000
	}
	return q, false, false
}

func wantsMediaSources(r *http.Request) bool {
	for _, f := range jfList(r, "Fields") {
		if strings.EqualFold(f, "MediaSources") || strings.EqualFold(f, "MediaStreams") {
			return true
		}
	}
	return false
}

func (s *jfServer) jfItems(w http.ResponseWriter, r *http.Request) {
	c := s.newCtx(r)
	if s.jfPlaylistQuery(w, r, c) {
		return
	}
	q, empty, viewsOnly := s.itemQuery(r, c)
	if viewsOnly {
		s.jfViews(w, r)
		return
	}
	if empty {
		jfJSON(w, http.StatusOK, jfItemsResult{Items: []*jfItemDto{}, StartIndex: q.Offset})
		return
	}
	ids, total, err := s.Store.Items().Query(c.ctx, q)
	if err != nil {
		s.Log.Error("jellyfin item query", "err", err)
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	jfJSON(w, http.StatusOK, jfItemsResult{Items: s.dtos(c, ids, wantsMediaSources(r)), TotalRecordCount: int(total), StartIndex: q.Offset})
}

func (s *jfServer) jfItem(w http.ResponseWriter, r *http.Request) {
	id := fromJFID(r.PathValue("id"))
	c := s.newCtx(r)
	if l := s.libraryOf(c.ctx, c.user, id); l != nil {
		jfJSON(w, http.StatusOK, s.viewDto(l))
		return
	}
	if jfID(id) == playlistsViewID {
		jfJSON(w, http.StatusOK, s.playlistsViewDto())
		return
	}
	if p := s.ownPlaylist(r, id); p != nil {
		jfJSON(w, http.StatusOK, s.playlistDto(c, p))
		return
	}
	it, ok := s.visibleItem(w, r, id)
	if !ok {
		return
	}
	cards, _ := s.Store.Items().Cards(c.ctx, c.user.ID, []string{it.ID})
	var card *domain.ItemCard
	if len(cards) == 1 {
		card = cards[0]
	}
	jfJSON(w, http.StatusOK, s.dto(c, it, card, true))
}

func (s *jfServer) jfLatest(w http.ResponseWriter, r *http.Request) {
	c := s.newCtx(r)
	limit := jfQueryInt(r, "Limit", 20)
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	q := domain.ItemQuery{UserID: c.user.ID, Sort: domain.QuerySortAdded, Desc: true, Limit: limit * 5}
	if parent := jfQuery(r, "ParentId"); parent != "" {
		l := s.libraryOf(c.ctx, c.user, fromJFID(parent))
		if l == nil {
			jfJSON(w, http.StatusOK, []any{})
			return
		}
		q.LibraryIDs = []string{l.ID}
	}
	kinds, ok := jfKinds(jfList(r, "IncludeItemTypes"))
	if !ok {
		jfJSON(w, http.StatusOK, []any{})
		return
	}
	if len(kinds) == 0 {
		kinds = []domain.ItemKind{domain.ItemMovie, domain.ItemEpisode}
	}
	q.Kinds = kinds
	if b := jfQueryBool(r, "IsPlayed"); b != nil {
		q.Played = b
	}
	ids, _, err := s.Store.Items().Query(c.ctx, q)
	if err != nil {
		s.Log.Error("latest", "err", err)
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	// New episodes are grouped under their show, as Jellyfin does.
	group := jfQueryBool(r, "GroupItems")
	var out []string
	seen := map[string]bool{}
	for _, id := range ids {
		if group == nil || *group {
			if it := c.item(s, id); it != nil && it.Kind == domain.ItemEpisode && it.ShowID != "" {
				id = it.ShowID
			} else if it != nil && it.Kind == domain.ItemTrack && it.ParentID != "" {
				id = it.ParentID // new songs show as their album
			}
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
		if len(out) >= limit {
			break
		}
	}
	jfJSON(w, http.StatusOK, s.dtos(c, out, false))
}

func (s *jfServer) jfResume(w http.ResponseWriter, r *http.Request) {
	c := s.newCtx(r)
	q := domain.ItemQuery{UserID: c.user.ID, Resumable: true, Sort: domain.QuerySortPlayed, Desc: true,
		Kinds: []domain.ItemKind{domain.ItemMovie, domain.ItemEpisode}, Limit: jfQueryInt(r, "Limit", 20),
		Offset: max(0, jfQueryInt(r, "StartIndex", 0))}
	if q.Limit <= 0 || q.Limit > 200 {
		q.Limit = 20
	}
	if parent := jfQuery(r, "ParentId"); parent != "" {
		if l := s.libraryOf(c.ctx, c.user, fromJFID(parent)); l != nil {
			q.LibraryIDs = []string{l.ID}
		}
	}
	if kinds, ok := jfKinds(jfList(r, "IncludeItemTypes")); ok && len(kinds) > 0 {
		q.Kinds = kinds
	}
	ids, total, err := s.Store.Items().Query(c.ctx, q)
	if err != nil {
		s.Log.Error("resume", "err", err)
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	jfJSON(w, http.StatusOK, jfItemsResult{Items: s.dtos(c, ids, false), TotalRecordCount: int(total), StartIndex: q.Offset})
}

// nextUpFor finds the episode to watch next in a show (shared with the
// native API's rule: the one in progress, else the first unwatched).
func (s *jfServer) nextUpFor(r *http.Request, show *domain.Item) (*domain.ItemCard, error) {
	children, err := s.Store.Items().ChildCards(r.Context(), s.user(r).ID, show.ID)
	if err != nil {
		return nil, err
	}
	return s.nextUp(r, show, children)
}

func (s *jfServer) jfNextUp(w http.ResponseWriter, r *http.Request) {
	c := s.newCtx(r)
	limit := jfQueryInt(r, "Limit", 20)
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var shows []string
	if sid := jfQuery(r, "SeriesId"); sid != "" {
		shows = []string{fromJFID(sid)}
	} else {
		// The same Next Up as the web app's Home: the episode after the last
		// one watched, for shows watched lately and not hidden.
		since := db.Now().Add(-nextUpWithin)
		if t, err := time.Parse(time.RFC3339, jfQuery(r, "NextUpDateCutoff")); err == nil {
			since = t
		}
		cards, err := s.Store.Items().NextUp(c.ctx, c.user.ID, since, 500)
		if err != nil {
			s.Log.Error("next up", "err", err)
			jfError(w, http.StatusInternalServerError, "Error")
			return
		}
		ids := make([]string, 0, len(cards))
		for _, card := range cards {
			ids = append(ids, card.ID)
		}
		if parent := jfQuery(r, "ParentId"); parent != "" {
			// Only one library's: keep the ids that library holds, in order.
			if l := s.libraryOf(c.ctx, c.user, fromJFID(parent)); l != nil {
				in, _, err := s.Store.Items().Query(c.ctx, domain.ItemQuery{UserID: c.user.ID, LibraryIDs: []string{l.ID}, IDs: ids})
				if err != nil {
					s.Log.Error("next up", "err", err)
					jfError(w, http.StatusInternalServerError, "Error")
					return
				}
				ids = slices.DeleteFunc(ids, func(id string) bool { return !slices.Contains(in, id) })
			}
		}
		if len(ids) > limit {
			ids = ids[:limit]
		}
		items := s.dtos(c, ids, false)
		jfJSON(w, http.StatusOK, jfItemsResult{Items: items, TotalRecordCount: len(items)})
		return
	}
	var next []string
	for _, id := range shows {
		show := c.item(s, id)
		if show == nil || show.Kind != domain.ItemShow {
			continue
		}
		if vis, err := s.Store.Items().Visible(c.ctx, c.user.ID, show.ID); err != nil || !vis {
			continue
		}
		if card, err := s.nextUpFor(r, show); err == nil && card != nil {
			next = append(next, card.ID)
		}
		if len(next) >= limit {
			break
		}
	}
	items := s.dtos(c, next, false)
	jfJSON(w, http.StatusOK, jfItemsResult{Items: items, TotalRecordCount: len(items)})
}

func (s *jfServer) jfSeasons(w http.ResponseWriter, r *http.Request) {
	show, ok := s.visibleItem(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	c := s.newCtx(r)
	ids, _, err := s.Store.Items().Query(c.ctx, domain.ItemQuery{UserID: c.user.ID, ParentID: show.ID,
		Kinds: []domain.ItemKind{domain.ItemSeason}, Sort: domain.QuerySortIndex})
	if err != nil {
		s.Log.Error("seasons", "err", err)
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	items := s.dtos(c, ids, false)
	jfJSON(w, http.StatusOK, jfItemsResult{Items: items, TotalRecordCount: len(items)})
}

func (s *jfServer) jfEpisodes(w http.ResponseWriter, r *http.Request) {
	show, ok := s.visibleItem(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	c := s.newCtx(r)
	q := domain.ItemQuery{UserID: c.user.ID, ParentID: show.ID, Recursive: true,
		Kinds: []domain.ItemKind{domain.ItemEpisode}, Sort: domain.QuerySortIndex}
	if sid := jfQuery(r, "SeasonId"); sid != "" {
		q.ParentID, q.Recursive = fromJFID(sid), false
	} else if n := jfQueryInt(r, "Season", -1); n >= 0 {
		children, err := s.Store.Items().ChildCards(c.ctx, c.user.ID, show.ID)
		if err == nil {
			for _, ch := range children {
				if ch.Kind == domain.ItemSeason && ch.IndexNumber != nil && *ch.IndexNumber == n {
					q.ParentID, q.Recursive = ch.ID, false
				}
			}
		}
		if q.Recursive {
			jfJSON(w, http.StatusOK, jfItemsResult{Items: []*jfItemDto{}})
			return
		}
	}
	if b := jfQueryBool(r, "IsMissing"); b != nil && *b {
		jfJSON(w, http.StatusOK, jfItemsResult{Items: []*jfItemDto{}})
		return
	}
	ids, _, err := s.Store.Items().Query(c.ctx, q)
	if err != nil {
		s.Log.Error("episodes", "err", err)
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	if start := jfQuery(r, "StartItemId"); start != "" {
		if i := slices.Index(ids, fromJFID(start)); i > 0 {
			ids = ids[i:]
		}
	}
	items := s.dtos(c, ids, wantsMediaSources(r))
	jfJSON(w, http.StatusOK, jfItemsResult{Items: items, TotalRecordCount: len(items)})
}

func (s *jfServer) jfAncestors(w http.ResponseWriter, r *http.Request) {
	it, ok := s.visibleItem(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	c := s.newCtx(r)
	var out []*jfItemDto
	for p := it.ParentID; p != ""; {
		parent := c.item(s, p)
		if parent == nil {
			break
		}
		out = append(out, s.dto(c, parent, nil, false))
		p = parent.ParentID
	}
	if l := s.libraryOf(c.ctx, c.user, it.LibraryID); l != nil {
		out = append(out, s.viewDto(l))
	}
	if out == nil {
		out = []*jfItemDto{}
	}
	jfJSON(w, http.StatusOK, out)
}

func (s *jfServer) jfFilters(w http.ResponseWriter, r *http.Request) {
	c := s.newCtx(r)
	lib := ""
	if parent := jfQuery(r, "ParentId"); parent != "" {
		if l := s.libraryOf(c.ctx, c.user, fromJFID(parent)); l != nil {
			lib = l.ID
		}
	}
	gs := s.genres(c, lib)
	names, items := []string{}, []jfNameID{}
	for _, g := range gs {
		names = append(names, c.genre(s, g.Name))
		items = append(items, jfNameID{c.genre(s, g.Name), genreID(g.Name)})
	}
	if strings.HasSuffix(r.URL.Path, "2") {
		jfJSON(w, http.StatusOK, map[string]any{"Genres": items, "Tags": []any{}})
		return
	}
	jfJSON(w, http.StatusOK, map[string]any{"Genres": names, "Tags": []any{}, "OfficialRatings": []any{}, "Years": []any{}})
}

func (s *jfServer) jfGenres(w http.ResponseWriter, r *http.Request) {
	c := s.newCtx(r)
	lib := ""
	if parent := jfQuery(r, "ParentId"); parent != "" {
		if l := s.libraryOf(c.ctx, c.user, fromJFID(parent)); l != nil {
			lib = l.ID
		}
	}
	gs := s.genres(c, lib)
	out := jfItemsResult{Items: []*jfItemDto{}}
	for _, g := range gs {
		out.Items = append(out.Items, &jfItemDto{Name: c.genre(s, g.Name), ServerID: s.serverID, ID: genreID(g.Name), Type: "Genre",
			IsFolder: true, ProviderIds: map[string]string{}, ImageTags: map[string]string{}, BackdropImageTags: []string{},
			LocationType: "Virtual", MediaType: "Unknown"})
	}
	out.TotalRecordCount = len(out.Items)
	jfJSON(w, http.StatusOK, out)
}

func (s *jfServer) jfSearchHints(w http.ResponseWriter, r *http.Request) {
	c := s.newCtx(r)
	term := strings.TrimSpace(jfQuery(r, "SearchTerm"))
	type hint struct {
		ItemID          string `json:"ItemId"`
		ID              string `json:"Id"`
		Name            string `json:"Name"`
		Type            string `json:"Type"`
		ProductionYear  *int   `json:"ProductionYear,omitempty"`
		PrimaryImageTag string `json:"PrimaryImageTag,omitempty"`
		Series          string `json:"Series,omitempty"`
		MediaType       string `json:"MediaType"`
		RunTimeTicks    *int64 `json:"RunTimeTicks,omitempty"`
	}
	out := []hint{}
	if term != "" {
		cards, err := s.Store.Metadata().Search(c.ctx, c.user.ID, term, max(1, min(jfQueryInt(r, "Limit", 30), 100)))
		if err != nil {
			s.Log.Error("search", "err", err)
			jfError(w, http.StatusInternalServerError, "Error")
			return
		}
		for _, cd := range cards {
			h := hint{ItemID: jfID(cd.ID), ID: jfID(cd.ID), Name: cd.Title, Type: jfTypes[cd.Kind], ProductionYear: cd.Year,
				PrimaryImageTag: cd.PosterID, Series: cd.ShowTitle, MediaType: "Unknown"}
			if cd.Kind.Playable() {
				h.MediaType = "Video"
			}
			if cd.RuntimeMs != nil {
				t := msToTicks(*cd.RuntimeMs)
				h.RunTimeTicks = &t
			}
			out = append(out, h)
		}
	}
	jfJSON(w, http.StatusOK, map[string]any{"SearchHints": out, "TotalRecordCount": len(out)})
}

// ── watch state ──────────────────────────────────────────────────────────

func (s *jfServer) userDataAnswer(w http.ResponseWriter, r *http.Request, it *domain.Item) {
	c := s.newCtx(r)
	cards, _ := s.Store.Items().Cards(c.ctx, c.user.ID, []string{it.ID})
	var card *domain.ItemCard
	if len(cards) == 1 {
		card = cards[0]
	}
	jfJSON(w, http.StatusOK, s.dto(c, it, card, false).UserData)
}

func (s *jfServer) jfPlayed(played bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		it, ok := s.visibleItem(w, r, r.PathValue("id"))
		if !ok {
			return
		}
		if err := library.SetPlayed(r.Context(), s.Store, s.user(r).ID, it.ID, played); err != nil {
			s.Log.Error("set played", "err", err)
			jfError(w, http.StatusInternalServerError, "Error")
			return
		}
		s.userDataAnswer(w, r, it)
	}
}

// jfRate sets or clears the thumbs of the signed-in user: Likes=true is up,
// false down; DELETE clears.
func (s *jfServer) jfRate(clear bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		it, ok := s.visibleItem(w, r, r.PathValue("id"))
		if !ok {
			return
		}
		rating := 0
		if !clear {
			likes := jfQueryBool(r, "Likes")
			if likes == nil {
				jfError(w, http.StatusBadRequest, "Likes is required")
				return
			}
			rating = domain.RatingDown
			if *likes {
				rating = domain.RatingUp
			}
		}
		if !ratable(it.Kind) {
			jfError(w, http.StatusBadRequest, "Only movies, shows, episodes and songs can be rated")
			return
		}
		if err := s.Recommend.SetRating(r.Context(), s.user(r).ID, it.ID, rating); err != nil {
			s.Log.Error("set rating", "err", err)
			jfError(w, http.StatusInternalServerError, "Error")
			return
		}
		s.userDataAnswer(w, r, it)
	}
}

func (s *jfServer) jfFavorite(fav bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		it, ok := s.visibleItem(w, r, r.PathValue("id"))
		if !ok {
			return
		}
		if _, err := library.SetFavorite(r.Context(), s.Store, s.user(r).ID, it.ID, fav); err != nil {
			s.Log.Error("set favourite", "err", err)
			jfError(w, http.StatusInternalServerError, "Error")
			return
		}
		s.userDataAnswer(w, r, it)
	}
}

// ── images ───────────────────────────────────────────────────────────────

// jfImage serves an item's or person's artwork. Apps often load images
// without their sign-in headers, so a request is allowed either with a
// sign-in that may see the item, or with the image's tag: a long random
// value apps only learn from item answers they were allowed to see.
func (s *jfServer) jfImage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := fromJFID(r.PathValue("id"))
	var viewer *domain.User
	if p, err := s.Auth.Authenticate(ctx, parseJFAuth(r).Token); err == nil {
		viewer = p.User
	}
	typ := strings.ToLower(r.PathValue("type"))
	index := 0
	if v := r.PathValue("index"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			jfError(w, http.StatusNotFound, "Not found")
			return
		}
		index = n
	}
	var list []*domain.Image
	kind := domain.ItemMovie
	if it, err := s.Store.Items().Get(ctx, id); err == nil {
		if viewer != nil {
			if vis, err := s.Store.Items().Visible(ctx, viewer.ID, it.ID); err != nil || !vis {
				jfError(w, http.StatusNotFound, "Not found")
				return
			}
		}
		if (it.Kind == domain.ItemPhoto || it.Kind == domain.ItemHomeVideo) && typ == "primary" {
			s.jfPhotoImage(w, r, it, viewer)
			return
		}
		kind = it.Kind
		list, _ = s.Store.Metadata().ItemImages(ctx, it.ID)
		// A song shows its album's cover.
		if it.Kind == domain.ItemTrack && pickImages(list, kind).primary == "" && it.ParentID != "" {
			list, kind = nil, domain.ItemAlbum
			list, _ = s.Store.Metadata().ItemImages(ctx, it.ParentID)
		}
	} else if p, err := s.Store.Metadata().GetPerson(ctx, id); err == nil {
		list, _ = s.Store.Metadata().PersonImages(ctx, p.ID)
		kind = ""
	} else if pl, err := s.Store.Playlists().Get(ctx, id); err == nil && (viewer == nil || viewer.ID == pl.UserID) {
		kind = ""
		if cover := s.playlistCover(&jfCtx{ctx: ctx}, pl); cover != "" {
			if img, err := s.Store.Metadata().GetImage(ctx, cover); err == nil {
				list = []*domain.Image{img}
			}
		}
	} else {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	var imageID string
	if kind == "" {
		if typ == "primary" && len(list) > 0 {
			imageID = list[0].ID
		}
	} else {
		set := pickImages(list, kind)
		switch typ {
		case "primary":
			imageID = set.primary
		case "logo":
			imageID = set.logo
		case "thumb":
			imageID = set.thumb
		case "banner":
			imageID = set.banner
		case "backdrop":
			if index < len(set.backdrops) {
				imageID = set.backdrops[index]
			}
		}
	}
	if imageID == "" || (viewer == nil && !strings.EqualFold(jfQuery(r, "tag"), imageID)) {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	img, err := s.Store.Metadata().GetImage(ctx, imageID)
	if err != nil {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	path, err := s.Images.File(ctx, img)
	if err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, db.ErrNotFound) {
			s.Log.Warn("image unavailable", "image", img.ID, "err", err)
		}
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	images.Serve(w, r, path)
}
