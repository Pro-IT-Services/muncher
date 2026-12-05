package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"muncher/internal/domain"
	"muncher/internal/playback/decision"
	"muncher/internal/probe"
)

// Defaults and limits of the player preferences kept in /me/prefs.
const (
	defaultStillWatching = 3  // episodes in a row before "Are you still watching?"
	maxStillWatching     = 20 // 0 turns the question off
	defaultSkipSeconds   = 10
	minSkipSeconds       = 5
	maxSkipSeconds       = 60

	defaultReplayGain = "auto" // off, track, album or auto
	defaultUntaggedDb = -6     // level for songs without ReplayGain tags
	minUntaggedDb     = -20
	maxUntaggedDb     = 0
)

var replayGainModes = []string{"off", "track", "album", "auto"}

// audioFormatOf is the badge of an audio stream ("" for other kinds).
func audioFormatOf(st *domain.Stream) string {
	if st.Kind != "audio" {
		return ""
	}
	return probe.AudioFormat(st.Codec, st.Profile, st.Title)
}

// playPrefs are a person's player preferences with defaults filled in.
type playPrefs struct {
	StillWatchingAfter int
	SkipBack, SkipFwd  int
	QualityHome        string
	QualityAway        string
	ReplayGain         string
	UntaggedDb         int
	Gapless            bool
	MusicSaved         bool // the person has saved music settings before
}

// playPrefsOf reads the stored preferences; anything missing or out of range
// is the default (a hand-edited or older value never breaks the player).
func playPrefsOf(stored string) playPrefs {
	var raw struct {
		StillWatchingAfter *int    `json:"stillWatchingAfter"`
		SkipBackSeconds    *int    `json:"skipBackSeconds"`
		SkipForwardSeconds *int    `json:"skipForwardSeconds"`
		DefaultQualityHome string  `json:"defaultQualityHome"`
		DefaultQualityAway string  `json:"defaultQualityAway"`
		ReplayGainMode     *string `json:"replayGainMode"`
		UntaggedGainDb     *int    `json:"untaggedGainDb"`
		Gapless            *bool   `json:"gapless"`
	}
	_ = json.Unmarshal([]byte(stored), &raw)
	p := playPrefs{StillWatchingAfter: defaultStillWatching, SkipBack: defaultSkipSeconds, SkipFwd: defaultSkipSeconds,
		ReplayGain: defaultReplayGain, UntaggedDb: defaultUntaggedDb, Gapless: true}
	p.MusicSaved = raw.ReplayGainMode != nil || raw.UntaggedGainDb != nil || raw.Gapless != nil
	if v := raw.ReplayGainMode; v != nil && slices.Contains(replayGainModes, *v) {
		p.ReplayGain = *v
	}
	if v := raw.UntaggedGainDb; v != nil && *v >= minUntaggedDb && *v <= maxUntaggedDb {
		p.UntaggedDb = *v
	}
	if v := raw.Gapless; v != nil {
		p.Gapless = *v
	}
	if v := raw.StillWatchingAfter; v != nil && *v >= 0 && *v <= maxStillWatching {
		p.StillWatchingAfter = *v
	}
	if v := raw.SkipBackSeconds; v != nil && *v >= minSkipSeconds && *v <= maxSkipSeconds {
		p.SkipBack = *v
	}
	if v := raw.SkipForwardSeconds; v != nil && *v >= minSkipSeconds && *v <= maxSkipSeconds {
		p.SkipFwd = *v
	}
	if decision.ValidLevel(raw.DefaultQualityHome) {
		p.QualityHome = raw.DefaultQualityHome
	}
	if decision.ValidLevel(raw.DefaultQualityAway) {
		p.QualityAway = raw.DefaultQualityAway
	}
	return p
}

// playPrefsIn is what PUT /me/prefs may change of them; left out keeps.
type playPrefsIn struct {
	StillWatchingAfter *int    `json:"stillWatchingAfter"`
	SkipBackSeconds    *int    `json:"skipBackSeconds"`
	SkipForwardSeconds *int    `json:"skipForwardSeconds"`
	DefaultQualityHome *string `json:"defaultQualityHome"`
	DefaultQualityAway *string `json:"defaultQualityAway"`
	ReplayGainMode     *string `json:"replayGainMode"`
	UntaggedGainDb     *int    `json:"untaggedGainDb"`
	Gapless            *bool   `json:"gapless"`
}

