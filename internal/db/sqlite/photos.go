package sqlite

import (
	"context"
	"strings"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

func (x repos) Photos() db.PhotoRepo  { return photoRepo(x) }
func (s *Store) Photos() db.PhotoRepo { return s.rp().Photos() }

type photoRepo repos

func (x photoRepo) Upsert(ctx context.Context, p *domain.PhotoInfo) error {
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = db.Now()
	}
	return mapErr(x.w.UpsertPhotoInfo(ctx, gen.UpsertPhotoInfoParams{ItemID: p.ItemID, TakenAt: p.TakenAt, Width: nint(p.Width),
		Height: nint(p.Height), Orientation: int64(max(1, p.Orientation)), Format: p.Format, CameraMake: p.CameraMake,
		CameraModel: p.CameraModel, Lens: p.Lens, Exposure: p.Exposure, Aperture: nfloat(p.Aperture), Iso: nint(p.ISO),
		FocalMm: nfloat(p.FocalMm), Latitude: nfloat(p.Latitude), Longitude: nfloat(p.Longitude), Altitude: nfloat(p.Altitude),
		City: p.City, Region: p.Region, Country: p.Country, CountryCode: p.CountryCode, UpdatedAt: db.Millis(p.UpdatedAt)}))
}

func (x photoRepo) Get(ctx context.Context, itemID string) (*domain.PhotoInfo, error) {
	p, err := x.r.GetPhotoInfo(ctx, itemID)
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.PhotoInfo{ItemID: p.ItemID, TakenAt: p.TakenAt, Width: intp(p.Width), Height: intp(p.Height),
		Orientation: int(p.Orientation), Format: p.Format, CameraMake: p.CameraMake, CameraModel: p.CameraModel, Lens: p.Lens,
		Exposure: p.Exposure, Aperture: floatp(p.Aperture), ISO: intp(p.Iso), FocalMm: floatp(p.FocalMm),
		Latitude: floatp(p.Latitude), Longitude: floatp(p.Longitude), Altitude: floatp(p.Altitude), City: p.City,
		Region: p.Region, Country: p.Country, CountryCode: p.CountryCode, UpdatedAt: db.FromMillis(p.UpdatedAt)}, nil
}

func (x photoRepo) Places(ctx context.Context, userID, libraryID string) ([]domain.PlaceCount, error) {
	rows, err := x.r.ListPhotoPlaces(ctx, gen.ListPhotoPlacesParams{LibraryID: libraryID, UserID: userID})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.PlaceCount, len(rows))
	for i, r := range rows {
		_, cover, _ := strings.Cut(r.Newest, "|")
		out[i] = domain.PlaceCount{Country: r.Country, CountryCode: r.CountryCode, Region: r.Region, City: r.City, Count: r.Photos, CoverID: cover}
	}
	return out, nil
}

func (x photoRepo) Months(ctx context.Context, userID, libraryID string) ([]domain.MonthCount, error) {
	rows, err := x.r.ListPhotoMonths(ctx, gen.ListPhotoMonthsParams{LibraryID: libraryID, UserID: userID})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.MonthCount, len(rows))
	for i, r := range rows {
		out[i] = domain.MonthCount{Month: r.Month, Count: r.Items}
	}
	return out, nil
}
