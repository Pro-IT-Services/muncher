package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"muncher/internal/domain"
	"muncher/internal/forwarded"
)

// The home network is judged by the connection, or by what a trusted proxy
// says, never by headers from anyone else (forwarded.Local), and in a
// container only by loopback or a trusted proxy.
func TestHomeNetwork(t *testing.T) {
	trust, _ := forwarded.Parse([]string{"10.0.0.2"})
	for _, c := range []struct {
		name      string
		trust     *forwarded.Trust
		remote    string
		xff       string
		container bool
		want      bool
	}{
		{"loopback", nil, "127.0.0.1:5000", "", false, true},
		{"home network", nil, "192.168.1.20:5000", "", false, true},
		{"link-local", nil, "[fe80::1]:5000", "", false, false},
		{"internet", nil, "203.0.113.9:5000", "", false, false},
		{"untrusted proxy claims local", nil, "192.168.1.20:5000", "192.168.1.30", false, false},
		{"untrusted proxy relays the internet", nil, "127.0.0.1:5000", "203.0.113.9", false, false},
		{"internet claims a local address", nil, "203.0.113.9:5000", "192.168.1.30", false, false},
		{"trusted proxy, local visitor", trust, "10.0.0.2:5000", "192.168.1.30", false, true},
		{"trusted proxy, internet visitor", trust, "10.0.0.2:5000", "203.0.113.9", false, false},
		{"trusted proxy names nobody", trust, "10.0.0.2:5000", "", false, false},
		{"container bridge", nil, "172.17.0.1:5000", "", true, false},
		{"container loopback", nil, "127.0.0.1:5000", "", true, true},
		{"container, trusted proxy, local visitor", trust, "10.0.0.2:5000", "192.168.1.30", true, true},
		{"container, trusted proxy, internet visitor", trust, "10.0.0.2:5000", "203.0.113.9", true, false},
		{"trusted proxy, headers disagree", trust, "10.0.0.2:5000", "192.168.1.30|203.0.113.9", false, false},
	} {
		var got bool
		h := c.trust.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = homeNetwork(r, c.container) }))
		r := httptest.NewRequest("GET", "/opds/", nil)
		r.RemoteAddr = c.remote
		if xff, real, ok := strings.Cut(c.xff, "|"); ok {
			r.Header.Set("X-Forwarded-For", xff)
			r.Header.Set("X-Real-Ip", real)
		} else if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		h.ServeHTTP(httptest.NewRecorder(), r)
		if got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// The book routes register beside the API without clashing.
func TestBookRoutesRegister(t *testing.T) {
	s := &server{}
	mux := http.NewServeMux()
	for _, rt := range s.routes() {
		mux.Handle(rt.method+" "+rt.path, rt.h)
	}
	for _, rt := range s.bookRoutes() {
		mux.Handle(rt.method+" "+rt.path, rt.h)
	}
}

// A download is noted once an hour per person and file.
func TestRecentSet(t *testing.T) {
	var s recentSet
	now := time.Now()
	if !s.first("ann|f1", now, time.Hour) || s.first("ann|f1", now.Add(time.Minute), time.Hour) {
		t.Fatal("the same download twice within the hour")
	}
	if !s.first("bob|f1", now, time.Hour) || !s.first("ann|f2", now, time.Hour) {
		t.Fatal("another person or file")
	}
	if !s.first("ann|f1", now.Add(61*time.Minute), time.Hour) {
		t.Fatal("not again after an hour")
	}
}

// KOReader's places map to the web reader's and back.
func TestKOReaderPlaces(t *testing.T) {
	epub := &domain.MediaFile{Path: "/b/x.epub", Probe: `{"format":"epub","pages":10}`}
	cbz := &domain.MediaFile{Path: "/b/x.cbz", Probe: `{"format":"cbz","pages":20}`}
	pdf := &domain.MediaFile{Path: "/b/x.pdf", Probe: `{"format":"pdf"}`}
	for _, c := range []struct {
		f              *domain.MediaFile
		progress, want string
	}{
		{epub, "/body/DocFragment[3]/body/div/p[2]/text().17", `{"spine":2,"scroll":0}`},
		{epub, "/body/DocFragment[11]/body", ""}, // past the last chapter
		{epub, "12", ""},
		{cbz, "5", `{"page":4}`},
		{cbz, "21", ""},
		{pdf, "40", `{"page":39}`},
		{pdf, "/body/DocFragment[1]", ""},
		{&domain.MediaFile{Path: "/b/x.cbr"}, "3", ""},
	} {
		if got := locatorFromKOReader(c.f, c.progress); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.f.Path, c.progress, got, c.want)
		}
	}
	if p, pct, ok := koreaderFromLocator(epub, `{"spine":4,"scroll":0.5}`); !ok || p != "/body/DocFragment[5]/body" || pct != 0.45 {
		t.Errorf("epub back: %q %v %v", p, pct, ok)
	}
	if p, pct, ok := koreaderFromLocator(cbz, `{"page":9}`); !ok || p != "10" || pct != 0.5 {
		t.Errorf("comic back: %q %v %v", p, pct, ok)
	}
	for _, bad := range []struct {
		f   *domain.MediaFile
		loc string
	}{{epub, `{"page":3}`}, {cbz, `{"spine":1}`}, {pdf, `{"page":3}`}, {epub, `{"spine":10}`}, {epub, `junk`}} {
		if _, _, ok := koreaderFromLocator(bad.f, bad.loc); ok {
			t.Errorf("%s %s mapped", bad.f.Path, bad.loc)
		}
	}
}
