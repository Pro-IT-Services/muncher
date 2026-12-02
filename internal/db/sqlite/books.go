package sqlite

import (
	"context"

	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

func (x metadataRepo) LibraryPeople(ctx context.Context, userID, libraryID, role string) ([]domain.PersonHit, error) {
	rows, err := x.r.ListLibraryPeople(ctx, gen.ListLibraryPeopleParams{LibraryID: libraryID, Role: role, UserID: userID})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.PersonHit, len(rows))
	for i, r := range rows {
		out[i] = domain.PersonHit{ID: r.ID, Name: r.Name, ImageID: r.ImageID, Credits: r.Credits}
	}
	return out, nil
}

func (x metadataRepo) LibraryCollections(ctx context.Context, userID, libraryID string) ([]domain.CollectionCount, error) {
	rows, err := x.r.ListLibraryCollections(ctx, gen.ListLibraryCollectionsParams{UserID: userID, LibraryID: libraryID})
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]domain.CollectionCount, len(rows))
	for i, r := range rows {
		out[i] = domain.CollectionCount{ID: r.ID, Title: r.Title, Items: r.Items, PosterID: r.PosterID}
	}
	return out, nil
}
