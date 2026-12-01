// Package decision chooses how a file reaches a client: played as it is,
// remuxed (video copied, audio and container adapted) or transcoded. It is
// a pure function of the source, the client's profile and the request, so
// every playback bug can become a fixture in the matrix test.
package decision

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// VideoCaps is what a client can decode for one video codec.
type VideoCaps struct {
	// Profiles lists accepted codec profiles as ffprobe names them
	// ("High", "Main 10"); empty accepts any.
	Profiles []string `yaml:"profiles,omitempty" json:"profiles,omitempty"`
	// MaxLevel is the highest level as ffprobe reports it (H.264 41 = 4.1,
	// HEVC 153 = 5.1); 0 is unlimited.
	MaxLevel    int `yaml:"maxLevel,omitempty" json:"maxLevel,omitempty"`
	MaxBitDepth int `yaml:"maxBitDepth,omitempty" json:"maxBitDepth,omitempty"` // 0 means 8
	// HDR lists dynamic ranges shown correctly ("HDR10", "HLG", "Dolby Vision").
	// Anything else is tone mapped to SDR.
	HDR       []string `yaml:"hdr,omitempty" json:"hdr,omitempty"`
	MaxWidth  int      `yaml:"maxWidth,omitempty" json:"maxWidth,omitempty"`
	MaxHeight int      `yaml:"maxHeight,omitempty" json:"maxHeight,omitempty"`
}

// AudioCaps is what a client can decode for one audio codec.
type AudioCaps struct {
	MaxChannels int `yaml:"maxChannels,omitempty" json:"maxChannels,omitempty"` // 0 means 2
}

// Profile describes a client. Built-in profiles are YAML files; a client
// can also send its own (a browser tests what it can play).
type Profile struct {
	Name string `yaml:"name" json:"name"`
	// Containers the client plays directly from a file.
	Containers []string `yaml:"containers" json:"containers"`
	// Video and Audio codecs the client decodes, keyed by ffprobe codec name.
	Video map[string]VideoCaps `yaml:"video" json:"video"`
	Audio map[string]AudioCaps `yaml:"audio" json:"audio"`
	// HLS lists the codecs accepted inside fMP4 HLS streams (remux and
	// transcode). Empty means the same as Video and Audio.
	HLSVideo []string `yaml:"hlsVideo,omitempty" json:"hlsVideo,omitempty"`
	HLSAudio []string `yaml:"hlsAudio,omitempty" json:"hlsAudio,omitempty"`
	// AudioTrackSwitch is true when the client can pick a non-default audio
	// track in a file it plays directly (browsers cannot, except Safari).
	AudioTrackSwitch bool `yaml:"audioTrackSwitch,omitempty" json:"audioTrackSwitch,omitempty"`
	// TextSubtitles: the client shows WebVTT tracks. ImageSubtitles: it
	// renders PGS/VobSub itself; otherwise they are burned in.
	TextSubtitles  bool `yaml:"textSubtitles,omitempty" json:"textSubtitles,omitempty"`
	ImageSubtitles bool `yaml:"imageSubtitles,omitempty" json:"imageSubtitles,omitempty"`
}

func (p *Profile) videoCaps(codec string) (VideoCaps, bool) {
	c, ok := p.Video[codec]
	return c, ok
}

func (p *Profile) hlsVideo(codec string) bool {
	if len(p.HLSVideo) == 0 {
		_, ok := p.Video[codec]
		return ok
	}
	return slices.Contains(p.HLSVideo, codec)
}

func (p *Profile) hlsAudio(codec string) bool {
	if len(p.HLSAudio) == 0 {
		_, ok := p.Audio[codec]
		return ok
	}
	return slices.Contains(p.HLSAudio, codec)
}

// Validate checks a profile, built-in or sent by a client.
func (p *Profile) Validate() error {
	if len(p.Name) > 100 || len(p.Containers) > 30 || len(p.Video) > 30 || len(p.Audio) > 40 ||
		len(p.HLSVideo) > 30 || len(p.HLSAudio) > 40 {
		return fmt.Errorf("profile too large")
	}
	if !p.hlsAudio("aac") {
		return fmt.Errorf("profile %q: every client must accept AAC audio", p.Name)
	}
	if !p.hlsVideo("h264") {
		return fmt.Errorf("profile %q: every client must accept H.264 in HLS", p.Name)
	}
	for _, s := range append(append([]string{}, p.Containers...), append(p.HLSVideo, p.HLSAudio...)...) {
		if s == "" || len(s) > 30 || strings.ContainsAny(s, " \t\n/\\\"") {
			return fmt.Errorf("profile %q: bad name %q", p.Name, s)
		}
	}
	return nil
}

//go:embed profiles/*.yaml
var profileFS embed.FS

var builtin = func() map[string]*Profile {
	out := map[string]*Profile{}
	entries, err := fs.Glob(profileFS, "profiles/*.yaml")
	if err != nil {
		panic(err)
	}
	for _, e := range entries {
		raw, _ := profileFS.ReadFile(e)
		var p Profile
		if err := yaml.Unmarshal(raw, &p); err != nil {
			panic(fmt.Sprintf("profile %s: %v", e, err))
		}
		if err := p.Validate(); err != nil {
			panic(err)
		}
		out[strings.TrimSuffix(path.Base(e), ".yaml")] = &p
	}
	return out
}()

// BuiltIn returns a built-in profile by key ("chrome", "safari" …).
func BuiltIn(key string) (*Profile, bool) {
	p, ok := builtin[key]
	if !ok {
		return nil, false
	}
	cp := *p
	return &cp, true
}

// BuiltInKeys lists the built-in profiles.
func BuiltInKeys() []string {
	keys := make([]string, 0, len(builtin))
	for k := range builtin {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
