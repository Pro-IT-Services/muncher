package hls

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"muncher/internal/fsroot"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"muncher/internal/playback/decision"
	"muncher/internal/playback/transcode"
)

// Errors returned to the API.
var (
	ErrBusy         = errors.New("the server is already transcoding as many streams as it is allowed to")
	ErrNoSession    = errors.New("no such playback session")
	ErrChunkTimeout = errors.New("the stream did not produce this part in time")
)

// Params describe a new session.
type Params struct {
	UserID, ItemID, VersionID, FileID, DeviceID string
	Input                                       string
	Plan                                        decision.Plan
	Src                                         decision.Source
	Duration                                    float64 // seconds
	StartAt                                     float64 // seconds
	Hardware                                    transcode.Hardware
	// Fallbacks are tried in turn when the hardware fails to start
	// (the last is the processor).
	Fallbacks        []transcode.Hardware
	ExternalSubtitle string
	// Roots are the library folders Input must lie inside. When set, each
	// FFmpeg run gets the input as a descriptor opened through os.Root, so a
	// folder swapped for a symlink after the check cannot change what it reads.
	Roots []string
	Index *Index // keyframes, required when video is copied
}

// Session is one viewer's HLS stream of one file.
type Session struct {
	ID      string
	Params  Params
	Chunks  []Chunk
	Dir     string
	Created time.Time

	m          *Manager
	mu         sync.Mutex
	run        *run
	hw         transcode.Hardware
	fallbacks  []transcode.Hardware // still to try should hw fail
	fellBack   string               // why hardware was abandoned
	lastAccess time.Time
	wanted     int // highest chunk asked for
	closed     bool
}

type run struct {
	cmd      *exec.Cmd
	start    int
	produced int // highest finished chunk, start-1 before the first
	paused   bool
	done     chan struct{}
	err      error
	stderr   *tail
}

// Info is a session as shown to admins.
type Info struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	ItemID    string    `json:"itemId"`
	DeviceID  string    `json:"deviceId,omitempty"`
	Method    string    `json:"method"`
	Reasons   []string  `json:"reasons"`
	Backend   string    `json:"backend"`
	GPU       string    `json:"gpu,omitempty"` // the graphics device converting it
	FellBack  string    `json:"fellBack,omitempty"`
	Running   bool      `json:"running"`
	Paused    bool      `json:"paused"`
	Position  float64   `json:"positionSeconds"`
	Encoded   float64   `json:"encodedSeconds"`
	Created   time.Time `json:"createdAt"`
	LastError string    `json:"lastError,omitempty"`
}

// Manager owns all sessions.
type Manager struct {
	FFmpeg        string
	Root          string // transcode temp directory
	MaxTranscodes int    // concurrent video encodes; 0 is unlimited
	Log           *slog.Logger
	// StopIdle stops FFmpeg when nobody asked for anything this long;
	// RemoveIdle deletes the session and its files.
	StopIdle, RemoveIdle time.Duration
	// Ahead is how far FFmpeg may run ahead of the viewer before it is paused.
	Ahead time.Duration

	// MaxSessions limits all FFmpeg-backed sessions (copies too) on the
	// server, MaxPerUser those of one user; 0 is unlimited.
	MaxSessions, MaxPerUser int

	mu            sync.Mutex
	sessions      map[string]*Session
	pendingStarts int            // sessions still starting
	pendingByUser map[string]int // the same, by user

	slotMu     sync.Mutex
	encoding   int            // video encodes running (holding a slot)
	encodingBy map[string]int // the same, by user
}

func (m *Manager) defaults() {
	if m.StopIdle == 0 {
		m.StopIdle = 60 * time.Second
	}
	if m.RemoveIdle == 0 {
		m.RemoveIdle = 15 * time.Minute
	}
	if m.Ahead == 0 {
		m.Ahead = 120 * time.Second
	}
	if m.sessions == nil {
		m.sessions = map[string]*Session{}
	}
}

// CleanRoot removes sessions left behind by a previous run.
func (m *Manager) CleanRoot() error {
	entries, err := os.ReadDir(m.Root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "s-") {
			_ = os.RemoveAll(filepath.Join(m.Root, e.Name()))
		}
	}
	return nil
}

// MaxDuration is the longest stream a schedule is built for. A container
// can claim any length; one that claims more is refused rather than
// allocating chunks for it.
const MaxDuration = 7 * 24 * 3600.0

