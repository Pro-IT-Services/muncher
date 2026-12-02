package library

import (
	"context"
	"errors"
	"path"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/library/naming"
	"muncher/internal/photos"
	"muncher/internal/places"
)

// Photo libraries: every folder is a photo album (albums nest), holding
// photos and home videos. A photo is known by its path; a moved photo is
// recognised by its content, as other files are, and keeps its favourite
// mark. Photos are read here (EXIF, place); home videos are probed like
// other videos.

// takenAt is when a photo was taken: its EXIF time, else the file's time.
func takenAt(info photos.Info, mtime time.Time) string {
	if info.TakenAt != "" {
		return info.TakenAt
	}
	return mtime.Local().Format("2006-01-02T15:04:05")
}

// ensureAlbums finds or creates the albums of a folder path ("" is the
// library's own folder). It returns the innermost album and the outermost.
func ensureAlbums(ctx context.Context, r db.Repos, lib *domain.Library, dir string, now time.Time) (album, top *domain.Item, err error) {
	if dir == "." || dir == "" {
		return nil, nil, nil
	}
	prefix := ""
	for _, name := range strings.Split(dir, "/") {
		if name == "" {
			continue
		}
		prefix = path.Join(prefix, name)
		key := "photoalbum:" + prefix
		it, err := r.Items().GetByGroupKey(ctx, lib.ID, key)
		if errors.Is(err, db.ErrNotFound) {
			it = &domain.Item{ID: db.NewID(), LibraryID: lib.ID, Kind: domain.ItemPhotoAlbum, GroupKey: key, Title: name,
				SortTitle: naming.SortTitle(name), SearchText: naming.SearchText(name), AddedAt: now, UpdatedAt: now}
			if album != nil {
				it.ParentID, it.ShowID = album.ID, top.ID
			}
			err = r.Items().Insert(ctx, it)
		}
		if err != nil {
			return nil, nil, err
		}
		if top == nil {
			top = it
		}
		album = it
	}
	return album, top, nil
}

// photoInfo turns what a photo says into its stored details.
func photoInfo(itemID string, info photos.Info, taken string, now time.Time) *domain.PhotoInfo {
	p := &domain.PhotoInfo{ItemID: itemID, TakenAt: taken, Orientation: max(1, info.Orientation), Format: info.Format,
		CameraMake: info.Make, CameraModel: info.Model, Lens: info.Lens, Exposure: info.Exposure, UpdatedAt: now}
	if info.Width > 0 && info.Height > 0 {
		w, h := info.Width, info.Height
		if info.Orientation >= 5 { // turned on its side
			w, h = h, w
		}
		p.Width, p.Height = &w, &h
	}
	if info.Aperture > 0 {
		v := info.Aperture
		p.Aperture = &v
	}
	if info.ISO > 0 {
		v := info.ISO
		p.ISO = &v
	}
	if info.FocalMm > 0 {
		v := info.FocalMm
		p.FocalMm = &v
	}
	if info.HasGPS {
		lat, lon := info.Latitude, info.Longitude
		p.Latitude, p.Longitude, p.Altitude = &lat, &lon, info.Altitude
		if pl, ok := places.Lookup(lat, lon); ok {
			p.City, p.Region, p.Country, p.CountryCode = pl.City, pl.Region, pl.Country, pl.CountryCode
		}
	}
	return p
}

// storePhoto records a photo file's details. Call inside a transaction.
func storePhoto(ctx context.Context, r db.Repos, it *domain.Item, v *domain.Version, file *domain.MediaFile, info photos.Info, now time.Time) error {
	file.ProbedAt, file.ProbeError, file.Probe, file.Container = &now, "", "{}", info.Format
	if err := r.Media().UpdateFileProbe(ctx, file); err != nil {
		return err
	}
	pi := photoInfo(it.ID, info, takenAt(info, file.Mtime), now)
	if err := r.Photos().Upsert(ctx, pi); err != nil {
		return err
	}
	v.Container, v.Width, v.Height, v.Label = info.Format, pi.Width, pi.Height, strings.ToUpper(info.Format)
	if err := r.Media().UpdateVersionMedia(ctx, v); err != nil {
		return err
	}
	// The photo's date is when it was taken.
	if it.PremiereDate != pi.TakenAt {
		it.PremiereDate, it.UpdatedAt = pi.TakenAt, now
		it.Year = intPtr(yearOf(pi.TakenAt))
		return r.Items().UpdateNaming(ctx, it)
	}
	return nil
}

