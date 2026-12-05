package api

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"sync"
	"time"

	"muncher/internal/auth"
	"muncher/internal/domain"
	"muncher/internal/forwarded"
)

type jfRoute = route

func (s *jfServer) jfRoutes() []jfRoute {
	a, admin := s.jfAuthed, s.jfAdmin
	pub := func(h http.HandlerFunc) http.Handler { return h }
	return []jfRoute{
		// Server and sign-in.
		{"GET", "/System/Info/Public", pub(s.jfPublicInfo)},
		{"GET", "/System/Ping", pub(s.jfPing)},
		{"POST", "/System/Ping", pub(s.jfPing)},
		{"GET", "/System/Info", a(s.jfSystemInfo)},
		{"GET", "/System/Endpoint", a(s.jfEndpoint)},
		{"GET", "/Branding/Configuration", pub(s.jfBranding)},
		{"GET", "/Branding/Css", pub(s.jfEmptyText)},
		{"GET", "/Branding/Css.css", pub(s.jfEmptyText)},
		{"GET", "/Users/Public", pub(s.jfEmptyList)},
		{"POST", "/Users/AuthenticateByName", pub(s.jfAuthenticate)},
		{"POST", "/Users/AuthenticateWithQuickConnect", pub(s.jfAuthenticateQC)},
		{"GET", "/QuickConnect/Enabled", pub(s.jfQCEnabled)},
		{"POST", "/QuickConnect/Initiate", pub(s.jfQCInitiate)},
		{"GET", "/QuickConnect/Initiate", pub(s.jfQCInitiate)},
		{"GET", "/QuickConnect/Connect", pub(s.jfQCConnect)},
		{"POST", "/QuickConnect/Authorize", a(s.jfQCAuthorize)},
		{"POST", "/Sessions/Logout", s.jfSignOut(s.jfLogout)},
		{"GET", "/Users/Me", a(s.jfMe)},
		{"GET", "/Users", admin(s.jfUsers)},
		{"GET", "/Users/{uid}", a(s.jfUserByID)},
		{"GET", "/Localization/Cultures", pub(s.jfEmptyList)},
		{"GET", "/Localization/Countries", pub(s.jfEmptyList)},
		{"GET", "/Localization/ParentalRatings", pub(s.jfEmptyList)},
		{"GET", "/Localization/Options", pub(s.jfEmptyList)},
		{"GET", "/Plugins", a(s.jfEmptyList)},
		{"GET", "/Sessions", a(s.jfSessions)},
		{"POST", "/Sessions/Capabilities", a(s.jfNoContent)},
		{"POST", "/Sessions/Capabilities/Full", a(s.jfNoContent)},
		{"GET", "/DisplayPreferences/{id}", a(s.jfDisplayPrefs)},
		{"POST", "/DisplayPreferences/{id}", a(s.jfNoContent)},

		// Libraries and items.
		{"GET", "/UserViews", a(s.jfViews)},
		{"GET", "/Users/{uid}/Views", a(s.jfViews)},
		{"GET", "/Users/{uid}/GroupingOptions", a(s.jfEmptyList)},
		{"GET", "/Library/MediaFolders", a(s.jfViews)},
		{"GET", "/Items", a(s.jfItems)},
		{"GET", "/Users/{uid}/Items", a(s.jfItems)},
		{"GET", "/Items/{id}", a(s.jfItem)},
		{"GET", "/Users/{uid}/Items/{id}", a(s.jfItem)},
		{"GET", "/Items/Latest", a(s.jfLatest)},
		{"GET", "/Users/{uid}/Items/Latest", a(s.jfLatest)},
		{"GET", "/UserItems/Resume", a(s.jfResume)},
		{"GET", "/Users/{uid}/Items/Resume", a(s.jfResume)},
		{"GET", "/Shows/NextUp", a(s.jfNextUp)},
		{"GET", "/Shows/{id}/Seasons", a(s.jfSeasons)},
		{"GET", "/Shows/{id}/Episodes", a(s.jfEpisodes)},
		{"GET", "/Items/{id}/Similar", a(s.jfSimilar)},
		{"GET", "/Movies/{id}/Similar", a(s.jfSimilar)},
		{"GET", "/Shows/{id}/Similar", a(s.jfSimilar)},
		{"GET", "/Items/{id}/Intros", a(s.jfEmptyResult)},
		{"GET", "/MediaSegments/{id}", a(s.jfMediaSegments)},
		{"GET", "/Episode/{id}/IntroTimestamps", a(s.jfIntroTimestamps)},
		{"GET", "/Episode/{id}/IntroTimestamps/v1", a(s.jfIntroTimestamps)},
		{"GET", "/Episode/{id}/IntroSkipperSegments", a(s.jfIntroSkipperSegments)},
		{"GET", "/Users/{uid}/Items/{id}/Intros", a(s.jfEmptyResult)},
		{"GET", "/Items/{id}/SpecialFeatures", a(s.jfEmptyList)},
		{"GET", "/Users/{uid}/Items/{id}/SpecialFeatures", a(s.jfEmptyList)},
		{"GET", "/Items/{id}/LocalTrailers", a(s.jfEmptyList)},
		{"GET", "/Users/{uid}/Items/{id}/LocalTrailers", a(s.jfEmptyList)},
		{"GET", "/Items/{id}/ThemeMedia", a(s.jfThemeMedia)},
		{"GET", "/Items/{id}/Ancestors", a(s.jfAncestors)},
		{"GET", "/Items/Filters", a(s.jfFilters)},
		{"GET", "/Items/Filters2", a(s.jfFilters)},
		{"GET", "/Genres", a(s.jfGenres)},
		{"GET", "/Search/Hints", a(s.jfSearchHints)},
		{"GET", "/Persons/{name}", a(s.jfNotFound)},

		// Images.
		{"GET", "/Items/{id}/Images/{type}", pub(s.jfImage)},
		{"GET", "/Items/{id}/Images/{type}/{index}", pub(s.jfImage)},

		// Watch state.
		{"POST", "/Users/{uid}/PlayedItems/{id}", a(s.jfPlayed(true))},
		{"DELETE", "/Users/{uid}/PlayedItems/{id}", a(s.jfPlayed(false))},
		{"POST", "/UserPlayedItems/{id}", a(s.jfPlayed(true))},
		{"DELETE", "/UserPlayedItems/{id}", a(s.jfPlayed(false))},
		{"POST", "/Users/{uid}/FavoriteItems/{id}", a(s.jfFavorite(true))},
		{"DELETE", "/Users/{uid}/FavoriteItems/{id}", a(s.jfFavorite(false))},
		{"POST", "/Users/{uid}/Items/{id}/Rating", a(s.jfRate(false))},
		{"DELETE", "/Users/{uid}/Items/{id}/Rating", a(s.jfRate(true))},
		{"POST", "/UserItems/{id}/Rating", a(s.jfRate(false))},
		{"DELETE", "/UserItems/{id}/Rating", a(s.jfRate(true))},
		{"POST", "/UserFavoriteItems/{id}", a(s.jfFavorite(true))},
		{"DELETE", "/UserFavoriteItems/{id}", a(s.jfFavorite(false))},

		// Playback.
		{"GET", "/Items/{id}/PlaybackInfo", a(s.jfPlaybackInfo)},
		{"POST", "/Items/{id}/PlaybackInfo", a(s.jfPlaybackInfo)},
		{"GET", "/Videos/{id}/{file}", a(s.jfVideo)},
		{"GET", "/Videos/{id}/hls/{sid}/{name}", a(s.jfHLS)},
		{"GET", "/Videos/{id}/{msid}/Subtitles/{index}/{file}", a(s.jfSubtitle)},
		{"GET", "/Videos/{id}/{msid}/Subtitles/{index}/{start}/{file}", a(s.jfSubtitle)},
		{"DELETE", "/Videos/ActiveEncodings", a(s.jfStopEncoding)},
		{"POST", "/Sessions/Playing", a(s.jfPlaying)},
		{"POST", "/Sessions/Playing/Progress", a(s.jfProgress)},
		{"POST", "/Sessions/Playing/Stopped", a(s.jfStopped)},
		{"POST", "/Sessions/Playing/Ping", a(s.jfNoContent)},
		{"GET", "/Items/{id}/Download", a(s.jfDownload)},

		// Music.
		{"GET", "/Audio/{id}/{file}", a(s.jfAudio)},
		{"GET", "/Audio/{id}/Lyrics", a(s.jfLyrics)},
		{"GET", "/Artists", a(s.jfArtists)},
		{"GET", "/Artists/AlbumArtists", a(s.jfArtists)},
		{"GET", "/Artists/{name}", a(s.jfArtistByName)},
		{"GET", "/MusicGenres", a(s.jfGenres)},
		{"GET", "/Items/{id}/InstantMix", a(s.jfInstantMix)},
		{"GET", "/Songs/{id}/InstantMix", a(s.jfInstantMix)},
		{"GET", "/Albums/{id}/InstantMix", a(s.jfInstantMix)},
		{"GET", "/Artists/{id}/InstantMix", a(s.jfInstantMix)},
		{"GET", "/Playlists/{id}/InstantMix", a(s.jfInstantMix)},
		{"GET", "/MusicGenres/{id}/InstantMix", a(s.jfInstantMix)},
		{"GET", "/Artists/InstantMix", a(s.jfInstantMix)},
		{"GET", "/MusicGenres/InstantMix", a(s.jfInstantMix)},
		{"POST", "/Playlists", a(s.jfCreatePlaylist)},
		{"GET", "/Playlists/{id}", a(s.jfPlaylistInfo)},
		{"POST", "/Playlists/{id}", a(s.jfUpdatePlaylist)},
		{"GET", "/Playlists/{id}/Items", a(s.jfPlaylistItems)},
		{"POST", "/Playlists/{id}/Items", a(s.jfAddToPlaylist)},
		{"DELETE", "/Playlists/{id}/Items", a(s.jfRemoveFromPlaylist)},
		{"POST", "/Playlists/{id}/Items/{item}/Move/{index}", a(s.jfMovePlaylistItem)},
		{"DELETE", "/Items/{id}", a(s.jfDeleteItem)},
	}
}

