package storetest

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

func newInvite(maker *domain.User, role domain.Role, uses int, hash string) *domain.Invite {
	now := db.Now()
	return &domain.Invite{ID: db.NewID(), CodeHash: hash, CreatedBy: maker.ID, CreatedAt: now,
		ExpiresAt: now.Add(7 * 24 * time.Hour), MaxUses: uses, Role: role, AllLibraries: true, LibraryIDs: []string{}}
}

func testInvites(t *testing.T, s db.Store) {
	owner := newUser("owner", domain.RoleOwner)
	admin := newUser("admin", domain.RoleAdmin)
	must(t, s.Users().Create(ctx(), owner))
	must(t, s.Users().Create(ctx(), admin))
	a := newLibrary(t, s, domain.LibraryMovies, "/m")
	b := newLibrary(t, s, domain.LibraryShows, "/s")

	inv := newInvite(admin, domain.RoleChild, 2, "hash-1")
	inv.AllLibraries, inv.LibraryIDs = false, []string{a.ID, b.ID}
	inv.MaxAge, inv.BlockUnrated, inv.CanDownload, inv.CanRequest = ip(12), true, bp(false), bp(true)
	inv.RequireTwoFactor, inv.Note = true, "for the cousins"
	must(t, s.InTx(ctx(), func(r db.Repos) error { return r.Invites().Insert(ctx(), inv) }))
	other := newInvite(owner, domain.RoleAdmin, 1, "hash-2")
	must(t, s.InTx(ctx(), func(r db.Repos) error { return r.Invites().Insert(ctx(), other) }))
	wantErr(t, s.Invites().Insert(ctx(), newInvite(owner, domain.RoleUser, 1, "hash-1")), db.ErrConflict)

	got, err := s.Invites().GetByHash(ctx(), "hash-1")
	must(t, err)
	slices.Sort(got.LibraryIDs)
	want := []string{a.ID, b.ID}
	slices.Sort(want)
	if got.ID != inv.ID || got.CreatedBy != admin.ID || got.Role != domain.RoleChild || got.AllLibraries ||
		!slices.Equal(got.LibraryIDs, want) || got.MaxAge == nil || *got.MaxAge != 12 || !got.BlockUnrated ||
		got.CanDownload == nil || *got.CanDownload || got.CanRequest == nil || !*got.CanRequest || !got.RequireTwoFactor ||
		got.Note != "for the cousins" || got.MaxUses != 2 || got.Uses != 0 || got.RevokedAt != nil ||
		!got.ExpiresAt.Equal(inv.ExpiresAt) || !got.CreatedAt.Equal(inv.CreatedAt) {
		t.Fatalf("invite round trip: %+v", got)
	}
	_, err = s.Invites().GetByHash(ctx(), "nope")
	wantErr(t, err, db.ErrNotFound)
	_, err = s.Invites().Get(ctx(), db.NewID())
	wantErr(t, err, db.ErrNotFound)
	_, err = s.Invites().Get(ctx(), "not-an-id")
	wantErr(t, err, db.ErrNotFound)

	list, err := s.Invites().List(ctx())
	must(t, err)
	if len(list) != 2 || len(list[0].LibraryIDs)+len(list[1].LibraryIDs) != 2 {
		t.Fatalf("list: %+v", list)
	}

	// Uses count up to the limit, then the invite stops working.
	now := db.Now()
	for n := 1; n <= 2; n++ {
		used, err := s.Invites().Use(ctx(), "hash-1", now)
		must(t, err)
		if used.Uses != n || used.ID != inv.ID || len(used.LibraryIDs) != 2 {
			t.Fatalf("use %d: %+v", n, used)
		}
	}
	_, err = s.Invites().Use(ctx(), "hash-1", now)
	wantErr(t, err, db.ErrNotFound)
	_, err = s.Invites().Use(ctx(), "nope", now)
	wantErr(t, err, db.ErrNotFound)

	// Expired: not usable at or after its expiry.
	_, err = s.Invites().Use(ctx(), "hash-2", other.ExpiresAt)
	wantErr(t, err, db.ErrNotFound)
	// Withdrawn: not usable, and withdrawing twice says so.
	must(t, s.Invites().Revoke(ctx(), other.ID, now))
	wantErr(t, s.Invites().Revoke(ctx(), other.ID, now), db.ErrNotFound)
	wantErr(t, s.Invites().Revoke(ctx(), db.NewID(), now), db.ErrNotFound)
	_, err = s.Invites().Use(ctx(), "hash-2", now)
	wantErr(t, err, db.ErrNotFound)
	got, err = s.Invites().Get(ctx(), other.ID)
	must(t, err)
	if got.RevokedAt == nil || got.Uses != 0 || got.Usable(now) {
		t.Fatalf("revoked invite: %+v", got)
	}

	// Who joined; a deleted account drops out, a deleted library too.
	guest := newUser("guest", domain.RoleChild)
	gone := newUser("gone", domain.RoleChild)
	must(t, s.Users().Create(ctx(), guest))
	must(t, s.Users().Create(ctx(), gone))
	must(t, s.Invites().AddUse(ctx(), domain.InviteUse{InviteID: inv.ID, UserID: guest.ID, At: now}))
	must(t, s.Invites().AddUse(ctx(), domain.InviteUse{InviteID: inv.ID, UserID: gone.ID, At: now.Add(time.Second)}))
	must(t, s.Users().Delete(ctx(), gone.ID))
	uses, err := s.Invites().Uses(ctx())
	must(t, err)
	if len(uses) != 1 || uses[0].UserID != guest.ID || uses[0].Username != "guest" || uses[0].InviteID != inv.ID || !uses[0].At.Equal(now) {
		t.Fatalf("uses: %+v", uses)
	}
	must(t, s.Libraries().Delete(ctx(), b.ID))
	got, err = s.Invites().Get(ctx(), inv.ID)
	must(t, err)
	if !slices.Equal(got.LibraryIDs, []string{a.ID}) {
		t.Fatalf("libraries after one was deleted: %v", got.LibraryIDs)
	}

	// Who may stand behind an invite: the owner for anything, an enabled
	// admin for anything but admins.
	for _, c := range []struct {
		u    *domain.User
		role domain.Role
		want bool
	}{
		{owner, domain.RoleAdmin, true}, {owner, domain.RoleUser, true},
		{admin, domain.RoleUser, true}, {admin, domain.RoleChild, true}, {admin, domain.RoleAdmin, false},
		{guest, domain.RoleChild, false},
	} {
		ok, err := s.Invites().HoldMaker(ctx(), c.u.ID, c.role)
		must(t, err)
		if ok != c.want {
			t.Errorf("HoldMaker(%s, %s) = %v", c.u.Username, c.role, ok)
		}
	}
	if ok, err := s.Invites().HoldMaker(ctx(), "not-an-id", domain.RoleUser); err != nil || ok {
		t.Fatalf("HoldMaker of nobody: %v %v", ok, err)
	}
	admin.Disabled = true
	must(t, s.Users().Update(ctx(), admin))
	if ok, _ := s.Invites().HoldMaker(ctx(), admin.ID, domain.RoleUser); ok {
		t.Fatal("a disabled admin still stands behind invites")
	}
	admin.Disabled, admin.Role = false, domain.RoleUser
	must(t, s.Users().Update(ctx(), admin))
	if ok, _ := s.Invites().HoldMaker(ctx(), admin.ID, domain.RoleUser); ok {
		t.Fatal("a demoted admin still stands behind invites")
	}
	got, err = s.Invites().Get(ctx(), inv.ID)
	must(t, err)
	if got.Uses != 2 {
		t.Fatalf("HoldMaker changed the invite: %+v", got)
	}

	// Deleting the maker keeps the invite, with no maker.
	must(t, s.Users().Delete(ctx(), admin.ID))
	got, err = s.Invites().Get(ctx(), inv.ID)
	must(t, err)
	if got.CreatedBy != "" {
		t.Fatalf("maker after deletion: %q", got.CreatedBy)
	}

	// Clean-up: invites that stopped working before a time go, with their
	// uses; ones still usable, or that stopped later, stay.
	fresh := newInvite(owner, domain.RoleUser, 1, "hash-3")
	old := newInvite(owner, domain.RoleUser, 1, "hash-4")
	old.CreatedAt, old.ExpiresAt = now.Add(-100*24*time.Hour), now.Add(-95*24*time.Hour)
	for _, i := range []*domain.Invite{fresh, old} {
		must(t, s.InTx(ctx(), func(r db.Repos) error { return r.Invites().Insert(ctx(), i) }))
	}
	n, err := s.Invites().DeleteFinishedBefore(ctx(), now.Add(-90*24*time.Hour))
	must(t, err)
	if n != 1 {
		t.Fatalf("cleaned up %d invites 90 days back, want the expired one", n)
	}
	_, err = s.Invites().Get(ctx(), old.ID)
	wantErr(t, err, db.ErrNotFound)
	// Later: the used-up one (by its last use) and the withdrawn one.
	n, err = s.Invites().DeleteFinishedBefore(ctx(), now.Add(time.Minute))
	must(t, err)
	if n != 2 {
		t.Fatalf("cleaned up %d invites, want the used-up and the withdrawn one", n)
	}
	list, err = s.Invites().List(ctx())
	must(t, err)
	if len(list) != 1 || list[0].ID != fresh.ID {
		t.Fatalf("after the clean-up: %+v", list)
	}
	if uses, err = s.Invites().Uses(ctx()); err != nil || len(uses) != 0 {
		t.Fatalf("uses after the clean-up: %v %v", uses, err)
	}
}

