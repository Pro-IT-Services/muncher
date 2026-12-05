package storetest

import (
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// testChannels: outgoing notification channels, per-person choices, and who
// is playing now.
func testChannels(t *testing.T, s db.Store) {
	alice := newUser("alice", domain.RoleUser)
	bob := newUser("bob", domain.RoleUser)
	must(t, s.Users().Create(ctx(), alice))
	must(t, s.Users().Create(ctx(), bob))
	ch := s.Channels()

	if list, err := ch.List(ctx()); err != nil || len(list) != 0 {
		t.Fatalf("empty list: %v %v", list, err)
	}
	c := &domain.NotifyChannel{Kind: domain.ChannelNtfy, Name: "ntfy", Enabled: true, Config: `{"url":"https://ntfy.example"}`,
		SecretEnc: "enc", AllowLocal: true, Events: `["server.problem"]`}
	must(t, ch.Insert(ctx(), c))
	got, err := ch.Get(ctx(), c.ID)
	must(t, err)
	if got.Name != "ntfy" || got.SecretEnc != "enc" || !got.AllowLocal || !got.Enabled || got.Events != `["server.problem"]` || got.LastAt != nil {
		t.Fatalf("channel: %+v", got)
	}
	jsonEqual(t, got.Config, `{"url":"https://ntfy.example"}`)
	got.Name, got.Enabled, got.AllowLocal, got.SecretEnc = "ntfy 2", false, false, ""
	must(t, ch.Update(ctx(), got))
	back, err := ch.Get(ctx(), c.ID)
	must(t, err)
	if back.Name != "ntfy 2" || back.Enabled || back.AllowLocal || back.SecretEnc != "" {
		t.Fatalf("after update: %+v", back)
	}
	at := time.Now().UTC().Truncate(time.Millisecond)
	must(t, ch.SetStatus(ctx(), c.ID, "ok", at))
	back, _ = ch.Get(ctx(), c.ID)
	if back.LastStatus != "ok" || back.LastAt == nil || !back.LastAt.Equal(at) {
		t.Fatalf("status: %+v", back)
	}
	other := *got
	other.ID = db.NewID()
	wantErr(t, ch.Update(ctx(), &other), db.ErrNotFound)
	_, err = ch.Get(ctx(), db.NewID())
	wantErr(t, err, db.ErrNotFound)
	_, err = ch.Get(ctx(), "not-an-id")
	wantErr(t, err, db.ErrNotFound)
	unknown := &domain.NotifyChannel{Kind: "carrier-pigeon", Name: "x", Config: "{}", Events: "[]"}
	if err := ch.Insert(ctx(), unknown); err == nil {
		t.Fatal("an unknown kind was stored")
	}

	// Choices.
	_, err = ch.Prefs(ctx(), alice.ID)
	wantErr(t, err, db.ErrNotFound)
	must(t, ch.SavePrefs(ctx(), &domain.NotifyPrefs{UserID: alice.ID, Email: "a@example.com", NtfyTopic: "alice", Routes: `{"library.new":["x"]}`}))
	must(t, ch.SavePrefs(ctx(), &domain.NotifyPrefs{UserID: alice.ID, Email: "a2@example.com", NtfyTopic: "alice", Routes: `{}`}))
	p, err := ch.Prefs(ctx(), alice.ID)
	must(t, err)
	if p.Email != "a2@example.com" || p.NtfyTopic != "alice" {
		t.Fatalf("prefs: %+v", p)
	}
	jsonEqual(t, p.Routes, `{}`)
	if p.EmailVerified || p.VerifyHash != "" || p.VerifyAttempts != 0 {
		t.Fatalf("verification state from nowhere: %+v", p)
	}
	exp := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Millisecond)
	must(t, ch.SavePrefs(ctx(), &domain.NotifyPrefs{UserID: alice.ID, Email: "a2@example.com", Routes: `{}`, EmailVerified: true,
		VerifyHash: "h", VerifyExpires: exp, VerifyAttempts: 2, VerifySent: `[1,2]`}))
	p, err = ch.Prefs(ctx(), alice.ID)
	must(t, err)
	if !p.EmailVerified || p.VerifyHash != "h" || !p.VerifyExpires.Equal(exp) || p.VerifyAttempts != 2 || p.VerifySent != `[1,2]` {
		t.Fatalf("verification state: %+v", p)
	}
	if _, err := ch.Prefs(ctx(), bob.ID); err == nil {
		t.Fatal("bob has choices he never made")
	}

	// Removing a person removes their choices.
	must(t, s.Users().Delete(ctx(), alice.ID))
	_, err = ch.Prefs(ctx(), alice.ID)
	wantErr(t, err, db.ErrNotFound)

	must(t, ch.Delete(ctx(), c.ID))
	wantErr(t, ch.Delete(ctx(), c.ID), db.ErrNotFound)

	// Who is playing: progress reported recently, and a play never closed.
	hour := time.Now().Add(-time.Hour)
	if ids, err := ch.PlayingSince(ctx(), hour, hour); err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("playing, nobody: %v %v", ids, err)
	}
	lib := newLibrary(t, s, domain.LibraryMovies, "/movies")
	it := insertTitled(t, s, lib, domain.ItemMovie, "movie:y:2021", "Y", "", "")
	v, _ := addFile(t, s, lib, it, "/movies/y.mkv", "h2")
	open := &domain.Play{UserID: bob.ID, ItemID: it.ID, VersionID: v.ID, Method: "direct", Client: "x"}
	must(t, s.Playback().StartPlay(ctx(), open))
	// An open play without progress is not "watching now".
	if ids, _ := ch.PlayingSince(ctx(), hour, hour); len(ids) != 0 {
		t.Fatalf("an open play with no progress counts: %v", ids)
	}
	last := db.Now()
	must(t, s.UserData().Upsert(ctx(), &domain.UserItemData{UserID: bob.ID, ItemID: it.ID, PositionMs: 5000, LastPlayedAt: &last, UpdatedAt: last}))
	if ids, _ := ch.PlayingSince(ctx(), hour, hour); len(ids) != 1 || ids[0] != bob.ID {
		t.Fatalf("playing, bob: %v", ids)
	}
	if ids, _ := ch.PlayingSince(ctx(), time.Now().Add(time.Hour), hour); len(ids) != 0 {
		t.Fatalf("progress before the window counts: %v", ids)
	}
	if ids, _ := ch.PlayingSince(ctx(), hour, time.Now().Add(time.Hour)); len(ids) != 0 {
		t.Fatalf("a play that started before the open window counts: %v", ids)
	}
	end := int64(1000)
	must(t, s.Playback().StopPlay(ctx(), open.ID, bob.ID, db.Now(), &end, "x"))
	if ids, _ := ch.PlayingSince(ctx(), hour, hour); len(ids) != 0 {
		t.Fatalf("a finished play counts: %v", ids)
	}
}
