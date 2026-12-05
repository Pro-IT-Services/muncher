package app

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"muncher/internal/backup"
)

// setUp runs a fresh SQLite server through setup and signs the owner in.
func setUp(t *testing.T) (*client, string, func()) {
	t.Helper()
	t.Setenv("MUNCHER_DB_DRIVER", "")
	dataDir := t.TempDir()
	c, stop := start(t, dataDir)
	c.do("POST", "/api/v1/setup/complete", map[string]any{
		"token": setupToken, "database": map[string]any{"driver": "sqlite"},
		"owner": map[string]any{"username": "owner", "password": "a good long phrase"},
	}, 200)
	c.do("POST", "/api/v1/auth/login", map[string]any{
		"username": "owner", "password": "a good long phrase", "useCookie": true,
	}, 200)
	c.enable2FA("a good long phrase")
	return c, dataDir, stop
}

// sseEvent is one parsed Server-Sent Event.
type sseEvent struct {
	Type string
	Data map[string]any
}

// openEvents connects to the event stream and returns a channel of events.
func openEvents(t *testing.T, c *client) (<-chan sseEvent, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", c.base+"/api/v1/events", nil)
	stream := &http.Client{Jar: c.http.Jar} // no timeout: long-lived
	resp, err := stream.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		cancel()
		t.Fatalf("events: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	out := make(chan sseEvent, 100)
	go func() {
		defer close(out)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		var ev sseEvent
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				ev.Type = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev.Data)
			case line == "" && ev.Type != "":
				out <- ev
				ev = sseEvent{}
			}
		}
	}()
	return out, cancel
}

func waitEvent(t *testing.T, ch <-chan sseEvent, match func(sseEvent) bool) sseEvent {
	t.Helper()
	timeout := time.After(10 * time.Second)
	var seen []string
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("event stream closed; saw %v", seen)
			}
			if match(ev) {
				return ev
			}
			seen = append(seen, ev.Type+fmt.Sprint(ev.Data))
		case <-timeout:
			t.Fatalf("timed out waiting for event; saw %v", seen)
		}
	}
}

func TestBackupJobWithLiveEvents(t *testing.T) {
	c, dataDir, stop := setUp(t)
	defer stop()
	events, closeEvents := openEvents(t, c)
	defer closeEvents()
	waitEvent(t, events, func(e sseEvent) bool { return e.Type == "hello" })

	job := c.do("POST", "/api/v1/admin/backups", map[string]any{}, 202)
	id, _ := job["id"].(string)
	if id == "" || job["kind"] != KindBackup {
		t.Fatalf("queued job: %v", job)
	}
	// Both must arrive; their relative order is not guaranteed.
	var succeeded, logged bool
	waitEvent(t, events, func(e sseEvent) bool {
		if e.Type == "job.updated" && e.Data["id"] == id && e.Data["state"] == "succeeded" {
			succeeded = true
		}
		if e.Type == "activity.added" && e.Data["kind"] == "backup.created" {
			logged = true
		}
		return succeeded && logged
	})

	var files []backup.File
	getJSON(t, c, "/api/v1/admin/backups", &files)
	if len(files) != 1 || files[0].Kind != backup.KindManual {
		t.Fatalf("backups: %+v", files)
	}

	// The owner can download it, and it is a valid backup.
	resp, err := c.http.Get(c.base + "/api/v1/admin/backups/" + files[0].Name)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("download: %v %v", err, resp)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if _, err := zip.NewReader(bytes.NewReader(body), int64(len(body))); err != nil {
		t.Fatalf("downloaded file is not a zip: %v", err)
	}
	c.do("GET", "/api/v1/admin/backups/..%2F..%2Fconfig.yaml", nil, 400)
	c.do("GET", "/api/v1/admin/backups/muncher-19990101-000000-manual.zip", nil, 404)

	var jobsList []map[string]any
	getJSON(t, c, "/api/v1/admin/jobs", &jobsList)
	if len(jobsList) == 0 || jobsList[0]["state"] != "succeeded" {
		t.Fatalf("jobs: %v", jobsList)
	}
	c.do("POST", "/api/v1/admin/jobs/"+id+"/cancel", map[string]any{}, 409) // already finished
	_ = dataDir
}

