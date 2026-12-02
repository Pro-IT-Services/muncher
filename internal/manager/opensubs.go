package manager

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"muncher/internal/buildinfo"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/subtitle"
)

// OpenSubtitles errors.
var (
	ErrNoSubtitleAccount = errors.New("add an OpenSubtitles API key and account first")
	ErrSubtitleAuth      = errors.New("OpenSubtitles did not accept the key or the account")
	ErrSubtitleQuota     = errors.New("the OpenSubtitles download limit for today is used up")
)

// OpenSubtitles is a client of the opensubtitles.com REST API.
type OpenSubtitles struct {
	APIKey, Username, Password string

	base string
	http *http.Client

	mu      sync.Mutex
	token   string
	dlBase  string // the API may move downloads to another host after login
	expires time.Time
}

// NewOpenSubtitles returns a client. MUNCHER_OPENSUBTITLES_URL points it at a
// stand-in server for tests.
func NewOpenSubtitles(apiKey, username, password string) *OpenSubtitles {
	base := "https://api.opensubtitles.com/api/v1"
	if v := os.Getenv("MUNCHER_OPENSUBTITLES_URL"); v != "" {
		base = strings.TrimSuffix(v, "/")
	}
	return &OpenSubtitles{APIKey: apiKey, Username: username, Password: password, base: base,
		http: &http.Client{Timeout: 30 * time.Second}}
}

func (o *OpenSubtitles) do(ctx context.Context, method, base, path string, body any, auth bool, dst any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Api-Key", o.APIKey)
	req.Header.Set("User-Agent", "Muncher v"+strings.TrimPrefix(buildinfo.Version, "v"))
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		req.Header.Set("Authorization", "Bearer "+o.token)
	}
	resp, err := o.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the URL carries nothing secret, but keep errors short
		}
		return fmt.Errorf("opensubtitles %s: %w", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ErrSubtitleAuth
	case resp.StatusCode == 406:
		return ErrSubtitleQuota
	case resp.StatusCode == http.StatusTooManyRequests:
		return errors.New("OpenSubtitles asks to slow down; try again in a moment")
	case resp.StatusCode >= 300:
		return fmt.Errorf("opensubtitles %s: HTTP %d", path, resp.StatusCode)
	}
	return json.Unmarshal(raw, dst)
}

func (o *OpenSubtitles) login(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.token != "" && time.Now().Before(o.expires) {
		return nil
	}
	if o.APIKey == "" || o.Username == "" || o.Password == "" {
		return ErrNoSubtitleAccount
	}
	var out struct {
		Token   string `json:"token"`
		BaseURL string `json:"base_url"`
	}
	if err := o.do(ctx, http.MethodPost, o.base, "/login", map[string]string{"username": o.Username, "password": o.Password}, false, &out); err != nil {
		return err
	}
	if out.Token == "" {
		return ErrSubtitleAuth
	}
	o.token, o.expires = out.Token, time.Now().Add(12*time.Hour)
	o.dlBase = o.base
	if out.BaseURL != "" && os.Getenv("MUNCHER_OPENSUBTITLES_URL") == "" {
		o.dlBase = "https://" + strings.TrimPrefix(strings.TrimSuffix(out.BaseURL, "/"), "https://") + "/api/v1"
	}
	return nil
}

// SubtitleQuery describes the video to find subtitles for.
type SubtitleQuery struct {
	MovieHash    string
	TMDbID       string // movies
	ParentTMDbID string // episodes: the show
	Season       int
	Episode      int
	Languages    []string // ISO 639-1
}

// SubtitleResult is one subtitle on offer.
type SubtitleResult struct {
	FileID          int64  `json:"fileId"`
	Language        string `json:"language"`
	Release         string `json:"release"`
	Downloads       int    `json:"downloads"`
	HashMatch       bool   `json:"hashMatch"` // made for exactly this file
	HearingImpaired bool   `json:"hearingImpaired"`
	Forced          bool   `json:"forced"`
}

