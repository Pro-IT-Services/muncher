package library

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"muncher/internal/domain"
	"muncher/internal/probe"
	"muncher/internal/testmedia"
)

func TestPhotoLibraryScan(t *testing.T) {
	testmedia.Require(t)
	e := newEnv(t, domain.LibraryPhotos)
	path, err := probe.Find("")
	if err != nil {
		t.Fatal(err)
	}
	e.sc.Prober = probe.New(path)
	root := e.root
	testmedia.MakePhoto(t, filepath.Join(root, "2023 Trip", "Day 1", "IMG_1.jpg"), testmedia.PhotoOptions{Make: "Canon", Model: "EOS R6",
		TakenAt: "2023:07:14 18:22:05", Lat: 48.1440, Lon: 17.1130, Width: 80, Height: 60, Orientation: 6})
	plain := filepath.Join(root, "2023 Trip", "IMG_2.jpg")
	testmedia.MakePhoto(t, plain, testmedia.PhotoOptions{Width: 40, Height: 30})
	when := time.Date(2021, 3, 4, 5, 6, 7, 0, time.Local)
	os.Chtimes(plain, when, when)
	testmedia.Make(t, filepath.Join(root, "2023 Trip", "clip.mp4"), testmedia.Options{Seconds: 1})
	testmedia.MakeRAW(t, filepath.Join(root, "Loose.dng"), testmedia.PhotoOptions{Make: "Leica", TakenAt: "2020:01:01 10:00:00"})
	os.WriteFile(filepath.Join(root, "notes.txt"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(root, "@eaDir"), 0o755)
	os.WriteFile(filepath.Join(root, "@eaDir", "thumb.jpg"), []byte("x"), 0o644)

	r := e.scan()
	if r.Found != 4 || r.Added != 4 || r.Probed != 1 || r.ProbeErrors != 0 {
		t.Fatalf("scan: %+v", r)
	}
	top := e.query(domain.ItemQuery{LibraryIDs: []string{e.lib.ID}, TopLevel: true, Sort: domain.QuerySortTitle})
	if got := itemTitles(top); len(got) != 2 || got[0] != "2023 Trip" || got[1] != "Loose" {
		t.Fatalf("top level: %v", got)
	}
	trip := top[0]
	inTrip := e.query(domain.ItemQuery{ParentID: trip.ID, Sort: domain.QuerySortTitle})
	if got := itemTitles(inTrip); len(got) != 3 || got[0] != "clip" || got[1] != "Day 1" || got[2] != "IMG_2" {
		t.Fatalf("in the trip: %v", got)
	}
	if inTrip[0].Kind != domain.ItemHomeVideo || inTrip[1].Kind != domain.ItemPhotoAlbum || !inTrip[1].Available {
		t.Fatalf("kinds: %+v", inTrip)
	}
	day := e.query(domain.ItemQuery{ParentID: inTrip[1].ID})
	if len(day) != 1 || day[0].PremiereDate != "2023-07-14T18:22:05" || day[0].ShowID != trip.ID || *day[0].Year != 2023 {
		t.Fatalf("photo: %+v", day)
	}
	pi, err := e.store.Photos().Get(bg, day[0].ID)
	if err != nil || pi.City != "Bratislava" || pi.Country != "Slovakia" || pi.CameraModel != "EOS R6" || pi.Orientation != 6 ||
		*pi.Width != 60 || *pi.Height != 80 {
		t.Fatalf("photo info: %+v %v", pi, err)
	}
	if inTrip[2].PremiereDate != "2021-03-04T05:06:07" {
		t.Fatalf("a photo without EXIF is dated by its file: %q", inTrip[2].PremiereDate)
	}
	// Places and months, as the viewer sees them.
	pl, err := e.store.Photos().Places(bg, e.user.ID, e.lib.ID)
	if err != nil || len(pl) != 1 || pl[0].City != "Bratislava" || pl[0].Count != 1 || pl[0].CoverID != day[0].ID {
		t.Fatalf("places: %+v %v", pl, err)
	}
	months, _ := e.store.Photos().Months(bg, e.user.ID, e.lib.ID)
	if len(months) != 4 || months[0].Month < months[3].Month {
		t.Fatalf("months: %+v", months)
	}
	if ids := e.query(domain.ItemQuery{LibraryIDs: []string{e.lib.ID}, Country: "Slovakia", City: "Bratislava"}); len(ids) != 1 {
		t.Fatalf("photos in Bratislava: %v", itemTitles(ids))
	}
	if ids := e.query(domain.ItemQuery{LibraryIDs: []string{e.lib.ID}, Month: "2021-03"}); len(ids) != 1 || ids[0].Title != "IMG_2" {
		t.Fatalf("photos of March 2021: %v", itemTitles(ids))
	}

	// A favourite photo moved to another album keeps its mark; the album it
	// left, now empty, goes.
	if _, err := SetFavorite(bg, e.store, e.user.ID, day[0].ID, true); err != nil {
		t.Fatal(err)
	}
	e.move("2023 Trip/Day 1/IMG_1.jpg", "Best/IMG_1.jpg")
	if r = e.scan(); r.Moved != 1 {
		t.Fatalf("rescan after a move: %+v", r)
	}
	best := e.query(domain.ItemQuery{LibraryIDs: []string{e.lib.ID}, Kinds: []domain.ItemKind{domain.ItemPhoto}, Country: "Slovakia"})
	if len(best) != 1 {
		t.Fatalf("moved photo: %v", itemTitles(best))
	}
	if d, err := e.store.UserData().Get(bg, e.user.ID, best[0].ID); err != nil || !d.Favorite {
		t.Fatalf("favourite after the move: %+v %v", d, err)
	}
	if got := itemTitles(e.query(domain.ItemQuery{ParentID: trip.ID})); len(got) != 2 {
		t.Fatalf("the empty album should be gone: %v", got)
	}
}