// Start creates a session and starts FFmpeg at the requested position.
func (m *Manager) Start(p Params) (*Session, error) {
	if !(p.Duration > 0 && p.Duration <= MaxDuration) && (p.Plan.Video != nil || p.Src.Video == nil) {
		return nil, errors.New("the file's length is not believable; it cannot be streamed")
	}
	// The same device starting again replaces its previous stream.
	m.mu.Lock()
	m.defaults()
	var prev []string
	if p.DeviceID != "" {
		for id, s := range m.sessions {
			if s.Params.UserID == p.UserID && s.Params.DeviceID == p.DeviceID {
				prev = append(prev, id)
			}
		}
	}
	m.mu.Unlock()
	for _, id := range prev {
		m.Stop(id)
	}

	// Admission: every FFmpeg-backed session, copies included, counts
	// against the server's and the user's session limits. Counting and
	// reserving happen under one lock.
	m.mu.Lock()
	total, mine := m.pendingStarts, m.pendingByUser[p.UserID]
	for _, s := range m.sessions {
		if !s.isClosed() {
			total++
			if s.Params.UserID == p.UserID {
				mine++
			}
		}
	}
	if (m.MaxSessions > 0 && total >= m.MaxSessions) || (m.MaxPerUser > 0 && mine >= m.MaxPerUser) {
		m.mu.Unlock()
		return nil, ErrBusy
	}
	m.pendingStarts++
	if m.pendingByUser == nil {
		m.pendingByUser = map[string]int{}
	}
	m.pendingByUser[p.UserID]++
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.pendingStarts--
		if m.pendingByUser[p.UserID]--; m.pendingByUser[p.UserID] <= 0 {
			delete(m.pendingByUser, p.UserID)
		}
		m.mu.Unlock()
	}()

	var chunks []Chunk
	if p.Plan.Video == nil && p.Src.Video != nil {
		if p.Index == nil {
			return nil, errors.New("copied video needs a keyframe index")
		}
		chunks = CopySchedule(p.Index)
	} else {
		chunks = TranscodeSchedule(p.Duration)
	}
	if len(chunks) == 0 {
		return nil, errors.New("nothing to play")
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	dir := filepath.Join(m.Root, "s-"+id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Session{ID: id, Params: p, Chunks: chunks, Dir: dir, Created: time.Now(), m: m, hw: p.Hardware, fallbacks: p.Fallbacks, lastAccess: time.Now()}
	first := ChunkAt(chunks, p.StartAt)
	s.wanted = first
	s.mu.Lock()
	err := s.startRun(first)
	s.mu.Unlock()
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()
	return s, nil
}

// Transcode slots. A video encode holds a slot only while its FFmpeg runs:
// the goroutine that waits for FFmpeg gives it back, so a stream stopped for
// idleness frees its slot at once, and restarting it takes a slot again.
// One user may hold at most MaxTranscodes-1 of them (1 when the limit is 1
// or 2), so one account cannot deny transcoding to everyone else.
// slotMu guards only these counters and is never held while taking another
// lock, so it may be taken with a session's lock held.

func (m *Manager) userShare() int {
	if m.MaxTranscodes <= 2 {
		return 1
	}
	return m.MaxTranscodes - 1
}

func (m *Manager) acquireSlot(user string) error {
	m.slotMu.Lock()
	defer m.slotMu.Unlock()
	if m.MaxTranscodes > 0 && (m.encoding >= m.MaxTranscodes || m.encodingBy[user] >= m.userShare()) {
		return ErrBusy
	}
	if m.encodingBy == nil {
		m.encodingBy = map[string]int{}
	}
	m.encoding++
	m.encodingBy[user]++
	return nil
}

func (m *Manager) releaseSlot(user string) {
	m.slotMu.Lock()
	defer m.slotMu.Unlock()
	m.encoding--
	if m.encodingBy[user]--; m.encodingBy[user] <= 0 {
		delete(m.encodingBy, user)
	}
}

// Get returns a session, nil if there is none.
// Using is how many streams a graphics device (transcode.Device ID) is
// converting now.
func (m *Manager) Using(deviceID string) int {
	m.mu.Lock()
	list := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	m.mu.Unlock()
	n := 0
	for _, s := range list {
		s.mu.Lock()
		if !s.closed && s.Params.Plan.Video != nil && s.hw.DeviceID == deviceID {
			n++
		}
		s.mu.Unlock()
	}
	return n
}

func (m *Manager) Get(id string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions == nil {
		return nil
	}
	return m.sessions[id]
}

// Stop ends a session and deletes its files.
func (m *Manager) Stop(id string) {
	m.mu.Lock()
	s := m.sessions[id]
	delete(m.sessions, id)
	m.mu.Unlock()
	if s != nil {
		s.close()
	}
}

// List describes the running sessions.
func (m *Manager) List() []Info {
	m.mu.Lock()
	list := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	m.mu.Unlock()
	out := make([]Info, 0, len(list))
	for _, s := range list {
		out = append(out, s.Info())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out
}

// Run looks after sessions until ctx ends, then stops them all.
func (m *Manager) Run(ctx context.Context) {
	m.mu.Lock()
	m.defaults()
	m.mu.Unlock()
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			m.mu.Lock()
			all := m.sessions
			m.sessions = map[string]*Session{}
			m.mu.Unlock()
			for _, s := range all {
				s.close()
			}
			return
		case <-t.C:
			m.tick()
		}
	}
}

