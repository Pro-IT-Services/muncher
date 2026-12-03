package sqlite

import (
	"context"
	"path/filepath"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

func (x repos) Manager() db.ManagerRepo  { return managerRepo(x) }
func (s *Store) Manager() db.ManagerRepo { return s.rp().Manager() }

type managerRepo repos

func toBatch(b gen.OperationBatch) *domain.Batch {
	return &domain.Batch{ID: b.ID, LibraryID: b.LibraryID, Kind: b.Kind, State: b.State, CreatedBy: b.CreatedBy.String,
		Summary: b.Summary, Error: b.Error, CreatedAt: db.FromMillis(b.CreatedAt), FinishedAt: tptr(b.FinishedAt)}
}

func toBatches(rows []gen.OperationBatch) []*domain.Batch {
	out := make([]*domain.Batch, len(rows))
	for i, b := range rows {
		out[i] = toBatch(b)
	}
	return out
}

func (x managerRepo) CreateBatch(ctx context.Context, b *domain.Batch, ops []*domain.FileOp) error {
	prepareBatch(b, ops)
	if err := x.w.InsertBatch(ctx, gen.InsertBatchParams{ID: b.ID, LibraryID: b.LibraryID, Kind: b.Kind, State: b.State,
		CreatedBy: nstr(b.CreatedBy), Summary: b.Summary, CreatedAt: db.Millis(b.CreatedAt)}); err != nil {
		return mapErr(err)
	}
	for _, o := range ops {
		if err := x.w.InsertFileOp(ctx, gen.InsertFileOpParams{ID: o.ID, BatchID: b.ID, Seq: int64(o.Seq), Op: o.Op,
			Src: o.Src, Dst: o.Dst, Staged: o.Staged, Backup: o.Backup, ItemID: nstr(o.ItemID), State: o.State}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

// prepareBatch fills ids, times and defaults.
func prepareBatch(b *domain.Batch, ops []*domain.FileOp) {
	if b.ID == "" {
		b.ID = db.NewID()
	}
	if b.CreatedAt.IsZero() {
		b.CreatedAt = db.Now()
	}
	if b.Summary == "" {
		b.Summary = "{}"
	}
	for _, o := range ops {
		if o.ID == "" {
			o.ID = db.NewID()
		}
		o.BatchID = b.ID
		if o.State == "" {
			o.State = domain.OpPlanned
		}
	}
}

func (x managerRepo) GetBatch(ctx context.Context, id string) (*domain.Batch, error) {
	b, err := x.r.GetBatch(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return toBatch(b), nil
}

func (x managerRepo) Batches(ctx context.Context, libraryID string, limit int) ([]*domain.Batch, error) {
	rows, err := x.r.ListBatches(ctx, gen.ListBatchesParams{LibraryID: libraryID, RowLimit: int64(limit)})
	if err != nil {
		return nil, mapErr(err)
	}
	return toBatches(rows), nil
}

func (x managerRepo) BatchesInState(ctx context.Context, state string) ([]*domain.Batch, error) {
	rows, err := x.r.ListBatchesInState(ctx, state)
	if err != nil {
		return nil, mapErr(err)
	}
	return toBatches(rows), nil
}

func (x managerRepo) SetBatchState(ctx context.Context, id, state, errMsg string, finished *time.Time) error {
	n, err := x.w.SetBatchState(ctx, gen.SetBatchStateParams{State: state, Error: errMsg, FinishedAt: nms(finished), ID: id})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x managerRepo) DeleteBatch(ctx context.Context, id string) error {
	n, err := x.w.DeleteBatch(ctx, id)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x managerRepo) Ops(ctx context.Context, batchID string) ([]*domain.FileOp, error) {
	rows, err := x.r.ListFileOps(ctx, batchID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.FileOp, len(rows))
	for i, o := range rows {
		out[i] = &domain.FileOp{ID: o.ID, BatchID: o.BatchID, Seq: int(o.Seq), Op: o.Op, Src: o.Src, Dst: o.Dst,
			Staged: o.Staged, Backup: o.Backup, ItemID: o.ItemID.String, State: o.State, Error: o.Error, DoneAt: tptr(o.DoneAt)}
	}
	return out, nil
}

func (x managerRepo) SetOpState(ctx context.Context, o *domain.FileOp) error {
	return mapErr(x.w.SetFileOpState(ctx, gen.SetFileOpStateParams{State: o.State, Error: o.Error, Backup: o.Backup,
		DoneAt: nms(o.DoneAt), ID: o.ID}))
}

func (x managerRepo) Repoint(ctx context.Context, src, dst string) error {
	if err := x.w.RepointFilePath(ctx, gen.RepointFilePathParams{Dst: dst, Src: src}); err != nil {
		return mapErr(err)
	}
	if err := x.w.RepointStreamPath(ctx, gen.RepointStreamPathParams{Dst: dst, Src: src}); err != nil {
		return mapErr(err)
	}
	if err := x.w.RepointImagePath(ctx, gen.RepointImagePathParams{Dst: dst, Src: src}); err != nil {
		return mapErr(err)
	}
	// A moved folder takes everything below it along.
	sp, dp := src+string(filepath.Separator), dst+string(filepath.Separator)
	if err := x.w.RepointFilePrefix(ctx, gen.RepointFilePrefixParams{DstPrefix: dp, SrcPrefix: sp}); err != nil {
		return mapErr(err)
	}
	if err := x.w.RepointStreamPrefix(ctx, gen.RepointStreamPrefixParams{DstPrefix: dp, SrcPrefix: sp}); err != nil {
		return mapErr(err)
	}
	return mapErr(x.w.RepointImagePrefix(ctx, gen.RepointImagePrefixParams{DstPrefix: dp, SrcPrefix: sp}))
}

func (x managerRepo) TopItems(ctx context.Context, libraryID string) ([]string, error) {
	ids, err := x.r.ListLibraryTopItems(ctx, libraryID)
	return ids, mapErr(err)
}

func (x managerRepo) MultiVersionItems(ctx context.Context) ([]string, error) {
	ids, err := x.r.ListMultiVersionItems(ctx)
	return ids, mapErr(err)
}

func (x managerRepo) SharedTitles(ctx context.Context) (map[string][]string, error) {
	out := map[string][]string{}
	ext, err := x.r.ListSharedExternalIDs(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	for _, r := range ext {
		k := r.Provider + ":" + r.ExternalID
		out[k] = append(out[k], r.ItemID)
	}
	names, err := x.r.ListSharedGroupKeys(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	for _, r := range names {
		out[r.GroupKey] = append(out[r.GroupKey], r.ID)
	}
	return out, nil
}
