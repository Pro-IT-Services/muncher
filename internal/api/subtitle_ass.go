package api

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/subtitle"
)

// subtitleASS sends a SubStation Alpha subtitle as ASS text (UTF-8), styles,
// positions and animation included, for players that draw it with libass.
func (s *server) subtitleASS(w http.ResponseWriter, r *http.Request) {
	st, err := s.Store.Media().GetStream(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get subtitle", err)
		return
	}
	if st.Kind != "subtitle" || !subtitle.IsStyled(st.Codec) {
		writeError(w, http.StatusUnprocessableEntity, "not_styled", "only ASS and SSA subtitles are sent as ASS")
		return
	}
	file, index, ok := s.subtitleSource(w, r, st)
	if !ok {
		return
	}
	var data []byte
	if index < 0 && st.Codec == "ass" {
		// A file next to the video: sent as it is, in UTF-8.
		data, err = readSmall(file, 20<<20)
		if err != nil {
			writeError(w, http.StatusNotFound, "not_found", "subtitle not available")
			return
		}
		data = subtitle.ToUTF8(data, st.Language)
	} else {
		if s.Playback == nil || s.Playback.Subs == nil {
			writeError(w, http.StatusServiceUnavailable, "unavailable", "subtitle conversion needs FFmpeg")
			return
		}
		data, err = s.Playback.Subs.ASS(r.Context(), st.ID, file, index, st.Language, st.Codec)
		if err != nil {
			s.Log.Warn("subtitle extraction failed", "stream", st.ID, "err", err)
			writeError(w, http.StatusUnprocessableEntity, "conversion_failed", "this subtitle could not be read")
			return
		}
	}
	w.Header().Set("Content-Type", "text/x-ssa; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = w.Write(data)
}

// subtitleFonts lists the fonts the subtitle's video file carries.
func (s *server) subtitleFonts(w http.ResponseWriter, r *http.Request) {
	st, fonts, ok := s.streamFonts(w, r)
	if !ok {
		return
	}
	urls := make([]string, 0, len(fonts))
	for _, f := range fonts {
		urls = append(urls, "/api/v1/streams/"+st.ID+"/fonts/"+strconv.Itoa(f.Index))
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{"fonts": urls})
}

// subtitleFont sends one of those fonts.
func (s *server) subtitleFont(w http.ResponseWriter, r *http.Request) {
	_, fonts, ok := s.streamFonts(w, r)
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such font")
		return
	}
	for _, f := range fonts {
		if f.Index != n {
			continue
		}
		fh, err := os.Open(f.Path)
		if err != nil {
			writeError(w, http.StatusNotFound, "not_found", "no such font")
			return
		}
		defer fh.Close()
		info, err := fh.Stat()
		if err != nil {
			writeError(w, http.StatusNotFound, "not_found", "no such font")
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Cache-Control", "private, max-age=86400")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		http.ServeContent(w, r, "", info.ModTime(), fh)
		return
	}
	writeError(w, http.StatusNotFound, "not_found", "no such font")
}

func (s *server) streamFonts(w http.ResponseWriter, r *http.Request) (*domain.Stream, []subtitle.Font, bool) {
	st, err := s.Store.Media().GetStream(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get subtitle", err)
		return nil, nil, false
	}
	if st.Kind != "subtitle" {
		writeError(w, http.StatusNotFound, "not_found", "not a subtitle")
		return nil, nil, false
	}
	videoPath, _, err := s.safeFile(r, st.FileID)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "subtitle not available")
		return nil, nil, false
	}
	if s.Playback == nil || s.Playback.Subs == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "reading fonts needs FFmpeg")
		return nil, nil, false
	}
	fonts, err := s.Playback.Subs.Fonts(r.Context(), st.FileID, videoPath)
	if err != nil {
		s.Log.Warn("reading fonts failed", "file", st.FileID, "err", err)
		fonts = nil
	}
	return st, fonts, true
}

// subtitleSource finds what to read a subtitle from: the video file and the
// stream's number, or a file next to the video (index -1) whose real path
// lies inside the library.
func (s *server) subtitleSource(w http.ResponseWriter, r *http.Request, st *domain.Stream) (string, int, bool) {
	videoPath, f, err := s.safeFile(r, st.FileID)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "subtitle not available")
		return "", 0, false
	}
	if !st.External {
		return videoPath, st.Index, true
	}
	if filepath.Dir(st.ExternalPath) != filepath.Dir(f.Path) {
		writeError(w, http.StatusForbidden, "forbidden", "subtitle not allowed")
		return "", 0, false
	}
	real, err := s.resolveInLibrary(r, f.LibraryID, st.ExternalPath)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "subtitle not available")
		return "", 0, false
	}
	if err != nil {
		s.Log.Warn("refused subtitle outside library", "stream", st.ID, "err", err)
		writeError(w, http.StatusForbidden, "forbidden", "subtitle not allowed")
		return "", 0, false
	}
	return real, -1, true
}

// readSmall reads a regular file of at most max bytes.
func readSmall(path string, max int64) ([]byte, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	info, err := fh.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > max {
		return nil, os.ErrNotExist
	}
	return io.ReadAll(io.LimitReader(fh, max))
}
