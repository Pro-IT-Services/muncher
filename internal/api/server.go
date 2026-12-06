package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"muncher/internal/activity"
	"muncher/internal/auth"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/downloads"
	"muncher/internal/events"
	"muncher/internal/forwarded"
	"muncher/internal/images"
	"muncher/internal/importer"
	"muncher/internal/jobs"
	"muncher/internal/lang"
	"muncher/internal/library"
	"muncher/internal/manager"
	"muncher/internal/metadata"
	"muncher/internal/notify"
	"muncher/internal/photos"
	"muncher/internal/playback"
	"muncher/internal/recommend"
	"muncher/internal/requests"
	"muncher/internal/sso"
	"muncher/internal/together"
)

// SessionCookie is the browser session cookie name.
const SessionCookie = "muncher_session"

// Deps are what the normal-mode API needs.
type Deps struct {
	Store     db.Store
	Auth      *auth.Service
	Version   string
	Log       *slog.Logger
	WebUI     http.Handler
	Bus       *events.Bus
	Runner    *jobs.Runner
	Scheduler *jobs.Scheduler
	Activity  *activity.Log
	BackupDir string
	// BackupKind is the job kind that writes a backup.
	BackupKind string
	// Closing is closed when the server starts shutting down; live streams end.
	Closing  <-chan struct{}
	Library  *library.Service
	Metadata *metadata.Refresher
	Images   *images.Cache
	Playback *playback.Service
	Manager  *manager.Service
	Requests *requests.Service
	// Notify sends notifications and announcements, runs the outgoing
	// channels and tells people about watchlist titles that arrived.
	Notify *notify.Service
	// Jellyfin controls the Jellyfin-compatible API's listener (optional).
	Jellyfin  JellyfinControl
	Downloads *downloads.Service
	Together  *together.Service
	// Photos makes thumbnails and views of photos (nil without FFmpeg).
	Photos *photos.Renderer
	// Recommend ranks the library for each person (one is made when nil).
	Recommend *recommend.Engine
	// SSO keeps single sign-on in flight (one is made when nil).
	SSO *sso.Service
	// Import brings watch state from Plex, Jellyfin and Emby (nil: off).
	Import *importer.Service
}

// JellyfinSettings are whether the Jellyfin-compatible API runs, and where.
type JellyfinSettings struct {
	Enabled bool   `json:"enabled"`
	Port    int    `json:"port"`
	Running bool   `json:"running"`
	Address string `json:"address,omitempty"`
	Error   string `json:"error,omitempty"`
	FromEnv bool   `json:"fromEnv"` // MUNCHER_JELLYFIN_LISTEN decides
	Version string `json:"version"` // the Jellyfin release it answers as
}

// JellyfinControl starts and stops the Jellyfin-compatible API.
type JellyfinControl interface {
	Settings(ctx context.Context) (JellyfinSettings, error)
	Apply(ctx context.Context, s JellyfinSettings) (JellyfinSettings, error)
}

type server struct {
	Deps
	// inviteLimit limits failed attempts on the public invite routes.
	inviteLimit *auth.Limiter
}

type ctxKey struct{}

func principal(r *http.Request) *auth.Principal {
	p, _ := r.Context().Value(ctxKey{}).(*auth.Principal)
	return p
}

// route is one API endpoint. The list is the single source for registering
// handlers and for the test that checks it against the OpenAPI document.
type route struct {
	method, path string
	h            http.Handler
}

