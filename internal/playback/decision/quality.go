package decision

// Level is one step of the quality list the player offers. The same ids are
// what an admin sets as a person's ceiling and what a person picks as their
// default, so a ceiling means the same thing in the web app, in the native
// apps and in the decision.
type Level struct {
	ID         string
	MaxBitrate int64 // bits per second for the whole stream; 0: as the file is
	MaxWidth   int   // 0: no limit
}

// Original is the "no conversion" level; it limits nothing.
const Original = "original"

// Levels lists the steps from the highest quality to the lowest.
var Levels = []Level{
	{Original, 0, 0},
	{"1080p", 9_000_000, 1920},
	{"720p", 4_500_000, 1280},
	{"720p-low", 2_200_000, 1280},
	{"480p", 1_100_000, 854},
}

// LevelOf finds a level by id.
func LevelOf(id string) (Level, bool) {
	for _, l := range Levels {
		if l.ID == id {
			return l, true
		}
	}
	return Level{}, false
}

// ValidLevel accepts a known level, or "" (none chosen).
func ValidLevel(id string) bool {
	if id == "" {
		return true
	}
	_, ok := LevelOf(id)
	return ok
}

// rank orders levels: 0 is the highest quality. "" counts as Original; an
// id nobody knows counts as the lowest, so a damaged setting never opens
// a limit.
func rank(id string) int {
	if id == "" {
		return 0
	}
	for i, l := range Levels {
		if l.ID == id {
			return i
		}
	}
	return len(Levels) - 1
}

// Exceeds reports whether level a is a higher quality than b.
func Exceeds(a, b string) bool { return rank(a) < rank(b) }

// Lower is the lower quality of two levels; "" is no choice, so the other
// one wins.
func Lower(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	case rank(a) >= rank(b):
		return a
	}
	return b
}

// ceilingLevel is the level a ceiling stands for; ok is false when it
// limits nothing.
func ceilingLevel(id string) (Level, bool) {
	if id == "" || id == Original {
		return Level{}, false
	}
	l, ok := LevelOf(id)
	if !ok {
		l = Levels[len(Levels)-1]
	}
	return l, true
}

// capped applies the request's ceiling to what the viewer asked for: the
// bit rate and width can only go down, whatever the client sent.
func (r Request) capped() Request {
	c, ok := ceilingLevel(r.Ceiling)
	if !ok {
		return r
	}
	if r.MaxBitrate <= 0 || r.MaxBitrate > c.MaxBitrate {
		r.MaxBitrate = c.MaxBitrate
	}
	if r.MaxWidth <= 0 || r.MaxWidth > c.MaxWidth {
		r.MaxWidth = c.MaxWidth
	}
	return r
}

// overCeiling reports whether the picture is wider than the ceiling lets
// through, which no copy of the stream can fix.
func (r Request) overCeiling(v *Video) bool {
	c, ok := ceilingLevel(r.Ceiling)
	return ok && v != nil && c.MaxWidth > 0 && v.Width > c.MaxWidth
}

// OverCeiling reports whether a file, played as it is, would go above a
// ceiling: its picture is wider, or the whole file's bit rate higher. Callers
// that hand a file out without asking Decide (an app that plays what it is
// given) use it to refuse that.
func OverCeiling(src Source, ceiling string) bool {
	if src.Video == nil {
		return false
	}
	r := Request{Ceiling: ceiling}.capped()
	if ceiling == "" || r.MaxBitrate == 0 {
		return false
	}
	return r.overCeiling(src.Video) || src.Bitrate > r.MaxBitrate || src.Bitrate <= 0
}

// limited reports whether the request's ceiling limits anything. A file
// whose bit rate is not known cannot be shown to be within a limit, so it
// counts as over it.
func (r Request) limited() bool {
	_, ok := ceilingLevel(r.Ceiling)
	return ok
}
