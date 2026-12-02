// Package markers finds intros, credits, recaps and previews.
//
// Chapter titles are used when a file has them ("Opening", "End Credits").
// Otherwise intros and credits are found by comparing audio fingerprints
// (Chromaprint, through FFmpeg) of the episodes of a season: the theme tune
// is the same stretch of audio in each episode, at different times.
package markers

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/bits"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/probe"
)

// ── chapters ─────────────────────────────────────────────────────────────

var chapterKinds = []struct {
	kind string
	re   *regexp.Regexp
}{
	{domain.MarkerIntro, regexp.MustCompile(`(?i)^(intro|opening( credits| theme)?|op|title sequence|main titles?)$`)},
	{domain.MarkerCredits, regexp.MustCompile(`(?i)^(credits|end credits|ending( credits| theme)?|ed|closing( credits)?|outro)$`)},
	{domain.MarkerRecap, regexp.MustCompile(`(?i)^(recap|previously( on.*)?)$`)},
	{domain.MarkerPreview, regexp.MustCompile(`(?i)^(preview|next episode|next time( on.*)?)$`)},
}

// FromChapters turns named chapters into markers. A chapter without an end
// lasts until the next one or the end of the file.
func FromChapters(chapters []*domain.Chapter, durationMs int64) []domain.Marker {
	var out []domain.Marker
	seen := map[string]bool{}
	for i, c := range chapters {
		title := strings.TrimSpace(c.Title)
		for _, k := range chapterKinds {
			if seen[k.kind] || !k.re.MatchString(title) {
				continue
			}
			end := c.EndMs
			if end <= c.StartMs {
				end = durationMs
				if i+1 < len(chapters) {
					end = chapters[i+1].StartMs
				}
			}
			if end > c.StartMs {
				out = append(out, domain.Marker{Kind: k.kind, StartMs: c.StartMs, EndMs: end, Source: domain.MarkerFromChapter})
				seen[k.kind] = true
			}
		}
	}
	return out
}

// ── fingerprints ─────────────────────────────────────────────────────────

// ItemSeconds is how much audio one Chromaprint value covers (11025 Hz,
// 4096-sample frames, two-thirds overlap).
const ItemSeconds = 4096.0 / 3.0 / 11025.0

// Search windows and limits.
const (
	HeadSeconds = 600 // intros are looked for in the first ten minutes
	TailSeconds = 420 // credits in the last seven
	MinSeconds  = 15
	MaxIntro    = 150
	maxBitError = 6 // differing bits for two values to count as the same sound
	maxGapItems = 4
	// leadItems: a Chromaprint value is computed from the audio around and
	// after it (filters up to 16 values wide), so a shared stretch starts
	// matching about this many values before it really begins.
	leadItems = 15
)

// Fingerprint reads Chromaprint values of a stretch of the first audio
// track: from the start (seconds of the head) or, with fromEnd, the tail.
func Fingerprint(ctx context.Context, ffmpeg, file string, seconds int, fromEnd bool) ([]uint32, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
	if fromEnd {
		args = append(args, "-sseof", "-"+strconv.Itoa(seconds))
	} else {
		args = append(args, "-t", strconv.Itoa(seconds))
	}
	args = append(args, "-i", probe.Input(file), "-map", "0:a:0", "-vn", "-sn", "-dn", "-ac", "2", "-f", "chromaprint", "-fp_format", "raw", "-")
	out, err := exec.CommandContext(ctx, ffmpeg, args...).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return nil, fmt.Errorf("fingerprint: %s", strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, err
	}
	fp := make([]uint32, len(out)/4)
	for i := range fp {
		fp[i] = binary.LittleEndian.Uint32(out[i*4:])
	}
	return fp, nil
}

// Match is a stretch of audio two fingerprints share, in items.
type Match struct {
	AStart, AEnd, BStart, BEnd int
}

// Seconds is the length of the match.
func (m Match) Seconds() float64 { return float64(m.AEnd-m.AStart) * ItemSeconds }

