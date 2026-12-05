package probe

import "testing"

// Audio streams as ffprobe writes them (codec_name, profile, tags.title),
// from FFmpeg 7 and from older builds that do not name the object layer.
const formatSample = `{
 "streams": [
  {"index":1,"codec_name":"truehd","codec_type":"audio","channels":8,"profile":"Dolby TrueHD + Dolby Atmos","tags":{"language":"eng"}},
  {"index":2,"codec_name":"truehd","codec_type":"audio","channels":8,"tags":{"language":"eng","title":"English TrueHD Atmos 7.1"}},
  {"index":3,"codec_name":"truehd","codec_type":"audio","channels":6,"tags":{"language":"fra"}},
  {"index":4,"codec_name":"eac3","codec_type":"audio","channels":6,"profile":"Dolby Digital Plus + Dolby Atmos","tags":{"language":"eng"}},
  {"index":5,"codec_name":"eac3","codec_type":"audio","channels":6,"tags":{"language":"eng"}},
  {"index":6,"codec_name":"dts","codec_type":"audio","channels":8,"profile":"DTS-HD MA + DTS:X","tags":{"language":"eng"}},
  {"index":7,"codec_name":"dts","codec_type":"audio","channels":8,"profile":"DTS-HD MA","tags":{"language":"eng"}},
  {"index":8,"codec_name":"dts","codec_type":"audio","channels":6,"profile":"DTS","tags":{"language":"eng"}},
  {"index":9,"codec_name":"dts","codec_type":"audio","channels":6,"profile":"DTS-HD HRA","tags":{"language":"eng"}},
  {"index":10,"codec_name":"ac3","codec_type":"audio","channels":6,"tags":{"language":"eng","title":"Atmos?"}},
  {"index":11,"codec_name":"aac","codec_type":"audio","channels":2,"profile":"LC","tags":{"language":"eng"}},
  {"index":12,"codec_name":"flac","codec_type":"audio","channels":2,"tags":{"language":"eng"}}
 ],
 "format": {"format_name":"matroska,webm","duration":"7000.1","bit_rate":"60000000"}
}`

func TestAudioFormatTitleFallback(t *testing.T) {
	for _, tc := range []struct{ codec, profile, title, want string }{
		{"truehd", "", "TrueHD Atmos 7.1", FormatAtmos},
		{"eac3", "", "Dolby Atmos", FormatAtmos},
		{"truehd", "", "TrueHD, no Atmos", FormatTrueHD},
		{"truehd", "", "Atmos Downmix 5.1", FormatTrueHD},
		{"eac3", "", "NO ATMOS", FormatEAC3},
		// With a profile the title is not believed.
		{"truehd", "Dolby TrueHD", "Atmos", FormatTrueHD},
		{"eac3", "Dolby Digital Plus", "Atmos", FormatEAC3},
	} {
		if got := AudioFormat(tc.codec, tc.profile, tc.title); got != tc.want {
			t.Errorf("%+v: %q", tc, got)
		}
	}
}

func TestAudioFormatFromProbe(t *testing.T) {
	r, err := Parse([]byte(formatSample), ".mkv")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		FormatAtmos, FormatAtmos, FormatTrueHD, FormatAtmos, FormatEAC3,
		FormatDTSX, FormatDTSHDMA, FormatDTS, FormatDTS, "", "", "",
	}
	if len(r.Streams) != len(want) {
		t.Fatalf("%d streams", len(r.Streams))
	}
	for i, s := range r.Streams {
		if got := AudioFormat(s.Codec, s.Profile, s.Title); got != want[i] {
			t.Errorf("stream %d (%s, %q, %q): %q, want %q", s.Index, s.Codec, s.Profile, s.Title, got, want[i])
		}
	}
	for code := range FormatLabels {
		if FormatLabels[code] == "" {
			t.Errorf("no label for %s", code)
		}
	}
}
