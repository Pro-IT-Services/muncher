package library

import (
	"context"

	"muncher/internal/books"
	"muncher/internal/domain"
	"muncher/internal/fsroot"
	"muncher/internal/jobs"
)

// KindBookDigests records KOReader's document ids for the book files of
// every book library that have none. It is queued at start-up, so libraries
// catalogued before KOReader sync have them without waiting for their next
// scan; each scan of a book library does the same for that library.
const KindBookDigests = "library.book_digests"

func (s *Service) registerBookDigests(r *jobs.Runner) {
	r.Register(KindBookDigests, jobs.KindConfig{
		Handler: func(ctx context.Context, _ *domain.Job, _ *jobs.Progress) error {
			return s.Scanner.DigestAllBooks(ctx)
		},
	})
}

// QueueBookDigests queues KindBookDigests (once: a queued one is reused).
func (s *Service) QueueBookDigests(ctx context.Context) error {
	_, _, err := s.Runner.Enqueue(ctx, KindBookDigests, nil, jobs.Options{DedupeKey: KindBookDigests})
	return err
}

// DigestAllBooks runs digestBooks for every book library.
func (s *Scanner) DigestAllBooks(ctx context.Context) error {
	libs, err := s.Store.Libraries().List(ctx)
	if err != nil {
		return err
	}
	for _, lib := range libs {
		if lib.Kind != domain.LibraryBooks {
			continue
		}
		if err := s.digestBooks(ctx, lib); err != nil {
			return err
		}
	}
	return nil
}

// digestBooks records KOReader's document id (books.PartialMD5) of every
// present book file of a library that has none yet, or whose size or
// modification time changed since. KOReader sync finds the book by it. It
// reads at most 12 KiB of each file, through the library's folders.
func (s *Scanner) digestBooks(ctx context.Context, lib *domain.Library) error {
	files, err := s.Store.Media().ListFilesByLibrary(ctx, lib.ID)
	if err != nil {
		return err
	}
	known, err := s.Store.BookSync().LibraryDigests(ctx, lib.ID)
	if err != nil {
		return err
	}
	have := make(map[string]domain.BookDigest, len(known))
	for _, d := range known {
		have[d.FileID] = d
	}
	for _, f := range files {
		if f.MissingSince != nil || books.Format(f.Path) == "" {
			continue
		}
		if d, ok := have[f.ID]; ok && d.Size == f.Size && d.Mtime.Equal(f.Mtime) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		fh, _, err := fsroot.OpenRegularIn(lib.Paths, f.Path)
		if err != nil {
			s.Log.Warn("cannot read book for its KOReader id", "path", f.Path, "err", err)
			continue
		}
		digest, err := books.PartialMD5(fh)
		fh.Close()
		if err != nil {
			s.Log.Warn("cannot read book for its KOReader id", "path", f.Path, "err", err)
			continue
		}
		if err := s.Store.BookSync().SetDigest(ctx, domain.BookDigest{FileID: f.ID, Digest: digest, Size: f.Size, Mtime: f.Mtime}); err != nil {
			return err
		}
	}
	return nil
}
