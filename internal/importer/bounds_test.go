package importer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/jobs"
)

// writeEntries answers a list page of n entries, each entry(i).
func writeEntries(w http.ResponseWriter, total, n int, entry func(int) string) {
	w.Write([]byte(fmt.Sprintf(`{"TotalRecordCount":%d,"Items":[`, total)))
	for i := range n {
		if i > 0 {
			w.Write([]byte(","))
		}
		w.Write([]byte(entry(i)))
	}
	w.Write([]byte("]}"))
}

// A page full of entries without ids ({}, {}, …) ends the run at once
// instead of being decoded whole and paged through.
func TestPageOfEmptyEntries(t *testing.T) {
	e := newEnv(t, false)
	f := newFake(t, domain.ImportJellyfin, testKey)
	f.users = []map[string]any{{"Id": "u1", "Name": "ann"}}
	var asked atomic.Int32
	f.handle = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/Items" {
			return false
		}
		asked.Add(1)
		writeEntries(w, 1_000_000, 20_000, func(int) string { return "{}" })
		return true
	}
	run, err := e.svc.Preview(bg, e.owner.ID, Request{Source: domain.ImportJellyfin, Address: f.srv.URL, APIKey: testKey})
	must(t, err)
	run = e.wait(run.ID, domain.ImportPreviewing)
	if run.State != domain.ImportFailed || !strings.Contains(run.Error, "without valid ids") {
		t.Fatalf("run: %+v", run)
	}
	if n := asked.Load(); n != 1 {
		t.Fatalf("pages asked for: %d", n)
	}
}

// A page is read one entry at a time: no more than asked for, each counted
// against the run's budget as it is read.
func TestPageStopsAtLimit(t *testing.T) {
	f := newFake(t, domain.ImportJellyfin, testKey)
	f.handle = func(w http.ResponseWriter, r *http.Request) bool {
		writeEntries(w, 10, 10, func(i int) string { return fmt.Sprintf(`{"Id":"a%d","Type":"Movie"}`, i) })
		return true
	}
	s := &mediaBrowser{kind: domain.ImportJellyfin, base: f.srv.URL, key: testKey, client: f.srv.Client()}
	snap := newSnapshot()
	var got []string
	keep := func(it mbItem) error { got = append(got, it.ID); return nil }
	n, _, err := s.page(bg, snap, "/Items", url.Values{}, 3, keep)
	if err != nil || n != 3 || len(got) != 3 || snap.rows != 3 {
		t.Fatalf("limit: %d %v %v rows %d", n, got, err, snap.rows)
	}
	defer func(n int) { maxItems = n }(maxItems)
	maxItems = 5
	snap, got = newSnapshot(), nil
	if _, _, err := s.page(bg, snap, "/Items", url.Values{}, PageSize, keep); !errors.Is(err, ErrTooMany) || len(got) != 5 {
		t.Fatalf("budget: %v, %d read", err, len(got))
	}
}

// All the text a run keeps is bounded too.
func TestTextBudget(t *testing.T) {
	old := maxSnapText
	t.Cleanup(func() { maxSnapText = old })
	maxSnapText = 10
	e := newEnv(t, false)
	f := newFake(t, domain.ImportEmby, testKey)
	mediaFixture(f)
	run, err := e.svc.Preview(bg, e.owner.ID, Request{Source: domain.ImportEmby, Address: f.srv.URL, APIKey: testKey})
	must(t, err)
	if run = e.wait(run.ID, domain.ImportPreviewing); run.State != domain.ImportFailed || !strings.Contains(run.Error, "256 MiB") {
		t.Fatalf("%+v", run)
	}
}

