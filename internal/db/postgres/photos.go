package postgres

import (
	"context"
	"strings"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x repos) Photos() db.PhotoRepo  { return photoRepo(x) }
func (s *Store) Photos() db.PhotoRepo { return s.rp().Photos() }

type photoRepo repos

func (x photoRepo) Upsert(ctx context.Context, p *domain.PhotoInfo) error {
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = db.Now()
	}
	id, err := mustID(p.ItemID)
	if err != nil {
		return err
	}
	return mapErr(x.q.UpsertPhotoInfo(ctx, gen.UpsertPhotoInfoParams{ItemID: id, TakenAt: p.TakenAt, Width: i32(p.Width),
		Height: i32(p.Height), Orientation: int32(max(1, p.Orientation)), Format: p.Format, CameraMake: p.CameraMake,
		CameraModel: p.CameraModel, Lens: p.Lens, Exposure: p.Exposure, Aperture: p.Aperture, Iso: i32(p.ISO),
		FocalMm: p.FocalMm, Latitude: p.Latitude, Longitude: p.Longitude, Altitude: p.Altitude,
		City: p.City, Region: p.Region, Country: p.Country, CountryCode: p.CountryCode, UpdatedAt: db.Millis(p.UpdatedAt)}))
}

func (x photoRepo) Get(ctx context.Context, itemID string) (*domain.PhotoInfo, error) {
	id, err := mustID(itemID)
	if err != nil {
		return nil, err
	}
	p, err := x.q.GetPhotoInfo(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return &domain.PhotoInfo{ItemID: p.ItemID.String(), TakenAt: p.TakenAt, Width: fromI32(p.Width), Height: fromI32(p.Height),
		Orientation: int(p.Orientation), Format: p.Format, CameraMake: p.CameraMake, CameraModel: p.CameraModel, Lens: p.Lens,
		Exposure: p.Exposure, Aperture: p.Aperture, ISO: fromI32(p.Iso), FocalMm: p.FocalMm, Latitude: p.Latitude,
		Longitude: p.Longitude, Altitude: p.Altitude, City: p.City, Region: p.Region, Country: p.Country,
		CountryCode: p.CountryCode, UpdatedAt: db.FromMillis(p.UpdatedAt)}, nil
}

func (x photoRepo) Places(ctx context.Context, userID, libraryID string) ([]domain.PlaceCount, error) {
	u, err := ids(libraryID, userID)
	if err != nil {
		return []domain.PlaceCount{}, nil
	}
	rows, err := x.q.ListPhotoPlaces(ctx, gen.ListPhotoPlacesParams{LibraryID: u[0], UserID: u[1]})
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
	u, err := ids(libraryID, userID)
	if err != nil {
		return []domain.MonthCount{}, nil
	}
	rows, err := x.q.ListPhotoMonths(ctx, gen.ListPhotoMonthsParams{LibraryID: u[0], UserID: u[1]})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.MonthCount, len(rows))
	for i, r := range rows {
		out[i] = domain.MonthCount{Month: r.Month, Count: r.Items}
	}
	return out, nil
}
