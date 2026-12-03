package postgres

import (
	"context"
	"path/filepath"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x repos) Manager() db.ManagerRepo  { return managerRepo(x) }
func (s *Store) Manager() db.ManagerRepo { return s.rp().Manager() }

type managerRepo repos

func toBatch(b gen.OperationBatch) *domain.Batch {
	return &domain.Batch{ID: b.ID.String(), LibraryID: b.LibraryID.String(), Kind: b.Kind, State: b.State,
		CreatedBy: idStr(b.CreatedBy), Summary: b.Summary, Error: b.Error, CreatedAt: db.FromMillis(b.CreatedAt),
		FinishedAt: tptr(b.FinishedAt)}
}

func toBatches(rows []gen.OperationBatch) []*domain.Batch {
	out := make([]*domain.Batch, len(rows))
	for i, b := range rows {
		out[i] = toBatch(b)
	}
	return out
}

func (x managerRepo) CreateBatch(ctx context.Context, b *domain.Batch, ops []*domain.FileOp) error {
	if b.ID == "" {
		b.ID = db.NewID()
	}
	if b.CreatedAt.IsZero() {
		b.CreatedAt = db.Now()
	}
	if b.Summary == "" {
		b.Summary = "{}"
	}
	id, err := mustID(b.ID)
	if err != nil {
		return err
	}
	lid, err := mustID(b.LibraryID)
	if err != nil {
		return err
	}
	by, err := optID(b.CreatedBy)
	if err != nil {
		return err
	}
	if err := x.q.InsertBatch(ctx, gen.InsertBatchParams{ID: id, LibraryID: lid, Kind: b.Kind, State: b.State,
		CreatedBy: by, Summary: b.Summary, CreatedAt: db.Millis(b.CreatedAt)}); err != nil {
		return mapErr(err)
	}
	for _, o := range ops {
		if o.ID == "" {
			o.ID = db.NewID()
		}
		o.BatchID = b.ID
		if o.State == "" {
			o.State = domain.OpPlanned
		}
		oid, err := mustID(o.ID)
		if err != nil {
			return err
		}
		item, err := optID(o.ItemID)
		if err != nil {
			return err
		}
		if err := x.q.InsertFileOp(ctx, gen.InsertFileOpParams{ID: oid, BatchID: id, Seq: int32(o.Seq), Op: o.Op,
			Src: o.Src, Dst: o.Dst, Staged: o.Staged, Backup: o.Backup, ItemID: item, State: o.State}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (x managerRepo) GetBatch(ctx context.Context, id string) (*domain.Batch, error) {
	bid, ok := pid(id)
	if !ok {
		return nil, db.ErrNotFound
	}
	b, err := x.q.GetBatch(ctx, bid)
	if err != nil {
		return nil, mapErr(err)
	}
	return toBatch(b), nil
}

func (x managerRepo) Batches(ctx context.Context, libraryID string, limit int) ([]*domain.Batch, error) {
	lid, ok := pid(libraryID)
	if !ok {
		return []*domain.Batch{}, nil
	}
	rows, err := x.q.ListBatches(ctx, gen.ListBatchesParams{LibraryID: lid, RowLimit: int32(limit)})
	if err != nil {
		return nil, mapErr(err)
	}
	return toBatches(rows), nil
}

func (x managerRepo) BatchesInState(ctx context.Context, state string) ([]*domain.Batch, error) {
	rows, err := x.q.ListBatchesInState(ctx, state)
	if err != nil {
		return nil, mapErr(err)
	}
	return toBatches(rows), nil
}

func (x managerRepo) SetBatchState(ctx context.Context, id, state, errMsg string, finished *time.Time) error {
	bid, ok := pid(id)
	if !ok {
		return db.ErrNotFound
	}
	n, err := x.q.SetBatchState(ctx, gen.SetBatchStateParams{State: state, Error: errMsg, FinishedAt: optMs(finished), ID: bid})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x managerRepo) DeleteBatch(ctx context.Context, id string) error {
	bid, ok := pid(id)
	if !ok {
		return db.ErrNotFound
	}
	n, err := x.q.DeleteBatch(ctx, bid)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x managerRepo) Ops(ctx context.Context, batchID string) ([]*domain.FileOp, error) {
	bid, ok := pid(batchID)
	if !ok {
		return []*domain.FileOp{}, nil
	}
	rows, err := x.q.ListFileOps(ctx, bid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.FileOp, len(rows))
	for i, o := range rows {
		out[i] = &domain.FileOp{ID: o.ID.String(), BatchID: o.BatchID.String(), Seq: int(o.Seq), Op: o.Op, Src: o.Src,
			Dst: o.Dst, Staged: o.Staged, Backup: o.Backup, ItemID: idStr(o.ItemID), State: o.State, Error: o.Error,
			DoneAt: tptr(o.DoneAt)}
	}
	return out, nil
}

func (x managerRepo) SetOpState(ctx context.Context, o *domain.FileOp) error {
	oid, ok := pid(o.ID)
	if !ok {
		return db.ErrNotFound
	}
	return mapErr(x.q.SetFileOpState(ctx, gen.SetFileOpStateParams{State: o.State, Error: o.Error, Backup: o.Backup,
		DoneAt: optMs(o.DoneAt), ID: oid}))
}

func (x managerRepo) Repoint(ctx context.Context, src, dst string) error {
	if err := x.q.RepointFilePath(ctx, gen.RepointFilePathParams{Dst: dst, Src: src}); err != nil {
		return mapErr(err)
	}
	if err := x.q.RepointStreamPath(ctx, gen.RepointStreamPathParams{Dst: dst, Src: src}); err != nil {
		return mapErr(err)
	}
	if err := x.q.RepointImagePath(ctx, gen.RepointImagePathParams{Dst: dst, Src: src}); err != nil {
		return mapErr(err)
	}
	// A moved folder takes everything below it along.
	sp, dp := src+string(filepath.Separator), dst+string(filepath.Separator)
	if err := x.q.RepointFilePrefix(ctx, gen.RepointFilePrefixParams{DstPrefix: dp, SrcPrefix: sp}); err != nil {
		return mapErr(err)
	}
	if err := x.q.RepointStreamPrefix(ctx, gen.RepointStreamPrefixParams{DstPrefix: dp, SrcPrefix: sp}); err != nil {
		return mapErr(err)
	}
	return mapErr(x.q.RepointImagePrefix(ctx, gen.RepointImagePrefixParams{DstPrefix: dp, SrcPrefix: sp}))
}

func (x managerRepo) TopItems(ctx context.Context, libraryID string) ([]string, error) {
	lid, ok := pid(libraryID)
	if !ok {
		return []string{}, nil
	}
	rows, err := x.q.ListLibraryTopItems(ctx, lid)
	if err != nil {
		return nil, mapErr(err)
	}
	return uuidStrings(rows), nil
}

func (x managerRepo) MultiVersionItems(ctx context.Context) ([]string, error) {
	ids, err := x.q.ListMultiVersionItems(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	return uuidStrings(ids), nil
}

func (x managerRepo) SharedTitles(ctx context.Context) (map[string][]string, error) {
	out := map[string][]string{}
	ext, err := x.q.ListSharedExternalIDs(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	for _, r := range ext {
		k := r.Provider + ":" + r.ExternalID
		out[k] = append(out[k], r.ItemID.String())
	}
	names, err := x.q.ListSharedGroupKeys(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	for _, r := range names {
		out[r.GroupKey] = append(out[r.GroupKey], r.ID.String())
	}
	return out, nil
}