func (s *jfServer) jfNoContent(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}
func (s *jfServer) jfEmptyList(w http.ResponseWriter, _ *http.Request) {
	jfJSON(w, http.StatusOK, []any{})
}
func (s *jfServer) jfNotFound(w http.ResponseWriter, _ *http.Request) {
	jfError(w, http.StatusNotFound, "Not found")
}
func (s *jfServer) jfEmptyText(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/css")
	w.WriteHeader(http.StatusOK)
}
func (s *jfServer) jfEmptyResult(w http.ResponseWriter, _ *http.Request) {
	jfJSON(w, http.StatusOK, jfItemsResult{Items: []*jfItemDto{}})
}

func (s *jfServer) jfThemeMedia(w http.ResponseWriter, _ *http.Request) {
	empty := jfItemsResult{Items: []*jfItemDto{}}
	jfJSON(w, http.StatusOK, map[string]any{"ThemeVideosResult": empty, "ThemeSongsResult": empty, "SoundtrackSongsResult": empty})
}

// ── server ───────────────────────────────────────────────────────────────

func (s *jfServer) serverName() string { return "Muncher" }

func (s *jfServer) jfPublicInfo(w http.ResponseWriter, r *http.Request) {
	jfJSON(w, http.StatusOK, map[string]any{
		"LocalAddress": forwarded.Scheme(r) + "://" + r.Host, "ServerName": s.serverName(), "Version": JellyfinVersion,
		"ProductName": "Jellyfin Server", "OperatingSystem": "", "Id": s.serverID, "StartupWizardCompleted": true,
	})
}

