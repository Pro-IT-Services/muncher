package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"muncher/internal/domain"
	"muncher/internal/images"
	"muncher/internal/photos"
)

// Photos in the Jellyfin-compatible API: photo libraries are "homevideos"
// views of PhotoAlbum, Photo and Video items. A photo's primary image is
// a picture of it; its tag comes from the file's content, so it changes
// with the file and cannot be guessed.

func (s *jfServer) photoTag(c *jfCtx, it *domain.Item) string {
	f, _ := s.photoFile(c.ctx, it.ID)
	if f == nil || len(f.ContentHash) < 16 {
		return ""
	}
	return "p" + f.ContentHash[:16]
}

// jfPhotoImage sends a photo's or home video's picture: a thumbnail for
// small sizes, else the screen-sized view.
func (s *jfServer) jfPhotoImage(w http.ResponseWriter, r *http.Request, it *domain.Item, viewer *domain.User) {
	ctx := r.Context()
	f, _ := s.photoFile(ctx, it.ID)
	if f == nil || s.Photos == nil {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	if viewer == nil && (len(f.ContentHash) < 16 || !strings.EqualFold(jfQuery(r, "tag"), "p"+f.ContentHash[:16])) {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	path, _, err := s.safeFile(r, f.ID)
	if err != nil {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	src := photos.Source{FileID: f.ID, Path: path, ContentHash: f.ContentHash, Format: f.Container, Orientation: 1}
	if it.Kind == domain.ItemHomeVideo {
		src.Format = "video"
	} else if pi, err := s.Store.Photos().Get(ctx, it.ID); err == nil {
		src.Format, src.Orientation = pi.Format, pi.Orientation
	}
	size := photos.Thumb
	for _, p := range []string{"maxWidth", "maxHeight", "fillWidth", "fillHeight", "width", "height"} {
		if v := jfQueryInt(r, p, 0); v > 600 {
			size = photos.View
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	pic, err := s.Photos.Picture(ctx, src, size)
	if err != nil {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	images.Serve(w, r, pic)
}
