// Package storetest is the conformance suite every db.Store implementation
// must pass. The sqlite and postgres packages run it from their own tests, so
// both backends are held to exactly the same behaviour.
package storetest

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// Opener returns a fresh, empty store. It must register cleanup with t.
type Opener func(t *testing.T) db.Store

// Run executes every conformance test against stores produced by open.
func Run(t *testing.T, open Opener) {
	tests := []struct {
		name string
		fn   func(*testing.T, db.Store)
	}{
		{"SchemaLifecycle", testSchemaLifecycle},
		{"Settings", testSettings},
		{"Users", testUsers},
		{"UsernameCaseInsensitive", testUsernameCaseInsensitive},
		{"Devices", testDevices},
		{"Tokens", testTokens},
		{"DeleteDeviceCascadesTokens", testDeleteDeviceCascades},
		{"Activity", testActivity},
		{"TxRollback", testTxRollback},
		{"TxCommit", testTxCommit},
		{"UnknownIDs", testUnknownIDs},
		{"JobLifecycle", testJobLifecycle},
		{"JobClaimOrder", testJobClaimOrder},
		{"JobDedupe", testJobDedupe},
		{"JobRequeue", testJobRequeue},
		{"ScheduledTasks", testScheduledTasks},
		{"BackupSpecMatchesSchema", testBackupSpecMatchesSchema},
		{"SchemaVersion", testSchemaVersion},
		{"ImportRollsBack", testImportRollsBack},
		{"Libraries", testLibraries},
		{"Catalogue", testCatalogue},
		{"MetadataFields", testMetadataFields},
		{"PeopleTagsCollections", testPeopleTagsCollections},
		{"ImagesAndCardArt", testImagesAndCardArt},
		{"Search", testSearch},
		{"Playback", testPlayback},
		{"Access", testAccess},
		{"Summaries", testSummaries},
		{"Requests", testRequests},
		{"Issues", testIssues},
		{"ItemQuery", testItemQuery},
		{"Downloads", testDownloads},
		{"Music", testMusic},
		{"Audio", testAudio},
		{"Books", testBooks},
		{"Photos", testPhotos},
		{"Languages", testLanguages},
		{"Recommend", testRecommend},
		{"NextUpAndHidden", testNextUp},
		{"Ratings", testRatings},
		{"Watchlist", testWatchlist},
		{"WatchlistLimitAndArrivals", testWatchlistLimit},
		{"WatchingFollowsItems", testWatchingFollowsItems},
		{"Channels", testChannels},
		{"Invites", testInvites},
		{"InviteConcurrentUse", testInviteConcurrentUse},
		{"UserRights", testUserRights},
		{"OIDC", testOIDC},
		{"SmartPlaylists", testSmartPlaylists},
		{"SmartUnicode", testSmartUnicode},
		{"AppPasswords", testAppPasswords},
		{"BookSync", testBookSync},
		{"Imports", testImports},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := open(t)
			if tc.name != "SchemaLifecycle" {
				if err := s.Migrate(context.Background()); err != nil {
					t.Fatalf("migrate: %v", err)
				}
			}
			tc.fn(t, s)
		})
	}
}

func ctx() context.Context { return context.Background() }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("got error %v, want %v", err, target)
	}
}

func newUser(name string, role domain.Role) *domain.User {
	return &domain.User{
		ID:           db.NewID(),
		Username:     name,
		DisplayName:  name,
		PasswordHash: "hash-" + name,
		Role:         role,
		CreatedAt:    db.Now(),
		AllLibraries: true,
	}
}

func jsonEqual(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	must(t, json.Unmarshal([]byte(got), &g))
	must(t, json.Unmarshal([]byte(want), &w))
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("json mismatch: got %s, want %s", got, want)
	}
}

func testSchemaLifecycle(t *testing.T, s db.Store) {
	st, err := s.SchemaState(ctx())
	must(t, err)
	if st != db.SchemaEmpty {
		t.Fatalf("fresh database: state %q, want empty", st)
	}
	n, err := s.PendingMigrations(ctx())
	must(t, err)
	if n == 0 {
		t.Fatal("fresh database should have pending migrations")
	}
	must(t, s.Migrate(ctx()))
	st, err = s.SchemaState(ctx())
	must(t, err)
	if st != db.SchemaOurs {
		t.Fatalf("after migrate: state %q, want ours", st)
	}
	n, err = s.PendingMigrations(ctx())
	must(t, err)
	if n != 0 {
		t.Fatalf("after migrate: %d pending, want 0", n)
	}
	must(t, s.Migrate(ctx())) // idempotent
	v, err := s.ServerVersion(ctx())
	must(t, err)
	if v == "" {
		t.Fatal("empty server version")
	}
}

