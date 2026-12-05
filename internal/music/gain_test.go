package music

import (
	"math"
	"testing"
)

func near(p *float64, want float64) bool { return p != nil && math.Abs(*p-want) < 0.001 }

func TestGainFromTags(t *testing.T) {
	cases := []struct {
		name string
		tags map[string]string
		tg   float64 // 999: not tagged
		tp   float64
		ag   float64
		ap   float64
	}{
		{"flac vorbis comments", map[string]string{
			"REPLAYGAIN_TRACK_GAIN": "-6.48 dB", "REPLAYGAIN_TRACK_PEAK": "0.988553",
			"REPLAYGAIN_ALBUM_GAIN": "-7.10 dB", "REPLAYGAIN_ALBUM_PEAK": "1.000000"}, -6.48, 0.988553, -7.10, 1},
		{"id3 TXXX through ffprobe, mixed case, no unit", map[string]string{
			"replaygain_track_gain": "+3.2", "ReplayGain_Track_Peak": "0.5"}, 3.2, 0.5, 999, 999},
		{"spaces in the names and no space before dB", map[string]string{
			"REPLAYGAIN TRACK GAIN": "-1dB", "replaygain-album-gain": "-2 DB"}, -1, 999, -2, 999},
		{"comma decimal and unicode minus", map[string]string{
			"REPLAYGAIN_TRACK_GAIN": "−6,5 dB", "REPLAYGAIN_TRACK_PEAK": "0,9"}, -6.5, 0.9, 999, 999},
		// Opus: Q7.8 relative to -23 LUFS; -1280 = -5 dB, +5 dB for ReplayGain 2's -18 LUFS = 0.
		{"opus r128", map[string]string{"R128_TRACK_GAIN": "-1280", "R128_ALBUM_GAIN": "256"}, 0, 999, 6, 999},
		{"replaygain wins over r128", map[string]string{"REPLAYGAIN_TRACK_GAIN": "-3 dB", "R128_TRACK_GAIN": "0"}, -3, 999, 999, 999},
		{"garbage", map[string]string{"REPLAYGAIN_TRACK_GAIN": "loud", "REPLAYGAIN_TRACK_PEAK": "NaN",
			"REPLAYGAIN_ALBUM_GAIN": "1e9", "REPLAYGAIN_ALBUM_PEAK": "-1"}, 999, 999, 999, 999},
		{"absurd values", map[string]string{"REPLAYGAIN_TRACK_GAIN": "-500 dB", "REPLAYGAIN_TRACK_PEAK": "1000000",
			"R128_ALBUM_GAIN": "99999"}, 999, 999, 999, 999},
		{"empty", map[string]string{}, 999, 999, 999, 999},
	}
	check := func(name, what string, p *float64, want float64) {
		t.Helper()
		if want == 999 {
			if p != nil {
				t.Errorf("%s: %s = %v, want none", name, what, *p)
			}
			return
		}
		if !near(p, want) {
			t.Errorf("%s: %s = %v, want %v", name, what, p, want)
		}
	}
	for _, c := range cases {
		g := GainFromTags(c.tags)
		check(c.name, "track gain", g.TrackGain, c.tg)
		check(c.name, "track peak", g.TrackPeak, c.tp)
		check(c.name, "album gain", g.AlbumGain, c.ag)
		check(c.name, "album peak", g.AlbumPeak, c.ap)
	}
	if GainFromTags(map[string]string{"title": "x"}).Any() {
		t.Fatal("no loudness tags counted as tagged")
	}
}

func TestGainKeyCollisions(t *testing.T) {
	// The upper-case standard spelling wins, whatever the map order.
	for i := 0; i < 50; i++ {
		g := GainFromTags(map[string]string{"replaygain_track_gain": "-1 dB", "REPLAYGAIN_TRACK_GAIN": "-2 dB", "ReplayGain_Track_Gain": "-3 dB"})
		if !near(g.TrackGain, -2) {
			t.Fatalf("collision: %v", g.TrackGain)
		}
	}
	// A tagged peak stays when the gain comes from iTunNORM.
	g := GainFromTags(map[string]string{"REPLAYGAIN_TRACK_PEAK": "0.7", "iTunNORM": " 00000064 00000064 0 0 0 0 00004000 00004000 0 0"})
	if !near(g.TrackGain, 10) || !near(g.TrackPeak, 0.7) {
		t.Fatalf("iTunNORM with a tagged peak: %+v", g)
	}
}

func TestSoundCheck(t *testing.T) {
	// 1000 is 0 dB; 100 is 10 dB louder to correct; the peak is 16384/32768.
	g := GainFromTags(map[string]string{"iTunNORM": " 00000064 00000064 00000000 00000000 00000000 00000000 00004000 00004000 00000000 00000000"})
	if !near(g.TrackGain, 10) || !near(g.TrackPeak, 0.5) || g.AlbumGain != nil {
		t.Fatalf("iTunNORM: %+v", g)
	}
	if GainFromTags(map[string]string{"iTunNORM": "zz"}).Any() || GainFromTags(map[string]string{"iTunNORM": "00000000 00000000"}).Any() {
		t.Fatal("broken iTunNORM counted")
	}
}

func TestGaplessFromTags(t *testing.T) {
	g := GaplessFromTags(map[string]string{"iTunSMPB": " 00000000 00000840 000001CC 00000000009A8DB4 00000000 00000000"})
	if g.DelaySamples != 0x840 || g.PaddingSamples != 0x1cc || g.Samples != 0x9a8db4 {
		t.Fatalf("iTunSMPB: %+v", g)
	}
	for _, bad := range []string{"", "0 1 2", "00000000 zz 00 00", "00000000 FFFFFFFF 0 0", "00000000 -1 0 0"} {
		if g := GaplessFromTags(map[string]string{"iTunSMPB": bad}); g != (Gapless{}) {
			t.Errorf("%q: %+v", bad, g)
		}
	}
}