// alterPlex changes a made-up Plex file.
func alterPlex(t *testing.T, path string, stmts ...string) {
	t.Helper()
	d, err := sql.Open("sqlite", path)
	must(t, err)
	defer d.Close()
	for _, q := range stmts {
		if _, err := d.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func fetchPlex(path string) (*Snapshot, error) {
	return (&plex{path: path}).Fetch(bg, func(float64) {})
}

// A file whose read tables are views (which could compute endless or huge
// rows), have computed columns or indexes on expressions, or that lacks a
// required table, is refused before it is read.
func TestPlexSchemaRefused(t *testing.T) {
	for _, c := range []struct {
		name  string
		stmts []string
	}{
		{"view", []string{`DROP TABLE accounts`, `CREATE VIEW accounts AS WITH RECURSIVE n(i) AS
			(SELECT 1 UNION ALL SELECT i + 1 FROM n) SELECT i AS id, printf('%.*c', 1000000, 'x') AS name FROM n`}},
		{"generated column", []string{`DROP TABLE tags`, `CREATE TABLE tags (id INTEGER PRIMARY KEY, metadata_item_id INTEGER,
			tag VARCHAR(255), tag_type INTEGER, big TEXT GENERATED ALWAYS AS (printf('%.*c', 1000, 'x')) VIRTUAL)`}},
		{"expression index", []string{`CREATE INDEX capped_titles ON metadata_items (substr(title, 1, 400))`}},
		{"missing watch state", []string{`DROP TABLE metadata_item_settings`}},
		{"missing titles", []string{`DROP TABLE metadata_items`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := makePlexDB(t)
			alterPlex(t, path, c.stmts...)
			if _, err := fetchPlex(path); !errors.Is(err, errPlexSchema) {
				t.Fatalf("%v", err)
			}
		})
	}
}

// Long values are cut in SQL; a value past SQLite's lowered length limit
// fails the run instead of being read into memory.
func TestPlexLongValues(t *testing.T) {
	path := makePlexDB(t)
	alterPlex(t, path, `UPDATE metadata_items SET title = printf('%.*c', 100000, 'x') WHERE id = 13`,
		`UPDATE accounts SET name = printf('%.*c', 100000, 'y') WHERE id = 1`)
	snap, err := fetchPlex(path)
	must(t, err)
	if it := snap.Items["13"]; it == nil || len([]rune(it.Title)) > maxText {
		t.Fatalf("long title: %+v", it)
	}
	for _, u := range snap.Users {
		if len([]rune(u.Name)) > maxText {
			t.Fatalf("long name: %d", len(u.Name))
		}
	}

	path = makePlexDB(t)
	alterPlex(t, path, fmt.Sprintf(`UPDATE metadata_items SET title = printf('%%.*c', %d, 'x') WHERE id = 13`, 2*plexMaxValue))
	if _, err := fetchPlex(path); err == nil || !strings.Contains(err.Error(), "too big") {
		t.Fatalf("a value past the limit: %v", err)
	}
}

// Playlists count against the run's budget, empty ones too.
func TestPlexPlaylistsCounted(t *testing.T) {
	path := makePlexDB(t)
	alterPlex(t, path, fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1000 UNION ALL SELECT i + 1 FROM n WHERE i < 2499)
		INSERT INTO metadata_items (id, metadata_type, title) SELECT i, %d, 'p' FROM n`, plexPlaylist))
	snap, err := fetchPlex(path)
	must(t, err)
	if snap.Ownerless != 1 || len(snap.Playlists["1"]) != 2 {
		t.Fatalf("ownerless %d, the owner's %+v", snap.Ownerless, snap.Playlists["1"])
	}
	defer func(n int) { maxItems = n }(maxItems)
	maxItems = 1000
	if _, err := fetchPlex(path); !errors.Is(err, ErrTooMany) {
		t.Fatalf("over the budget: %v", err)
	}
	if _, err := fetchPlex(makePlexDB(t)); err != nil {
		t.Fatalf("the file without them: %v", err)
	}
}

// makeLargePlex writes a Plex file of a household of 4 people: titles
// films, each with 4 ids on other sites and a file, of which each person
// watched watched.
func makeLargePlex(t *testing.T, titles, watched int) string {
	t.Helper()
	registerCollations()
	path := filepath.Join(t.TempDir(), "large.db")
	alterPlex(t, path, plexSchema,
		`INSERT INTO accounts (id, name) VALUES (1, 'plexadmin'), (2, 'Ann'), (3, 'Bob'), (4, 'Cat')`,
		fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d)
			INSERT INTO metadata_items (id, metadata_type, guid, title, year) SELECT i, %d, 'plex://movie/' || i, 'Film ' || i, 2000 FROM n`,
			titles, plexMovie),
		fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d),
			k(k) AS (VALUES (0), (1), (2), (3))
			INSERT INTO tags (id, tag, tag_type) SELECT i * 4 + k, CASE k WHEN 0 THEN 'tmdb://' WHEN 1 THEN 'imdb://tt'
				WHEN 2 THEN 'tvdb://' ELSE 'mbid://' END || i, %d FROM n, k`, titles, plexGUIDTag),
		`INSERT INTO taggings (metadata_item_id, tag_id) SELECT id / 4, id FROM tags`,
		`INSERT INTO media_items (id, metadata_item_id) SELECT id, id FROM metadata_items`,
		`INSERT INTO media_parts (media_item_id, file) SELECT id, '/data/movies/Film ' || id || '.mkv' FROM media_items`,
		fmt.Sprintf(`INSERT INTO metadata_item_settings (account_id, guid, view_count, last_viewed_at)
			SELECT a.id, m.guid, 1, 1700000000 FROM accounts a, metadata_items m WHERE (m.id + a.id * 97) %% %d < %d`,
			titles, watched),
	)
	return path
}

// The run's limit counts titles and watch records, not each title's ids
// and files: a large household fits. Scaled down 40 times (and the limit
// with it), this is 4 people who watched 40,000 titles each out of 50,000,
// each title with 4 ids and a file.
func TestPlexLargeHousehold(t *testing.T) {
	defer func(n int) { maxItems = n }(maxItems)
	maxItems = MaxItems / 40
	snap, err := fetchPlex(makeLargePlex(t, 1250, 1000))
	must(t, err)
	if len(snap.Items) != 1250 || len(snap.States["2"]) != 1000 || len(snap.Items["7"].IDs) < 2 || len(snap.Items["7"].Paths) != 1 {
		t.Fatalf("items %d, ann's states %d, ids %v, paths %v", len(snap.Items), len(snap.States["2"]),
			snap.Items["7"].IDs, snap.Items["7"].Paths)
	}
	// More watch records than the limit still end the run.
	if _, err := fetchPlex(makeLargePlex(t, 3200, 3200)); !errors.Is(err, ErrTooMany) {
		t.Fatalf("over the limit: %v", err)
	}
}

// The raw guids and titles held while reading count against the text
// budget, beside the titles made from them.
func TestPlexRawText(t *testing.T) {
	base, err := fetchPlex(makePlexDB(t))
	must(t, err)
	path := makePlexDB(t)
	long := "plex://movie/" + strings.Repeat("x", 400)
	alterPlex(t, path, `UPDATE metadata_items SET title = printf('%.*c', 400, 'x'), guid = '`+long+`' WHERE id = 13`,
		`UPDATE metadata_item_settings SET guid = '`+long+`' WHERE guid = 'plex://movie/twins'`)
	snap, err := fetchPlex(path)
	must(t, err)
	// Raw title +395, its cleaned title +195, the guid read with the title
	// and with the watch state +395 each.
	if d := snap.bytes - base.bytes; d < 395+195+395+395 {
		t.Fatalf("text counted: %d more", d)
	}
}

// Only the titles and the watch state are required: without the other
// tables, the people are the accounts the watch state names, and there are
// no ids, files or playlists.
func TestPlexOptionalTables(t *testing.T) {
	path := makePlexDB(t)
	alterPlex(t, path, `DROP TABLE accounts`, `DROP TABLE library_sections`, `DROP TABLE tags`, `DROP TABLE taggings`,
		`DROP TABLE media_items`, `DROP TABLE media_parts`, `DROP TABLE metadata_item_accounts`, `DROP TABLE play_queue_generators`)
	snap, err := fetchPlex(path)
	must(t, err)
	names := map[string]string{}
	for _, u := range snap.Users {
		names[u.ID] = u.Name
	}
	if snap.SourceKey != "plex" || len(names) != 3 || names["2"] != "Plex account 2" || names["99"] == "" {
		t.Fatalf("source %q, people %v", snap.SourceKey, names)
	}
	if len(snap.States["2"]) == 0 || len(snap.Playlists) != 0 || len(snap.Items["10"].IDs) != 0 || len(snap.Items["11"].Paths) != 0 {
		t.Fatalf("states %d, playlists %v, heat %+v, alien %+v", len(snap.States["2"]), snap.Playlists, snap.Items["10"], snap.Items["11"])
	}
}

// Without owner rows every playlist is the server owner's (account 1).
func TestPlexPlaylistsWithoutOwnerRows(t *testing.T) {
	path := makePlexDB(t)
	alterPlex(t, path, `DROP TABLE metadata_item_accounts`)
	snap, err := fetchPlex(path)
	must(t, err)
	if snap.Ownerless != 0 || len(snap.Playlists["1"]) != 4 || len(snap.Playlists["2"]) != 0 {
		t.Fatalf("ownerless %d, playlists %+v", snap.Ownerless, snap.Playlists)
	}
}

// noJobIDs is a store that cannot store a run's job id.
type noJobIDs struct{ db.Store }

func (s noJobIDs) Imports() db.ImportRepo { return noJobIDRepo{s.Store.Imports()} }

type noJobIDRepo struct{ db.ImportRepo }

func (noJobIDRepo) SetJob(context.Context, string, string) error {
	return errors.New("the disk is full")
}

// A run whose job id could not be stored does not stay busy without a job
// (which, after a while, would let a second import start beside it): its
// job is stopped and the run fails.
func TestJobIDNotStored(t *testing.T) {
	e := newEnv(t, false)
	f := newFake(t, domain.ImportJellyfin, testKey)
	mediaFixture(f)
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	f.handle = func(w http.ResponseWriter, r *http.Request) bool {
		select {
		case <-block:
		case <-r.Context().Done():
		}
		return false
	}
	e.svc.Store = noJobIDs{e.store}
	if _, err := e.svc.Preview(bg, e.owner.ID, Request{Source: domain.ImportJellyfin, Address: f.srv.URL, APIKey: testKey}); err == nil {
		t.Fatal("no error")
	}
	runs, err := e.store.Imports().ListRuns(bg, 10)
	must(t, err)
	if len(runs) != 1 {
		t.Fatalf("runs: %+v", runs)
	}
	run := e.wait(runs[0].ID, domain.ImportPreviewing)
	if run.State != domain.ImportFailed {
		t.Fatalf("run: %+v", run)
	}
	jobsList, err := e.store.Jobs().List(bg, 10)
	must(t, err)
	if len(jobsList) != 1 {
		t.Fatalf("jobs: %+v", jobsList)
	}
	if j := e.waitJob(jobsList[0].ID); j.State != domain.JobCancelled && j.State != domain.JobFailed {
		t.Fatalf("job: %+v", j)
	}
	e.svc.mu.Lock()
	held := len(e.svc.keys)
	e.svc.mu.Unlock()
	if held != 0 {
		t.Fatal("the key is still held")
	}
}

// Shares on other computers and devices are refused on Windows.
func TestNetworkPath(t *testing.T) {
	for p, want := range map[string]bool{
		`\\host\share\library.db`:          true,
		`\\?\UNC\host\share\library.db`:    true,
		`\\.\PhysicalDrive0`:               true,
		`//host/share/library.db`:          true,
		`\/host/share/library.db`:          true,
		`/\host\share\library.db`:          true,
		`C:\Plex\library.db`:               false,
		`/home/plex/library.db`:            false,
		`\\?\C:\Plex\library.db`:           true, // long form: refused too
		`C:/Users/plex/AppData/library.db`: false,
	} {
		if networkPath(p) != want {
			t.Errorf("%s: %v", p, !want)
		}
	}
}