// testInviteConcurrentUse uses a one-use invite from many goroutines at once,
// each in its own transaction that also creates an account, as the invite
// page does: exactly one account is made.
func testInviteConcurrentUse(t *testing.T, s db.Store) {
	owner := newUser("owner", domain.RoleOwner)
	must(t, s.Users().Create(ctx(), owner))
	inv := newInvite(owner, domain.RoleUser, 1, "race")
	must(t, s.InTx(ctx(), func(r db.Repos) error { return r.Invites().Insert(ctx(), inv) }))

	const n = 12
	errGone := errors.New("gone")
	var wg sync.WaitGroup
	results := make([]error, n)
	start := make(chan struct{})
	for k := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[k] = s.InTx(ctx(), func(r db.Repos) error {
				used, err := r.Invites().Use(ctx(), "race", db.Now())
				if errors.Is(err, db.ErrNotFound) {
					return errGone
				}
				if err != nil {
					return err
				}
				if ok, err := r.Invites().HoldMaker(ctx(), used.CreatedBy, used.Role); err != nil || !ok {
					t.Errorf("maker: %v %v", ok, err)
					return errGone
				}
				u := newUser("guest"+string(rune('a'+k)), domain.RoleUser)
				if err := r.Users().Create(ctx(), u); err != nil {
					return err
				}
				return r.Invites().AddUse(ctx(), domain.InviteUse{InviteID: used.ID, UserID: u.ID, At: db.Now()})
			})
		}()
	}
	close(start)
	wg.Wait()
	ok := 0
	for _, err := range results {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, errGone):
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d accounts made with a one-use invite", ok)
	}
	got, err := s.Invites().Get(ctx(), inv.ID)
	must(t, err)
	uses, err := s.Invites().Uses(ctx())
	must(t, err)
	if got.Uses != 1 || len(uses) != 1 {
		t.Fatalf("uses %d, joined %d", got.Uses, len(uses))
	}
	n2, err := s.Users().Count(ctx())
	must(t, err)
	if n2 != 2 {
		t.Fatalf("%d users, want the owner and one guest", n2)
	}

	// A use whose transaction fails (a taken name) is given back.
	two := newInvite(owner, domain.RoleUser, 1, "rollback")
	must(t, s.InTx(ctx(), func(r db.Repos) error { return r.Invites().Insert(ctx(), two) }))
	err = s.InTx(ctx(), func(r db.Repos) error {
		if _, err := r.Invites().Use(ctx(), "rollback", db.Now()); err != nil {
			return err
		}
		return r.Users().Create(ctx(), newUser("OWNER", domain.RoleUser))
	})
	wantErr(t, err, db.ErrConflict)
	if _, err := s.Invites().Use(ctx(), "rollback", db.Now()); err != nil {
		t.Fatalf("use after a rolled-back use: %v", err)
	}
}

