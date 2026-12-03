package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"muncher/internal/testmedia"
)

func get(t *testing.T, c *client, path string) (int, string, []byte) {
	t.Helper()
	resp, err := c.http.Get(c.base + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), b
}

func TestPlaybackAPI(t *testing.T) {
	testmedia.Require(t)
	c, _, stop := setUp(t)
	defer stop()

	media := t.TempDir()
	dir := filepath.Join(media, "Rip (2020)")
	os.MkdirAll(dir, 0o755)
	srt := filepath.Join(t.TempDir(), "en.srt")
	os.WriteFile(srt, []byte("1\n00:00:01,000 --> 00:00:02,000\nHello from inside\n"), 0o644)
	// A typical rip: H.264 + AC-3 in Matroska, with an embedded SubRip track.
	out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25:duration=14", "-f", "lavfi", "-i", "sine=duration=14",
		"-i", srt, "-map", "0", "-map", "1", "-map", "2", "-c:v", "libx264", "-preset", "ultrafast", "-g", "50",
		"-c:a", "ac3", "-c:s", "srt", filepath.Join(dir, "Rip (2020).mkv")).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	testmedia.Make(t, filepath.Join(media, "Web (2021)", "Web (2021).mp4"), testmedia.Options{Seconds: 3, Audio: true})

	lib := c.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Movies", "kind": "movie", "paths": []string{media}}, 201)
	waitIdle(t, c)
	var page itemPage
	getJSON(t, c, "/api/v1/libraries/"+lib["id"].(string)+"/items", &page)
	ids := map[string]string{}
	for _, it := range page.Items {
		ids[it["title"].(string)] = it["id"].(string)
	}

	// A web-friendly MP4 plays directly.
	direct := c.do("POST", "/api/v1/items/"+ids["Web"]+"/playback", map[string]any{"profileName": "chrome"}, 200)
	if direct["method"] != "direct" || !strings.HasPrefix(direct["url"].(string), "/api/v1/files/") || direct["hls"] != false {
		t.Fatalf("direct: %v", direct)
	}
	c.do("POST", "/api/v1/playback/stop", map[string]any{"playId": direct["playId"], "positionMs": 1500}, 204)

	// The MKV is remuxed with the audio converted; its subtitle is extracted.
	var item struct {
		Versions []struct {
			Files []struct {
				Streams []struct {
					ID     string `json:"id"`
					Kind   string `json:"kind"`
					Codec  string `json:"codec"`
					WebVTT bool   `json:"webVtt"`
				} `json:"streams"`
			} `json:"files"`
		} `json:"versions"`
	}
	getJSON(t, c, "/api/v1/items/"+ids["Rip"], &item)
	var subID string
	for _, s := range item.Versions[0].Files[0].Streams {
		if s.Kind == "subtitle" {
			subID = s.ID
		}
	}
	if subID == "" {
		t.Fatalf("no subtitle stream: %+v", item)
	}
	rm := c.do("POST", "/api/v1/items/"+ids["Rip"]+"/playback", map[string]any{"profileName": "chrome", "subtitleStreamId": subID, "startMs": 5000}, 200)
	if rm["method"] != "remux" || rm["hls"] != true || rm["sessionId"] == nil {
		t.Fatalf("remux: %v", rm)
	}
	sub := rm["subtitle"].(map[string]any)
	if sub["mode"] != "vtt" {
		t.Fatalf("subtitle: %v", sub)
	}
	code, ct, body := get(t, c, sub["url"].(string))
	if code != 200 || !strings.HasPrefix(ct, "text/vtt") || !strings.Contains(string(body), "Hello from inside") {
		t.Fatalf("embedded subtitle: %d %s %s", code, ct, body)
	}

	base := strings.TrimSuffix(rm["url"].(string), "master.m3u8")
	code, ct, body = get(t, c, rm["url"].(string))
	if code != 200 || ct != "application/vnd.apple.mpegurl" || !strings.Contains(string(body), "main.m3u8") || !strings.Contains(string(body), "mp4a.40.2") {
		t.Fatalf("master: %d %s %s", code, ct, body)
	}
	code, _, body = get(t, c, base+"main.m3u8")
	if code != 200 || !strings.Contains(string(body), "#EXT-X-ENDLIST") || !strings.Contains(string(body), "c0.m4s") {
		t.Fatalf("playlist: %d %s", code, body)
	}
	for _, part := range []string{"init.mp4", "c0.m4s", "c2.m4s"} {
		code, ct, body = get(t, c, base+part)
		if code != 200 || ct != "video/mp4" || len(body) < 100 {
			t.Fatalf("%s: %d %s %d bytes", part, code, ct, len(body))
		}
	}
	if code, _, _ = get(t, c, base+"c99999.m4s"); code != 404 {
		t.Fatalf("out of range part: %d", code)
	}
	if code, _, _ = get(t, c, base+"../../x"); code == 200 {
		t.Fatal("path escape")
	}

	// Admins see the stream and why it is not direct.
	var sessions []map[string]any
	getJSON(t, c, "/api/v1/admin/playback/sessions", &sessions)
	if len(sessions) != 1 || sessions[0]["itemTitle"] != "Rip" || sessions[0]["backend"] != "copy" {
		t.Fatalf("sessions: %v", sessions)
	}
	reasons, _ := json.Marshal(sessions[0]["reasons"])
	if !strings.Contains(string(reasons), "container") || !strings.Contains(string(reasons), "audio_codec") {
		t.Fatalf("reasons: %s", reasons)
	}

	c.do("POST", "/api/v1/playback/stop", map[string]any{"playId": rm["playId"], "sessionId": rm["sessionId"], "positionMs": 9000}, 204)
	if code, _, _ = get(t, c, base+"main.m3u8"); code != 404 {
		t.Fatalf("stopped session still served: %d", code)
	}

	// Forced transcode, with the encoder the server picked.
	tc := c.do("POST", "/api/v1/items/"+ids["Web"]+"/playback", map[string]any{"profileName": "chrome", "forceTranscode": true}, 200)
	if tc["method"] != "transcode" || tc["video"] == nil {
		t.Fatalf("transcode: %v", tc)
	}
	tbase := strings.TrimSuffix(tc["url"].(string), "master.m3u8")
	if code, ct, _ = get(t, c, tbase+"c0.m4s"); code != 200 || ct != "video/mp4" {
		t.Fatalf("transcoded part: %d", code)
	}
	c.do("POST", "/api/v1/playback/stop", map[string]any{"playId": tc["playId"], "sessionId": tc["sessionId"]}, 204)

	// History records all three, newest first.
	var hist []map[string]any
	getJSON(t, c, "/api/v1/admin/playback/history", &hist)
	if len(hist) != 3 || hist[0]["method"] != "transcode" || hist[1]["method"] != "remux" || hist[2]["method"] != "direct" {
		t.Fatalf("history: %v", hist)
	}
	if hist[2]["endPositionMs"] != float64(1500) || hist[1]["stoppedAt"] == nil || hist[1]["backend"] != "copy" {
		t.Fatalf("history details: %v / %v", hist[2], hist[1])
	}

	// Validation.
	c.do("POST", "/api/v1/items/"+ids["Rip"]+"/playback", map[string]any{"profileName": "nokia"}, 422)
	c.do("POST", "/api/v1/items/"+ids["Rip"]+"/playback", map[string]any{"profile": map[string]any{"name": "x",
		"containers": []string{"mp4"}, "video": map[string]any{"hevc": map[string]any{}}, "audio": map[string]any{"aac": map[string]any{}}}}, 422)
	c.do("POST", "/api/v1/items/"+ids["Rip"]+"/playback", map[string]any{"subtitleStreamId": "not-a-stream"}, 422)

	// Settings.
	st := c.do("GET", "/api/v1/admin/settings/playback", nil, 200)
	if st["settings"].(map[string]any)["hwaccel"] != "auto" {
		t.Fatalf("settings: %v", st)
	}
	c.do("PUT", "/api/v1/admin/settings/playback", map[string]any{"hwaccel": "none", "device": "/dev/dri/renderD128", "maxTranscodes": 1, "trickplay": true, "markers": true}, 200)
	c.do("PUT", "/api/v1/admin/settings/playback", map[string]any{"hwaccel": "none", "device": "/etc/passwd", "maxTranscodes": 1}, 422)
	if st = c.do("GET", "/api/v1/admin/settings/playback", nil, 200); st["current"] != "software" {
		t.Fatalf("hardware off: %v", st)
	}
	// With a limit of one, a second transcode (from another device: one from
	// the same device replaces the first) is refused politely.
	// (Signed in first: the slot is held only while FFmpeg runs, and this
	// short clip is encoded quickly.)
	jar, _ := cookiejar.New(nil)
	other := &client{t: t, base: c.base, http: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
	other.do("POST", "/api/v1/auth/login", map[string]any{"username": "owner", "password": "a good long phrase",
		"code": c.recoveryCode(), "useCookie": true, "device": map[string]any{"id": "second-device"}}, 200)
	one := c.do("POST", "/api/v1/items/"+ids["Web"]+"/playback", map[string]any{"profileName": "chrome", "forceTranscode": true}, 200)
	other.do("POST", "/api/v1/items/"+ids["Web"]+"/playback", map[string]any{"profileName": "chrome", "forceTranscode": true}, 503)
	c.do("POST", "/api/v1/playback/stop", map[string]any{"playId": one["playId"], "sessionId": one["sessionId"]}, 204)

	// Manual markers show up for the player.
	c.do("PUT", "/api/v1/admin/versions/"+rm["versionId"].(string)+"/markers/intro", map[string]any{"startMs": 1000, "endMs": 4000}, 204)
	c.do("PUT", "/api/v1/admin/versions/"+rm["versionId"].(string)+"/markers/intro", map[string]any{"startMs": 4000, "endMs": 1000}, 422)
	again := c.do("POST", "/api/v1/items/"+ids["Rip"]+"/playback", map[string]any{"profileName": "android-tv"}, 200)
	if ms := again["markers"].([]any); len(ms) != 1 || ms[0].(map[string]any)["source"] != "manual" || again["method"] != "direct" {
		t.Fatalf("markers / android tv: %v", again)
	}

	// Segments: the same intro, with its confidence; analysing the title
	// now keeps it and records the analysis. (The analysis that follows the
	// library scan may already have looked at it, before the intro was set.)
	segs := c.do("GET", "/api/v1/items/"+ids["Rip"]+"/segments", nil, 200)
	if l := segs["segments"].([]any); len(l) != 1 || l[0].(map[string]any)["confidence"] != float64(1) {
		t.Fatalf("segments: %v", segs)
	}
	c.do("POST", "/api/v1/admin/segments/analyse", map[string]any{"itemId": ids["Rip"], "force": true}, 202)
	c.do("POST", "/api/v1/admin/segments/analyse", map[string]any{"itemId": "not-an-item"}, 404)
	waitIdle(t, c)
	segs = c.do("GET", "/api/v1/items/"+ids["Rip"]+"/segments", nil, 200)
	if a, _ := segs["analysis"].(map[string]any); a == nil || a["result"] != "intro" || len(segs["segments"].([]any)) != 1 {
		t.Fatalf("after analysis: %v", segs)
	}
	if st := c.do("GET", "/api/v1/admin/segments/status", nil, 200); st["analysed"].(float64) < 1 || st["enabled"] != true {
		t.Fatalf("segment status: %v", st)
	}
	c.do("DELETE", "/api/v1/admin/versions/"+rm["versionId"].(string)+"/segments/intro", nil, 204)

	// What the player does in segments: a button unless chosen otherwise.
	p := c.do("PUT", "/api/v1/me/prefs", map[string]any{"subtitleMode": "forced", "segmentSkip": map[string]any{"intro": "auto"}}, 200)
	if sk := p["segmentSkip"].(map[string]any); sk["intro"] != "auto" || sk["credits"] != "ask" {
		t.Fatalf("segment skip: %v", p)
	}
	p = c.do("PUT", "/api/v1/me/prefs", map[string]any{"subtitleMode": "forced", "segmentSkip": map[string]any{"credits": "off"}}, 200)
	if sk := p["segmentSkip"].(map[string]any); sk["intro"] != "auto" || sk["credits"] != "off" {
		t.Fatalf("segment skip kept: %v", p)
	}
	c.do("PUT", "/api/v1/me/prefs", map[string]any{"subtitleMode": "forced", "segmentSkip": map[string]any{"intro": "maybe"}}, 422)
	_ = http.StatusOK
}
