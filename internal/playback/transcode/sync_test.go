package transcode

import (
	"slices"
	"strings"
	"testing"

	"muncher/internal/playback/decision"
)

// Converted video with copied audio, started mid-file (resume or seek): the
// copied audio must not begin at the keyframe before the start, seconds
// ahead of the picture, or the player's clock (and the subtitles on it)
// runs that much off.
func TestCopiedAudioStartsWithConvertedVideo(t *testing.T) {
	chrome, _ := decision.BuiltIn("chrome")
	hi10 := decision.Source{Container: "mkv",
		Video: &decision.Video{Index: 0, Codec: "h264", Profile: "High 10", Width: 1920, Height: 1080, BitDepth: 10},
		Audio: []decision.Audio{{Index: 1, Codec: "aac", Channels: 2, Default: true}}}
	avc := hi10
	avc.Video = &decision.Video{Index: 0, Codec: "h264", Profile: "High", Width: 1920, Height: 1080, BitDepth: 8}

	cases := []struct {
		name  string
		src   decision.Source
		start float64
		want  bool
	}{
		{"converted, from 19:30", hi10, 1170, true},
		{"converted, from the start", hi10, 0, false},
		{"video copied too, from a keyframe", avc, 1170, false},
	}
	for _, c := range cases {
		plan := decision.Decide(c.src, chrome, decision.Request{AudioIndex: -1})
		if !plan.Audio.Copy {
			t.Fatalf("%s: audio should be copied: %+v", c.name, plan.Audio)
		}
		args := Args(Job{Input: "/m/in.mkv", Plan: plan, Src: c.src, Start: c.start, OutDir: "/tmp/s"}, Hardware{Backend: Software})
		got := slices.Contains(args, "-copypriorss:a")
		if got != c.want {
			t.Errorf("%s: -copypriorss:a %v, want %v\n%s", c.name, got, c.want, strings.Join(args, " "))
		}
	}
}
