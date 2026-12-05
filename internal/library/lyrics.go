package library

import (
	"context"
	"path/filepath"
	"strings"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/fsroot"
	"muncher/internal/music"
	"muncher/internal/probe"
)

// Where lyrics came from.
const (
	LyricsLRC      = "lrc"      // a .lrc file next to the song
	LyricsText     = "txt"      // a .txt file next to the song
	LyricsEmbedded = "embedded" // the song's own tags
)

// Lyrics are looked up when asked for, not at scan: a file dropped next to
// a song shows without a rescan. The sidecar is the song's path with another
// extension, opened only through the library's folders (OpenIn); the tags
// come from the probe stored at scan.

// LoadLyrics finds the lyrics of an audio file: synced ones (.lrc, then the
// tags) win over plain ones (.txt, or whichever has words). ErrNotFound when
// there are none.
func LoadLyrics(ctx context.Context, store db.Store, f *domain.MediaFile) (*music.Lyrics, string, error) {
	if f.MissingSince != nil {
		return nil, "", db.ErrNotFound
	}
	lib, err := store.Libraries().Get(ctx, f.LibraryID)
	if err != nil {
		return nil, "", err
	}
	type cand struct {
		l   *music.Lyrics
		src string
	}
	var cands []cand
	add := func(text, src string) {
		if l := music.Parse(text); !l.Empty() {
			cands = append(cands, cand{l, src})
		}
	}
	if text, ok := readSidecar(lib.Paths, f.Path, ".lrc"); ok {
		add(text, LyricsLRC)
	}
	if res, err := probe.Parse([]byte(f.Probe), filepath.Ext(f.Path)); err == nil {
		if text := music.EmbeddedLyrics(res.Tags); text != "" {
			add(text, LyricsEmbedded)
		}
	}
	if text, ok := readSidecar(lib.Paths, f.Path, ".txt"); ok {
		add(text, LyricsText)
	}
	for _, c := range cands {
		if c.l.Synced {
			return c.l, c.src, nil
		}
	}
	if len(cands) > 0 {
		return cands[0].l, cands[0].src, nil
	}
	return nil, "", db.ErrNotFound
}

// lyricExts are the names tried beside a song, and looked for at scan.
var lyricExts = []string{".lrc", ".LRC", ".txt", ".TXT"}

// readSidecar reads the file beside song with the extension ext (in lower
// or upper case), at most music.MaxLyricsBytes of it. The file is opened
// through the library's folders without waiting (a named pipe put there
// cannot hold the request) and must be an ordinary file, as the handle says.
func readSidecar(roots []string, song, ext string) (string, bool) {
	base := strings.TrimSuffix(song, filepath.Ext(song))
	for _, e := range []string{ext, strings.ToUpper(ext)} {
		fh, _, err := fsroot.OpenRegularIn(roots, base+e)
		if err != nil {
			continue
		}
		text, err := music.ReadText(fh)
		fh.Close()
		if err == nil {
			return text, true
		}
	}
	return "", false
}

// BackfillAudio reads the audio details of song files scanned before they
// were kept, from the probe stored with each file. It runs in the
// background after start-up; a request just sees no row until it has run.
// Rows a scan wrote in the meantime are left as they are. Whether a lyrics
// file lies beside a song is left to the next scan.
func BackfillAudio(ctx context.Context, store db.Store) (int, error) {
	n := 0
	for {
		files, err := store.Audio().WithoutRow(ctx, 200)
		if err != nil || len(files) == 0 {
			return n, err
		}
		for _, f := range files {
			if err := ctx.Err(); err != nil {
				return n, err
			}
			var tags map[string]string
			if f.ProbeError == "" {
				if res, err := probe.Parse([]byte(f.Probe), filepath.Ext(f.Path)); err == nil {
					tags = res.Tags
				}
			}
			// A row of nothing marks a file as read, so it is not picked again.
			if err := store.Audio().SetIfMissing(ctx, FileAudioOf(f.ID, tags, false, db.Now())); err != nil {
				return n, err
			}
			n++
		}
	}
}