// The file opened by its path again must be the one checked, unchanged.
func TestSameFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	must(t, os.WriteFile(path, []byte("one"), 0o600))
	fh, err := os.Open(path)
	must(t, err)
	defer fh.Close()
	must(t, sameFile(fh, path))
	other := path + ".new"
	must(t, os.WriteFile(other, []byte("two"), 0o600))
	if err := os.Rename(other, path); err == nil {
		if err := sameFile(fh, path); !errors.Is(err, ErrPlexFile) {
			t.Fatalf("replaced: %v", err)
		}
	}
	must(t, os.Remove(path))
	if err := sameFile(fh, path); !errors.Is(err, ErrPlexFile) {
		t.Fatalf("removed: %v", err)
	}
}

// One import runs at a time: while one previews, another preview and an
// apply are refused.
func TestOneRunAtATime(t *testing.T) {
	e := newEnv(t, false)
	f := newFake(t, domain.ImportJellyfin, testKey)
	mediaFixture(f)
	var blocking atomic.Bool
	block := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(block) }) }
	t.Cleanup(release)
	f.handle = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/Users" && blocking.Load() {
			<-block
		}
		return false
	}
	req := Request{Source: domain.ImportJellyfin, Address: f.srv.URL, APIKey: testKey}
	done, _ := e.preview(req)

	blocking.Store(true)
	busy, err := e.svc.Preview(bg, e.owner.ID, req)
	must(t, err)
	if _, err := e.svc.Preview(bg, e.owner.ID, req); !errors.Is(err, ErrAnotherRunning) {
		t.Fatalf("second preview: %v", err)
	}
	if _, err := e.svc.Apply(bg, e.owner.ID, done.ID, testKey, map[string]string{"u-ann": e.ann.ID}); !errors.Is(err, ErrAnotherRunning) {
		t.Fatalf("apply meanwhile: %v", err)
	}
	blocking.Store(false)
	release()
	if run := e.wait(busy.ID, domain.ImportPreviewing); run.State != domain.ImportPreviewed {
		t.Fatalf("the first: %+v", run)
	}
	e.apply(done.ID, testKey, map[string]string{"u-ann": e.ann.ID})
}