func testSettings(t *testing.T, s db.Store) {
	_, err := s.Settings().Get(ctx(), "missing")
	wantErr(t, err, db.ErrNotFound)

	must(t, s.Settings().Set(ctx(), "a", `{"x":1,"y":[true,"z"]}`))
	must(t, s.Settings().Set(ctx(), "b", `"text"`))
	v, err := s.Settings().Get(ctx(), "a")
	must(t, err)
	jsonEqual(t, v, `{"x":1,"y":[true,"z"]}`)

	must(t, s.Settings().Set(ctx(), "a", `2`)) // overwrite
	v, err = s.Settings().Get(ctx(), "a")
	must(t, err)
	jsonEqual(t, v, `2`)

	all, err := s.Settings().All(ctx())
	must(t, err)
	if len(all) != 2 {
		t.Fatalf("All: %d entries, want 2", len(all))
	}
	jsonEqual(t, all["b"], `"text"`)
}

func testUsers(t *testing.T, s db.Store) {
	u := newUser("Alice", domain.RoleOwner)
	u.MaxContentRating = "PG-13"
	must(t, s.Users().Create(ctx(), u))

	got, err := s.Users().Get(ctx(), u.ID)
	must(t, err)
	if got.Username != "Alice" || got.Role != domain.RoleOwner || got.MaxContentRating != "PG-13" ||
		got.Disabled || !got.CreatedAt.Equal(u.CreatedAt) || got.LastLoginAt != nil {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	jsonEqual(t, got.Prefs, `{}`)

	child := newUser("kid", domain.RoleChild)
	child.Disabled = true
	must(t, s.Users().Create(ctx(), child))
	got, err = s.Users().Get(ctx(), child.ID)
	must(t, err)
	if !got.Disabled || got.MaxContentRating != "" {
		t.Fatalf("child mismatch: %+v", got)
	}

	n, err := s.Users().Count(ctx())
	must(t, err)
	if n != 2 {
		t.Fatalf("Count = %d, want 2", n)
	}
	n, err = s.Users().CountByRole(ctx(), domain.RoleOwner)
	must(t, err)
	if n != 1 {
		t.Fatalf("CountByRole(owner) = %d, want 1", n)
	}

	list, err := s.Users().List(ctx())
	must(t, err)
	if len(list) != 2 || list[0].Username != "Alice" || list[1].Username != "kid" {
		t.Fatalf("List order wrong: %v, %v", list[0].Username, list[1].Username)
	}

	at := db.Now()
	must(t, s.Users().SetLastLogin(ctx(), u.ID, at))
	must(t, s.Users().SetPasswordHash(ctx(), u.ID, "new-hash"))
	got, err = s.Users().Get(ctx(), u.ID)
	must(t, err)
	if got.LastLoginAt == nil || !got.LastLoginAt.Equal(at) || got.PasswordHash != "new-hash" {
		t.Fatalf("updates not stored: %+v", got)
	}
	wantErr(t, s.Users().SetPasswordHash(ctx(), db.NewID(), "x"), db.ErrNotFound)
}

func testUsernameCaseInsensitive(t *testing.T, s db.Store) {
	must(t, s.Users().Create(ctx(), newUser("Alice", domain.RoleOwner)))
	wantErr(t, s.Users().Create(ctx(), newUser("alice", domain.RoleUser)), db.ErrConflict)
	wantErr(t, s.Users().Create(ctx(), newUser(" ALICE ", domain.RoleUser)), db.ErrConflict)
	got, err := s.Users().GetByUsername(ctx(), "aLiCe")
	must(t, err)
	if got.Username != "Alice" {
		t.Fatalf("lookup returned %q", got.Username)
	}
	_, err = s.Users().GetByUsername(ctx(), "nobody")
	wantErr(t, err, db.ErrNotFound)
}

func newDevice(userID, clientID string) *domain.Device {
	now := db.Now()
	return &domain.Device{
		ID: db.NewID(), UserID: userID, ClientDeviceID: clientID, Name: "Browser",
		Client: "Muncher Web", ClientVersion: "0.1", Platform: "web",
		CreatedAt: now, LastSeenAt: now, LastIP: "192.0.2.1",
	}
}

func testDevices(t *testing.T, s db.Store) {
	a := newUser("a", domain.RoleUser)
	b := newUser("b", domain.RoleUser)
	must(t, s.Users().Create(ctx(), a))
	must(t, s.Users().Create(ctx(), b))

	d := newDevice(a.ID, "client-1")
	must(t, s.Devices().Insert(ctx(), d))
	// Same client id for another user is allowed; twice for one user is not.
	must(t, s.Devices().Insert(ctx(), newDevice(b.ID, "client-1")))
	wantErr(t, s.Devices().Insert(ctx(), newDevice(a.ID, "client-1")), db.ErrConflict)

	got, err := s.Devices().GetByClientID(ctx(), a.ID, "client-1")
	must(t, err)
	if got.ID != d.ID || got.LastIP != "192.0.2.1" || !got.CreatedAt.Equal(d.CreatedAt) {
		t.Fatalf("device mismatch: %+v", got)
	}

	d.Name, d.LastIP, d.LastSeenAt = "Renamed", "198.51.100.7", d.LastSeenAt.Add(time.Minute)
	must(t, s.Devices().UpdateSeen(ctx(), d))
	got, err = s.Devices().Get(ctx(), d.ID)
	must(t, err)
	if got.Name != "Renamed" || got.LastIP != "198.51.100.7" || !got.LastSeenAt.Equal(d.LastSeenAt) {
		t.Fatalf("update not stored: %+v", got)
	}

	list, err := s.Devices().ListByUser(ctx(), a.ID)
	must(t, err)
	if len(list) != 1 {
		t.Fatalf("ListByUser = %d devices, want 1", len(list))
	}

	// A user cannot delete another user's device.
	wantErr(t, s.Devices().Delete(ctx(), d.ID, b.ID), db.ErrNotFound)
	must(t, s.Devices().Delete(ctx(), d.ID, a.ID))
	_, err = s.Devices().Get(ctx(), d.ID)
	wantErr(t, err, db.ErrNotFound)
}

func testTokens(t *testing.T, s db.Store) {
	u := newUser("u", domain.RoleUser)
	must(t, s.Users().Create(ctx(), u))
	d := newDevice(u.ID, "c")
	must(t, s.Devices().Insert(ctx(), d))

	exp := db.Now().Add(time.Hour)
	tok := &domain.Token{
		ID: db.NewID(), UserID: u.ID, DeviceID: d.ID, Kind: domain.TokenSession,
		Hash: "h1", CreatedAt: db.Now(), ExpiresAt: &exp,
	}
	must(t, s.Tokens().Insert(ctx(), tok))
	key := &domain.Token{
		ID: db.NewID(), UserID: u.ID, Kind: domain.TokenAPIKey, Name: "script",
		Hash: "h2", Scopes: `["read"]`, CreatedAt: db.Now(),
	}
	must(t, s.Tokens().Insert(ctx(), key))
	dup := *key
	dup.ID = db.NewID()
	wantErr(t, s.Tokens().Insert(ctx(), &dup), db.ErrConflict)

	got, err := s.Tokens().GetByHash(ctx(), "h1")
	must(t, err)
	if got.ID != tok.ID || got.DeviceID != d.ID || got.ExpiresAt == nil || !got.ExpiresAt.Equal(exp) ||
		got.RevokedAt != nil || got.LastUsedAt != nil || !got.Usable(db.Now()) {
		t.Fatalf("token mismatch: %+v", got)
	}
	jsonEqual(t, got.Scopes, `[]`)

	got, err = s.Tokens().GetByHash(ctx(), "h2")
	must(t, err)
	if got.DeviceID != "" || got.ExpiresAt != nil || got.Name != "script" {
		t.Fatalf("api key mismatch: %+v", got)
	}
	jsonEqual(t, got.Scopes, `["read"]`)

	at := db.Now()
	must(t, s.Tokens().Touch(ctx(), tok.ID, at))
	must(t, s.Tokens().Revoke(ctx(), tok.ID, at))
	wantErr(t, s.Tokens().Revoke(ctx(), tok.ID, at), db.ErrNotFound) // already revoked
	got, err = s.Tokens().GetByHash(ctx(), "h1")
	must(t, err)
	if got.LastUsedAt == nil || got.RevokedAt == nil || got.Usable(db.Now()) {
		t.Fatalf("touch/revoke not stored: %+v", got)
	}

	list, err := s.Tokens().ListByUser(ctx(), u.ID)
	must(t, err)
	if len(list) != 2 {
		t.Fatalf("ListByUser = %d, want 2", len(list))
	}

	_, err = s.Tokens().GetByHash(ctx(), "nope")
	wantErr(t, err, db.ErrNotFound)
}

func testDeleteDeviceCascades(t *testing.T, s db.Store) {
	u := newUser("u", domain.RoleUser)
	must(t, s.Users().Create(ctx(), u))
	d := newDevice(u.ID, "c")
	must(t, s.Devices().Insert(ctx(), d))
	must(t, s.Tokens().Insert(ctx(), &domain.Token{
		ID: db.NewID(), UserID: u.ID, DeviceID: d.ID, Kind: domain.TokenSession, Hash: "h", CreatedAt: db.Now(),
	}))
	must(t, s.Tokens().RevokeForDevice(ctx(), d.ID, db.Now()))
	got, err := s.Tokens().GetByHash(ctx(), "h")
	must(t, err)
	if got.RevokedAt == nil {
		t.Fatal("RevokeForDevice did not revoke")
	}
	must(t, s.Devices().Delete(ctx(), d.ID, u.ID))
	_, err = s.Tokens().GetByHash(ctx(), "h")
	wantErr(t, err, db.ErrNotFound)
}

func testActivity(t *testing.T, s db.Store) {
	u := newUser("u", domain.RoleUser)
	must(t, s.Users().Create(ctx(), u))
	base := db.Now()
	for i := range 5 {
		a := &domain.Activity{
			ID: db.NewID(), At: base.Add(time.Duration(i) * time.Second), Severity: "info",
			Kind: "test", Message: "m", Data: `{"i":` + string(rune('0'+i)) + `}`,
		}
		if i%2 == 0 {
			a.UserID = u.ID
		}
		must(t, s.Activity().Add(ctx(), a))
	}
	list, err := s.Activity().List(ctx(), 3)
	must(t, err)
	if len(list) != 3 {
		t.Fatalf("List(3) returned %d", len(list))
	}
	if !list[0].At.Equal(base.Add(4 * time.Second)) {
		t.Fatalf("newest first expected, got %v", list[0].At)
	}
	if list[0].UserID != u.ID || list[1].UserID != "" {
		t.Fatalf("user ids wrong: %q %q", list[0].UserID, list[1].UserID)
	}
	jsonEqual(t, list[0].Data, `{"i":4}`)
}

func testTxRollback(t *testing.T, s db.Store) {
	boom := errors.New("boom")
	err := s.InTx(ctx(), func(r db.Repos) error {
		if err := r.Users().Create(ctx(), newUser("ghost", domain.RoleUser)); err != nil {
			return err
		}
		if err := r.Settings().Set(ctx(), "k", `1`); err != nil {
			return err
		}
		return boom
	})
	wantErr(t, err, boom)
	_, err = s.Users().GetByUsername(ctx(), "ghost")
	wantErr(t, err, db.ErrNotFound)
	_, err = s.Settings().Get(ctx(), "k")
	wantErr(t, err, db.ErrNotFound)
}

func testTxCommit(t *testing.T, s db.Store) {
	u := newUser("real", domain.RoleOwner)
	must(t, s.InTx(ctx(), func(r db.Repos) error {
		if err := r.Users().Create(ctx(), u); err != nil {
			return err
		}
		// Reads inside the transaction see its own writes.
		n, err := r.Users().CountByRole(ctx(), domain.RoleOwner)
		if err != nil {
			return err
		}
		if n != 1 {
			t.Errorf("in-tx count = %d, want 1", n)
		}
		return r.Settings().Set(ctx(), "setup.completed", `true`)
	}))
	_, err := s.Users().Get(ctx(), u.ID)
	must(t, err)
	v, err := s.Settings().Get(ctx(), "setup.completed")
	must(t, err)
	jsonEqual(t, v, `true`)
}

func testUnknownIDs(t *testing.T, s db.Store) {
	// Malformed and unknown ids behave the same on both backends: not found.
	for _, id := range []string{db.NewID(), "not-a-uuid", ""} {
		_, err := s.Users().Get(ctx(), id)
		wantErr(t, err, db.ErrNotFound)
		_, err = s.Devices().Get(ctx(), id)
		wantErr(t, err, db.ErrNotFound)
	}
	list, err := s.Devices().ListByUser(ctx(), "not-a-uuid")
	must(t, err)
	if len(list) != 0 {
		t.Fatal("expected no devices")
	}
}
