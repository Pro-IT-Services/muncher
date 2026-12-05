package storetest

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// testAppPasswords: app passwords are kept per person, by hash only, listed
// newest first, touched, and removed only by their owner.
func testAppPasswords(t *testing.T, s db.Store) {
	c := ctx()
	ann := newUser("ann", domain.RoleUser)
	bob := newUser("bob", domain.RoleUser)
	must(t, s.Users().Create(c, ann))
	must(t, s.Users().Create(c, bob))
	now := db.Now()
	first := &domain.AppPassword{ID: db.NewID(), UserID: ann.ID, Name: "Kobo", Hash: "h1", KOSyncHash: "k1", CreatedAt: now}
	second := &domain.AppPassword{ID: db.NewID(), UserID: ann.ID, Name: "KOReader", Hash: "h2", KOSyncHash: "k2",
		CreatedAt: now.Add(time.Second)}
	must(t, s.AppPasswords().Insert(c, first))
	must(t, s.AppPasswords().Insert(c, second))
	// The same secret twice is refused.
	wantErr(t, s.AppPasswords().Insert(c, &domain.AppPassword{ID: db.NewID(), UserID: bob.ID, Name: "x", Hash: "h1",
		KOSyncHash: "k9", CreatedAt: now}), db.ErrConflict)

	list, err := s.AppPasswords().ListByUser(c, ann.ID)
	must(t, err)
	if len(list) != 2 || list[0].ID != second.ID || list[1].Name != "Kobo" || list[1].Hash != "h1" ||
		list[1].KOSyncHash != "k1" || list[1].Scope != domain.AppPasswordScopeBooks || list[1].LastUsedAt != nil {
		t.Fatalf("list: %+v", list)
	}
	if n, err := s.AppPasswords().CountByUser(c, ann.ID); err != nil || n != 2 {
		t.Fatalf("count: %d %v", n, err)
	}
	at := now.Add(time.Minute)
	must(t, s.AppPasswords().Touch(c, first.ID, at, "192.0.2.4"))
	list, _ = s.AppPasswords().ListByUser(c, ann.ID)
	if list[1].LastUsedAt == nil || !list[1].LastUsedAt.Equal(at) || list[1].LastIP != "192.0.2.4" {
		t.Fatalf("touched: %+v", list[1])
	}
	// Someone else cannot revoke it; its owner can.
	wantErr(t, s.AppPasswords().Delete(c, first.ID, bob.ID), db.ErrNotFound)
	must(t, s.AppPasswords().Delete(c, first.ID, ann.ID))
	wantErr(t, s.AppPasswords().Delete(c, first.ID, ann.ID), db.ErrNotFound)
	wantErr(t, s.AppPasswords().Delete(c, "not-an-id", ann.ID), db.ErrNotFound)
	// All of a person's at once (a new password), nobody else's.
	must(t, s.AppPasswords().Insert(c, &domain.AppPassword{ID: db.NewID(), UserID: bob.ID, Name: "b", Hash: "h3",
		KOSyncHash: "k3", CreatedAt: now}))
	must(t, s.AppPasswords().Insert(c, &domain.AppPassword{ID: db.NewID(), UserID: ann.ID, Name: "c", Hash: "h4",
		KOSyncHash: "k4", CreatedAt: now}))
	if n, err := s.AppPasswords().DeleteByUser(c, ann.ID); err != nil || n != 2 {
		t.Fatalf("delete by user: %d %v", n, err)
	}
	if n, _ := s.AppPasswords().CountByUser(c, bob.ID); n != 1 {
		t.Fatalf("bob's went too: %d", n)
	}
	if n, err := s.AppPasswords().DeleteByUser(c, "not-an-id"); err != nil || n != 0 {
		t.Fatalf("delete by unknown user: %d %v", n, err)
	}
	must(t, s.AppPasswords().Insert(c, &domain.AppPassword{ID: db.NewID(), UserID: ann.ID, Name: "d", Hash: "h5",
		KOSyncHash: "k5", CreatedAt: now}))
	// They go with their person.
	must(t, s.Users().Delete(c, ann.ID))
	if list, err := s.AppPasswords().ListByUser(c, ann.ID); err != nil || len(list) != 0 {
		t.Fatalf("after deleting the person: %v %v", list, err)
	}
}