func TestScheduledTasksAPI(t *testing.T) {
	c, _, stop := setUp(t)
	defer stop()
	var tasks []map[string]any
	getJSON(t, c, "/api/v1/admin/tasks", &tasks)
	if len(tasks) != 9 { // backup, jobs cleanup, invites cleanup, library scan, metadata refresh, thumbnails, markers, requests, downloads
		t.Fatalf("tasks: %v", tasks)
	}
	upd := c.do("PATCH", "/api/v1/admin/tasks/"+TaskBackup, map[string]any{"intervalMinutes": 720, "enabled": false}, 200)
	if upd["intervalMinutes"] != float64(720) || upd["enabled"] != false {
		t.Fatalf("update: %v", upd)
	}
	c.do("PATCH", "/api/v1/admin/tasks/"+TaskBackup, map[string]any{"intervalMinutes": 0}, 422)
	c.do("PATCH", "/api/v1/admin/tasks/nope", map[string]any{"enabled": true}, 404)
	run := c.do("POST", "/api/v1/admin/tasks/"+TaskJobsCleanup+"/run", map[string]any{}, 202)
	if run["kind"] != KindJobsCleanup {
		t.Fatalf("run: %v", run)
	}
	c.do("POST", "/api/v1/admin/tasks/nope/run", map[string]any{}, 404)
}

func TestNonAdminsAreRefused(t *testing.T) {
	c, _, stop := setUp(t)
	defer stop()
	c.do("POST", "/api/v1/auth/logout", nil, 204)
	for _, p := range []string{"/api/v1/admin/jobs", "/api/v1/admin/backups", "/api/v1/admin/tasks", "/api/v1/events"} {
		c.do("GET", p, nil, 401)
	}
	spec, err := c.http.Get(c.base + "/api/v1/openapi.yaml")
	if err != nil || spec.StatusCode != 200 {
		t.Fatalf("spec: %v %v", err, spec)
	}
	spec.Body.Close()
}

func TestBackupAndRestoreCommands(t *testing.T) {
	c, dataDir, stop := setUp(t)
	stop() // the commands work on a stopped server
	_ = c

	path, m, err := BackupCommand(context.Background(), dataDir, "")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != BackupDir(dataDir) || m.SourceDriver != "sqlite" {
		t.Fatalf("backup %s: %+v", path, m)
	}

	// Restore into a brand-new data directory with no configuration.
	newDir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if _, err := RestoreCommand(context.Background(), newDir, path, log); err != nil {
		t.Fatal(err)
	}
	// Restoring again into the same, now non-empty, database is refused.
	if _, err := RestoreCommand(context.Background(), newDir, path, log); err == nil {
		t.Fatal("second restore accepted")
	}

	// The restored server starts in normal mode and the owner can sign in.
	c2, stop2 := start(t, newDir)
	defer stop2()
	if c2.do("GET", "/api/v1/system/info", nil, 200)["mode"] != "normal" {
		t.Fatal("restored server is not in normal mode")
	}
	c2.do("POST", "/api/v1/auth/login", map[string]any{"username": "owner", "password": "a good long phrase"}, 401)
	// The restored server has its own secret.key: the authenticator secret
	// cannot be read there, but a recovery code still signs in.
	c2.do("POST", "/api/v1/auth/login", map[string]any{"username": "owner", "password": "a good long phrase", "code": "123456"}, 401)
	c2.do("POST", "/api/v1/auth/login", map[string]any{"username": "owner", "password": "a good long phrase", "code": c.recoveryCode()}, 200)
	if err := ResetTwoFactorCommand(context.Background(), newDir, "owner"); err != nil {
		t.Fatal(err)
	}

	if _, _, err := BackupCommand(context.Background(), t.TempDir(), ""); err == nil {
		t.Fatal("backup of an unconfigured data directory accepted")
	}
}

func getJSON(t *testing.T, c *client, path string, dst any) {
	t.Helper()
	resp, err := c.http.Get(c.base + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, b)
	}
	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		t.Fatal(err)
	}
}

// Guessing the code (or the password) to turn two-factor sign-in off with a
// signed-in session hits the same lockout as signing in.
func TestTwoFactorChangesAreRateLimited(t *testing.T) {
	c, _, stop := setUp(t)
	defer stop()
	for i := 0; i < 5; i++ {
		c.do("POST", "/api/v1/me/2fa/disable", map[string]any{"password": "a good long phrase", "code": "000000"}, 422)
	}
	c.do("POST", "/api/v1/me/2fa/disable", map[string]any{"password": "a good long phrase", "code": c.recoveryCode()}, 429)
	if st := c.do("GET", "/api/v1/me/2fa", nil, 200); st["enabled"] != true {
		t.Fatalf("two-factor sign-in turned off while locked out: %v", st)
	}
}