func (s *server) routes() []route {
	return []route{
		{"GET", "/api/v1/system/info", http.HandlerFunc(s.systemInfo)},
		{"GET", "/api/v1/openapi.yaml", http.HandlerFunc(serveSpec)},
		{"POST", "/api/v1/auth/login", http.HandlerFunc(s.login)},
		{"POST", "/api/v1/auth/logout", s.authed(s.logout)},
		{"GET", "/api/v1/auth/me", s.authed(s.me)},
		{"GET", "/api/v1/me/devices", s.authed(s.listDevices)},
		{"DELETE", "/api/v1/me/devices/{id}", s.authed(s.deleteDevice)},
		{"GET", "/api/v1/events", s.authed(s.events)},
		{"GET", "/api/v1/admin/activity", s.admin(s.listActivity)},
		{"GET", "/api/v1/admin/jobs", s.admin(s.listJobs)},
		{"POST", "/api/v1/admin/jobs/{id}/cancel", s.admin(s.cancelJob)},
		{"GET", "/api/v1/admin/tasks", s.admin(s.listTasks)},
		{"PATCH", "/api/v1/admin/tasks/{key}", s.admin(s.updateTask)},
		{"POST", "/api/v1/admin/tasks/{key}/run", s.admin(s.runTask)},
		{"GET", "/api/v1/admin/backups", s.admin(s.listBackups)},
		{"POST", "/api/v1/admin/backups", s.admin(s.createBackup)},
		{"GET", "/api/v1/admin/backups/{name}", s.owner(s.downloadBackup)},
		// Imports from other media servers: the owner only.
		{"GET", "/api/v1/admin/import/runs", s.owner(s.listImportRuns)},
		{"POST", "/api/v1/admin/import/runs", s.owner(s.previewImport)},
		{"GET", "/api/v1/admin/import/runs/{id}", s.owner(s.getImportRun)},
		{"DELETE", "/api/v1/admin/import/runs/{id}", s.owner(s.deleteImportRun)},
		{"POST", "/api/v1/admin/import/runs/{id}/apply", s.owner(s.applyImport)},

		{"GET", "/api/v1/libraries", s.authed(s.listLibraries)},
		{"GET", "/api/v1/libraries/{id}/items", s.authed(s.libraryScoped(s.libraryItems))},
		{"GET", "/api/v1/home", s.authed(s.home)},
		{"GET", "/api/v1/recommendations", s.authed(s.feature(recommendationsOn, s.recommendations))},
		{"GET", "/api/v1/items/{id}/similar", s.authed(s.itemScoped(s.feature(recommendationsOn, s.similarItems)))},
		{"GET", "/api/v1/items/{id}/watch-order", s.authed(s.itemScoped(s.watchOrder))},
		{"POST", "/api/v1/items/{id}/not-interested", s.authed(s.itemScoped(s.feature(recommendationsOn, s.setNotInterested)))},
		// Home and watching: hide from Continue Watching, thumbs, watchlist, missing episodes.
		{"PUT", "/api/v1/items/{id}/continue-hidden", s.authed(s.itemScoped(s.setContinueHidden))},
		{"PUT", "/api/v1/items/{id}/rating", s.authed(s.itemScoped(s.setRating))},
		{"PUT", "/api/v1/items/{id}/watchlist", s.authed(s.itemScoped(s.setItemWatchlist))},
		{"GET", "/api/v1/items/{id}/missing-episodes", s.authed(s.itemScoped(s.missingEpisodes))},
		{"GET", "/api/v1/watchlist", s.authed(s.myWatchlist)},
		{"PUT", "/api/v1/watchlist/tmdb/{type}/{id}", s.authed(s.putTmdbWatchlist)},
		{"DELETE", "/api/v1/watchlist/tmdb/{type}/{id}", s.authed(s.deleteTmdbWatchlist)},
		{"GET", "/api/v1/items/summaries", s.authed(s.itemSummaries)},
		{"GET", "/api/v1/items/{id}", s.authed(s.itemScoped(s.itemDetail))},
		{"GET", "/api/v1/items/{id}/children", s.authed(s.itemScoped(s.itemChildren))},
		{"POST", "/api/v1/items/{id}/progress", s.authed(s.itemScoped(s.reportProgress))},
		{"POST", "/api/v1/items/{id}/played", s.authed(s.itemScoped(s.setPlayed))},
		{"GET", "/api/v1/files/{id}/stream", s.authed(s.fileScoped(s.streamFile))},
		{"GET", "/api/v1/streams/{id}/subtitle.vtt", s.authed(s.streamScoped(s.subtitleVTT))},
		{"GET", "/api/v1/streams/{id}/subtitle.ass", s.authed(s.streamScoped(s.subtitleASS))},
		{"GET", "/api/v1/streams/{id}/fonts", s.authed(s.streamScoped(s.subtitleFonts))},
		{"GET", "/api/v1/streams/{id}/fonts/{n}", s.authed(s.streamScoped(s.subtitleFont))},
		{"POST", "/api/v1/admin/libraries", s.admin(s.createLibrary)},
		{"PATCH", "/api/v1/admin/libraries/{id}", s.admin(s.updateLibrary)},
		{"DELETE", "/api/v1/admin/libraries/{id}", s.admin(s.deleteLibrary)},
		{"POST", "/api/v1/admin/libraries/{id}/scan", s.admin(s.scanLibrary)},
		{"POST", "/api/v1/admin/libraries/{id}/remove-missing", s.admin(s.removeMissing)},
		{"GET", "/api/v1/admin/folders", s.admin(s.browseFolders)},

		{"GET", "/api/v1/admin/users", s.admin(s.listUsers)},
		{"POST", "/api/v1/admin/users", s.admin(s.createUser)},
		{"PATCH", "/api/v1/admin/users/{id}", s.admin(s.updateUser)},
		{"DELETE", "/api/v1/admin/users/{id}", s.admin(s.deleteUser)},
		{"GET", "/api/v1/admin/users/{id}/devices", s.admin(s.userDevices)},
		{"DELETE", "/api/v1/admin/users/{id}/devices/{device}", s.admin(s.deleteUserDevice)},
		{"GET", "/api/v1/admin/users/{id}/app-passwords", s.admin(s.userAppPasswords)},
		{"DELETE", "/api/v1/admin/users/{id}/app-passwords/{appPassword}", s.admin(s.revokeUserAppPassword)},
		{"DELETE", "/api/v1/admin/users/{id}/2fa", s.admin(s.resetTwoFactor)},
		{"GET", "/api/v1/admin/stats", s.admin(s.stats)},
		{"GET", "/api/v1/admin/libraries/{id}/manager", s.admin(s.getManagerSettings)},
		{"PUT", "/api/v1/admin/libraries/{id}/manager", s.admin(s.putManagerSettings)},
		{"POST", "/api/v1/admin/libraries/{id}/manager/rename", s.admin(s.planRename)},
		{"POST", "/api/v1/admin/libraries/{id}/manager/export", s.admin(s.planExport)},
		{"GET", "/api/v1/admin/libraries/{id}/manager/batches", s.admin(s.listBatches)},
		{"GET", "/api/v1/admin/libraries/{id}/reports", s.admin(s.libraryReports)},
		{"GET", "/api/v1/admin/duplicates", s.admin(s.duplicates)},
		{"GET", "/api/v1/admin/items/{id}/copies", s.admin(s.itemCopies)},
		{"GET", "/api/v1/admin/manager/batches/{id}", s.admin(s.getBatch)},
		{"POST", "/api/v1/admin/manager/batches/{id}/apply", s.admin(s.runBatch(false))},
		{"POST", "/api/v1/admin/manager/batches/{id}/undo", s.admin(s.runBatch(true))},
		{"DELETE", "/api/v1/admin/manager/batches/{id}", s.admin(s.discardBatch)},
		{"POST", "/api/v1/admin/items/bulk", s.admin(s.bulkEdit)},
		{"GET", "/api/v1/admin/items/{id}/subtitles", s.admin(s.searchSubtitles)},
		{"POST", "/api/v1/admin/items/{id}/subtitles", s.admin(s.downloadSubtitle)},
		{"GET", "/api/v1/admin/settings/subtitles", s.admin(s.subtitleSettings)},
		{"PUT", "/api/v1/admin/settings/subtitles", s.admin(s.putSubtitleSettings)},
		{"PATCH", "/api/v1/me", s.authed(s.updateMe)},
		{"POST", "/api/v1/me/password", s.authed(s.changePassword)},
		{"GET", "/api/v1/me/2fa", s.authed(s.myTwoFactor)},
		{"POST", "/api/v1/me/2fa/setup", s.authed(s.setupTwoFactor)},
		{"POST", "/api/v1/me/2fa/enable", s.authed(s.enableTwoFactor)},
		{"POST", "/api/v1/me/2fa/disable", s.authed(s.disableTwoFactor)},
		{"POST", "/api/v1/me/2fa/recovery", s.authed(s.newRecoveryCodes)},
		{"GET", "/api/v1/me/prefs", s.authed(s.getPrefs)},
		{"PUT", "/api/v1/me/prefs", s.authed(s.putPrefs)},
		{"GET", "/api/v1/me/history", s.authed(s.myHistory)},
		{"GET", "/api/v1/me/notifications", s.authed(s.myNotifications)},
		{"POST", "/api/v1/me/notifications/read", s.authed(s.readNotifications)},
		{"POST", "/api/v1/auth/device/start", http.HandlerFunc(s.deviceCodeStart)},
		{"POST", "/api/v1/auth/device/poll", http.HandlerFunc(s.deviceCodePoll)},
		{"POST", "/api/v1/auth/device/decide", s.authed(s.deviceCodeDecide)},

		{"GET", "/api/v1/images/{id}", s.authed(s.imageScoped(s.image))},
		{"GET", "/api/v1/search", s.authed(s.search)},
		{"GET", "/api/v1/people/{id}", s.authed(s.person)},
		{"GET", "/api/v1/collections/{id}", s.authed(s.collectionScoped(s.collection))},
		{"GET", "/api/v1/libraries/{id}/genres", s.authed(s.libraryScoped(s.libraryGenres))},
		{"GET", "/api/v1/admin/settings/metadata", s.admin(s.getMetadataSettings)},
		{"PUT", "/api/v1/admin/settings/metadata", s.admin(s.putMetadataSettings)},
		{"PATCH", "/api/v1/admin/items/{id}", s.admin(s.editItem)},
		{"GET", "/api/v1/admin/items/{id}/match", s.admin(s.matchCandidates)},
		{"POST", "/api/v1/admin/items/{id}/match", s.admin(s.setMatch)},
		{"DELETE", "/api/v1/admin/items/{id}/match", s.admin(s.unmatch)},
		{"POST", "/api/v1/admin/items/{id}/refresh", s.admin(s.refreshItem)},
		{"GET", "/api/v1/admin/items/{id}/images", s.admin(s.itemImages)},
		{"PUT", "/api/v1/admin/items/{id}/images/{kind}", s.admin(s.selectImage)},
		{"POST", "/api/v1/admin/libraries/{id}/refresh-metadata", s.admin(s.refreshLibraryMetadata)},

		{"POST", "/api/v1/items/{id}/playback", s.authed(s.itemScoped(s.startPlayback))},
		{"POST", "/api/v1/playback/stop", s.authed(s.stopPlayback)},
		{"GET", "/api/v1/playback/{id}/{name}", s.authed(s.hlsFile)},
		{"GET", "/api/v1/versions/{id}/trickplay/{width}/{sheet}", s.authed(s.versionScoped(s.trickplaySheet))},
		{"GET", "/api/v1/admin/playback/sessions", s.admin(s.listPlaybackSessions)},
		{"DELETE", "/api/v1/admin/playback/sessions/{id}", s.admin(s.stopPlaybackSession)},
		{"GET", "/api/v1/admin/playback/history", s.admin(s.playbackHistory)},
		{"GET", "/api/v1/admin/settings/playback", s.admin(s.getPlaybackSettings)},
		{"PUT", "/api/v1/admin/settings/playback", s.admin(s.putPlaybackSettings)},
		{"POST", "/api/v1/admin/playback/detect", s.admin(s.detectHardware)},
		{"PUT", "/api/v1/admin/versions/{id}/markers/{kind}", s.admin(s.setMarker)},
		{"DELETE", "/api/v1/admin/versions/{id}/markers/{kind}", s.admin(s.deleteMarker)},
		{"GET", "/api/v1/items/{id}/segments", s.authed(s.itemScoped(s.getSegments))},
		{"PUT", "/api/v1/admin/versions/{id}/segments/{kind}", s.admin(s.setMarker)},
		{"DELETE", "/api/v1/admin/versions/{id}/segments/{kind}", s.admin(s.deleteMarker)},
		{"POST", "/api/v1/admin/segments/analyse", s.admin(s.analyseSegments)},
		{"GET", "/api/v1/admin/segments/status", s.admin(s.segmentStatus)},

		{"GET", "/api/v1/discover/{list}", s.authed(s.discover)},
		{"GET", "/api/v1/discover/{type}/{id}", s.authed(s.discoverTitle)},
		{"GET", "/api/v1/me/request-limits", s.authed(s.myRequestLimits)},
		{"GET", "/api/v1/requests", s.authed(s.listRequests)},
		{"POST", "/api/v1/requests", s.authed(s.createRequest)},
		{"GET", "/api/v1/requests/{id}", s.authed(s.getRequest)},
		{"DELETE", "/api/v1/requests/{id}", s.authed(s.deleteRequest)},
		{"POST", "/api/v1/admin/requests/{id}/approve", s.admin(s.approveRequest)},
		{"POST", "/api/v1/admin/requests/{id}/decline", s.admin(s.declineRequest)},
		{"POST", "/api/v1/admin/requests/{id}/retry", s.admin(s.retryRequest)},
		{"POST", "/api/v1/admin/requests/{id}/available", s.admin(s.markRequestAvailable)},
		{"GET", "/api/v1/admin/settings/requests", s.admin(s.getRequestSettings)},
		{"PUT", "/api/v1/admin/settings/requests", s.admin(s.putRequestSettings)},
		{"POST", "/api/v1/admin/settings/requests/hook-password", s.admin(s.rotateHookToken)},
		{"GET", "/api/v1/admin/request-targets", s.admin(s.listTargets)},
		{"POST", "/api/v1/admin/request-targets", s.admin(s.saveTarget(true))},
		{"POST", "/api/v1/admin/request-targets/test", s.admin(s.testTarget)},
		{"PUT", "/api/v1/admin/request-targets/{id}", s.admin(s.saveTarget(false))},
		{"DELETE", "/api/v1/admin/request-targets/{id}", s.admin(s.deleteTarget)},
		{"GET", "/api/v1/admin/users/{id}/request-rules", s.admin(s.userRequestRules)},
		{"PUT", "/api/v1/admin/users/{id}/request-rules", s.admin(s.putUserRequestRules)},
		{"POST", "/api/v1/hooks/arr", http.HandlerFunc(s.arrHook)},
		{"GET", "/api/v1/issues", s.authed(s.feature(issuesOn, s.listIssues))},
		{"POST", "/api/v1/items/{id}/issues", s.authed(s.itemScoped(s.feature(issuesOn, s.reportIssue)))},
		{"GET", "/api/v1/issues/{id}", s.authed(s.feature(issuesOn, s.getIssue))},
		{"POST", "/api/v1/issues/{id}/comments", s.authed(s.feature(issuesOn, s.commentIssue))},
		{"POST", "/api/v1/issues/{id}/resolve", s.authed(s.feature(issuesOn, s.resolveIssue(true)))},
		{"POST", "/api/v1/issues/{id}/reopen", s.authed(s.feature(issuesOn, s.resolveIssue(false)))},
		{"DELETE", "/api/v1/admin/issues/{id}", s.admin(s.feature(issuesOn, s.deleteIssue))},
		{"GET", "/api/v1/files/{id}/download", s.authed(s.fileScoped(s.downloadOriginal))},
		{"POST", "/api/v1/items/{id}/downloads", s.authed(s.itemScoped(s.createDownload))},
		{"GET", "/api/v1/me/downloads", s.authed(s.myDownloads)},
		{"GET", "/api/v1/downloads/{id}/file", s.authed(s.downloadCopy)},
		{"DELETE", "/api/v1/downloads/{id}", s.authed(s.deleteDownload)},
		{"GET", "/api/v1/admin/settings/downloads", s.admin(s.getDownloadSettings)},
		{"PUT", "/api/v1/admin/settings/downloads", s.admin(s.putDownloadSettings)},
		{"POST", "/api/v1/together", s.authed(s.createTogether)},
		{"GET", "/api/v1/together/{id}", s.authed(s.togetherScoped(s.getTogether))},
		{"POST", "/api/v1/together/{id}/join", s.authed(s.togetherScoped(s.joinTogether))},
		{"POST", "/api/v1/together/{id}/command", s.authed(s.togetherScoped(s.commandTogether))},
		{"POST", "/api/v1/together/{id}/leave", s.authed(s.leaveTogether)},
		{"POST", "/api/v1/items/{id}/cast", s.authed(s.itemScoped(s.startCast))},
		{"GET", "/api/v1/cast/{token}/file", s.castScoped(s.castFile)},
		{"GET", "/api/v1/cast/{token}/hls/{name}", s.castScoped(s.castHLS)},
		{"GET", "/api/v1/cast/{token}/subtitle.vtt", s.castScoped(s.castSubtitle)},
		{"OPTIONS", "/api/v1/cast/{token}/{rest...}", http.HandlerFunc(s.castPreflight)},
		{"GET", "/api/v1/admin/settings/cast", s.admin(s.getCastSettings)},
		{"PUT", "/api/v1/admin/settings/cast", s.admin(s.putCastSettings)},
		{"GET", "/api/v1/admin/settings/features", s.admin(s.getFeatures)},
		{"PUT", "/api/v1/admin/settings/features", s.admin(s.putFeatures)},
		{"GET", "/api/v1/admin/notify/channels", s.admin(s.listChannels)},
		{"POST", "/api/v1/admin/notify/channels", s.admin(s.saveChannel(true))},
		{"PUT", "/api/v1/admin/notify/channels/{id}", s.admin(s.saveChannel(false))},
		{"DELETE", "/api/v1/admin/notify/channels/{id}", s.admin(s.deleteChannel)},
		{"POST", "/api/v1/admin/notify/channels/{id}/test", s.admin(s.testChannel)},
		{"POST", "/api/v1/admin/announcements", s.admin(s.announce)},
		{"GET", "/api/v1/me/notify", s.authed(s.getNotifyPrefs)},
		{"PUT", "/api/v1/me/notify", s.authed(s.putNotifyPrefs)},
		{"POST", "/api/v1/me/notify/verify/send", s.authed(s.sendNotifyCode)},
		{"POST", "/api/v1/me/notify/verify", s.authed(s.confirmNotifyCode)},
		{"GET", "/api/v1/libraries/{id}/music/{view}", s.authed(s.libraryScoped(s.libraryMusic))},
		{"GET", "/api/v1/items/{id}/tracks", s.authed(s.itemScoped(s.itemTracks))},
		{"GET", "/api/v1/items/{id}/lyrics", s.authed(s.itemScoped(s.itemLyrics))},
		{"POST", "/api/v1/items/{id}/listened", s.authed(s.itemScoped(s.listened))},
		{"POST", "/api/v1/items/{id}/favorite", s.authed(s.itemScoped(s.setFavorite))},
		{"GET", "/api/v1/files/{id}/audio", s.authed(s.fileScoped(s.audioStream))},
		{"GET", "/api/v1/playlists", s.authed(s.feature(playlistsOn, s.listPlaylists))},
		{"POST", "/api/v1/playlists", s.authed(s.feature(playlistsOn, s.createPlaylist))},
		{"POST", "/api/v1/playlists/preview", s.authed(s.feature(playlistsOn, s.previewSmart))},
		{"GET", "/api/v1/playlists/{id}", s.authed(s.feature(playlistsOn, s.getPlaylist))},
		{"PATCH", "/api/v1/playlists/{id}", s.authed(s.feature(playlistsOn, s.renamePlaylist))},
		{"DELETE", "/api/v1/playlists/{id}", s.authed(s.feature(playlistsOn, s.deletePlaylist))},
		{"POST", "/api/v1/playlists/{id}/entries", s.authed(s.feature(playlistsOn, s.addPlaylistEntries))},
		{"DELETE", "/api/v1/playlists/{id}/entries/{entry}", s.authed(s.feature(playlistsOn, s.removePlaylistEntry))},
		{"PUT", "/api/v1/playlists/{id}/order", s.authed(s.feature(playlistsOn, s.orderPlaylist))},
		{"GET", "/api/v1/libraries/{id}/books/{view}", s.authed(s.libraryScoped(s.libraryBooks))},
		{"GET", "/api/v1/items/{id}/audiobook", s.authed(s.itemScoped(s.audiobook))},
		{"PUT", "/api/v1/items/{id}/reading", s.authed(s.itemScoped(s.saveReading))},
		{"POST", "/api/v1/files/{id}/read", s.authed(s.fileScoped(s.openRead))},
		{"GET", "/api/v1/read/{token}/{rest...}", http.HandlerFunc(s.readFile)},
		{"GET", "/api/v1/libraries/{id}/photos", s.authed(s.libraryScoped(s.libraryPhotos))},
		{"GET", "/api/v1/libraries/{id}/albums", s.authed(s.libraryScoped(s.libraryAlbums))},
		{"GET", "/api/v1/libraries/{id}/places", s.authed(s.libraryScoped(s.libraryPlaces))},
		{"GET", "/api/v1/libraries/{id}/months", s.authed(s.libraryScoped(s.libraryMonths))},
		{"GET", "/api/v1/items/{id}/photo", s.authed(s.itemScoped(s.photoDetail))},
		{"GET", "/api/v1/photos/{id}/{size}", s.authed(s.itemScoped(s.photoPicture))},
		{"GET", "/api/v1/admin/settings/jellyfin", s.admin(s.getJellyfinSettings)},
		{"PUT", "/api/v1/admin/settings/jellyfin", s.admin(s.putJellyfinSettings)},
		{"GET", "/api/v1/admin/invites", s.admin(s.listInvites)},
		{"POST", "/api/v1/admin/invites", s.admin(s.createInvite)},
		{"POST", "/api/v1/admin/invites/{id}/revoke", s.admin(s.revokeInvite)},
		{"POST", "/api/v1/invites/lookup", http.HandlerFunc(s.lookupInvite)},
		{"POST", "/api/v1/invites/accept", http.HandlerFunc(s.acceptInvite)},
		{"GET", "/api/v1/admin/users/{id}/rights", s.admin(s.userRights)},
		{"PUT", "/api/v1/admin/users/{id}/rights", s.admin(s.putUserRights)},

		// Single sign-on (OpenID Connect).
		{"GET", "/api/v1/auth/oidc/providers", http.HandlerFunc(s.oidcPublicProviders)},
		{"POST", "/api/v1/auth/oidc/start", http.HandlerFunc(s.oidcStart)},
		{"GET", "/api/v1/auth/oidc/callback", http.HandlerFunc(s.oidcCallback)},
		{"GET", "/api/v1/auth/oidc/choice", http.HandlerFunc(s.getOIDCChoice)},
		{"DELETE", "/api/v1/auth/oidc/choice", http.HandlerFunc(s.cancelOIDCChoice)},
		{"POST", "/api/v1/auth/oidc/choice/link", http.HandlerFunc(s.linkOIDCChoice)},
		{"POST", "/api/v1/auth/oidc/choice/create", http.HandlerFunc(s.createOIDCChoice)},
		{"POST", "/api/v1/auth/oidc/choice/totp", http.HandlerFunc(s.totpOIDCChoice)},
		{"GET", "/api/v1/me/oidc", s.authed(s.myOIDC)},
		{"POST", "/api/v1/me/oidc/link", s.authed(s.linkMyOIDC)},
		{"POST", "/api/v1/me/oidc/confirm", s.authed(s.confirmMyOIDC)},
		{"DELETE", "/api/v1/me/oidc/{id}", s.authed(s.unlinkMyOIDC)},
		{"GET", "/api/v1/admin/settings/public-url", s.admin(s.getPublicURL)},
		{"PUT", "/api/v1/admin/settings/public-url", s.admin(s.putPublicURL)},
		{"GET", "/api/v1/admin/oidc/providers", s.admin(s.listOIDCProviders)},
		{"POST", "/api/v1/admin/oidc/providers", s.admin(s.saveOIDCProvider(true))},
		{"PUT", "/api/v1/admin/oidc/providers/{id}", s.admin(s.saveOIDCProvider(false))},
		{"DELETE", "/api/v1/admin/oidc/providers/{id}", s.admin(s.deleteOIDCProvider)},
		{"GET", "/api/v1/me/app-passwords", s.authed(s.listAppPasswords)},
		{"POST", "/api/v1/me/app-passwords", s.authed(s.createAppPassword)},
		{"DELETE", "/api/v1/me/app-passwords/{id}", s.authed(s.revokeAppPassword)},
		{"GET", "/api/v1/admin/settings/books", s.admin(s.getBookAppSettings)},
		{"PUT", "/api/v1/admin/settings/books", s.admin(s.putBookAppSettings)},
	}
}

