package music

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Gain is a song's loudness, as its tags say: ReplayGain (dB to add so the
// song plays at the reference level, and the highest sample as a fraction of
// full scale) for the track and for its album. A nil field is not tagged.
type Gain struct {
	TrackGain *float64
	TrackPeak *float64
	AlbumGain *float64
	AlbumPeak *float64
}

// Any reports whether the tags said anything about loudness.
func (g Gain) Any() bool {
	return g.TrackGain != nil || g.TrackPeak != nil || g.AlbumGain != nil || g.AlbumPeak != nil
}

// Gapless is what an encoder tells about the silence it added: samples at
// the start (delay) and at the end (padding) that are not music, and the
// number of real samples. Zero means unknown.
type Gapless struct {
	DelaySamples   int
	PaddingSamples int
	Samples        int64
}

// Tagged gain beyond these is a broken tag, not a loud or quiet song.
const (
	maxGainDB = 60.0
	maxPeak   = 100.0
)

var gainRE = regexp.MustCompile(`^([+-]?\d+(?:[.,]\d+)?)\s*(?:db)?$`)

// parseDB reads "-6.48 dB", "+3.2dB", "−6,5 dB" or "-6.48".
func parseDB(v string) *float64 {
	v = strings.ToLower(strings.TrimSpace(v))
	v = strings.NewReplacer("−", "-", "–", "-").Replace(v)
	m := gainRE.FindStringSubmatch(v)
	if m == nil {
		return nil
	}
	f, err := strconv.ParseFloat(strings.Replace(m[1], ",", ".", 1), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > maxGainDB {
		return nil
	}
	return &f
}

// parsePeak reads a peak as a fraction of full scale ("0.988553").
func parsePeak(v string) *float64 {
	f, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(v), ",", ".", 1), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 || f > maxPeak {
		return nil
	}
	return &f
}

// r128 reads Opus's R128_*_GAIN: a signed 16-bit number in 1/256 dB,
// relative to -23 LUFS. ReplayGain 2 uses -18 LUFS, so 5 dB are added.
func r128(v string) *float64 {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < -32768 || n > 32767 {
		return nil
	}
	f := float64(n)/256 + 5
	if math.Abs(f) > maxGainDB {
		return nil
	}
	return &f
}

// soundCheck converts iTunes' iTunNORM (ten hex numbers; the first two are
// the left and right loudness in 1/1000 W) to dB, and the 7th and 8th to a
// peak. Approximate: iTunes' reference level is not ReplayGain's.
func soundCheck(v string) (gain, peak *float64) {
	f := strings.Fields(v)
	if len(f) < 2 {
		return nil, nil
	}
	num := func(i int) float64 {
		n, err := strconv.ParseUint(f[i], 16, 32)
		if err != nil {
			return 0
		}
		return float64(n)
	}
	if l := math.Max(num(0), num(1)); l > 0 {
		if g := -10 * math.Log10(l/1000); math.Abs(g) <= maxGainDB {
			gain = &g
		}
	}
	if len(f) >= 8 {
		if p := math.Max(num(6), num(7)) / 32768; p > 0 && p <= maxPeak {
			peak = &p
		}
	}
	return gain, peak
}

// GainFromTags reads ReplayGain from a file's tags (as ffprobe reports
// them): REPLAYGAIN_* (ID3 TXXX, Vorbis comments, MP4 freeform atoms), Opus's
// R128_* and, last, iTunes' iTunNORM. Tag names are matched without case,
// spaces, "_" or "-".
func GainFromTags(raw map[string]string) Gain {
	// Names that differ only in case, spaces or "_" are one tag; when a file
	// has several, the upper-case standard spelling wins, else the first in
	// sorted order, so the answer does not depend on map order.
	names := make([]string, 0, len(raw))
	for k := range raw {
		names = append(names, k)
	}
	sort.Strings(names)
	t := tagSet{}
	upper := map[string]bool{}
	for _, k := range names {
		f := key(k)
		isUpper := k == strings.ToUpper(k)
		if _, seen := t[f]; seen && (upper[f] || !isUpper) {
			continue
		}
		t[f], upper[f] = raw[k], isUpper
	}
	var g Gain
	g.TrackGain = parseDB(t.get("replaygaintrackgain"))
	g.TrackPeak = parsePeak(t.get("replaygaintrackpeak"))
	g.AlbumGain = parseDB(t.get("replaygainalbumgain"))
	g.AlbumPeak = parsePeak(t.get("replaygainalbumpeak"))
	if g.TrackGain == nil {
		g.TrackGain = r128(t.get("r128trackgain"))
	}
	if g.AlbumGain == nil {
		g.AlbumGain = r128(t.get("r128albumgain"))
	}
	if g.TrackGain == nil && g.AlbumGain == nil {
		sg, sp := soundCheck(t.get("itunnorm"))
		g.TrackGain = sg
		if g.TrackPeak == nil { // a tagged peak is more exact than iTunes'
			g.TrackPeak = sp
		}
	}
	return g
}

// GaplessFromTags reads iTunSMPB (written by iTunes, and by FFmpeg and
// others for AAC): hex fields "0000000 delay padding samples …".
func GaplessFromTags(raw map[string]string) Gapless {
	for k, v := range raw {
		if key(k) != "itunsmpb" {
			continue
		}
		f := strings.Fields(v)
		if len(f) < 4 {
			return Gapless{}
		}
		hex := func(s string) (int64, bool) {
			n, err := strconv.ParseInt(s, 16, 64)
			return n, err == nil && n >= 0
		}
		d, ok1 := hex(f[1])
		p, ok2 := hex(f[2])
		n, ok3 := hex(f[3])
		// An encoder delay is at most a few thousand samples; more is nonsense.
		if !ok1 || !ok2 || !ok3 || d > 100000 || p > 100000 {
			return Gapless{}
		}
		return Gapless{DelaySamples: int(d), PaddingSamples: int(p), Samples: n}
	}
	return Gapless{}
}