// What a source says is bounded: play counts (no wrap on either
// database), positions past a title's end or of absurd length, and
// last-played times in the future, which would win every later merge.
func TestSourceBounds(t *testing.T) {
	for _, postgres := range []bool{false, true} {
		name := "sqlite"
		if postgres {
			name = "postgres"
		}
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, postgres)
			f := newFake(t, domain.ImportJellyfin, testKey)
			f.users = []map[string]any{{"Id": "u-ann", "Name": "Ann"}}
			f.items["u-ann"] = []mbItem{
				{ID: "m-heat", Name: "Heat", Type: "Movie", ProductionYear: 1995, ProviderIDs: map[string]string{"Tmdb": "949"},
					UserData: &mbUserData{Played: true, PlayCount: 3_000_000_000, LastPlayedDate: "9999-01-01T00:00:00Z"}},
				{ID: "m-alien", Name: "Alien", Type: "Movie", ProductionYear: 1979, Path: "/data/movies/Alien/Alien.mkv",
					UserData: &mbUserData{PlaybackPositionTicks: (alienRuntime + 60_000) * 10_000, LastPlayedDate: "2024-03-01T10:00:00Z"}},
				{ID: "m-arrival", Name: "Arrival", Type: "Movie", ProductionYear: 2016,
					UserData: &mbUserData{PlaybackPositionTicks: 1 << 62, LastPlayedDate: "2024-03-01T10:00:00Z"}},
			}
			run, _ := e.preview(Request{Source: domain.ImportJellyfin, Address: f.srv.URL, APIKey: testKey, Rewrites: rewrites})
			e.apply(run.ID, testKey, map[string]string{"u-ann": e.ann.ID})
			if d := e.data(e.ann, "heat"); !d.Played || d.PlayCount != maxPlayCount || d.LastPlayedAt != nil {
				t.Fatalf("heat: %+v", d)
			}
			for _, n := range []string{"alien", "arrival"} {
				if d := e.data(e.ann, n); d.PositionMs != 0 || d.LastPlayedAt == nil {
					t.Fatalf("%s: %+v", n, d)
				}
			}
		})
	}
}