// bookRoutes are the OPDS catalogue and the KOReader sync server, outside
// /api/v1 (their clients expect them at fixed paths) and outside the
// OpenAPI document: they sign in with app passwords only (bookapps.go).
func (s *server) bookRoutes() []route {
	opds := func(h http.HandlerFunc) http.Handler { return s.opdsAuthed(h) }
	kosync := func(h http.HandlerFunc) http.Handler { return s.kosyncAuthed(h) }
	return []route{
		{"GET", "/opds", opds(s.opdsRoot)},
		{"GET", "/opds/{$}", opds(s.opdsRoot)},
		{"GET", "/opds/opensearch.xml", opds(s.opdsOpenSearch)},
		{"GET", "/opds/search", opds(s.opdsSearch)},
		{"GET", "/opds/recent", opds(s.opdsRecent)},
		{"GET", "/opds/libraries/{id}", opds(s.opdsLibraryNav)},
		{"GET", "/opds/libraries/{id}/books", opds(s.opdsLibraryBooks)},
		{"GET", "/opds/libraries/{id}/authors", opds(s.opdsAuthors)},
		{"GET", "/opds/libraries/{id}/authors/{person}", opds(s.opdsAuthor)},
		{"GET", "/opds/libraries/{id}/series", opds(s.opdsSeriesList)},
		{"GET", "/opds/series/{id}", opds(s.opdsSeries)},
		{"GET", "/opds/files/{id}/{name}", opds(s.opdsFile)},
		{"GET", "/opds/images/{id}", opds(s.opdsImage)},
		{"POST", "/kosync/users/create", http.HandlerFunc(s.kosyncCreateUser)},
		{"GET", "/kosync/users/auth", kosync(s.kosyncAuth)},
		{"PUT", "/kosync/syncs/progress", kosync(s.kosyncPut)},
		{"GET", "/kosync/syncs/progress/{document}", kosync(s.kosyncGet)},
		{"GET", "/kosync/healthcheck", http.HandlerFunc(s.kosyncHealth)},
	}
}

