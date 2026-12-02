package metadata

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var imageExts = []string{".jpg", ".jpeg", ".png", ".webp"}

// findImage returns the first existing file among the base names, trying
// every image extension (case-insensitively, using the directory listing).
func findImage(dir string, listing map[string]string, bases ...string) string {
	for _, b := range bases {
		for _, ext := range imageExts {
			if real, ok := listing[strings.ToLower(b+ext)]; ok {
				return filepath.Join(dir, real)
			}
		}
	}
	return ""
}

// dirListing maps lower-case file names to their real names.
func dirListing(dir string) map[string]string {
	out := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.Type().IsRegular() {
			out[strings.ToLower(e.Name())] = e.Name()
		}
	}
	return out
}

// MovieArtwork finds artwork for a movie file. Folder-wide names
// (poster.jpg) count only when the movie has its own folder.
func MovieArtwork(videoPath string, ownFolder bool) []ImageMeta {
	dir := filepath.Dir(videoPath)
	stem := strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath))
	l := dirListing(dir)
	pick := func(kind string, stemSuffixes []string, folderNames []string) []ImageMeta {
		var bases []string
		for _, s := range stemSuffixes {
			bases = append(bases, stem+s)
		}
		if ownFolder {
			bases = append(bases, folderNames...)
		}
		if p := findImage(dir, l, bases...); p != "" {
			return []ImageMeta{{Kind: kind, Path: p}}
		}
		return nil
	}
	var out []ImageMeta
	out = append(out, pick("poster", []string{"-poster", ""}, []string{"poster", "folder", "cover", "movie"})...)
	out = append(out, pick("backdrop", []string{"-fanart", "-backdrop"}, []string{"fanart", "backdrop", "background"})...)
	out = append(out, pick("logo", []string{"-clearlogo", "-logo"}, []string{"clearlogo", "logo"})...)
	out = append(out, pick("thumb", []string{"-landscape", "-thumb"}, []string{"landscape", "thumb"})...)
	return out
}

// ShowArtwork finds artwork in a show's folder.
func ShowArtwork(showDir string) []ImageMeta {
	l := dirListing(showDir)
	var out []ImageMeta
	for kind, bases := range map[string][]string{
		"poster":   {"poster", "folder", "cover", "show"},
		"backdrop": {"fanart", "backdrop", "background"},
		"logo":     {"clearlogo", "logo"},
		"thumb":    {"landscape", "thumb"},
	} {
		if p := findImage(showDir, l, bases...); p != "" {
			out = append(out, ImageMeta{Kind: kind, Path: p})
		}
	}
	return out
}

// SeasonPoster finds a season poster: "season01-poster.jpg" in the show
// folder, or "poster.jpg"/"folder.jpg" inside the season's own folder.
func SeasonPoster(showDir, seasonDir string, number int) string {
	l := dirListing(showDir)
	names := []string{"season" + pad2(number) + "-poster", "season" + strconv.Itoa(number) + "-poster"}
	if number == 0 {
		names = append(names, "season-specials-poster")
	}
	if p := findImage(showDir, l, names...); p != "" {
		return p
	}
	if seasonDir != "" && seasonDir != showDir {
		return findImage(seasonDir, dirListing(seasonDir), "poster", "folder", "cover")
	}
	return ""
}

// EpisodeThumb finds "<stem>-thumb.jpg" or "<stem>.jpg" next to an episode.
func EpisodeThumb(videoPath string) string {
	dir := filepath.Dir(videoPath)
	stem := strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath))
	return findImage(dir, dirListing(dir), stem+"-thumb", stem)
}

// AlbumArtwork finds an album cover in the album's folder ("cover.jpg",
// "folder.jpg", "front.jpg", "album.jpg") or, for multi-disc albums kept in
// "CD1" folders, in the folder above.
func AlbumArtwork(dirs ...string) []ImageMeta {
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if p := findImage(dir, dirListing(dir), "cover", "folder", "front", "album", "albumart", "poster"); p != "" {
			return []ImageMeta{{Kind: "poster", Path: p}}
		}
	}
	return nil
}

// ArtistArtwork finds an artist's pictures in their folder.
func ArtistArtwork(dir string) []ImageMeta {
	if dir == "" {
		return nil
	}
	l := dirListing(dir)
	var out []ImageMeta
	for _, k := range []struct {
		kind  string
		bases []string
	}{
		{"poster", []string{"artist", "folder", "poster", "photo"}},
		{"backdrop", []string{"fanart", "backdrop", "background"}},
		{"logo", []string{"logo", "clearlogo"}},
	} {
		if p := findImage(dir, l, k.bases...); p != "" {
			out = append(out, ImageMeta{Kind: k.kind, Path: p})
		}
	}
	return out
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}
