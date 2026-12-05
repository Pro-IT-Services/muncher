package api

import (
	"net/http"
	"strings"
)

// webPages are the first path segments of the web interface's own pages
// (web/src/pages/Shell.tsx), so a reload of one of them works on the
// Jellyfin port too. They are lower case; Jellyfin apps call capitalised
// paths (/Items, /Library/…), which stay with the Jellyfin API.
var webPages = map[string]bool{
	"about": true, "account": true, "admin": true, "collection": true, "discover": true, "issues": true,
	"invite": true, "item": true, "library": true, "link": true, "person": true, "play": true, "playlist": true,
	"playlists": true, "read": true, "requests": true, "search": true,
}

// JellyfinWithWeb serves Muncher's web interface next to the
// Jellyfin-compatible API on the Jellyfin port. The official Jellyfin phone
// app (and the webOS and Tizen apps) show the server's web interface from
// /web/: they are sent to Muncher's, on the same address, so it opens inside
// the app and the app's check of the server passes. Only the web
// interface's own paths go to web; anything else, including paths the
// Jellyfin API does not know, stays with jf (a 404 there, as apps expect).
func JellyfinWithWeb(jf, web http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch webPath(r.URL.Path) {
		case "redirect":
			http.Redirect(w, r, "/", http.StatusFound)
		case "web":
			web.ServeHTTP(w, r)
		default:
			jf.ServeHTTP(w, r)
		}
	})
}

func webPath(p string) string {
	lower := strings.ToLower(p)
	for _, prefix := range []string{"/emby", "/jellyfin"} {
		lower = strings.TrimPrefix(lower, prefix)
	}
	switch {
	case lower == "/web" || strings.HasPrefix(lower, "/web/"):
		return "redirect"
	case p == "/" || strings.HasPrefix(p, "/api/v1/") || strings.HasPrefix(p, "/assets/"):
		return "web"
	}
	first, _, nested := strings.Cut(strings.TrimPrefix(p, "/"), "/")
	switch {
	case webPages[first]:
		return "web"
	case !nested && strings.Contains(first, ".") && first == strings.ToLower(first):
		// Files at the root of the web interface: favicon.ico,
		// manifest.json, icon-192.png …
		return "web"
	}
	return "jellyfin"
}
