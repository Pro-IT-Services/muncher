package app

import (
	"bytes"
	"encoding/json"
	"image"
	_ "image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"muncher/internal/testmedia"
)

func jpegSize(t *testing.T, b []byte) (int, int) {
	t.Helper()
	c, f, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || f != "jpeg" {
		t.Fatalf("not a jpeg: %s %v", f, err)
	}
	return c.Width, c.Height
}

// TestPhotos: a photo library browsed by time, album and place, its
// pictures made on demand, through the web API and the compatible API.
func TestPhotos(t *testing.T) {
	testmedia.Require(t)
	t.Setenv("MUNCHER_JELLYFIN_LISTEN", "127.0.0.1:0")
	t.Setenv("MUNCHER_TMDB_KEY", "")
	owner, _, stop := setUp(t)
	defer stop()
	media := t.TempDir()
	testmedia.MakePhoto(t, filepath.Join(media, "Trips", "Iceland", "IMG_1.jpg"), testmedia.PhotoOptions{Width: 1200, Height: 800,
		Make: "Canon", Model: "Canon EOS R6", TakenAt: "2024:05:06 07:08:09", Lat: 64.1466, Lon: -21.9426, Orientation: 6})
	testmedia.MakePhoto(t, filepath.Join(media, "Trips", "Iceland", "IMG_2.jpg"), testmedia.PhotoOptions{Width: 600, Height: 400,
		TakenAt: "2024:05:07 10:00:00", Lat: 64.1466, Lon: -21.9426})
	testmedia.MakeRAW(t, filepath.Join(media, "Trips", "DSC_9.NEF"), testmedia.PhotoOptions{Width: 900, Height: 600,
		Make: "NIKON CORPORATION", Model: "NIKON Z 6", TakenAt: "2023:12:24 18:00:00"})
	testmedia.Make(t, filepath.Join(media, "Trips", "Iceland", "geyser.mp4"), testmedia.Options{Seconds: 2, Audio: true})
	testmedia.Make(t, filepath.Join(media, "Trips", "phone.mov"), testmedia.Options{Seconds: 1, CreationTime: "2022-06-01T10:00:00Z"})
	loose := filepath.Join(media, "scan.jpg")
	testmedia.MakePhoto(t, loose, testmedia.PhotoOptions{Width: 300, Height: 200})
	when := time.Date(2019, 8, 1, 12, 0, 0, 0, time.Local)
	os.Chtimes(loose, when, when)

	lib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Photos", "kind": "photo", "paths": []string{media}}, 201)["id"].(string)
	waitIdle(t, owner)
	libs := decodeList(t, owner, "/api/v1/libraries")
	if c := libs[0]["counts"].(map[string]any); c["photos"] != 4.0 || c["homeVideos"] != 2.0 {
		t.Fatalf("counts: %v", c)
	}

	// The timeline, newest first; months; one month.
	var page itemPage
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/photos", &page)
	order := []string{}
	for _, it := range page.Items {
		order = append(order, it["title"].(string))
	}
	// The video has no recording time, so its file's (now) dates it.
	if page.Total != 6 || order[0] != "geyser" || order[1] != "IMG_2" || order[len(order)-1] != "scan" {
		t.Fatalf("timeline: %v", order)
	}
	var months []map[string]any
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/months", &months)
	if len(months) != 5 || months[1]["month"] != "2024-05" || months[1]["count"] != 2.0 {
		t.Fatalf("months: %v", months)
	}
	page = itemPage{}
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/photos?month=2023-12", &page)
	if page.Total != 1 || page.Items[0]["title"] != "DSC_9" || page.Items[0]["format"] != "raw" {
		t.Fatalf("December: %v", page.Items)
	}

	// Albums nest; an album lists its own photos, oldest first.
	var albums []map[string]any
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/albums", &albums)
	if len(albums) != 1 || albums[0]["title"] != "Trips" || albums[0]["count"] != 2.0 || albums[0]["albums"] != 1.0 || albums[0]["coverId"] == nil {
		t.Fatalf("albums: %v", albums)
	}
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/albums?parent="+albums[0]["id"].(string), &albums)
	if len(albums) != 1 || albums[0]["title"] != "Iceland" || albums[0]["count"] != 3.0 {
		t.Fatalf("inner albums: %v", albums)
	}
	page = itemPage{}
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/photos?album="+albums[0]["id"].(string), &page)
	if page.Total != 3 || page.Items[0]["title"] != "IMG_1" {
		t.Fatalf("album photos: %v", page.Items)
	}
	img1 := page.Items[0]
	if img1["width"] != 800.0 || img1["height"] != 1200.0 {
		t.Fatalf("a photo taken sideways is taller than wide: %v", img1)
	}

	// Places, named offline.
	var places []map[string]any
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/places", &places)
	if len(places) != 1 || places[0]["city"] != "Reykjavík" || places[0]["country"] != "Iceland" || places[0]["count"] != 2.0 {
		t.Fatalf("places: %v", places)
	}
	page = itemPage{}
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/photos?country=Iceland&city=Reykjav%C3%ADk", &page)
	if page.Total != 2 {
		t.Fatalf("photos in Reykjavík: %v", page.Items)
	}
	detail := owner.do("GET", "/api/v1/items/"+img1["id"].(string)+"/photo", nil, 200)
	if detail["exif"].(map[string]any)["camera"] != "Canon EOS R6" || detail["place"].(map[string]any)["city"] != "Reykjavík" ||
		len(detail["albums"].([]any)) != 2 {
		t.Fatalf("detail: %v", detail)
	}

	// Pictures: thumbnails upright; the original as it is; a RAW and a video as pictures.
	resp, body := getBody(t, owner, "/api/v1/photos/"+img1["id"].(string)+"/thumb")
	if resp.StatusCode != 200 {
		t.Fatalf("thumb: %d %s", resp.StatusCode, body)
	}
	if w, h := jpegSize(t, body); w != 320 || h != 480 {
		t.Fatalf("thumb size: %dx%d", w, h)
	}
	img2 := page.Items[0]["id"].(string)
	if page.Items[0]["title"] != "IMG_2" {
		img2 = page.Items[1]["id"].(string)
	}
	resp, body = getBody(t, owner, "/api/v1/photos/"+img2+"/original")
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("original: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if w, h := jpegSize(t, body); w != 600 || h != 400 {
		t.Fatalf("original size: %dx%d", w, h)
	}
	// A sideways original is sent turned upright (as the view).
	if _, body = getBody(t, owner, "/api/v1/photos/"+img1["id"].(string)+"/original"); true {
		if w, h := jpegSize(t, body); w != 800 || h != 1200 {
			t.Fatalf("sideways original: %dx%d", w, h)
		}
	}
	var dec struct {
		Items []map[string]any `json:"items"`
	}
	page = itemPage{}
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/photos?month=2022-06", &page)
	if page.Total != 1 || page.Items[0]["title"] != "phone" {
		t.Fatalf("a video dated by its recording time: %v", page.Items)
	}
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/photos?kind=video", &dec)
	if len(dec.Items) != 2 || dec.Items[0]["durationMs"] == nil {
		t.Fatalf("videos: %v", dec.Items)
	}
	if resp, body = getBody(t, owner, "/api/v1/photos/"+dec.Items[0]["id"].(string)+"/thumb"); resp.StatusCode != 200 {
		t.Fatalf("video thumb: %d", resp.StatusCode)
	}
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/photos?month=2023-12", &dec)
	if resp, body = getBody(t, owner, "/api/v1/photos/"+dec.Items[0]["id"].(string)+"/view"); resp.StatusCode != 200 {
		t.Fatalf("raw view: %d %s", resp.StatusCode, body)
	}
	owner.do("GET", "/api/v1/photos/"+img2+"/huge", nil, 404)
	// Home videos play like other videos.
	owner.do("POST", "/api/v1/items/"+dec.Items[0]["id"].(string)+"/playback", map[string]any{}, 422)
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/photos?kind=video", &dec)
	if pb := owner.do("POST", "/api/v1/items/"+dec.Items[0]["id"].(string)+"/playback", map[string]any{}, 200); pb["playId"] == nil {
		t.Fatalf("home video playback: %v", pb)
	}

	// Someone without the library sees nothing.
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "bob", "password": "bobs long passphrase",
		"allLibraries": false, "libraryIds": []string{}}, 201)
	bob := signIn(t, owner, "bob", "bobs long passphrase")
	bob.do("GET", "/api/v1/photos/"+img2+"/thumb", nil, 404)
	bob.do("GET", "/api/v1/items/"+img1["id"].(string)+"/photo", nil, 404) // no camera, place or albums either
	bob.do("GET", "/api/v1/libraries/"+lib+"/photos", nil, 404)

	// Apps made for Jellyfin: a home videos view, albums, photos and their pictures.
	base := "http://" + owner.do("GET", "/api/v1/admin/settings/jellyfin", nil, 200)["address"].(string)
	app := &jfClient{t: t, base: base, app: "Jellyfin Web", device: "Browser", deviceID: "web-2"}
	auth := app.do("POST", "/Users/AuthenticateByName", map[string]any{"Username": "owner", "Pw": "a good long phrase"}, 200)
	app.token = auth["AccessToken"].(string)
	views := byName(app.list("/UserViews"))
	if views["Photos"]["CollectionType"] != "homevideos" {
		t.Fatalf("views: %v", views)
	}
	top := byName(app.list("/Items?ParentId=" + views["Photos"]["Id"].(string)))
	if top["Trips"]["Type"] != "PhotoAlbum" || top["scan"]["Type"] != "Photo" || top["scan"]["MediaType"] != "Photo" {
		t.Fatalf("top: %v", top)
	}
	scan := top["scan"]
	tag := scan["ImageTags"].(map[string]any)["Primary"].(string)
	resp, body = (&jfClient{t: t, base: base}).raw("GET", "/Items/"+scan["Id"].(string)+"/Images/Primary?tag="+tag+"&maxWidth=300", nil, nil)
	if resp.StatusCode != 200 || !bytes.HasPrefix(body, []byte{0xFF, 0xD8}) {
		t.Fatalf("photo image: %d", resp.StatusCode)
	}
	if resp, _ = (&jfClient{t: t, base: base}).raw("GET", "/Items/"+scan["Id"].(string)+"/Images/Primary?tag=pwrong", nil, nil); resp.StatusCode != 404 {
		t.Fatalf("photo image with a wrong tag: %d", resp.StatusCode)
	}
	all := app.list("/Items?ParentId=" + views["Photos"]["Id"].(string) + "&Recursive=true&IncludeItemTypes=Photo,Video")
	if len(all) != 6 {
		b, _ := json.Marshal(all)
		t.Fatalf("all photos and videos: %d %s", len(all), b)
	}
	if !strings.HasPrefix(tag, "p") {
		t.Fatalf("tag: %s", tag)
	}
}
