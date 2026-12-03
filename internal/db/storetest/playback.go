package storetest

import (
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

func testPlayback(t *testing.T, s db.Store) {
	lib := newLibrary(t, s, domain.LibraryShows, "/tv")
	it := insertTitled(t, s, lib, domain.ItemMovie, "movie:x:2020", "X", "", "")
	v, f := addFile(t, s, lib, it, "/tv/x.mkv", "h1")
	pb := s.Playback()

	// Markers: one per kind; detected ones never replace manual ones.
	must(t, pb.SetMarker(ctx(), &domain.Marker{VersionID: v.ID, Kind: domain.MarkerIntro, StartMs: 1000, EndMs: 60000, Source: domain.MarkerDetected}))
	must(t, pb.SetMarker(ctx(), &domain.Marker{VersionID: v.ID, Kind: domain.MarkerCredits, StartMs: 2_500_000, EndMs: 2_600_000, Source: domain.MarkerFromChapter}))
	must(t, pb.SetMarker(ctx(), &domain.Marker{VersionID: v.ID, Kind: domain.MarkerIntro, StartMs: 2000, EndMs: 62000, Source: domain.MarkerManual}))
	must(t, pb.SetMarker(ctx(), &domain.Marker{VersionID: v.ID, Kind: domain.MarkerIntro, StartMs: 5, EndMs: 6, Source: domain.MarkerDetected}))
	ms, err := pb.Markers(ctx(), v.ID)
	must(t, err)
	if len(ms) != 2 || ms[0].Kind != domain.MarkerIntro || ms[0].Source != domain.MarkerManual || ms[0].StartMs != 2000 {
		t.Fatalf("markers: %+v %+v", ms[0], ms)
	}
	must(t, pb.DeleteMarkers(ctx(), v.ID, domain.MarkerFromChapter))
	must(t, pb.DeleteMarker(ctx(), v.ID, domain.MarkerIntro))
	if ms, _ = pb.Markers(ctx(), v.ID); len(ms) != 0 {
		t.Fatalf("after delete: %+v", ms)
	}
	// Confidence and detail are kept; markers without one count as sure.
	must(t, pb.SetMarker(ctx(), &domain.Marker{VersionID: v.ID, Kind: domain.MarkerCredits, StartMs: 10, EndMs: 20,
		Source: domain.MarkerDetected, Confidence: 0.75, Detail: "season"}))
	must(t, pb.SetMarker(ctx(), &domain.Marker{VersionID: v.ID, Kind: domain.MarkerRecap, StartMs: 0, EndMs: 5, Source: domain.MarkerFromChapter}))
	ms, err = pb.Markers(ctx(), v.ID)
	must(t, err)
	if len(ms) != 2 || ms[1].Confidence != 0.75 || ms[1].Detail != "season" || ms[0].Confidence != 1 {
		t.Fatalf("confidence: %+v %+v", ms[0], ms[1])
	}
	must(t, pb.DeleteMarker(ctx(), v.ID, domain.MarkerCredits))
	must(t, pb.DeleteMarker(ctx(), v.ID, domain.MarkerRecap))

	// Segment analyses: one per version, replaced.
	_, err = pb.SegmentAnalysis(ctx(), v.ID)
	wantErr(t, err, db.ErrNotFound)
	must(t, pb.SetSegmentAnalysis(ctx(), &domain.SegmentAnalysis{VersionID: v.ID, Signature: "a", Partners: 1, Result: "none"}))
	must(t, pb.SetSegmentAnalysis(ctx(), &domain.SegmentAnalysis{VersionID: v.ID, Signature: "b", Partners: 3, Result: "intro"}))
	an, err := pb.SegmentAnalysis(ctx(), v.ID)
	must(t, err)
	if an.Signature != "b" || an.Partners != 3 || an.Result != "intro" || an.AnalysedAt.IsZero() {
		t.Fatalf("analysis: %+v", an)
	}
	if n, err := pb.CountSegmentAnalyses(ctx()); err != nil || n != 1 {
		t.Fatalf("count: %d %v", n, err)
	}

	// Trickplay: versions of available items without thumbnails.
	dur := int64(3_600_000)
	v.DurationMs = &dur
	must(t, s.Media().UpdateVersionMedia(ctx(), v))
	must(t, s.Items().RefreshAvailability(ctx(), lib.ID))
	ids, err := pb.VersionsWithoutTrickplay(ctx(), 10)
	must(t, err)
	if len(ids) != 1 || ids[0] != v.ID {
		t.Fatalf("without trickplay: %v", ids)
	}
	tp := &domain.Trickplay{VersionID: v.ID, Width: 320, Height: 180, IntervalMs: 10000, TileCols: 10, TileRows: 10, ThumbCount: 360, FileID: f.ID}
	must(t, pb.SetTrickplay(ctx(), tp))
	tp.ThumbCount = 361
	must(t, pb.SetTrickplay(ctx(), tp))
	got, err := pb.Trickplay(ctx(), v.ID)
	must(t, err)
	if len(got) != 1 || got[0].ThumbCount != 361 || got[0].FileID != f.ID {
		t.Fatalf("trickplay: %+v", got)
	}
	if ids, _ = pb.VersionsWithoutTrickplay(ctx(), 10); len(ids) != 0 {
		t.Fatalf("still listed: %v", ids)
	}
	must(t, pb.DeleteTrickplay(ctx(), v.ID))

	// Play history.
	u := newUser("viewer", domain.RoleUser)
	must(t, s.Users().Create(ctx(), u))
	p := &domain.Play{UserID: u.ID, ItemID: it.ID, VersionID: v.ID, Method: "transcode",
		TranscodeReasons: `["video_codec","container"]`, Backend: "nvenc", Client: "Muncher Web", IP: "192.0.2.1", StartPositionMs: 5000}
	must(t, pb.StartPlay(ctx(), p))
	end := int64(900_000)
	at := db.Now().Add(time.Minute)
	must(t, pb.StopPlay(ctx(), p.ID, db.NewID(), at, &end, "x")) // someone else's play: ignored
	must(t, pb.StopPlay(ctx(), p.ID, u.ID, at, &end, "software"))
	must(t, pb.StopPlay(ctx(), p.ID, u.ID, at.Add(time.Hour), nil, "x")) // only the first stop counts
	plays, err := pb.RecentPlays(ctx(), 10)
	must(t, err)
	if len(plays) != 1 || plays[0].StoppedAt == nil || !plays[0].StoppedAt.Equal(at) || *plays[0].EndPositionMs != end ||
		plays[0].Backend != "software" || plays[0].VersionID != v.ID || plays[0].DeviceID != "" {
		t.Fatalf("plays: %+v", plays[0])
	}
	jsonEqual(t, plays[0].TranscodeReasons, `["video_codec","container"]`)

	// Unknown ids are harmless.
	if ms, err := pb.Markers(ctx(), "nope"); err != nil || len(ms) != 0 {
		t.Fatalf("unknown version: %v %v", ms, err)
	}
}