func (m *Manager) tick() {
	m.mu.Lock()
	list := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	m.mu.Unlock()
	for _, s := range list {
		idle := time.Since(s.accessed())
		switch {
		case idle > m.RemoveIdle:
			m.Stop(s.ID)
		case idle > m.StopIdle:
			s.mu.Lock()
			s.killRun()
			s.mu.Unlock()
		default:
			s.throttle()
		}
	}
}

// Info describes the session.
func (s *Session) Info() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	in := Info{
		ID: s.ID, UserID: s.Params.UserID, ItemID: s.Params.ItemID, DeviceID: s.Params.DeviceID,
		Method: string(s.Params.Plan.Method), Reasons: s.Params.Plan.Reasons, Backend: string(s.hw.Backend), GPU: s.hw.Name,
		FellBack: s.fellBack, Created: s.Created, Position: s.Chunks[min(s.wanted, len(s.Chunks)-1)].Start,
	}
	if s.Params.Plan.Video == nil {
		in.Backend = "copy"
	}
	if r := s.run; r != nil {
		s.scan(r)
		select {
		case <-r.done:
			if r.err != nil {
				in.LastError = r.stderr.String()
			}
		default:
			in.Running, in.Paused = true, r.paused
		}
		if r.produced >= 0 && r.produced < len(s.Chunks) {
			c := s.Chunks[r.produced]
			in.Encoded = c.Start + c.Duration
		}
	}
	return in
}

func (s *Session) accessed() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastAccess
}

func (s *Session) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *Session) touch(n int) {
	s.lastAccess = time.Now()
	if n > s.wanted || n < s.wanted-3 {
		s.wanted = n
	}
}

func (s *Session) close() {
	s.mu.Lock()
	s.closed = true
	s.killRun()
	s.mu.Unlock()
	_ = os.RemoveAll(s.Dir)
}

// startRun starts FFmpeg at chunk n. Caller holds s.mu.
func (s *Session) startRun(n int) error {
	s.killRun()
	job := transcode.Job{
		Input: s.Params.Input, Plan: s.Params.Plan, Src: s.Params.Src,
		Start: s.Chunks[n].Start, StartChunk: n, StartLength: s.Chunks[n].Duration, OutDir: s.Dir, ExternalSubtitle: s.Params.ExternalSubtitle,
	}
	var pin *fsroot.Pinned
	if len(s.Params.Roots) > 0 && !strings.HasPrefix(job.Input, "bluray:") {
		p, err := fsroot.Pin(s.Params.Roots, job.Input)
		if err != nil {
			return fmt.Errorf("open input: %w", err)
		}
		pin = p
		defer pin.Close() // the child keeps its own copy of the descriptor
		job.Input = pin.Path
	}
	args := transcode.Args(job, s.hw)
	cmd := exec.Command(s.m.FFmpeg, args...)
	cmd.ExtraFiles = pin.Extra()
	r := &run{cmd: cmd, start: n, produced: n - 1, done: make(chan struct{}), stderr: &tail{max: 4096}}
	cmd.Stderr = r.stderr
	slot := s.Params.Plan.Video != nil
	if slot {
		if err := s.m.acquireSlot(s.Params.UserID); err != nil {
			return err
		}
	}
	if err := cmd.Start(); err != nil {
		if slot {
			s.m.releaseSlot(s.Params.UserID)
		}
		return fmt.Errorf("start ffmpeg: %w", err)
	}
	s.run = r
	go func() {
		r.err = cmd.Wait()
		if slot {
			s.m.releaseSlot(s.Params.UserID)
		}
		close(r.done)
	}()
	if s.m.Log != nil {
		s.m.Log.Debug("ffmpeg started", "session", s.ID, "chunk", n, "backend", s.hw.Backend)
	}
	return nil
}

