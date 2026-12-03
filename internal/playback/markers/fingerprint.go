package markers

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"muncher/internal/probe"
)

// ItemSeconds is how much audio one Chromaprint value stands for: 4096-sample
// frames at 11025 Hz, a hop of a third of a frame (1365 samples).
const ItemSeconds = 1365.0 / 11025.0

// Limits of what counts as an intro or as credits.
const (
	MinSeconds = 15  // shorter shared stretches are stings and logos
	MaxIntro   = 150 // anime openings are 90 s, the longest title sequences about two minutes

	maxBitError = 6  // differing bits (of 32) for two values to be the same sound
	maxGapItems = 16 // about 2 s of talk over the music is bridged …
	minDensity  = 0.5
	// … as long as at least half the values of a stretch match.

	// leadItems: a Chromaprint value is computed from the audio after it
	// as well (classifier filters up to 16 values wide), so a shared stretch
	// starts matching this many values before it really begins.
	leadItems = 15
)

var itemSeconds = ItemSeconds

var minItems = int(MinSeconds / itemSeconds)

func itemMs(i int) int64 { return int64(float64(i) * ItemSeconds * 1000) }

// ffmpegRun runs FFmpeg at low priority and returns what it wrote.
func ffmpegRun(ctx context.Context, ffmpeg string, args []string) (stdout []byte, stderr []byte, err error) {
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	lowPriority(cmd)
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	lowerStarted(cmd)
	err = cmd.Wait()
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	} else if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			err = fmt.Errorf("ffmpeg: %s", lastLines(errb.String(), 3))
		}
	}
	return out.Bytes(), errb.Bytes(), err
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

func threadArgs(threads int) []string {
	if threads <= 0 {
		return nil
	}
	return []string{"-threads", strconv.Itoa(threads)}
}

// Fingerprint reads Chromaprint values of the first audio track: of the
// first seconds or, with fromEnd, the last.
func Fingerprint(ctx context.Context, ffmpeg, file string, seconds int, fromEnd bool, threads int) ([]uint32, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
	args = append(args, threadArgs(threads)...)
	if fromEnd {
		args = append(args, "-sseof", "-"+strconv.Itoa(seconds))
	} else {
		args = append(args, "-t", strconv.Itoa(seconds))
	}
	args = append(args, "-i", probe.Input(file), "-map", "0:a:0", "-vn", "-sn", "-dn", "-ac", "2",
		"-f", "chromaprint", "-fp_format", "raw", "-")
	out, _, err := ffmpegRun(ctx, ffmpeg, args)
	if err != nil {
		return nil, fmt.Errorf("fingerprint: %w", err)
	}
	fp := make([]uint32, len(out)/4)
	for i := range fp {
		fp[i] = binary.LittleEndian.Uint32(out[i*4:])
	}
	return fp, nil
}

// Available reports whether this FFmpeg can make fingerprints.
func Available(ctx context.Context, ffmpeg string) bool {
	out, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-muxers").Output()
	return err == nil && strings.Contains(string(out), "chromaprint")
}

// Match is a stretch of audio two fingerprints share, in values.
type Match struct {
	AStart, AEnd, BStart, BEnd int
}

// Seconds is the length of the match.
func (m Match) Seconds() float64 { return float64(m.AEnd-m.AStart) * ItemSeconds }

// Compare finds the longest stretch of b that also occurs in a. Candidate
// alignments come from values the two share exactly; each is then walked
// value by value allowing a few differing bits, bridging short gaps where
// talk or effects cover the music. Stretches without variety (silence, a
// steady tone) are not matches: every quiet moment would match.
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
// b[i-shift]) and returns the longest stretch of near-identical values.
// Dense runs (gaps of a few values) are found first, then runs less than
// maxGapItems apart are joined: talk over the music breaks a run for a
// moment without ending it.
func longestRun(a, b []uint32, shift int) (Match, bool) {
	lo := max(0, shift)
	hi := min(len(a), len(b)+shift)
	type run struct{ s, e, good int } // e exclusive
	var runs []run
	for i := lo; i < hi; i++ {
		if bits.OnesCount32(a[i]^b[i-shift]) > maxBitError {
			continue
		}
		if n := len(runs); n > 0 && i-runs[n-1].e <= 4 {
			runs[n-1].e, runs[n-1].good = i+1, runs[n-1].good+1
		} else {
			runs = append(runs, run{i, i + 1, 1})
		}
	}
	// Only real cores are joined: scattered chance matches (two noisy
	// passages are alike in about one value in six) must not carry a
	// stretch into the scenes around it.
	var joined []run
	for _, r := range runs {
		if r.good < 8 || float64(r.good) < 0.6*float64(r.e-r.s) {
			continue
		}
		if n := len(joined); n > 0 && r.s-joined[n-1].e <= maxGapItems {
			joined[n-1].e, joined[n-1].good = r.e, joined[n-1].good+r.good
		} else {
			joined = append(joined, r)
		}
	}
	best := run{-1, -1, 0}
	for _, r := range joined {
		if r.e-r.s > best.e-best.s && float64(r.good) >= minDensity*float64(r.e-r.s) && informative(a[r.s:r.e]) {
			best = r
		}
	}
	if best.s < 0 {
		return Match{}, false
	}
	return Match{AStart: best.s, AEnd: best.e, BStart: best.s - shift, BEnd: best.e - shift}, true
}

// informative reports whether a stretch of values varies like sound does:
// silence and steady tones give the same value over and over.
func informative(v []uint32) bool {
	if len(v) < 8 {
		return true // too short to judge; long stretches are what count
	}
	seen := make(map[uint32]struct{}, len(v))
	for _, x := range v {
		seen[x] = struct{}{}
	}
	return len(seen)*5 >= len(v) // at least a fifth distinct
}