// Compare finds the longest stretch of b that also occurs in a. Candidate
// alignments come from values the two share exactly; each is then checked
// value by value allowing a few differing bits.
func Compare(a, b []uint32) (Match, bool) {
	if len(a) == 0 || len(b) == 0 {
		return Match{}, false
	}
	where := map[uint32][]int{}
	for j, v := range b {
		if len(where[v]) < 8 {
			where[v] = append(where[v], j)
		}
	}
	votes := map[int]int{}
	for i, v := range a {
		for _, j := range where[v] {
			votes[i-j]++
		}
	}
	type cand struct{ shift, n int }
	var cands []cand
	for s, n := range votes {
		if n >= 3 {
			cands = append(cands, cand{s, n})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].n != cands[j].n {
			return cands[i].n > cands[j].n
		}
		return cands[i].shift < cands[j].shift
	})
	if len(cands) > 25 {
		cands = cands[:25]
	}
	var best Match
	found := false
	for _, c := range cands {
		if m, ok := longestRun(a, b, c.shift); ok && (!found || m.AEnd-m.AStart > best.AEnd-best.AStart) {
			best, found = m, true
		}
	}
	return best, found
}

// longestRun walks the overlap of a and b at one alignment (a[i] against
// b[i-shift]) and returns the longest stretch of near-identical values,
// bridging gaps of up to maxGapItems.
func longestRun(a, b []uint32, shift int) (Match, bool) {
	lo := max(0, shift)
	hi := min(len(a), len(b)+shift)
	bestStart, bestEnd := -1, -1
	runStart, lastGood := -1, -1
	for i := lo; i < hi; i++ {
		if bits.OnesCount32(a[i]^b[i-shift]) <= maxBitError {
			if runStart < 0 || i-lastGood > maxGapItems+1 {
				runStart = i
			}
			lastGood = i
			if lastGood-runStart > bestEnd-bestStart {
				bestStart, bestEnd = runStart, lastGood
			}
		}
	}
	if bestStart < 0 {
		return Match{}, false
	}
	return Match{AStart: bestStart, AEnd: bestEnd + 1, BStart: bestStart - shift, BEnd: bestEnd + 1 - shift}, true
}

// ── season analysis ──────────────────────────────────────────────────────

// Detector stores markers for seasons and movies.
type Detector struct {
	FFmpeg   string
	CacheDir string
	Store    db.Store
	Log      *slog.Logger
}

type episode struct {
	item                 *domain.Item
	version              *domain.Version
	file                 *domain.MediaFile
	durMs                int64
	head                 []uint32
	tail                 []uint32
	hasIntro, hasCredits bool
}

// AnalyseItem stores chapter markers for a movie's versions.
func (d *Detector) AnalyseItem(ctx context.Context, itemID string) error {
	versions, err := d.Store.Media().ListVersions(ctx, itemID)
	if err != nil {
		return err
	}
	for _, v := range versions {
		if _, err := d.chapterMarkers(ctx, v); err != nil {
			return err
		}
	}
	return nil
}

// chapterMarkers stores the markers named by chapters and returns them.
func (d *Detector) chapterMarkers(ctx context.Context, v *domain.Version) ([]domain.Marker, error) {
	files, err := d.Store.Media().ListFilesByVersion(ctx, v.ID)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	chapters, err := d.Store.Media().ListChapters(ctx, files[0].ID)
	if err != nil {
		return nil, err
	}
	dur := int64(0)
	if v.DurationMs != nil {
		dur = *v.DurationMs
	}
	ms := FromChapters(chapters, dur)
	if err := d.Store.Playback().DeleteMarkers(ctx, v.ID, domain.MarkerFromChapter); err != nil {
		return nil, err
	}
	for i := range ms {
		ms[i].VersionID = v.ID
		if err := d.Store.Playback().SetMarker(ctx, &ms[i]); err != nil {
			return nil, err
		}
	}
	return ms, nil
}