func (s *jfServer) jfPing(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write([]byte(`"Jellyfin Server"`))
}

func (s *jfServer) jfSystemInfo(w http.ResponseWriter, r *http.Request) {
	jfJSON(w, http.StatusOK, map[string]any{
		"LocalAddress": forwarded.Scheme(r) + "://" + r.Host, "ServerName": s.serverName(), "Version": JellyfinVersion,
		"ProductName": "Jellyfin Server", "OperatingSystem": runtime.GOOS, "Id": s.serverID, "StartupWizardCompleted": true,
		"OperatingSystemDisplayName": runtime.GOOS, "HasPendingRestart": false, "IsShuttingDown": false,
		"SupportsLibraryMonitor": true, "WebSocketPortNumber": 0, "CanSelfRestart": false, "CanLaunchWebBrowser": false,
		"HasUpdateAvailable": false, "TranscodingTempPath": "", "LogPath": "", "InternalMetadataPath": "", "CachePath": "",
		"SystemArchitecture": runtime.GOARCH, "CompletedInstallations": []any{}, "EncoderLocation": "System",
	})
}

func (s *jfServer) jfEndpoint(w http.ResponseWriter, r *http.Request) {
	jfJSON(w, http.StatusOK, map[string]any{"IsLocal": true, "IsInNetwork": true})
}

