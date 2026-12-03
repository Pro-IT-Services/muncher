package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"muncher/internal/testmedia"
)

// jfClient calls the Jellyfin-compatible API the way the apps do: an
// Authorization: MediaBrowser header naming the app, device and token.
type jfClient struct {
	t                     *testing.T
	base                  string
	app, device, deviceID string
	token                 string
}

// ownerSignIn signs the owner in for this app. The owner has two-factor
// sign-in, which Jellyfin's password sign-in cannot carry, so the token comes
// from Muncher's own sign-in (with a recovery code), as Quick Connect would
// give it.
func (j *jfClient) ownerSignIn(owner *client) map[string]any {
	j.t.Helper()
	if e := j.do("POST", "/Users/AuthenticateByName", map[string]any{"Username": "owner", "Pw": "a good long phrase"}, 401); e == nil {
		j.t.Fatal("two-factor account signed in with the password alone")
	}
	jar, _ := cookiejar.New(nil)
	c := &client{t: j.t, base: owner.base, http: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
	login := c.do("POST", "/api/v1/auth/login", map[string]any{"username": "owner", "password": "a good long phrase",
		"code": owner.recoveryCode(), "device": map[string]any{"id": j.deviceID, "name": j.device, "client": j.app}}, 200)
	j.token = login["token"].(string)
	return map[string]any{"AccessToken": j.token, "User": j.do("GET", "/Users/Me", nil, 200)}
}

func (j *jfClient) header() string {
	h := fmt.Sprintf(`MediaBrowser Client="%s", Device="%s", DeviceId="%s", Version="1.0.0"`, j.app, j.device, j.deviceID)
	if j.token != "" {
		h += `, Token="` + j.token + `"`
	}
	return h
}

func (j *jfClient) raw(method, path string, body any, hdr map[string]string) (*http.Response, []byte) {
	j.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, j.base+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", j.header())
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		j.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func (j *jfClient) do(method, path string, body any, want int) map[string]any {
	j.t.Helper()
	resp, b := j.raw(method, path, body, nil)
	if resp.StatusCode != want {
		j.t.Fatalf("%s %s: %d, want %d: %s", method, path, resp.StatusCode, want, b)
	}
	out := map[string]any{}
	if len(b) > 0 && b[0] == '{' {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func (j *jfClient) list(path string) []any {
	j.t.Helper()
	resp, b := j.raw("GET", path, nil, nil)
	if resp.StatusCode != 200 {
		j.t.Fatalf("GET %s: %d: %s", path, resp.StatusCode, b)
	}
	if len(b) > 0 && b[0] == '[' {
		var out []any
		_ = json.Unmarshal(b, &out)
		return out
	}
	var res struct {
		Items []any `json:"Items"`
	}
	_ = json.Unmarshal(b, &res)
	return res.Items
}

func byName(items []any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, it := range items {
		m := it.(map[string]any)
		out[m["Name"].(string)] = m
	}
	return out
}

// TestJellyfinAPI signs in, browses and plays through the compatible API
// with the calls Findroid, Swiftfin, Infuse and Jellyfin for Android TV make.
func TestJellyfinAPI(t *testing.T) {
	testmedia.Require(t)
	t.Setenv("MUNCHER_JELLYFIN_LISTEN", "127.0.0.1:0")
	t.Setenv("MUNCHER_TMDB_KEY", "")
	owner, _, stop := setUp(t)
	defer stop()

	st := owner.do("GET", "/api/v1/admin/settings/jellyfin", nil, 200)
	if st["running"] != true || st["fromEnv"] != true {
		t.Fatalf("jellyfin settings: %v", st)
	}
	base := "http://" + st["address"].(string)

	media := t.TempDir()
	movies, shows := filepath.Join(media, "Movies"), filepath.Join(media, "TV")
	testmedia.Make(t, filepath.Join(movies, "Clip (2024)", "Clip (2024).mp4"), testmedia.Options{Seconds: 3, Audio: true})
	os.WriteFile(filepath.Join(movies, "Clip (2024)", "Clip (2024).en.srt"), []byte("1\n00:00:00,500 --> 00:00:01,500\nHello\n"), 0o644)
	var jpg bytes.Buffer
	jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 20, 30)), nil)
	os.WriteFile(filepath.Join(movies, "Clip (2024)", "poster.jpg"), jpg.Bytes(), 0o644)
	testmedia.Make(t, filepath.Join(shows, "Lost", "Season 01", "Lost - S01E01.mp4"), testmedia.Options{Seconds: 2, Audio: true})
	testmedia.Make(t, filepath.Join(shows, "Lost", "Season 01", "Lost - S01E02.mp4"), testmedia.Options{Seconds: 2, Audio: true})
	owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Movies", "kind": "movie", "paths": []string{movies}}, 201)
	owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "TV", "kind": "show", "paths": []string{shows}}, 201)
	waitIdle(t, owner)
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "alice", "password": "alices long passphrase"}, 201)
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "bob", "password": "bobs long passphrase",
		"allLibraries": false, "libraryIds": []string{}}, 201)

	app := &jfClient{t: t, base: base, app: "Findroid", device: "Pixel 8", deviceID: "pixel-1"}

	// Finding the server and signing in.
	info := app.do("GET", "/System/Info/Public", nil, 200)
	if info["ProductName"] != "Jellyfin Server" || info["Version"] == "" || len(info["Id"].(string)) != 32 {
		t.Fatalf("public info: %v", info)
	}
	app.do("GET", "/emby/system/info/public", nil, 200) // case and prefix do not matter
	app.do("GET", "/Users/Me", nil, 401)
	app.do("POST", "/Users/AuthenticateByName", map[string]any{"Username": "alice", "Pw": "wrong password"}, 401)
	auth := app.do("POST", "/Users/AuthenticateByName", map[string]any{"Username": "alice", "Pw": "alices long passphrase"}, 200)
	app.token = auth["AccessToken"].(string)
	user := auth["User"].(map[string]any)
	uid := user["Id"].(string)
	if len(uid) != 32 || auth["ServerId"] != info["Id"] || user["Policy"].(map[string]any)["IsAdministrator"] != false {
		t.Fatalf("auth: %v", auth)
	}
	if me := app.do("GET", "/Users/"+uid, nil, 200); me["Name"] != "alice" {
		t.Fatalf("user: %v", me)
	}
	app.do("GET", "/System/Info", nil, 200)
	// The token also works the other ways apps send it.
	if resp, _ := (&jfClient{t: t, base: base}).raw("GET", "/Users/Me", nil, map[string]string{"X-Emby-Token": app.token}); resp.StatusCode != 200 {
		t.Fatalf("X-Emby-Token: %d", resp.StatusCode)
	}
	(&jfClient{t: t, base: base}).do("GET", "/Users/Me?api_key="+app.token, nil, 200)

	// Libraries and items.
	views := byName(app.list("/UserViews?userId=" + uid))
	if views["Movies"]["CollectionType"] != "movies" || views["TV"]["CollectionType"] != "tvshows" || views["TV"]["Type"] != "CollectionFolder" {
		t.Fatalf("views: %v", views)
	}
	moviesID, tvID := views["Movies"]["Id"].(string), views["TV"]["Id"].(string)
	films := app.list("/Users/" + uid + "/Items?ParentId=" + moviesID + "&Recursive=true&IncludeItemTypes=Movie&SortBy=SortName&SortOrder=Ascending&StartIndex=0&Limit=50&Fields=Overview,Genres")
	if len(films) != 1 {
		t.Fatalf("movies: %v", films)
	}
	clip := films[0].(map[string]any)
	clipID := clip["Id"].(string)
	if clip["Type"] != "Movie" || clip["ProductionYear"] != 2024.0 || clip["UserData"].(map[string]any)["Played"] != false ||
		clip["ImageTags"].(map[string]any)["Primary"] == nil {
		t.Fatalf("movie: %v", clip)
	}
	detail := app.do("GET", "/Users/"+uid+"/Items/"+clipID, nil, 200)
	srcs := detail["MediaSources"].([]any)
	if len(srcs) != 1 || detail["RunTimeTicks"] == nil {
		t.Fatalf("detail: %v", detail)
	}
	types := map[string]int{}
	for _, s := range srcs[0].(map[string]any)["MediaStreams"].([]any) {
		types[s.(map[string]any)["Type"].(string)]++
	}
	if types["Video"] != 1 || types["Audio"] != 1 || types["Subtitle"] != 1 {
		t.Fatalf("streams: %v", types)
	}
	// Artwork loads without sign-in headers given its tag, as apps request it,
	// or with a sign-in; a bare id is not enough.
	tag := clip["ImageTags"].(map[string]any)["Primary"].(string)
	resp, img := (&jfClient{t: t, base: base}).raw("GET", "/Items/"+clipID+"/Images/Primary?maxWidth=300&tag="+tag, nil, nil)
	if resp.StatusCode != 200 || len(img) == 0 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "image/") {
		t.Fatalf("poster: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	(&jfClient{t: t, base: base}).do("GET", "/Items/"+clipID+"/Images/Primary", nil, 404)
	(&jfClient{t: t, base: base}).do("GET", "/Items/"+clipID+"/Images/Primary?tag=wrong", nil, 404)
	app.do("GET", "/Items/"+clipID+"/Images/Primary", nil, 200)
	(&jfClient{t: t, base: base}).do("GET", "/Items/"+clipID+"/Images/Logo", nil, 404)

	shows2 := app.list("/Items?ParentId=" + tvID + "&IncludeItemTypes=Series&Recursive=true")
	if len(shows2) != 1 || shows2[0].(map[string]any)["Type"] != "Series" {
		t.Fatalf("shows: %v", shows2)
	}
	lostID := shows2[0].(map[string]any)["Id"].(string)
	seasons := app.list("/Shows/" + lostID + "/Seasons?userId=" + uid)
	if len(seasons) != 1 || seasons[0].(map[string]any)["IndexNumber"] != 1.0 {
		t.Fatalf("seasons: %v", seasons)
	}
	seasonID := seasons[0].(map[string]any)["Id"].(string)
	eps := app.list("/Shows/" + lostID + "/Episodes?seasonId=" + seasonID + "&userId=" + uid + "&Fields=MediaSources")
	if len(eps) != 2 || eps[0].(map[string]any)["IndexNumber"] != 1.0 || eps[0].(map[string]any)["SeriesName"] != "Lost" ||
		eps[0].(map[string]any)["MediaSources"] == nil {
		t.Fatalf("episodes: %v", eps)
	}
	if latest := app.list("/Users/" + uid + "/Items/Latest?ParentId=" + tvID); len(latest) != 1 || latest[0].(map[string]any)["Type"] != "Series" {
		t.Fatalf("latest: %v", latest)
	}
	if hints := app.do("GET", "/Search/Hints?SearchTerm=clip", nil, 200); hints["TotalRecordCount"] != 1.0 {
		t.Fatalf("search: %v", hints)
	}
	if found := app.list("/Items?SearchTerm=lost&Recursive=true&IncludeItemTypes=Series"); len(found) != 1 {
		t.Fatalf("item search: %v", found)
	}

	// Direct play: the app's profile plays the file as it is.
	exo := map[string]any{"DeviceProfile": map[string]any{
		"DirectPlayProfiles":  []any{map[string]any{"Container": "mp4,mkv", "Type": "Video", "VideoCodec": "h264,hevc", "AudioCodec": "aac,ac3"}},
		"TranscodingProfiles": []any{map[string]any{"Container": "ts", "Type": "Video", "VideoCodec": "h264", "AudioCodec": "aac", "Protocol": "hls"}},
		"SubtitleProfiles":    []any{map[string]any{"Format": "srt", "Method": "External"}},
	}}
	pi := app.do("POST", "/Items/"+clipID+"/PlaybackInfo?UserId="+uid, exo, 200)
	src := pi["MediaSources"].([]any)[0].(map[string]any)
	if src["SupportsDirectPlay"] != true || src["TranscodingUrl"] != nil || pi["PlaySessionId"] == "" {
		t.Fatalf("playback info: %v", pi)
	}
	var subURL string
	for _, s := range src["MediaStreams"].([]any) {
		if m := s.(map[string]any); m["Type"] == "Subtitle" {
			subURL = m["DeliveryUrl"].(string)
		}
	}
	resp, body := (&jfClient{t: t, base: base}).raw("GET", subURL, nil, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "Hello") || !strings.HasPrefix(string(body), "WEBVTT") {
		t.Fatalf("subtitle: %d %s", resp.StatusCode, body)
	}
	resp, body = (&jfClient{t: t, base: base}).raw("GET", "/Videos/"+clipID+"/stream?static=true&MediaSourceId="+src["Id"].(string)+"&api_key="+app.token,
		nil, map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != 206 || len(body) != 100 {
		t.Fatalf("stream: %d %d", resp.StatusCode, len(body))
	}
	session := pi["PlaySessionId"].(string)
	app.do("POST", "/Sessions/Playing", map[string]any{"ItemId": clipID, "PlaySessionId": session, "PositionTicks": 0, "PlayMethod": "DirectPlay"}, 204)
	app.do("POST", "/Sessions/Playing/Progress", map[string]any{"ItemId": clipID, "PlaySessionId": session, "PositionTicks": 10_000_000}, 204)
	runtime := int64(detail["RunTimeTicks"].(float64))
	app.do("POST", "/Sessions/Playing/Stopped", map[string]any{"ItemId": clipID, "PlaySessionId": session, "PositionTicks": runtime}, 204)
	if d := app.do("GET", "/Items/"+clipID, nil, 200); d["UserData"].(map[string]any)["Played"] != true {
		t.Fatalf("not played after watching to the end: %v", d["UserData"])
	}
	if hist := owner.do("GET", "/api/v1/admin/playback/history", nil, 200); hist == nil {
		t.Fatal("history")
	}

	// Converted: a profile that cannot play the file gets HLS.
	vp9Only := map[string]any{"DeviceProfile": map[string]any{
		"DirectPlayProfiles":  []any{map[string]any{"Container": "webm", "Type": "Video", "VideoCodec": "vp9", "AudioCodec": "opus"}},
		"TranscodingProfiles": []any{map[string]any{"Container": "ts", "Type": "Video", "VideoCodec": "h264", "AudioCodec": "aac", "Protocol": "hls"}},
	}}
	epID := eps[0].(map[string]any)["Id"].(string)
	pi = app.do("POST", "/Items/"+epID+"/PlaybackInfo", vp9Only, 200)
	src = pi["MediaSources"].([]any)[0].(map[string]any)
	turl, _ := src["TranscodingUrl"].(string)
	if src["SupportsDirectPlay"] != false || !strings.Contains(turl, "master.m3u8") || src["TranscodingSubProtocol"] != "hls" {
		t.Fatalf("transcode info: %v", src)
	}
	resp, master := (&jfClient{t: t, base: base}).raw("GET", turl, nil, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(master), "hls/") || !strings.Contains(string(master), "api_key=") {
		t.Fatalf("master: %d %s", resp.StatusCode, master)
	}
	var mainURL string
	for _, l := range strings.Split(string(master), "\n") {
		if strings.HasPrefix(l, "hls/") {
			mainURL = "/Videos/" + epID + "/" + l
		}
	}
	resp, playlist := (&jfClient{t: t, base: base}).raw("GET", mainURL, nil, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(playlist), "c0.m4s?api_key=") {
		t.Fatalf("media playlist: %d %s", resp.StatusCode, playlist)
	}
	dir := mainURL[:strings.LastIndex(mainURL, "/")+1]
	for _, part := range []string{"init.mp4", "c0.m4s"} {
		resp, b := (&jfClient{t: t, base: base}).raw("GET", dir+part+"?api_key="+app.token, nil, nil)
		if resp.StatusCode != 200 || len(b) == 0 {
			t.Fatalf("%s: %d", part, resp.StatusCode)
		}
	}
	(&jfClient{t: t, base: base}).do("GET", dir+"c0.m4s", nil, 401) // the token is needed
	app.do("POST", "/Sessions/Playing/Stopped", map[string]any{"ItemId": epID, "PlaySessionId": pi["PlaySessionId"], "PositionTicks": 5_000_000}, 204)

	// Intros and credits: as Jellyfin's MediaSegments and the intro-skipper
	// plugin's endpoints.
	if src["HasSegments"] != false {
		t.Fatalf("segments before any: %v", src["HasSegments"])
	}
	vid := src["Id"].(string)
	vid = vid[0:8] + "-" + vid[8:12] + "-" + vid[12:16] + "-" + vid[16:20] + "-" + vid[20:]
	owner.do("PUT", "/api/v1/admin/versions/"+vid+"/segments/intro", map[string]any{"startMs": 200, "endMs": 1500}, 204)
	segs := app.list("/MediaSegments/" + epID)
	if len(segs) != 1 {
		t.Fatalf("media segments: %v", segs)
	}
	if sg := segs[0].(map[string]any); sg["Type"] != "Intro" || sg["StartTicks"] != float64(2_000_000) || sg["EndTicks"] != float64(15_000_000) || sg["ItemId"] != epID {
		t.Fatalf("media segment: %v", sg)
	}
	if l := app.list("/MediaSegments/" + epID + "?includeSegmentTypes=Outro&includeSegmentTypes=Recap"); len(l) != 0 {
		t.Fatalf("filtered segments: %v", l)
	}
	sk := app.do("GET", "/Episode/"+epID+"/IntroSkipperSegments", nil, 200)
	if in := sk["Introduction"].(map[string]any); in["Valid"] != true || in["IntroEnd"] != 1.5 || sk["Credits"].(map[string]any)["Valid"] != false {
		t.Fatalf("intro skipper: %v", sk)
	}
	app.do("GET", "/Episode/"+epID+"/IntroTimestamps/v1", nil, 200)
	pi = app.do("POST", "/Items/"+epID+"/PlaybackInfo", vp9Only, 200)
	if pi["MediaSources"].([]any)[0].(map[string]any)["HasSegments"] != true {
		t.Fatalf("HasSegments: %v", pi)
	}

	// Watch state and favourites.
	app.do("POST", "/Users/"+uid+"/FavoriteItems/"+clipID, nil, 200)
	if favs := app.list("/Items?Recursive=true&Filters=IsFavorite"); len(favs) != 1 {
		t.Fatalf("favourites: %v", favs)
	}
	app.do("DELETE", "/UserFavoriteItems/"+clipID, nil, 200)
	app.do("DELETE", "/Users/"+uid+"/PlayedItems/"+clipID, nil, 200)
	app.do("POST", "/UserPlayedItems/"+lostID, nil, 200)
	if d := app.do("GET", "/Items/"+lostID, nil, 200); d["UserData"].(map[string]any)["Played"] != true ||
		d["UserData"].(map[string]any)["UnplayedItemCount"] != 0.0 {
		t.Fatalf("show played: %v", d["UserData"])
	}

	// Quick Connect: a TV shows a code, a signed-in app approves it.
	tv := &jfClient{t: t, base: base, app: "Jellyfin Android TV", device: "Shield", deviceID: "shield-1"}
	if b, _ := tv.raw("GET", "/QuickConnect/Enabled", nil, nil); b.StatusCode != 200 {
		t.Fatal("quick connect")
	}
	qc := tv.do("POST", "/QuickConnect/Initiate", nil, 200)
	secret, code := qc["Secret"].(string), qc["Code"].(string)
	if c := tv.do("GET", "/QuickConnect/Connect?Secret="+secret, nil, 200); c["Authenticated"] != false {
		t.Fatalf("connect before approval: %v", c)
	}
	tv.do("POST", "/Users/AuthenticateWithQuickConnect", map[string]any{"Secret": secret}, 401)
	app.do("POST", "/QuickConnect/Authorize?Code="+code, nil, 200)
	time.Sleep(4100 * time.Millisecond) // apps poll every 5 s; faster polls are told to wait
	if c := tv.do("GET", "/QuickConnect/Connect?Secret="+secret, nil, 200); c["Authenticated"] != true {
		t.Fatalf("connect after approval: %v", c)
	}
	qa := tv.do("POST", "/Users/AuthenticateWithQuickConnect", map[string]any{"Secret": secret}, 200)
	tv.token = qa["AccessToken"].(string)
	if me := tv.do("GET", "/Users/Me", nil, 200); me["Name"] != "alice" {
		t.Fatalf("quick connect user: %v", me)
	}
	tv.do("POST", "/Sessions/Logout", nil, 204)
	tv.do("GET", "/Users/Me", nil, 401)

	// Library access applies.
	bob := &jfClient{t: t, base: base, app: "Swiftfin", device: "iPhone", deviceID: "iphone-1"}
	bob.token = bob.do("POST", "/Users/AuthenticateByName", map[string]any{"Username": "bob", "Pw": "bobs long passphrase"}, 200)["AccessToken"].(string)
	if v := bob.list("/UserViews"); len(v) != 0 {
		t.Fatalf("bob's views: %v", v)
	}
	bob.do("GET", "/Items/"+clipID, nil, 404)
	bob.do("POST", "/Items/"+clipID+"/PlaybackInfo", map[string]any{}, 404)
	if resp, _ := bob.raw("GET", "/Videos/"+clipID+"/stream?static=true", nil, nil); resp.StatusCode != 404 {
		t.Fatalf("bob streamed: %d", resp.StatusCode)
	}
	bob.do("GET", "/Users/"+uid, nil, 403)
	bob.do("GET", "/Items/"+clipID+"/Images/Primary", nil, 404) // signed in, but not allowed to see it

	// Switching it off.
	off := owner.do("PUT", "/api/v1/admin/settings/jellyfin", map[string]any{"enabled": false, "port": 8096}, 200)
	if off["fromEnv"] != true {
		t.Fatalf("settings with the environment: %v", off)
	}
}
