package markers

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"muncher/internal/probe"
)

// Frames are analysed small and grey: enough to tell a dark frame with
// lines of text from a scene.
const (
	frameW = 160
	frameH = 90
)

// FrameKind is what a frame looks like.
type FrameKind int

const (
	FrameScene   FrameKind = iota
	FrameBlack             // (almost) entirely black
	FrameCredits           // dark, with thin bright shapes: text
)

// Sample is one analysed frame.
type Sample struct {
	T    float64 // seconds from the start of the file
	Kind FrameKind
}

// ClassifyFrame looks at an 8-bit grey frame. Credits are mostly dark with
// a little bright content that is made of thin strokes: many sharp edges
// for each bright pixel. Lamps and windows in a night scene are bright
// too, but as blobs with soft edges.
func ClassifyFrame(px []byte, w, h int) FrameKind {
	n := w * h
	if len(px) < n || n == 0 {
		return FrameScene
	}
	dark, lit, edges := 0, 0, 0
	for y := 0; y < h; y++ {
		row := px[y*w : (y+1)*w]
		for x, p := range row {
			if p < 40 {
				dark++
			} else if p >= 90 {
				lit++
			}
			if x+1 < w && absDiff(p, row[x+1]) > 45 {
				edges++
			}
			if y+1 < h && absDiff(p, px[(y+1)*w+x]) > 45 {
				edges++
			}
		}
	}
	fd, fl := float64(dark)/float64(n), float64(lit)/float64(n)
	switch {
	case fd >= 0.98 && fl < 0.001:
		return FrameBlack
	case fd >= 0.70 && fl >= 0.002 && fl <= 0.30 && float64(edges) >= 1.0*float64(lit):
		return FrameCredits
	}
	return FrameScene
}

func absDiff(a, b byte) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

var ptsTime = regexp.MustCompile(`\bn:\s*\d+\s.*\bpts_time:\s*(-?[0-9.]+)`)

// ScanFrames decodes the video from start for length seconds and
// classifies its frames: only keyframes (fast, a few seconds apart) or,
// with fps > 0, that many frames a second.
func ScanFrames(ctx context.Context, ffmpeg, file string, start, length float64, keyOnly bool, fps float64, hw bool, threads int) ([]Sample, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "info"}
	args = append(args, threadArgs(threads)...)
	if hw {
		args = append(args, "-hwaccel", "auto")
	}
	if keyOnly {
		args = append(args, "-skip_frame", "nokey")
	}
	vf := fmt.Sprintf("scale=%d:%d:flags=area,format=gray,showinfo", frameW, frameH)
	if fps > 0 {
		vf = fmt.Sprintf("fps=%g,", fps) + vf
	}
	args = append(args, "-ss", ftoa(max(0, start)), "-t", ftoa(length), "-i", probe.Input(file),
		"-map", "0:v:0", "-an", "-sn", "-dn", "-vf", vf, "-fps_mode", "passthrough", "-f", "rawvideo", "-")

	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	lowPriority(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	lowerStarted(cmd)

	var (
		mu    sync.Mutex
		times []float64
		tail  []string
		wg    sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if m := ptsTime.FindStringSubmatch(line); m != nil {
				if t, err := strconv.ParseFloat(m[1], 64); err == nil {
					mu.Lock()
					times = append(times, t)
					mu.Unlock()
				}
				continue
			}
			if len(tail) == 3 {
				tail = tail[1:]
			}
			tail = append(tail, line)
		}
	}()
	var kinds []FrameKind
	buf := make([]byte, frameW*frameH)
	for {
		if _, err := io.ReadFull(stdout, buf); err != nil {
			break
		}
		kinds = append(kinds, ClassifyFrame(buf, frameW, frameH))
	}
	wg.Wait()
	werr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if werr != nil {
		var ee *exec.ExitError
		if errors.As(werr, &ee) {
			return nil, fmt.Errorf("ffmpeg: %s", strings.Join(tail, " | "))
		}
		return nil, werr
	}
	n := min(len(kinds), len(times))
	out := make([]Sample, n)
	for i := range n {
		out[i] = Sample{T: start + times[i], Kind: kinds[i]}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].T < out[j].T })
	return out, nil
}

func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', 3, 64) }

// CreditsRun finds the credits among samples of a file's last minutes: the
// longest run of credits and black frames (a single scene frame in it is
// allowed: a logo, a flash) that is mostly credits, not just black, and at
// least minSeconds long. It returns its start and end in seconds; a scene
// after it (a post-credits scene, a preview) ends it.
func CreditsRun(samples []Sample, minSeconds float64) (start, end float64, ok bool) {
	if len(samples) < 2 {
		return 0, 0, false
	}
	spacing := medianGap(samples)
	maxGap := max(8, 2.5*spacing)
	type run struct{ i, j, credits, total int }
	var best run
	bestLen := 0.0
	cur := run{i: -1}
	scenes := 0
	closeRun := func() {
		if cur.i < 0 {
			return
		}
		l := samples[cur.j].T - samples[cur.i].T + spacing
		if l >= minSeconds && float64(cur.credits) >= 0.6*float64(cur.total) && l > bestLen {
			best, bestLen = cur, l
		}
		cur = run{i: -1}
	}
	for k, s := range samples {
		good := s.Kind != FrameScene
		switch {
		case good && cur.i >= 0 && s.T-samples[cur.j].T <= maxGap:
			cur.j = k
			cur.total += 1 + scenes
			scenes = 0
		case good:
			closeRun()
			cur = run{i: k, j: k, total: 1}
			scenes = 0
		case cur.i >= 0 && scenes == 0:
			scenes = 1 // one scene frame is tolerated, if credits follow
			continue
		default:
			closeRun()
			scenes = 0
			continue
		}
		if s.Kind == FrameCredits {
			cur.credits++
		}
	}
	closeRun()
	if bestLen == 0 {
		return 0, 0, false
	}
	return samples[best.i].T, samples[best.j].T + spacing, true
}