// AnalyseSeason stores markers for every episode of a season. It is skipped
// when the season's files have not changed since the last analysis.
func (d *Detector) AnalyseSeason(ctx context.Context, seasonID string) error {
	children, err := d.Store.Metadata().Children(ctx, seasonID)
	if err != nil {
		return err
	}
	var eps []*episode
	var sig []string
	for _, it := range children {
		if it.Kind != domain.ItemEpisode {
			continue
		}
		versions, err := d.Store.Media().ListVersions(ctx, it.ID)
		if err != nil || len(versions) == 0 {
			continue
		}
		v := versions[0]
		files, err := d.Store.Media().ListFilesByVersion(ctx, v.ID)
		if err != nil || len(files) == 0 || files[0].MissingSince != nil {
			continue
		}
		ep := &episode{item: it, version: v, file: files[0]}
		if v.DurationMs != nil {
			ep.durMs = *v.DurationMs
		}
		eps = append(eps, ep)
		sig = append(sig, fmt.Sprintf("%s:%d:%d", files[0].ID, files[0].Size, files[0].Mtime.UnixMilli()))
	}
	sort.Strings(sig)
	stamp := filepath.Join(d.CacheDir, "markers", seasonID+".json")
	if raw, err := os.ReadFile(stamp); err == nil {
		var old []string
		if json.Unmarshal(raw, &old) == nil && strings.Join(old, "|") == strings.Join(sig, "|") {
			return nil
		}
	}

	for _, ep := range eps {
		ms, err := d.chapterMarkers(ctx, ep.version)
		if err != nil {
			return err
		}
		for _, m := range ms {
			ep.hasIntro = ep.hasIntro || m.Kind == domain.MarkerIntro
			ep.hasCredits = ep.hasCredits || m.Kind == domain.MarkerCredits
		}
	}
	if len(eps) >= 2 {
		if err := d.detect(ctx, eps); err != nil {
			return err
		}
	}
	if raw, err := json.Marshal(sig); err == nil {
		_ = os.MkdirAll(filepath.Dir(stamp), 0o700)
		_ = os.WriteFile(stamp, raw, 0o600)
	}
	return nil
}

func (d *Detector) detect(ctx context.Context, eps []*episode) error {
	for _, ep := range eps {
		var err error
		if ep.head, err = Fingerprint(ctx, d.FFmpeg, ep.file.Path, HeadSeconds, false); err != nil {
			d.warn("fingerprint failed", ep, err)
			continue
		}
		if ep.durMs > (HeadSeconds+60)*1000 {
			if ep.tail, err = Fingerprint(ctx, d.FFmpeg, ep.file.Path, TailSeconds, true); err != nil {
				d.warn("fingerprint failed", ep, err)
			}
		}
	}
	// Each episode is compared with up to three neighbours; the longest
	// shared stretch within the limits wins.
	for i, ep := range eps {
		if err := d.Store.Playback().DeleteMarkers(ctx, ep.version.ID, domain.MarkerDetected); err != nil {
			return err
		}
		var intro, credits *domain.Marker
		for _, j := range []int{i + 1, i - 1, i + 2, i - 2} {
			if j < 0 || j >= len(eps) || j == i {
				continue
			}
			other := eps[j]
			if !ep.hasIntro {
				if m, ok := Compare(ep.head, other.head); ok && m.Seconds() >= MinSeconds && m.Seconds() <= MaxIntro {
					start := min(m.AStart+leadItems, m.AEnd-minItems)
					c := &domain.Marker{Kind: domain.MarkerIntro, StartMs: itemMs(start), EndMs: itemMs(m.AEnd), Source: domain.MarkerDetected}
					if intro == nil || c.EndMs-c.StartMs > intro.EndMs-intro.StartMs {
						intro = c
					}
				}
			}
			if !ep.hasCredits && len(ep.tail) > 0 && len(other.tail) > 0 {
				if m, ok := Compare(ep.tail, other.tail); ok && m.Seconds() >= MinSeconds {
					// Credits run from the shared stretch to the end of the file.
					tailStart := ep.durMs - TailSeconds*1000
					c := &domain.Marker{Kind: domain.MarkerCredits, StartMs: tailStart + itemMs(m.AStart+leadItems), EndMs: ep.durMs, Source: domain.MarkerDetected}
					if credits == nil || c.StartMs < credits.StartMs {
						credits = c
					}
				}
			}
		}
		for _, m := range []*domain.Marker{intro, credits} {
			if m == nil {
				continue
			}
			m.VersionID = ep.version.ID
			if err := d.Store.Playback().SetMarker(ctx, m); err != nil {
				return err
			}
		}
	}
	return nil
}

// minItems is MinSeconds in fingerprint values.
var minItems = int(MinSeconds / itemSecs)

var itemSecs float64 = ItemSeconds

func itemMs(i int) int64 { return int64(float64(i) * ItemSeconds * 1000) }

func (d *Detector) warn(msg string, ep *episode, err error) {
	if d.Log != nil {
		d.Log.Warn(msg, "item", ep.item.ID, "err", err)
	}
}

// Available reports whether this FFmpeg can make fingerprints.
func Available(ctx context.Context, ffmpeg string) bool {
	out, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-muxers").Output()
	return err == nil && strings.Contains(string(out), "chromaprint")
}
