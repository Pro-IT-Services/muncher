package library

import (
	"testing"

	"muncher/internal/domain"
	"muncher/internal/probe"
)

// A copied Blu-ray is one movie, not one per stream; an .iso image is one
// too. Moving the disc folder keeps its item and watch state.
func TestBluRayDiscsAreOneTitle(t *testing.T) {
	e := newEnv(t, domain.LibraryMovies)
	e.write("Avatar (2009)/BDMV/index.bdmv", "INDX")
	e.write("Avatar (2009)/BDMV/MovieObject.bdmv", "MOBJ")
	e.write("Avatar (2009)/BDMV/STREAM/00000.m2ts", "main feature, the largest stream of the disc")
	e.write("Avatar (2009)/BDMV/STREAM/00001.m2ts", "trailer")
	e.write("Avatar (2009)/BDMV/BACKUP/index.bdmv", "INDX")
	e.write("Avatar (2009)/Avatar (2009).en.srt", "1\n00:00:01,000 --> 00:00:02,000\nHi\n")
	e.write("Inception.2010.1080p.BluRay.Remux/BDMV/index.bdmv", "INDX")
	e.write("Inception.2010.1080p.BluRay.Remux/BDMV/STREAM/00800.m2ts", "inception")
	e.write("Heat (1995).iso", "an image")

	r := e.scan()
	if r.Found != 3 || r.Added != 3 {
		t.Fatalf("scan: %+v (titles %v)", r, titles(e.top()))
	}
	got := map[string]bool{}
	for _, c := range e.top() {
		got[c.Title] = true
	}
	if !got["Avatar"] || !got["Inception"] || !got["Heat"] {
		t.Fatalf("titles: %v", titles(e.top()))
	}

	avatar := e.byTitle("Avatar")
	f := e.files(e.versions(avatar.ID)[0].ID)[0]
	if !probe.IsDiscFolder(f.Path) || probe.Input(f.Path) != "bluray:"+f.Path || f.Size == 0 || f.ContentHash == "" {
		t.Fatalf("disc file: %+v", f)
	}
	// The probe was asked for the folder (it reads it through the bluray protocol).
	if e.prob.calls.Load() != 3 {
		t.Fatalf("probes: %d", e.prob.calls.Load())
	}

	// Moved to a tidier name: the same movie and watch state.
	e.watch(avatar.ID, 1_000_000)
	e.move("Avatar (2009)", "Discs/Avatar (2009)")
	r = e.scan()
	if r.Moved != 1 || r.Added != 0 {
		t.Fatalf("move: %+v", r)
	}
	if e.position(avatar.ID) != 1_000_000 {
		t.Fatal("moving the disc lost its watch state")
	}
}

func TestDiscInput(t *testing.T) {
	if probe.Input("/m/Heat.mkv") != "/m/Heat.mkv" || probe.Input("/m/Heat.ISO") != "bluray:/m/Heat.ISO" {
		t.Fatal("inputs")
	}
	if probe.IsDiscFolder(t.TempDir()) {
		t.Fatal("an empty folder is no disc")
	}
}