func medianGap(s []Sample) float64 {
	var g []float64
	for i := 1; i < len(s); i++ {
		if d := s[i].T - s[i-1].T; d > 0 {
			g = append(g, d)
		}
	}
	if len(g) == 0 {
		return 1
	}
	sort.Float64s(g)
	return g[len(g)/2]
}

// RunStart refines where credits begin, from dense samples around a rough
// start: the first frame from which (almost) every frame is credits or
// black to the end of the window.
func RunStart(samples []Sample) (float64, bool) {
	last := -1
	for k, s := range samples {
		if s.Kind == FrameScene {
			// A lone scene frame among credits does not end them.
			if k+1 < len(samples) && samples[k+1].Kind != FrameScene && k > 0 && samples[k-1].Kind != FrameScene {
				continue
			}
			last = k
		}
	}
	if last+1 >= len(samples) {
		return 0, false
	}
	return samples[last+1].T, true
}

// RunEnd refines where credits end when a scene follows them: the first
// scene frame after the last credits frame that is followed by scene
// frames only.
func RunEnd(samples []Sample) (float64, bool) {
	for k, s := range samples {
		if s.Kind != FrameScene {
			continue
		}
		rest := samples[k:]
		scene := 0
		for _, r := range rest {
			if r.Kind == FrameScene {
				scene++
			}
		}
		if float64(scene) >= 0.9*float64(len(rest)) {
			return s.T, true
		}
	}
	return 0, false
}

// Interval is a stretch of black picture or silence, in seconds.
type Interval struct{ Start, End float64 }

var (
	blackRE   = regexp.MustCompile(`black_start:\s*(-?[0-9.]+)\s+black_end:\s*(-?[0-9.]+)`)
	silStart  = regexp.MustCompile(`silence_start:\s*(-?[0-9.]+)`)
	silEndRE  = regexp.MustCompile(`silence_end:\s*(-?[0-9.]+)`)
	noStreams = regexp.MustCompile(`(?i)matches no streams|does not contain any stream`)
)

// Edges finds black pictures and silences in a short window of a file.
func Edges(ctx context.Context, ffmpeg, file string, start, length float64, threads int) (black, silence []Interval, err error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	start = max(0, start)
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "info"}
	args = append(args, threadArgs(threads)...)
	args = append(args, "-ss", ftoa(start), "-t", ftoa(length), "-i", probe.Input(file),
		"-map", "0:v:0?", "-map", "0:a:0?", "-sn", "-dn",
		"-vf", "scale=320:-2:flags=fast_bilinear,blackdetect=d=0.04:pix_th=0.10:pic_th=0.97",
		"-af", "silencedetect=n=-45dB:d=0.25", "-f", "null", "-")
	_, errb, err := ffmpegRun(ctx, ffmpeg, args)
	if err != nil {
		if noStreams.Match(errb) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	var open float64 = -1
	for _, line := range strings.Split(string(errb), "\n") {
		if m := blackRE.FindStringSubmatch(line); m != nil {
			s, _ := strconv.ParseFloat(m[1], 64)
			e, _ := strconv.ParseFloat(m[2], 64)
			black = append(black, Interval{start + s, start + e})
		}
		if m := silStart.FindStringSubmatch(line); m != nil {
			open, _ = strconv.ParseFloat(m[1], 64)
		}
		if m := silEndRE.FindStringSubmatch(line); m != nil && open >= 0 {
			e, _ := strconv.ParseFloat(m[1], 64)
			silence = append(silence, Interval{start + max(0, open), start + e})
			open = -1
		}
	}
	if open >= 0 {
		silence = append(silence, Interval{start + max(0, open), start + length})
	}
	return black, silence, nil
}

// SnapEnd moves the end of a segment to where the next scene starts: the
// end of black picture, or of silence, that ends within ±tol seconds of it.
// Black picture is preferred: it is where the cut is.
func SnapEnd(t float64, black, silence []Interval, tol float64) (float64, bool) {
	if v, ok := nearest(t, black, tol, func(i Interval) float64 { return i.End }); ok {
		return v, true
	}
	return nearest(t, silence, tol, func(i Interval) float64 { return i.End })
}

// SnapStart moves the start of a segment to the start of black picture or
// silence that starts within ±tol seconds of it.
func SnapStart(t float64, black, silence []Interval, tol float64) (float64, bool) {
	if v, ok := nearest(t, black, tol, func(i Interval) float64 { return i.Start }); ok {
		return v, true
	}
	return nearest(t, silence, tol, func(i Interval) float64 { return i.Start })
}

func nearest(t float64, ivs []Interval, tol float64, at func(Interval) float64) (float64, bool) {
	best, found := 0.0, false
	for _, iv := range ivs {
		v := at(iv)
		if d := v - t; d >= -tol && d <= tol && (!found || absf(d) < absf(best-t)) {
			best, found = v, true
		}
	}
	return best, found
}

func absf(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}