func TestTidy(t *testing.T) {
	now := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	soon, far := now.Add(23*time.Hour), now.Add(25*time.Hour)
	snap := newSnapshot()
	snap.States["u"] = []State{
		{PlayCount: -5, PositionMs: -1, LastPlayed: &soon},
		{PlayCount: 3_000_000_000, PositionMs: maxPositionMs + 1, LastPlayed: &far},
		{PlayCount: 7, PositionMs: maxPositionMs},
	}
	snap.tidy(now)
	got := snap.States["u"]
	if got[0].PlayCount != 0 || got[0].PositionMs != 0 || got[0].LastPlayed == nil {
		t.Errorf("first: %+v", got[0])
	}
	if got[1].PlayCount != maxPlayCount || got[1].PositionMs != 0 || got[1].LastPlayed != nil {
		t.Errorf("second: %+v", got[1])
	}
	if got[2].PlayCount != 7 || got[2].PositionMs != maxPositionMs {
		t.Errorf("third: %+v", got[2])
	}
}

// waitJob waits for a job to end.
func (e *env) waitJob(id string) *domain.Job {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		j, err := e.store.Jobs().Get(bg, id)
		must(e.t, err)
		if j.State.Finished() {
			return j
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatalf("job %s still running", id)
	return nil
}

// A task for a run that no longer waits for it (brought back after a
// restart, or of the other kind) leaves the run as it is; how a run ends
// follows the task's kind, not the run's stored state.
func TestStaleTask(t *testing.T) {
	e := newEnv(t, false)
	now := time.Now().UTC()
	failed := &domain.ImportRun{ID: db.NewID(), SourceKind: domain.ImportPlex, Label: "x", Settings: "{}",
		State: domain.ImportFailed, Error: "the server stopped", CreatedAt: now, UpdatedAt: now}
	applying := &domain.ImportRun{ID: db.NewID(), SourceKind: domain.ImportPlex, Label: "y", Settings: "{}",
		State: domain.ImportApplying, CreatedAt: now, UpdatedAt: now}
	must(t, e.store.Imports().InsertRun(bg, failed))
	must(t, e.store.Imports().InsertRun(bg, applying))
	for _, c := range []struct {
		run  *domain.ImportRun
		kind string
	}{{failed, KindApply}, {applying, KindPreview}} {
		job, _, err := e.svc.Runner.Enqueue(bg, c.kind, payload{RunID: c.run.ID, UserID: e.owner.ID}, jobs.Options{MaxAttempts: 1})
		must(t, err)
		j := e.waitJob(job.ID)
		if !strings.Contains(j.LastError, "no longer waits") {
			t.Fatalf("job: %+v", j)
		}
		got, err := e.store.Imports().GetRun(bg, c.run.ID)
		must(t, err)
		if got.State != c.run.State || got.Error != c.run.Error || got.Report != "" {
			t.Fatalf("run changed: %+v", got)
		}
	}
	e.svc.finish(failed, &Report{}, nil, true)
	if got, _ := e.store.Imports().GetRun(bg, failed.ID); got.State != domain.ImportApplied {
		t.Fatalf("ended by an apply: %+v", got)
	}
}

// A job that fails at once never has its end overwritten by the run's
// "waiting" write after queuing it.
func TestQuickFailures(t *testing.T) {
	e := newEnv(t, false)
	dead := httptest.NewServer(http.NotFoundHandler())
	addr := dead.URL
	dead.Close()
	for i := range 10 {
		run, err := e.svc.Preview(bg, e.owner.ID, Request{Source: domain.ImportJellyfin, Address: addr, APIKey: testKey})
		must(t, err)
		run = e.wait(run.ID, domain.ImportPreviewing)
		if run.State != domain.ImportFailed || strings.Contains(run.Error, "job ended") || run.Error == "" {
			t.Fatalf("run %d: %+v", i, run)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A source's error text is cleaned before the run, the activity log and
// the task show it: no terminal escapes, bidi controls or line breaks.
func TestSourceErrorCleaned(t *testing.T) {
	e := newEnv(t, false)
	e.svc.Client = func() *http.Client {
		return &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("\x1b[2J\u202Eevil\nnext " + strings.Repeat("z", 5000))
		})}
	}
	run, err := e.svc.Preview(bg, e.owner.ID, Request{Source: domain.ImportJellyfin, Address: "http://127.0.0.1:9", APIKey: testKey})
	must(t, err)
	run = e.wait(run.ID, domain.ImportPreviewing)
	acts, err := e.store.Activity().List(bg, 10)
	must(t, err)
	if len(acts) == 0 {
		t.Fatal("no activity")
	}
	// The job ends after the run; it may have failed before the run held its id.
	var job *domain.Job
	for deadline := time.Now().Add(10 * time.Second); job == nil && time.Now().Before(deadline); {
		list, err := e.store.Jobs().List(bg, 10)
		must(t, err)
		for _, j := range list {
			if j.Kind == KindPreview && j.State.Finished() {
				job = j
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if job == nil {
		t.Fatal("no finished task")
	}
	for what, s := range map[string]string{"run": run.Error, "activity": acts[0].Message, "task": job.LastError} {
		if !strings.Contains(s, "evil next") || strings.ContainsAny(s, "\x1b\u202E\n") || len([]rune(s)) > 2*maxText {
			t.Errorf("%s: %q", what, s)
		}
	}
	if strings.ContainsAny(e.logs.String(), "\x1b\u202E") {
		t.Error("the log holds the raw text")
	}
}

// A job cancelled before it started drops the key held for it.
func TestCancelledJobDropsKey(t *testing.T) {
	e := newEnv(t, false)
	e.svc.keys = map[string]string{"r1": testKey, "r2": testKey}
	e.svc.jobRuns = map[string]string{"j1": "r1", "j2": "r2"}
	e.svc.JobCancelled("j9")
	if len(e.svc.keys) != 2 {
		t.Fatal("a key went for an unknown job")
	}
	e.svc.JobCancelled("j1")
	if _, ok := e.svc.keys["r1"]; ok || len(e.svc.keys) != 1 || len(e.svc.jobRuns) != 1 {
		t.Fatalf("keys %v, jobs %v", e.svc.keys, e.svc.jobRuns)
	}
}
