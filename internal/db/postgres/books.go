package postgres

import (
	"context"

	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x metadataRepo) LibraryPeople(ctx context.Context, userID, libraryID, role string) ([]domain.PersonHit, error) {
	u, err := ids(libraryID, userID)
	if err != nil {
		return []domain.PersonHit{}, nil
	}
	rows, err := x.q.ListLibraryPeople(ctx, gen.ListLibraryPeopleParams{LibraryID: u[0], Role: role, UserID: u[1]})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.PersonHit, len(rows))
	for i, r := range rows {
		out[i] = domain.PersonHit{ID: r.ID.String(), Name: r.Name, ImageID: r.ImageID, Credits: r.Credits}
	}
	return out, nil
}

func (x metadataRepo) LibraryCollections(ctx context.Context, userID, libraryID string) ([]domain.CollectionCount, error) {
	u, err := ids(libraryID, userID)
	if err != nil {
		return []domain.CollectionCount{}, nil
	}
	rows, err := x.q.ListLibraryCollections(ctx, gen.ListLibraryCollectionsParams{LibraryID: u[0], UserID: u[1]})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.CollectionCount, len(rows))
	for i, r := range rows {
		out[i] = domain.CollectionCount{ID: r.ID.String(), Title: r.Title, Items: r.Items, PosterID: r.PosterID}
	}
	return out, nil
}