func (s *jfServer) jfBranding(w http.ResponseWriter, _ *http.Request) {
	jfJSON(w, http.StatusOK, map[string]any{"LoginDisclaimer": "", "CustomCss": "", "SplashscreenEnabled": false})
}

// ── users ────────────────────────────────────────────────────────────────

type jfUserDto struct {
	Name                      string         `json:"Name"`
	ServerID                  string         `json:"ServerId"`
	ID                        string         `json:"Id"`
	HasPassword               bool           `json:"HasPassword"`
	HasConfiguredPassword     bool           `json:"HasConfiguredPassword"`
	HasConfiguredEasyPassword bool           `json:"HasConfiguredEasyPassword"`
	EnableAutoLogin           bool           `json:"EnableAutoLogin"`
	LastLoginDate             string         `json:"LastLoginDate,omitempty"`
	LastActivityDate          string         `json:"LastActivityDate,omitempty"`
	Configuration             map[string]any `json:"Configuration"`
	Policy                    map[string]any `json:"Policy"`
}

func (s *jfServer) userDto(u *domain.User) jfUserDto {
	d := jfUserDto{Name: u.DisplayName, ServerID: s.serverID, ID: jfID(u.ID), HasPassword: true, HasConfiguredPassword: true}
	if d.Name == "" {
		d.Name = u.Username
	}
	if u.LastLoginAt != nil {
		d.LastLoginDate, d.LastActivityDate = jfTime(*u.LastLoginAt), jfTime(*u.LastLoginAt)
	}
	d.Configuration = map[string]any{
		"PlayDefaultAudioTrack": true, "SubtitleLanguagePreference": "", "DisplayMissingEpisodes": false,
		"GroupedFolders": []any{}, "SubtitleMode": "Default", "DisplayCollectionsView": false, "EnableLocalPassword": false,
		"OrderedViews": []any{}, "LatestItemsExcludes": []any{}, "MyMediaExcludes": []any{}, "HidePlayedInLatest": true,
		"RememberAudioSelections": true, "RememberSubtitleSelections": true, "EnableNextEpisodeAutoPlay": true,
		"CastReceiverId": "",
	}
	admin := u.Role.IsAdmin()
	d.Policy = map[string]any{
		"IsAdministrator": admin, "IsHidden": true, "IsDisabled": u.Disabled, "EnableAllFolders": admin || u.AllLibraries,
		"EnabledFolders": []any{}, "EnableMediaPlayback": true, "EnableAudioPlaybackTranscoding": true,
		"EnableVideoPlaybackTranscoding": true, "EnablePlaybackRemuxing": true, "ForceRemoteSourceTranscoding": false,
		"EnableContentDownloading": s.mayDownloadJF(u), "EnableContentDeletion": false, "EnableContentDeletionFromFolders": []any{},
		"EnableRemoteAccess": true, "EnableLiveTvAccess": false, "EnableLiveTvManagement": false,
		"EnableSharedDeviceControl": false, "EnableRemoteControlOfOtherUsers": false, "EnablePublicSharing": false,
		"EnableUserPreferenceAccess": true, "EnableSyncTranscoding": false, "EnableMediaConversion": false,
		"EnableSubtitleManagement": false, "EnableLyricManagement": false, "EnableCollectionManagement": false,
		"EnableAllDevices": true, "EnabledDevices": []any{}, "EnabledChannels": []any{}, "EnableAllChannels": false,
		"BlockedTags": []any{}, "AllowedTags": []any{}, "BlockUnratedItems": []any{}, "AccessSchedules": []any{},
		"InvalidLoginAttemptCount": 0, "LoginAttemptsBeforeLockout": -1, "MaxActiveSessions": 0,
		"RemoteClientBitrateLimit": 0, "SyncPlayAccess": "None",
		"AuthenticationProviderId": "Jellyfin.Server.Implementations.Users.DefaultAuthenticationProvider",
		"PasswordResetProviderId":  "Jellyfin.Server.Implementations.Users.DefaultPasswordResetProvider",
	}
	return d
}