// NewHandler returns the API and web interface for a set-up server.
func NewHandler(d Deps) http.Handler {
	if d.Recommend == nil {
		d.Recommend = recommend.New(d.Store, d.Log)
	}
	if d.SSO == nil {
		d.SSO = &sso.Service{Log: d.Log}
		if d.Auth != nil && d.Auth.Secrets != nil {
			d.SSO.Box = d.Auth.Secrets
		}
	}
	s := &server{Deps: d, inviteLimit: auth.NewInviteLimiter()}
	s.loadCast(context.Background())
	mux := http.NewServeMux()
	for _, rt := range s.routes() {
		mux.Handle(rt.method+" "+rt.path, s.watched(rt.path, rt.h))
	}
	for _, rt := range s.bookRoutes() {
		mux.Handle(rt.method+" "+rt.path, rt.h)
	}
	mux.HandleFunc("/opds/", func(w http.ResponseWriter, r *http.Request) { plainError(w, http.StatusNotFound, "not found") })
	mux.HandleFunc("/kosync/", func(w http.ResponseWriter, r *http.Request) { kosyncError(w, http.StatusNotFound, 2000, "not found") })
	mux.HandleFunc("/api/v1/setup/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusConflict, "setup_complete", "setup is already complete")
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
	})
	mux.Handle("/", d.WebUI)
	return Common(d.Log, mux)
}