// killRun stops FFmpeg. Caller holds s.mu.
func (s *Session) killRun() {
	r := s.run
	if r == nil {
		return
	}
	select {
	case <-r.done:
		return
	default:
	}
	if r.paused {
		resume(r.cmd.Process)
	}
	_ = r.cmd.Process.Kill()
	<-r.done
}

func (s *Session) chunkPath(n int) string { return filepath.Join(s.Dir, "c"+strconv.Itoa(n)+".m4s") }

// scan updates which chunks the current run has finished. Caller holds s.mu.
func (s *Session) scan(r *run) {
	for r.produced+1 < len(s.Chunks) {
		if _, err := os.Stat(s.chunkPath(r.produced + 1)); err != nil {
			return
		}
		r.produced++
	}
}

// throttle pauses FFmpeg when it is far ahead of the viewer.
func (s *Session) throttle() {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.run
	if r == nil {
		return
	}
	select {
	case <-r.done:
		return
	default:
	}
	s.scan(r)
	if r.produced < 0 {
		return
	}
	ahead := s.Chunks[min(r.produced, len(s.Chunks)-1)].Start - s.Chunks[min(s.wanted, len(s.Chunks)-1)].Start
	limit := s.m.Ahead.Seconds()
	switch {
	case !r.paused && ahead > limit:
		r.paused = pause(r.cmd.Process)
	case r.paused && ahead < limit/2:
		resume(r.cmd.Process)
		r.paused = false
	}
}