// apply checks the changes and writes them into the stored preferences. A
// person may pick any default up to the ceiling an admin set for them, and
// below it, never above.
func (in playPrefsIn) apply(all map[string]any, u *domain.User) error {
	if v := in.StillWatchingAfter; v != nil {
		if *v < 0 || *v > maxStillWatching {
			return errors.New("stillWatchingAfter is 0 (off) to 20 episodes")
		}
		all["stillWatchingAfter"] = *v
	}
	for key, v := range map[string]*int{"skipBackSeconds": in.SkipBackSeconds, "skipForwardSeconds": in.SkipForwardSeconds} {
		if v == nil {
			continue
		}
		if *v < minSkipSeconds || *v > maxSkipSeconds {
			return errors.New(key + " is 5 to 60 seconds")
		}
		all[key] = *v
	}
	if v := in.ReplayGainMode; v != nil {
		if !slices.Contains(replayGainModes, *v) {
			return errors.New("replayGainMode is off, track, album or auto")
		}
		all["replayGainMode"] = *v
	}
	if v := in.UntaggedGainDb; v != nil {
		if *v < minUntaggedDb || *v > maxUntaggedDb {
			return errors.New("untaggedGainDb is -20 to 0 dB")
		}
		all["untaggedGainDb"] = *v
	}
	if v := in.Gapless; v != nil {
		all["gapless"] = *v
	}
	for _, q := range []struct {
		key     string
		v       *string
		ceiling string
	}{
		{"defaultQualityHome", in.DefaultQualityHome, u.MaxQualityHome},
		{"defaultQualityAway", in.DefaultQualityAway, u.MaxQualityAway},
	} {
		if q.v == nil {
			continue
		}
		if !decision.ValidLevel(*q.v) {
			return errors.New(q.key + " is a level of the quality list: original, 1080p, 720p, 720p-low or 480p")
		}
		if decision.Exceeds(*q.v, q.ceiling) && q.ceiling != "" {
			return errors.New(q.key + " is above the limit set for your account")
		}
		if *q.v == "" {
			delete(all, q.key)
		} else {
			all[q.key] = *q.v
		}
	}
	return nil
}

// ceilingFor is the quality ceiling an admin set for a person on this kind
// of connection; "" is none. Admins are not limited.
func ceilingFor(u *domain.User, home bool) string {
	if u.Role.IsAdmin() {
		return ""
	}
	if home {
		return u.MaxQualityHome
	}
	return u.MaxQualityAway
}

// qualityFor settles the quality of a playback start. A level the client
// names wins over the raw limits it sends; a client that asks for nothing
// gets the person's default for this connection. The ceiling is not applied
// here but passed on to the decision, which holds it whatever the numbers.
// Home is decided from the connection alone, through the trusted proxies
// (homeNetwork: forwarded.Local, and in a container only loopback or a trusted
// proxy), never from anything the client sends.
func (s *server) qualityFor(r *http.Request, u *domain.User, level string, rate int64, width int) (outRate int64, outWidth int, chosen, ceiling string, err error) {
	home := homeNetwork(r, inContainer())
	ceiling = ceilingFor(u, home)
	if level != "" && !decision.ValidLevel(level) {
		return 0, 0, "", "", errors.New("unknown quality level")
	}
	if level == "" && rate == 0 && width == 0 {
		p := playPrefsOf(u.Prefs)
		if home {
			level = p.QualityHome
		} else {
			level = p.QualityAway
		}
	}
	if l, ok := decision.LevelOf(level); ok {
		rate, width = l.MaxBitrate, l.MaxWidth
	}
	chosen = decision.Lower(level, ceiling)
	if chosen == "" {
		chosen = decision.Original
	}
	return rate, width, chosen, ceiling, nil
}

// streamAllowed reports whether a file may be sent as it is to this
// person on this connection: not when it is above the ceiling an admin set
// (the playback decision converts such files instead). Downloads are a
// separate right and are not checked here.
func (s *server) streamAllowed(r *http.Request, u *domain.User, f *domain.MediaFile) bool {
	ceiling := ceilingFor(u, homeNetwork(r, inContainer()))
	if ceiling == "" {
		return true
	}
	streams, err := s.Store.Media().ListStreams(r.Context(), f.ID)
	if err != nil {
		return false
	}
	return !decision.OverCeiling(decision.FromStreams(f, streams), ceiling)
}