func (s *server) internalError(w http.ResponseWriter, what string, err error) {
	s.Log.Error(what, "err", err)
	writeError(w, http.StatusInternalServerError, "internal", "internal server error")
}

// ── authentication middleware ────────────────────────────────────────────

// tokenFrom returns the request's token and whether it came from the cookie.
func tokenFrom(r *http.Request) (string, bool) {
	if h := r.Header.Get("Authorization"); h != "" {
		if t, ok := strings.CutPrefix(h, "Bearer "); ok {
			return strings.TrimSpace(t), false
		}
		return "", false
	}
	if c, err := r.Cookie(SessionCookie); err == nil {
		return c.Value, true
	}
	return "", false
}

func (s *server) authed(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, fromCookie := tokenFrom(r)
		// Cookie-authenticated writes must be JSON: a cross-site HTML form
		// cannot send that content type without a CORS preflight.
		if fromCookie && isUnsafe(r.Method) && r.ContentLength != 0 && !isJSON(r) {
			writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "send application/json")
			return
		}
		p, err := s.Auth.Authenticate(r.Context(), raw)
		if err != nil {
			if !errors.Is(err, auth.ErrUnauthenticated) {
				s.internalError(w, "authentication error", err)
				return
			}
			if fromCookie {
				clearSessionCookie(w, r)
			}
			writeError(w, http.StatusUnauthorized, "unauthenticated", "sign in first")
			return
		}
		// Someone who must turn on two-factor sign-in first may do only that.
		if !twoFactorSetupRoutes[r.Pattern] {
			if must, err := s.mustSetUpTwoFactor(r.Context(), p.User); err != nil {
				s.internalError(w, "two-factor requirement", err)
				return
			} else if must {
				writeError(w, http.StatusForbidden, "2fa_setup_required", "turn on two-factor sign-in first: this account needs it")
				return
			}
		}
		h(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, p)))
	})
}

