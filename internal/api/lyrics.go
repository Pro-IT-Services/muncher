package api

import (
	"context"
	"errors"
	"net/http"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/library"
	"muncher/internal/music"
)

// Loudness (ReplayGain), encoder padding and lyrics of songs, for the web
// player and, as NormalizationGain and /Audio/{id}/Lyrics, music apps.

type replayGainJSON struct {
	TrackGain *float64 `json:"trackGain,omitempty"` // dB to add
	TrackPeak *float64 `json:"trackPeak,omitempty"` // fraction of full scale
	AlbumGain *float64 `json:"albumGain,omitempty"`
	AlbumPeak *float64 `json:"albumPeak,omitempty"`
}

type gaplessJSON struct {
	DelaySamples   int   `json:"delaySamples"`
	PaddingSamples int   `json:"paddingSamples"`
	Samples        int64 `json:"samples"` // real samples, without delay and padding
}

// fileAudio returns what a file's tags say about its sound, or nil when the
// file has no row (not scanned since this was kept; the background fill-in
// (library.BackfillAudio) writes the rows, requests never do).
func (s *server) fileAudio(ctx context.Context, f *domain.MediaFile) *domain.FileAudio {
	a, err := s.Store.Audio().Get(ctx, f.ID)
	if err != nil {
		if !errors.Is(err, db.ErrNotFound) {
			s.Log.Warn("reading audio tags", "file", f.ID, "err", err)
		}
		return nil
	}
	return a
}

func audioJSON(a *domain.FileAudio) (*replayGainJSON, *gaplessJSON) {
	if a == nil {
		return nil, nil
	}
	var rg *replayGainJSON
	if a.TrackGain != nil || a.TrackPeak != nil || a.AlbumGain != nil || a.AlbumPeak != nil {
		rg = &replayGainJSON{a.TrackGain, a.TrackPeak, a.AlbumGain, a.AlbumPeak}
	}
	var gl *gaplessJSON
	if a.Samples != nil && a.DelaySamples != nil && a.PaddingSamples != nil {
		gl = &gaplessJSON{*a.DelaySamples, *a.PaddingSamples, *a.Samples}
	}
	return rg, gl
}

type lyricLineJSON struct {
	StartMs *int64 `json:"startMs,omitempty"` // synced lyrics only
	Text    string `json:"text"`
}

type lyricsJSON struct {
	Source string          `json:"source"` // lrc, txt or embedded
	Synced bool            `json:"synced"`
	Title  string          `json:"title,omitempty"`
	Artist string          `json:"artist,omitempty"`
	Album  string          `json:"album,omitempty"`
	Lines  []lyricLineJSON `json:"lines"`
}

// songLyrics finds the lyrics of a song (nil when there are none). The
// caller has checked that the person may see the song.
func (s *server) songLyrics(ctx context.Context, it *domain.Item) (*music.Lyrics, string, error) {
	if it.Kind != domain.ItemTrack {
		return nil, "", db.ErrNotFound
	}
	f := s.audioFile(ctx, it.ID)
	if f == nil {
		return nil, "", db.ErrNotFound
	}
	return library.LoadLyrics(ctx, s.Store, f)
}

// itemLyrics answers a song's lyrics, as text lines (never markup).
func (s *server) itemLyrics(w http.ResponseWriter, r *http.Request) {
	it, err := s.Store.Items().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		notVisible(w)
		return
	}
	l, src, err := s.songLyrics(r.Context(), it)
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no lyrics")
		return
	case err != nil:
		s.internalError(w, "lyrics", err)
		return
	}
	out := lyricsJSON{Source: src, Synced: l.Synced, Title: l.Title, Artist: l.Artist, Album: l.Album,
		Lines: make([]lyricLineJSON, len(l.Lines))}
	for i, ln := range l.Lines {
		out.Lines[i].Text = ln.Text
		if l.Synced {
			ms := ln.StartMs
			out.Lines[i].StartMs = &ms
		}
	}
	h := w.Header()
	h.Set("Cache-Control", "private, no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, http.StatusOK, out)
}

// ── Jellyfin ─────────────────────────────────────────────────────────────

type jfLyricMetadata struct {
	Artist   string `json:"Artist,omitempty"`
	Album    string `json:"Album,omitempty"`
	Title    string `json:"Title,omitempty"`
	Length   *int64 `json:"Length,omitempty"`
	IsSynced bool   `json:"IsSynced"`
}

type jfLyricLine struct {
	Text  string `json:"Text"`
	Start *int64 `json:"Start,omitempty"` // ticks
}

type jfLyricDto struct {
	Metadata jfLyricMetadata `json:"Metadata"`
	Lyrics   []jfLyricLine   `json:"Lyrics"`
}

// jfLyrics answers GET /Audio/{id}/Lyrics (Jellyfin's LyricDto).
func (s *jfServer) jfLyrics(w http.ResponseWriter, r *http.Request) {
	it, ok := s.visibleItem(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	l, _, err := s.songLyrics(r.Context(), it)
	switch {
	case errors.Is(err, db.ErrNotFound):
		jfError(w, http.StatusNotFound, "Lyrics not found")
		return
	case err != nil:
		s.Log.Error("lyrics", "err", err)
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	out := jfLyricDto{Metadata: jfLyricMetadata{Artist: l.Artist, Album: l.Album, Title: l.Title, IsSynced: l.Synced},
		Lyrics: make([]jfLyricLine, len(l.Lines))}
	if it.RuntimeMs != nil {
		n := msToTicks(*it.RuntimeMs)
		out.Metadata.Length = &n
	}
	for i, ln := range l.Lines {
		out.Lyrics[i].Text = ln.Text
		if l.Synced {
			t := msToTicks(ln.StartMs)
			out.Lyrics[i].Start = &t
		}
	}
	jfJSON(w, http.StatusOK, out)
}