func yearOf(s string) int {
	if len(s) < 4 {
		return 0
	}
	y := 0
	for _, c := range s[:4] {
		if c < '0' || c > '9' {
			return 0
		}
		y = y*10 + int(c-'0')
	}
	return y
}

// addPhoto files a new photo or home video; a video is returned to be probed.
func (s *Scanner) addPhoto(ctx context.Context, lib *domain.Library, f found, res *Result) (*probeTask, error) {
	format := photos.Format(f.rel)
	var info photos.Info
	if format != "" {
		var err error
		if info, err = photos.ReadInfo(f.path); err != nil {
			s.Log.Warn("cannot read photo", "path", f.path, "err", err)
			return nil, nil
		}
	}
	hash, err := ContentHash(f.path, f.size)
	if err != nil {
		s.Log.Warn("cannot read file", "path", f.path, "err", err)
		return nil, nil
	}
	now := s.now()
	kind := domain.ItemHomeVideo
	if format != "" {
		kind = domain.ItemPhoto
	}
	var task *probeTask
	err = s.Store.InTx(ctx, func(r db.Repos) error {
		album, top, err := ensureAlbums(ctx, r, lib, path.Dir(f.rel), now)
		if err != nil {
			return err
		}
		key := string(kind) + ":" + f.rel
		it, err := r.Items().GetByGroupKey(ctx, lib.ID, key)
		if errors.Is(err, db.ErrNotFound) {
			stem := strings.TrimSuffix(path.Base(f.rel), path.Ext(f.rel))
			taken := takenAt(info, f.mtime)
			it = &domain.Item{ID: db.NewID(), LibraryID: lib.ID, Kind: kind, GroupKey: key, Title: stem,
				SortTitle: naming.SortTitle(stem), SearchText: naming.SearchText(stem), PremiereDate: taken,
				Year: intPtr(yearOf(taken)), AddedAt: now, UpdatedAt: now}
			if album != nil {
				it.ParentID, it.ShowID = album.ID, top.ID
			}
			err = r.Items().Insert(ctx, it)
		}
		if err != nil {
			return err
		}
		v, err := ensureVersion(ctx, r, it.ID, identity{versionKey: f.rel}, now)
		if err != nil {
			return err
		}
		t := &musicTask{f: f, hash: hash}
		file, err := placeFile(ctx, r, lib, t, v, it.ID, now, res)
		if err != nil {
			return err
		}
		if kind == domain.ItemPhoto {
			return storePhoto(ctx, r, it, v, file, info, now)
		}
		if file.ProbedAt == nil {
			task = &probeTask{file: file, itemID: it.ID, homeVideo: true}
		}
		return nil
	})
	return task, err
}

// dateHomeVideo dates a home video by the time it was recorded, which
// phones and cameras keep as creation_time (UTC), shown in local time.
func dateHomeVideo(ctx context.Context, r db.Repos, itemID string, tags map[string]string) error {
	v := ""
	for k, val := range tags {
		if strings.EqualFold(k, "creation_time") || strings.EqualFold(k, "com.apple.quicktime.creationdate") {
			v = val
		}
	}
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(v))
	if err != nil || t.Year() < 1971 {
		return nil
	}
	it, err := r.Items().Get(ctx, itemID)
	if err != nil {
		return err
	}
	taken := t.Local().Format("2006-01-02T15:04:05")
	if it.PremiereDate == taken {
		return nil
	}
	it.PremiereDate, it.Year = taken, intPtr(t.Local().Year())
	return r.Items().UpdateNaming(ctx, it)
}

// rereadPhoto stores a changed photo's details again.
func (s *Scanner) rereadPhoto(ctx context.Context, ex *domain.MediaFile) error {
	info, err := photos.ReadInfo(ex.Path)
	if err != nil {
		return err
	}
	now := s.now()
	return s.Store.InTx(ctx, func(r db.Repos) error {
		v, err := r.Media().GetVersion(ctx, ex.VersionID)
		if err != nil {
			return err
		}
		it, err := r.Items().Get(ctx, v.ItemID)
		if err != nil {
			return err
		}
		return storePhoto(ctx, r, it, v, ex, info, now)
	})
}