// Search finds subtitles, exact-file matches first.
func (o *OpenSubtitles) Search(ctx context.Context, q SubtitleQuery) ([]SubtitleResult, error) {
	if o.APIKey == "" {
		return nil, ErrNoSubtitleAccount
	}
	v := url.Values{}
	if q.MovieHash != "" {
		v.Set("moviehash", q.MovieHash)
	}
	if q.TMDbID != "" {
		v.Set("tmdb_id", q.TMDbID)
	}
	if q.ParentTMDbID != "" {
		v.Set("parent_tmdb_id", q.ParentTMDbID)
		v.Set("season_number", strconv.Itoa(q.Season))
		v.Set("episode_number", strconv.Itoa(q.Episode))
	}
	if len(q.Languages) > 0 {
		v.Set("languages", strings.ToLower(strings.Join(q.Languages, ",")))
	}
	var out struct {
		Data []struct {
			Attributes struct {
				Language         string `json:"language"`
				Release          string `json:"release"`
				DownloadCount    int    `json:"download_count"`
				MovieHashMatch   bool   `json:"moviehash_match"`
				HearingImpaired  bool   `json:"hearing_impaired"`
				ForeignPartsOnly bool   `json:"foreign_parts_only"`
				Files            []struct {
					FileID int64 `json:"file_id"`
				} `json:"files"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := o.do(ctx, http.MethodGet, o.base, "/subtitles?"+v.Encode(), nil, false, &out); err != nil {
		return nil, err
	}
	res := []SubtitleResult{}
	for _, d := range out.Data {
		a := d.Attributes
		if len(a.Files) == 0 {
			continue
		}
		res = append(res, SubtitleResult{FileID: a.Files[0].FileID, Language: a.Language, Release: a.Release,
			Downloads: a.DownloadCount, HashMatch: a.MovieHashMatch, HearingImpaired: a.HearingImpaired, Forced: a.ForeignPartsOnly})
	}
	sort.SliceStable(res, func(i, j int) bool {
		if res[i].HashMatch != res[j].HashMatch {
			return res[i].HashMatch
		}
		return res[i].Downloads > res[j].Downloads
	})
	if len(res) > 50 {
		res = res[:50]
	}
	return res, nil
}

// Download fetches a subtitle file's content, as UTF-8.
func (o *OpenSubtitles) Download(ctx context.Context, fileID int64, lang string) ([]byte, error) {
	if err := o.login(ctx); err != nil {
		return nil, err
	}
	var out struct {
		Link      string `json:"link"`
		Remaining int    `json:"remaining"`
	}
	if err := o.do(ctx, http.MethodPost, o.dlBase, "/download", map[string]any{"file_id": fileID, "sub_format": "srt"}, true, &out); err != nil {
		return nil, err
	}
	u, err := url.Parse(out.Link)
	if err != nil || (u.Scheme != "https" && !(u.Scheme == "http" && (strings.HasPrefix(u.Host, "127.") || strings.HasPrefix(u.Host, "localhost")))) {
		return nil, errors.New("OpenSubtitles gave an unexpected download link")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, out.Link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Muncher v"+strings.TrimPrefix(buildinfo.Version, "v"))
	resp, err := o.http.Do(req)
	if err != nil {
		return nil, errors.New("the subtitle could not be downloaded")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("subtitle download: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 5<<20 {
		return nil, errors.New("the subtitle is too large")
	}
	data = subtitle.ToUTF8(data, lang)
	if !bytes.Contains(data, []byte("-->")) {
		return nil, errors.New("the download is not a subtitle file")
	}
	return data, nil
}

// MovieHash is OpenSubtitles' file fingerprint: the size plus the 64-bit
// little-endian words of the first and last 64 KiB, added up.
func MovieHash(path string) (string, error) {
	const chunk = 64 << 10
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if st.Size() < chunk*2 {
		return "", errors.New("file too small for a hash")
	}
	sum := uint64(st.Size())
	buf := make([]byte, chunk)
	for _, off := range []int64{0, st.Size() - chunk} {
		if _, err := f.ReadAt(buf, off); err != nil {
			return "", err
		}
		for i := 0; i < chunk; i += 8 {
			sum += binary.LittleEndian.Uint64(buf[i:])
		}
	}
	return fmt.Sprintf("%016x", sum), nil
}

// PlanSubtitle plans saving a subtitle next to a video as
// "<video name>.<lang>.srt" (".<lang>.forced.srt" for forced ones).
func PlanSubtitle(ctx context.Context, store db.Store, file *domain.MediaFile, itemID, lang string, forced bool, content []byte, stageDir, userID string) (*Plan, error) {
	lib, err := store.Libraries().Get(ctx, file.LibraryID)
	if err != nil {
		return nil, err
	}
	var roots []string
	for _, r := range lib.Paths {
		if rr, err := filepath.EvalSymlinks(r); err == nil {
			roots = append(roots, rr)
		}
	}
	root := rootOf(roots, file.Path)
	if root == "" {
		return nil, ErrOutside
	}
	lang = strings.ToLower(lang)
	if len(lang) < 2 || len(lang) > 3 || strings.Trim(lang, "abcdefghijklmnopqrstuvwxyz") != "" {
		return nil, errors.New("bad language code")
	}
	suffix := "." + lang
	if forced {
		suffix += ".forced"
	}
	dst := base(file.Path) + suffix + ".srt"
	for n := 2; exists(dst); n++ {
		dst = fmt.Sprintf("%s%s.%d.srt", base(file.Path), suffix, n)
	}
	b := &domain.Batch{ID: db.NewID(), LibraryID: lib.ID, Kind: domain.BatchSubtitles, State: domain.BatchPlanned, CreatedBy: userID}
	stage := filepath.Join(stageDir, b.ID)
	if err := os.MkdirAll(stage, 0o700); err != nil {
		return nil, err
	}
	staged := filepath.Join(stage, "1")
	if err := os.WriteFile(staged, content, 0o600); err != nil {
		return nil, err
	}
	sum, _ := json.Marshal(map[string]any{"changes": 1, "files": 1, "language": lang})
	b.Summary = string(sum)
	return &Plan{Batch: b, Changes: 1, Conflicts: []Conflict{}, Ops: []*domain.FileOp{{Seq: 1, Op: domain.OpWrite, Dst: dst, Staged: staged,
		ItemID: itemID, Backup: filepath.Join(root, TrashDir, b.ID, "replaced", "1_"+filepath.Base(dst))}}}, nil
}