func (s *server) admin(h http.HandlerFunc) http.Handler {
	return s.authed(func(w http.ResponseWriter, r *http.Request) {
		if !principal(r).User.Role.IsAdmin() {
			writeError(w, http.StatusForbidden, "forbidden", "administrators only")
			return
		}
		if s.needsTwoFactor(r, principal(r).User) {
			twoFactorRequired(w)
			return
		}
		h(w, r)
	})
}

func (s *server) owner(h http.HandlerFunc) http.Handler {
	return s.authed(func(w http.ResponseWriter, r *http.Request) {
		if principal(r).User.Role != domain.RoleOwner {
			writeError(w, http.StatusForbidden, "forbidden", "the owner only")
			return
		}
		if s.needsTwoFactor(r, principal(r).User) {
			twoFactorRequired(w)
			return
		}
		h(w, r)
	})
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, raw string) {
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: raw, Path: "/", HttpOnly: true, Secure: forwarded.HTTPS(r),
		SameSite: http.SameSiteStrictMode, MaxAge: int(auth.SessionLifetime / time.Second),
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: "", Path: "/", HttpOnly: true, Secure: forwarded.HTTPS(r),
		SameSite: http.SameSiteStrictMode, MaxAge: -1,
	})
}

func queryLimit(w http.ResponseWriter, r *http.Request, def, maxN int) (int, bool) {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return def, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > maxN {
		writeError(w, http.StatusBadRequest, "bad_request", "limit must be 1 to "+strconv.Itoa(maxN))
		return 0, false
	}
	return n, true
}