// Playlist is the media playlist: every chunk of the file, so players can
// seek anywhere; chunks are made on demand.
func (s *Session) Playlist() []byte {
	var b bytes.Buffer
	target := 1.0
	for _, c := range s.Chunks {
		target = math.Max(target, c.Duration)
	}
	fmt.Fprintf(&b, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:%d\n#EXT-X-PLAYLIST-TYPE:VOD\n", int(math.Ceil(target)))
	b.WriteString("#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-INDEPENDENT-SEGMENTS\n#EXT-X-MAP:URI=\"init.mp4\"\n")
	for i, c := range s.Chunks {
		fmt.Fprintf(&b, "#EXTINF:%.6f,\nc%d.m4s\n", c.Duration, i)
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return b.Bytes()
}

// Master is the multivariant playlist pointing at the media playlist.
func (s *Session) Master() []byte {
	p := s.Params
	var bw int64 = 8_000_000
	w, h := 0, 0
	if p.Plan.Video != nil {
		bw = p.Plan.Video.Bitrate + p.Plan.Audio.Bitrate
		w, h = p.Plan.Video.Width, p.Plan.Video.Height
	} else if p.Src.Video != nil {
		if p.Src.Bitrate > 0 {
			bw = p.Src.Bitrate
		}
		w, h = p.Src.Video.Width, p.Src.Video.Height
	}
	attrs := fmt.Sprintf("BANDWIDTH=%d", bw)
	if w > 0 && h > 0 {
		attrs += fmt.Sprintf(",RESOLUTION=%dx%d", w, h)
	}
	if c := Codecs(p.Plan, p.Src); c != "" {
		attrs += `,CODECS="` + c + `"`
	}
	// Muncher's subtitles come separately. Without this, Apple's players look for captions
	// inside the video and add a captions menu of their own.
	attrs += ",CLOSED-CAPTIONS=NONE"
	return []byte("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-INDEPENDENT-SEGMENTS\n#EXT-X-STREAM-INF:" + attrs + "\nmain.m3u8\n")
}

// Init waits for the initialisation segment.
func (s *Session) Init(ctx context.Context) (string, error) {
	s.mu.Lock()
	s.lastAccess = time.Now()
	start := 0
	if s.run != nil {
		start = s.run.start
	}
	s.mu.Unlock()
	path := filepath.Join(s.Dir, "init.mp4")
	// The init segment is complete once the first chunk of a run exists.
	if _, err := s.Chunk(ctx, start); err != nil {
		return "", err
	}
	if st, err := os.Stat(path); err != nil || st.Size() == 0 {
		return "", ErrChunkTimeout
	}
	return path, nil
}

// Chunk returns the file of chunk n, restarting FFmpeg there if the current
// run will not reach it soon.
func (s *Session) Chunk(ctx context.Context, n int) (string, error) {
	if n < 0 || n >= len(s.Chunks) {
		return "", ErrNoSession
	}
	path := s.chunkPath(n)
	deadline := time.Now().Add(60 * time.Second)
	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return "", ErrNoSession
		}
		s.touch(n)
		if _, err := os.Stat(path); err == nil {
			s.mu.Unlock()
			return path, nil
		}
		if err := s.ensure(n); err != nil {
			s.mu.Unlock()
			return "", err
		}
		s.mu.Unlock()
		if time.Now().After(deadline) {
			return "", ErrChunkTimeout
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// reach is how far ahead of the encoder a request may be before FFmpeg is
// restarted at the request instead of waited for.
const reach = 30.0

// ensure makes sure a run is producing chunk n. Caller holds s.mu.
func (s *Session) ensure(n int) error {
	r := s.run
	if r != nil {
		s.scan(r)
		select {
		case <-r.done:
			if r.err != nil && r.produced < r.start {
				// It failed before producing anything.
				if s.hw.Backend != transcode.Software && s.Params.Plan.Video != nil {
					// The next device in line, the processor last.
					next := transcode.Hardware{Backend: transcode.Software}
					if len(s.fallbacks) > 0 {
						next, s.fallbacks = s.fallbacks[0], s.fallbacks[1:]
					}
					what := string(s.hw.Backend)
					if s.hw.Name != "" {
						what = s.hw.Name + " (" + what + ")"
					}
					s.fellBack = fmt.Sprintf("%s failed: %s", what, r.stderr.String())
					if s.m.Log != nil {
						s.m.Log.Warn("hardware transcode failed; trying the next", "session", s.ID, "failed", what,
							"next", next.Backend, "device", next.Name, "err", r.stderr.String())
					}
					s.hw = next
					return s.startRun(n)
				}
				return fmt.Errorf("ffmpeg: %s", strings.TrimSpace(r.stderr.String()))
			}
			// Finished or stopped; start again if the chunk is still missing.
			return s.startRun(n)
		default:
		}
		ahead := s.Chunks[n].Start - s.Chunks[min(max(r.produced, r.start), len(s.Chunks)-1)].Start
		if n >= r.start && ahead <= reach {
			if r.paused {
				resume(r.cmd.Process)
				r.paused = false
			}
			return nil
		}
	}
	return s.startRun(n)
}

// Codecs is the RFC 6381 codec list of the stream, or "" when unsure (the
// player then reads it from the init segment).
func Codecs(p decision.Plan, src decision.Source) string {
	var parts []string
	switch {
	case p.Video != nil:
		parts = append(parts, avc1("High", levelFor(p.Video.Width, p.Video.Height)))
	case src.Video != nil:
		c := sourceVideoCodec(src.Video)
		if c == "" {
			return ""
		}
		parts = append(parts, c)
	}
	if p.Audio.Index >= 0 {
		switch p.Audio.Codec {
		case "aac":
			parts = append(parts, "mp4a.40.2")
		case "mp3":
			parts = append(parts, "mp4a.40.34")
		case "ac3":
			parts = append(parts, "ac-3")
		case "eac3":
			parts = append(parts, "ec-3")
		case "opus":
			parts = append(parts, "opus")
		case "flac":
			parts = append(parts, "fLaC")
		default:
			return ""
		}
	}
	return strings.Join(parts, ",")
}

func levelFor(w, h int) int {
	switch px := w * h; {
	case px <= 1280*720:
		return 31
	case px <= 1920*1088:
		return 41
	default:
		return 51
	}
}

func avc1(profile string, level int) string {
	idc, constraint := 100, 0
	switch strings.ToLower(profile) {
	case "constrained baseline":
		idc, constraint = 66, 0xE0
	case "baseline":
		idc = 66
	case "main":
		idc = 77
	case "high":
		idc = 100
	default:
		return ""
	}
	return fmt.Sprintf("avc1.%02X%02X%02X", idc, constraint, level)
}

func sourceVideoCodec(v *decision.Video) string {
	switch v.Codec {
	case "h264":
		if v.Level <= 0 {
			return ""
		}
		return avc1(v.Profile, v.Level)
	case "hevc":
		if v.Level <= 0 {
			return ""
		}
		switch v.Profile {
		case "Main":
			return fmt.Sprintf("hvc1.1.6.L%d.B0", v.Level)
		case "Main 10":
			return fmt.Sprintf("hvc1.2.4.L%d.B0", v.Level)
		}
	}
	return ""
}

// tail keeps the end of FFmpeg's error output.
type tail struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := strings.TrimSpace(string(t.buf))
	if i := strings.LastIndex(s, "\n"); i >= 0 && len(s)-i > 20 {
		s = s[i+1:]
	}
	return s
}