// testBookSync: document ids of book files, found again by id while the file
// is present, and KOReader's places per person and document.
func testBookSync(t *testing.T, s db.Store) {
	c := ctx()
	lib := newLibrary(t, s, domain.LibraryBooks, "/books")
	other := newLibrary(t, s, domain.LibraryBooks, "/more")
	book := newItem(lib, domain.ItemBook, "book:a:b", "Book", "", "")
	must(t, s.Items().Insert(c, book))
	_, f1 := addFile(t, s, lib, book, "/books/a.epub", "h1")
	_, f2 := addFile(t, s, lib, book, "/books/a copy.epub", "h2")
	book2 := newItem(other, domain.ItemBook, "book:c:d", "Other", "", "")
	must(t, s.Items().Insert(c, book2))
	_, f3 := addFile(t, s, other, book2, "/more/c.pdf", "h3")

	mt := db.Now()
	const doc = "5ee5bd3cdf6c8c5ef4bbd2ac1eb6ad5a"
	must(t, s.BookSync().SetDigest(c, domain.BookDigest{FileID: f1.ID, Digest: doc, Size: 10, Mtime: mt}))
	must(t, s.BookSync().SetDigest(c, domain.BookDigest{FileID: f2.ID, Digest: "old", Size: 9, Mtime: mt}))
	must(t, s.BookSync().SetDigest(c, domain.BookDigest{FileID: f2.ID, Digest: doc, Size: 11, Mtime: mt}))
	must(t, s.BookSync().SetDigest(c, domain.BookDigest{FileID: f3.ID, Digest: "elsewhere", Size: 1, Mtime: mt}))
	ds, err := s.BookSync().LibraryDigests(c, lib.ID)
	must(t, err)
	got := map[string]domain.BookDigest{}
	for _, d := range ds {
		got[d.FileID] = d
	}
	if len(ds) != 2 || got[f2.ID].Digest != doc || got[f2.ID].Size != 11 || !got[f1.ID].Mtime.Equal(mt) {
		t.Fatalf("digests: %+v", ds)
	}
	ids, err := s.BookSync().FilesByDigest(c, doc)
	must(t, err)
	if len(ids) != 2 || ids[0] != f1.ID || ids[1] != f2.ID {
		t.Fatalf("files by digest: %v (want %s, %s)", ids, f1.ID, f2.ID)
	}
	must(t, s.Media().MarkFileMissing(c, f1.ID, db.Now()))
	if ids, _ = s.BookSync().FilesByDigest(c, doc); len(ids) != 1 || ids[0] != f2.ID {
		t.Fatalf("a missing file was found: %v", ids)
	}
	if ids, _ = s.BookSync().FilesByDigest(c, "nothing"); len(ids) != 0 {
		t.Fatalf("unknown digest: %v", ids)
	}

	ann := newUser("ann", domain.RoleUser)
	bob := newUser("bob", domain.RoleUser)
	must(t, s.Users().Create(c, ann))
	must(t, s.Users().Create(c, bob))
	_, err = s.BookSync().GetProgress(c, ann.ID, doc)
	if !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("no place yet: %v", err)
	}
	p := &domain.KOSyncProgress{UserID: ann.ID, Document: doc, Progress: "/body/DocFragment[3]/body/p[2]/text().4",
		Percentage: 0.25, Device: "Kobo", DeviceID: "dev1", Locator: `{"spine":2,"scroll":0}`, UpdatedAt: mt}
	must(t, s.BookSync().SetProgress(c, p))
	p2 := *p
	p2.Progress, p2.Percentage, p2.UpdatedAt = "/body/DocFragment[4]/body", 0.5, mt.Add(time.Second)
	must(t, s.BookSync().SetProgress(c, &p2))
	must(t, s.BookSync().SetProgress(c, &domain.KOSyncProgress{UserID: bob.ID, Document: doc, Progress: "7",
		Percentage: 0.1, UpdatedAt: mt}))
	g, err := s.BookSync().GetProgress(c, ann.ID, doc)
	must(t, err)
	if g.Progress != p2.Progress || g.Percentage != 0.5 || g.Device != "Kobo" || g.DeviceID != "dev1" ||
		g.Locator != p.Locator || !g.UpdatedAt.Equal(p2.UpdatedAt) || g.UserID != ann.ID {
		t.Fatalf("place: %+v", g)
	}
	if n, err := s.BookSync().CountProgress(c, ann.ID); err != nil || n != 1 {
		t.Fatalf("count: %d %v", n, err)
	}
	// The lock is taken in a transaction and changes nothing by itself.
	must(t, s.InTx(c, func(r db.Repos) error {
		if err := r.BookSync().LockProgress(c, ann.ID); err != nil {
			return err
		}
		return r.BookSync().SetProgress(c, &domain.KOSyncProgress{UserID: ann.ID, Document: "second", Progress: "1", UpdatedAt: mt})
	}))
	if n, _ := s.BookSync().CountProgress(c, ann.ID); n != 2 {
		t.Fatalf("count after the locked write: %d", n)
	}
	// The cap holds against parallel writers; known documents still update.
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- db.SetProgressCapped(c, s, &domain.KOSyncProgress{UserID: bob.ID, Document: fmt.Sprintf("doc%d", i),
				Progress: "1", UpdatedAt: mt}, 5)
		}()
	}
	wg.Wait()
	close(errs)
	full := 0
	for err := range errs {
		switch {
		case errors.Is(err, db.ErrTooManyPlaces):
			full++
		case err != nil:
			t.Fatalf("capped write: %v", err)
		}
	}
	// Bob had one place already: four more fit.
	if n, _ := s.BookSync().CountProgress(c, bob.ID); n != 5 || full != 16 {
		t.Fatalf("cap of 5: %d places, %d refused", n, full)
	}
	must(t, db.SetProgressCapped(c, s, &domain.KOSyncProgress{UserID: bob.ID, Document: doc, Progress: "8", UpdatedAt: mt}, 5))
	if g, _ := s.BookSync().GetProgress(c, bob.ID, doc); g == nil || g.Progress != "8" {
		t.Fatalf("a known document at the cap: %+v", g)
	}
	// Deleting a library's files takes their document ids along.
	must(t, s.Libraries().Delete(c, other.ID))
	if ds, _ := s.BookSync().LibraryDigests(c, other.ID); len(ds) != 0 {
		t.Fatalf("digests of a deleted library: %v", ds)
	}
}