func (s *jfServer) authResult(r *http.Request, raw string, p *auth.Principal, a jfAuth) map[string]any {
	now := jfTime(time.Now())
	return map[string]any{
		"User": s.userDto(p.User),
		"SessionInfo": map[string]any{
			"Id": jfID(p.Token.DeviceID), "UserId": jfID(p.User.ID), "UserName": p.User.Username, "Client": a.Client,
			"DeviceId": a.DeviceID, "DeviceName": a.Device, "ApplicationVersion": a.Version, "IsActive": true,
			"LastActivityDate": now, "SupportsMediaControl": false, "SupportsRemoteControl": false,
			"PlayableMediaTypes": []any{}, "AdditionalUsers": []any{}, "ServerId": s.serverID, "HasCustomDeviceName": false,
			"NowPlayingQueue": []any{}, "SupportedCommands": []any{},
		},
		"AccessToken": raw,
		"ServerId":    s.serverID,
	}
}

func (s *jfServer) jfAuthenticate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"Username"`
		Pw       string `json:"Pw"`
		Password string `json:"Password"`
	}
	if err := decodeJF(r, &req); err != nil {
		jfError(w, http.StatusBadRequest, "Invalid request")
		return
	}
	if req.Pw == "" {
		req.Pw = req.Password
	}
	a := parseJFAuth(r)
	raw, p, err := s.Auth.Login(r.Context(), req.Username, req.Pw, "", a.device(), clientIP(r))
	var rl *auth.RateLimitedError
	switch {
	case err == nil:
	case errors.As(err, &rl):
		w.Header().Set("Retry-After", retryAfter(rl.RetryAfter))
		jfError(w, http.StatusTooManyRequests, rl.Error())
		return
	case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrAccountDisabled), errors.Is(err, auth.ErrTOTPInvalid):
		jfError(w, http.StatusUnauthorized, "Error processing request.")
		return
	case errors.Is(err, auth.ErrTOTPRequired):
		// Jellyfin apps have no field for a code: such accounts sign in
		// with Quick Connect, approved from the web app.
		jfError(w, http.StatusUnauthorized, "This account uses two-factor sign-in. Sign in with Quick Connect instead.")
		return
	case errors.Is(err, auth.ErrBusy):
		w.Header().Set("Retry-After", "5")
		jfError(w, http.StatusServiceUnavailable, err.Error())
		return
	default:
		s.Log.Error("jellyfin sign-in failed", "err", err)
		jfError(w, http.StatusInternalServerError, "Error processing request.")
		return
	}
	jfJSON(w, http.StatusOK, s.authResult(r, raw, p, a))
}

func (s *jfServer) jfLogout(w http.ResponseWriter, r *http.Request) {
	if err := s.Auth.Logout(r.Context(), principal(r)); err != nil {
		s.Log.Error("jellyfin sign-out failed", "err", err)
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *jfServer) jfMe(w http.ResponseWriter, r *http.Request) {
	jfJSON(w, http.StatusOK, s.userDto(s.user(r)))
}

func (s *jfServer) jfUserByID(w http.ResponseWriter, r *http.Request) {
	me := s.user(r)
	id := fromJFID(r.PathValue("uid"))
	if id == me.ID {
		jfJSON(w, http.StatusOK, s.userDto(me))
		return
	}
	if !me.Role.IsAdmin() || s.needsTwoFactor(r, me) {
		jfError(w, http.StatusForbidden, "Forbidden")
		return
	}
	u, err := s.Store.Users().Get(r.Context(), id)
	if err != nil {
		jfError(w, http.StatusNotFound, "User not found")
		return
	}
	jfJSON(w, http.StatusOK, s.userDto(u))
}

func (s *jfServer) jfUsers(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Users().List(r.Context())
	if err != nil {
		s.Log.Error("list users", "err", err)
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	out := make([]jfUserDto, 0, len(list))
	for _, u := range list {
		out = append(out, s.userDto(u))
	}
	jfJSON(w, http.StatusOK, out)
}

func (s *jfServer) jfSessions(w http.ResponseWriter, r *http.Request) {
	jfJSON(w, http.StatusOK, []any{})
}

func (s *jfServer) jfDisplayPrefs(w http.ResponseWriter, r *http.Request) {
	jfJSON(w, http.StatusOK, map[string]any{
		"Id": r.PathValue("id"), "SortBy": "SortName", "SortOrder": "Ascending", "RememberIndexing": false,
		"PrimaryImageHeight": 250, "PrimaryImageWidth": 250, "CustomPrefs": map[string]any{}, "ScrollDirection": "Horizontal",
		"ShowBackdrop": true, "RememberSorting": false, "ShowSidebar": false, "Client": jfQuery(r, "client"),
	})
}

// ── Quick Connect: Muncher's sign-in codes ───────────────────────────────

// qcTokens holds tokens issued to approved Quick Connect codes until the
// app collects them with AuthenticateWithQuickConnect (one use, short-lived).
var qcTokens = struct {
	sync.Mutex
	m map[string]qcIssued
}{m: map[string]qcIssued{}}

type qcIssued struct {
	raw     string
	p       *auth.Principal
	expires time.Time
}

func (s *jfServer) jfQCEnabled(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write([]byte("true"))
}

func (s *jfServer) jfQCInitiate(w http.ResponseWriter, r *http.Request) {
	a := parseJFAuth(r)
	secret, code, err := s.Auth.StartDeviceCode(a.device(), clientIP(r))
	if err != nil {
		jfError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	jfJSON(w, http.StatusOK, map[string]any{
		"Authenticated": false, "Secret": secret, "Code": code, "DeviceId": a.DeviceID, "DeviceName": a.Device,
		"AppName": a.Client, "AppVersion": a.Version, "DateAdded": jfTime(time.Now()),
	})
}

func (s *jfServer) jfQCConnect(w http.ResponseWriter, r *http.Request) {
	secret := jfQuery(r, "secret")
	qcTokens.Lock()
	issued, done := qcTokens.m[secret]
	qcTokens.Unlock()
	authenticated := done
	if !done {
		raw, p, err := s.Auth.PollDeviceCode(r.Context(), secret, clientIP(r))
		switch {
		case err == nil:
			qcTokens.Lock()
			now := time.Now()
			for k, v := range qcTokens.m {
				if now.After(v.expires) {
					delete(qcTokens.m, k)
				}
			}
			qcTokens.m[secret] = qcIssued{raw, p, now.Add(5 * time.Minute)}
			qcTokens.Unlock()
			authenticated = true
		case errors.Is(err, auth.ErrAuthorizationPending), errors.Is(err, auth.ErrSlowDown):
		default:
			jfError(w, http.StatusNotFound, "Unknown secret")
			return
		}
	} else if time.Now().After(issued.expires) {
		jfError(w, http.StatusNotFound, "Unknown secret")
		return
	}
	jfJSON(w, http.StatusOK, map[string]any{"Authenticated": authenticated, "Secret": secret})
}

func (s *jfServer) jfAuthenticateQC(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Secret string `json:"Secret"`
	}
	if err := decodeJF(r, &req); err != nil {
		jfError(w, http.StatusBadRequest, "Invalid request")
		return
	}
	qcTokens.Lock()
	issued, ok := qcTokens.m[req.Secret]
	delete(qcTokens.m, req.Secret)
	qcTokens.Unlock()
	if !ok || time.Now().After(issued.expires) {
		jfError(w, http.StatusUnauthorized, "Quick Connect is not authorized")
		return
	}
	jfJSON(w, http.StatusOK, s.authResult(r, issued.raw, issued.p, parseJFAuth(r)))
}

// jfQCAuthorize approves a code shown on a TV, as Muncher's own "link a
// device" page does.
func (s *jfServer) jfQCAuthorize(w http.ResponseWriter, r *http.Request) {
	if _, err := s.Auth.DecideDeviceCode(r.Context(), principal(r), jfQuery(r, "code"), true); err != nil {
		jfError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write([]byte("true"))
}

// mayDownloadJF tells apps whether to offer downloads.
func (s *jfServer) mayDownloadJF(u *domain.User) bool {
	if s.Downloads == nil {
		return false
	}
	files, _, err := s.Downloads.Allowed(context.Background(), u)
	return err == nil && files
}