// ── system and account ───────────────────────────────────────────────────

func (s *server) systemInfo(w http.ResponseWriter, r *http.Request) {
	cast := s.loadCast(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"name": "Muncher", "version": s.Version, "mode": "normal",
		"cast": cast.Enabled, "castAddress": cast.Address,
		// The languages people can choose, and the server's default (for
		// sign-in pages and users who have not chosen yet).
		"languages": lang.Supported, "defaultLanguage": s.serverLanguage(r.Context()),
		"features": s.loadFeatures(r.Context())})
}

// serverLanguage is the server's default language: the metadata language.
func (s *server) serverLanguage(ctx context.Context) string {
	if st, err := metadata.LoadSettings(ctx, s.Store, s.Metadata.Box); err == nil && lang.Valid(lang.Of(st.Language)) {
		return lang.Of(st.Language)
	}
	return "en"
}

type userJSON struct {
	ID          string     `json:"id"`
	Username    string     `json:"username"`
	DisplayName string     `json:"displayName"`
	Role        string     `json:"role"`
	LastLoginAt *time.Time `json:"lastLoginAt,omitempty"`
	// Language is "" until the user chooses one (asked at first sign-in).
	Language string `json:"language"`
	Nav      Nav    `json:"nav"`
	// MustSetUpTwoFactor: the account may do nothing else until it turns on
	// two-factor sign-in (asked for by an admin or its invite).
	MustSetUpTwoFactor bool `json:"mustSetUpTwoFactor,omitempty"`
}