func testUserRights(t *testing.T, s db.Store) {
	u := newUser("pat", domain.RoleUser)
	must(t, s.Users().Create(ctx(), u))
	_, err := s.Users().Rights(ctx(), u.ID)
	wantErr(t, err, db.ErrNotFound)
	_, err = s.Users().Rights(ctx(), "not-an-id")
	wantErr(t, err, db.ErrNotFound)

	must(t, s.Users().SetRights(ctx(), &domain.UserRights{UserID: u.ID, CanDownload: bp(false), RequireTwoFactor: true}))
	r, err := s.Users().Rights(ctx(), u.ID)
	must(t, err)
	if r.CanDownload == nil || *r.CanDownload || !r.RequireTwoFactor || r.UpdatedAt.IsZero() {
		t.Fatalf("rights: %+v", r)
	}
	must(t, s.Users().SetRights(ctx(), &domain.UserRights{UserID: u.ID, CanDownload: bp(true)}))
	r, err = s.Users().Rights(ctx(), u.ID)
	must(t, err)
	if r.CanDownload == nil || !*r.CanDownload || r.RequireTwoFactor {
		t.Fatalf("rights replaced: %+v", r)
	}
	// Rights that change nothing are removed.
	must(t, s.Users().SetRights(ctx(), &domain.UserRights{UserID: u.ID}))
	_, err = s.Users().Rights(ctx(), u.ID)
	wantErr(t, err, db.ErrNotFound)

	must(t, s.Users().SetRights(ctx(), &domain.UserRights{UserID: u.ID, RequireTwoFactor: true}))
	must(t, s.Users().Delete(ctx(), u.ID))
	_, err = s.Users().Rights(ctx(), u.ID)
	wantErr(t, err, db.ErrNotFound)
}