// Nav is how a user arranges the web app's top bar: place ids ("home",
// "library:<id>", "playlists", "discover", "requests", "issues") in the order
// wanted, and the ones hidden. Places missing from Order keep their usual
// position after the ordered ones.
type Nav struct {
	Order  []string `json:"order"`
	Hidden []string `json:"hidden"`
}

func navOf(prefs string) Nav {
	var p struct {
		Nav Nav `json:"nav"`
	}
	_ = json.Unmarshal([]byte(prefs), &p)
	if p.Nav.Order == nil {
		p.Nav.Order = []string{}
	}
	if p.Nav.Hidden == nil {
		p.Nav.Hidden = []string{}
	}
	return p.Nav
}

func toUserJSON(u *domain.User) userJSON {
	return userJSON{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Role: string(u.Role), LastLoginAt: u.LastLoginAt,
		Language: u.Language, Nav: navOf(u.Prefs)}
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username  string          `json:"username"`
		Password  string          `json:"password"`
		Device    auth.DeviceInfo `json:"device"`
		UseCookie bool            `json:"useCookie"`
		// Code is the second factor (authenticator or recovery code).
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	// A page from another origin may sign in (TV apps), but only to get a
	// token in the answer: it must not set this server's session cookie in
	// the browser (login cross-site request forgery).
	if req.UseCookie && crossOrigin(r) {
		writeError(w, http.StatusForbidden, "cross_origin", "cross-origin request refused")
		return
	}
	raw, p, err := s.Auth.Login(r.Context(), req.Username, req.Password, req.Code, req.Device, clientIP(r))
	var rl *auth.RateLimitedError
	switch {
	case err == nil:
	case errors.As(err, &rl):
		w.Header().Set("Retry-After", retryAfter(rl.RetryAfter))
		writeError(w, http.StatusTooManyRequests, "rate_limited", rl.Error())
		return
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, "invalid_credentials", err.Error())
		return
	case errors.Is(err, auth.ErrAccountDisabled):
		writeError(w, http.StatusForbidden, "account_disabled", err.Error())
		return
	case errors.Is(err, auth.ErrTOTPRequired):
		writeError(w, http.StatusUnauthorized, "totp_required", err.Error())
		return
	case errors.Is(err, auth.ErrTOTPInvalid):
		writeError(w, http.StatusUnauthorized, "totp_invalid", err.Error())
		return
	case errors.Is(err, auth.ErrTOTPUnreadable):
		writeError(w, http.StatusUnauthorized, "totp_unreadable", err.Error())
		return
	case errors.Is(err, auth.ErrBusy):
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "busy", err.Error())
		return
	default:
		s.internalError(w, "login failed", err)
		return
	}

	resp := map[string]any{"user": toUserJSON(p.User), "deviceId": p.Token.DeviceID}
	if req.UseCookie {
		// Browsers keep the token in an HttpOnly cookie, out of reach of scripts.
		setSessionCookie(w, r, raw)
	} else {
		resp["token"] = raw
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if err := s.Auth.Logout(r.Context(), principal(r)); err != nil {
		s.internalError(w, "logout failed", err)
		return
	}
	// Only a cookie session ends the cookie: a client signing out its
	// bearer token must not sign out the browser it happens to run in.
	if _, fromCookie := tokenFrom(r); fromCookie {
		clearSessionCookie(w, r)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) me(w http.ResponseWriter, r *http.Request) {
	j := toUserJSON(principal(r).User)
	must, err := s.mustSetUpTwoFactor(r.Context(), principal(r).User)
	if err != nil {
		s.internalError(w, "two-factor requirement", err)
		return
	}
	j.MustSetUpTwoFactor = must
	writeJSON(w, http.StatusOK, j)
}

func (s *server) listDevices(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	list, err := s.Store.Devices().ListByUser(r.Context(), p.User.ID)
	if err != nil {
		s.internalError(w, "list devices", err)
		return
	}
	type deviceJSON struct {
		ID            string    `json:"id"`
		Name          string    `json:"name"`
		Client        string    `json:"client"`
		ClientVersion string    `json:"clientVersion"`
		Platform      string    `json:"platform"`
		LastSeenAt    time.Time `json:"lastSeenAt"`
		LastIP        string    `json:"lastIp"`
		Current       bool      `json:"current"`
	}
	out := make([]deviceJSON, len(list))
	for i, d := range list {
		out[i] = deviceJSON{d.ID, d.Name, d.Client, d.ClientVersion, d.Platform, d.LastSeenAt, d.LastIP,
			d.ID == p.Token.DeviceID}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) deleteDevice(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	err := s.Store.Devices().Delete(r.Context(), r.PathValue("id"), p.User.ID)
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such device")
	case err != nil:
		s.internalError(w, "delete device", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *server) listActivity(w http.ResponseWriter, r *http.Request) {
	limit, ok := queryLimit(w, r, 100, 1000)
	if !ok {
		return
	}
	list, err := s.Store.Activity().List(r.Context(), limit)
	if err != nil {
		s.internalError(w, "list activity", err)
		return
	}
	out := make([]activity.ActivityView, len(list))
	for i, a := range list {
		out[i] = activity.View(a)
	}
	writeJSON(w, http.StatusOK, out)
}
