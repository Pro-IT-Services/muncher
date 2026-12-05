package music

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestParseLRC(t *testing.T) {
	src := "\xef\xbb\xbf[ti:Airbag]\r\n[ar:Radiohead]\r\n[al:OK Computer]\r\n[by:someone]\r\n" +
		"[00:12.00]In the next world war\r\n" +
		"[00:15.5]In a jackknifed juggernaut\n" +
		"[01:02.250][00:30.1] I am born again \n" + // two stamps, one text
		"[00:40:50]colon fraction\n" +
		"[1:00:00.5]an hour in\n" +
		"[00:50.00]<00:50.00>word <00:50.40>timed <00:50.80>line\n" +
		"[00:55.00]\n" + // an empty line marks a pause
		"[Chorus]\n" + // not a stamp, not a tag
		"no stamp here\n" +
		"[99:99.00]bad seconds\n" +
		"[00:61.00]bad seconds again\n"
	l, ok := ParseLRC(src)
	if !ok || !l.Synced || l.Title != "Airbag" || l.Artist != "Radiohead" || l.Album != "OK Computer" {
		t.Fatalf("parse: %v %+v", ok, l)
	}
	want := []Line{
		{12000, "In the next world war"}, {15500, "In a jackknifed juggernaut"}, {30100, "I am born again"},
		{40500, "colon fraction"}, {50000, "word timed line"}, {55000, ""}, {62250, "I am born again"},
		{3600500, "an hour in"},
	}
	// "[99:99.00]" has 99 seconds: refused. "[00:61.00]" likewise.
	if !reflect.DeepEqual(l.Lines, want) {
		t.Fatalf("lines:\n got  %v\n want %v", l.Lines, want)
	}
}

func TestParseLRCOffset(t *testing.T) {
	l, ok := ParseLRC("[offset:+500]\n[00:01.00]a\n[00:00.20]b\n[00:03.00]c")
	if !ok || l.Lines[0].StartMs != 0 || l.Lines[1].StartMs != 500 || l.Lines[2].StartMs != 2500 {
		t.Fatalf("positive offset: %+v", l.Lines)
	}
	l, _ = ParseLRC("[offset:-250]\n[00:01.00]a")
	if l.Lines[0].StartMs != 1250 {
		t.Fatalf("negative offset: %+v", l.Lines)
	}
	l, _ = ParseLRC("[offset:abc]\n[offset:99999999999]\n[00:01.00]a")
	if l.Lines[0].StartMs != 1000 {
		t.Fatalf("bad offset: %+v", l.Lines)
	}
}

func TestParseLRCNotLRC(t *testing.T) {
	for _, s := range []string{"", "   \n\n", "just words\nmore words", "[Verse 1]\nwords", "[ti:Only a tag]\n", "[00:xx.00]nope", "[0:0:0:0]x"} {
		if l, ok := ParseLRC(s); ok {
			t.Errorf("%q parsed as LRC: %+v", s, l)
		}
	}
}

func TestParseFallsBackToPlain(t *testing.T) {
	l := Parse("\n\nFirst line\r\nSecond   line\n\n\n\nThird\n\n")
	if l.Synced || !reflect.DeepEqual(l.Lines, []Line{{-1, "First line"}, {-1, "Second line"}, {-1, ""}, {-1, "Third"}}) {
		t.Fatalf("plain: %+v", l)
	}
	if l := Parse("[00:01.00]x"); !l.Synced {
		t.Fatal("synced lyrics read as plain")
	}
	if !Parse("   \n").Empty() || Parse("a").Empty() {
		t.Fatal("Empty")
	}
}

func TestLyricsHostileInput(t *testing.T) {
	// Markup stays text; control characters and bidi overrides go.
	l := Parse("<script>alert(1)</script>\x00\x07‮reversed\x1b[31m")
	if len(l.Lines) != 1 || strings.ContainsAny(l.Lines[0].Text, "\x00\x07\x1b‮") || !strings.Contains(l.Lines[0].Text, "<script>") {
		t.Fatalf("hostile: %v", l.Lines)
	}
	// Invalid UTF-8 is made valid.
	if s := Parse("ok \xff\xfe bytes").Lines[0].Text; !strings.Contains(s, "ok") {
		t.Fatalf("invalid utf-8: %q", s)
	}
	// A very long line is cut.
	if got := Parse(strings.Repeat("a", 100000)).Lines[0].Text; len([]rune(got)) != maxLineRunes {
		t.Fatalf("long line: %d", len(got))
	}
	// Many stamps in front of one line are limited.
	many := strings.Repeat("[00:01.00]", 10000) + "x"
	if l, _ := ParseLRC(many); len(l.Lines) != maxStampsLine {
		t.Fatalf("stamps per line: %d", len(l.Lines))
	}
	// A huge file: bounded lines, and quick.
	var b strings.Builder
	for i := 0; i < 200000; i++ {
		b.WriteString("[00:01.00]line\n")
	}
	if l, _ := ParseLRC(b.String()); len(l.Lines) != MaxLyricsLines {
		t.Fatalf("lines of a huge file: %d", len(l.Lines))
	}
	if l := ParsePlain(strings.Repeat("x\n", 200000)); len(l.Lines) != MaxLyricsLines {
		t.Fatalf("plain lines of a huge file: %d", len(l.Lines))
	}
	// Absurd stamps are refused rather than overflowing.
	if _, ok := ParseLRC("[1000:00.0]x"); ok {
		t.Fatal("a stamp beyond a day was accepted")
	}
	if _, ok := ParseLRC("[99999999999999999999:00.00]x"); ok {
		t.Fatal("overflowing stamp accepted")
	}
}

func TestDecodeText(t *testing.T) {
	if got := DecodeText([]byte("\xef\xbb\xbfMeine Nacht")); got != "Meine Nacht" {
		t.Fatalf("utf-8 bom: %q", got)
	}
	if got := DecodeText([]byte("Nuit d\xe9j\xe0 vu")); got != "Nuit déjà vu" {
		t.Fatalf("windows-1252: %q", got)
	}
	le := []byte{0xff, 0xfe}
	for _, u := range utf16.Encode([]rune("Zażółć [00:01.00]")) {
		le = append(le, byte(u), byte(u>>8))
	}
	if got := DecodeText(le); got != "Zażółć [00:01.00]" {
		t.Fatalf("utf-16le: %q", got)
	}
	be := []byte{0xfe, 0xff}
	for _, u := range utf16.Encode([]rune("Žluťoučký")) {
		be = append(be, byte(u>>8), byte(u))
	}
	if got := DecodeText(be); got != "Žluťoučký" {
		t.Fatalf("utf-16be: %q", got)
	}
	if got := DecodeText(append([]byte{0xff, 0xfe}, 'a')); got != "" { // a lone half unit
		t.Fatalf("truncated utf-16: %q", got)
	}
	if got := DecodeText(make([]byte, MaxLyricsBytes+1000)); len(got) > MaxLyricsBytes {
		t.Fatalf("size limit: %d", len(got))
	}
}

func TestEmbeddedLyrics(t *testing.T) {
	cases := []struct {
		tags map[string]string
		want string
	}{
		{map[string]string{"LYRICS": "vorbis"}, "vorbis"},
		{map[string]string{"UNSYNCEDLYRICS": "id3 unsynced"}, "id3 unsynced"},
		{map[string]string{"lyrics-eng": "usltlang"}, "usltlang"},
		{map[string]string{"lyrics-eng": "second", "lyrics": "first"}, "first"},
		{map[string]string{"USLT": "u"}, "u"},
		{map[string]string{"lyrics": "  ", "title": "x"}, ""},
		{map[string]string{"title": "x"}, ""},
	}
	for _, c := range cases {
		if got := EmbeddedLyrics(c.tags); got != c.want {
			t.Errorf("%v: %q, want %q", c.tags, got, c.want)
		}
	}
	if got := EmbeddedLyrics(map[string]string{"lyrics": strings.Repeat("x", 2*MaxLyricsBytes)}); len(got) != MaxLyricsBytes {
		t.Fatalf("embedded size limit: %d", len(got))
	}
}

// A file at the size limit, built to multiply: every line repeated by its
// stamps. What is kept stays within the cap.
func TestLyricsWorstCase(t *testing.T) {
	line := strings.Repeat("[00:01.00]", maxStampsLine) + strings.Repeat("x", maxLineRunes) + "\n"
	src := strings.Repeat(line, MaxLyricsBytes/len(line))
	if len(src) > MaxLyricsBytes {
		t.Fatalf("test file is %d bytes", len(src))
	}
	l, ok := ParseLRC(DecodeText([]byte(src)))
	if !ok {
		t.Fatal("not read")
	}
	total := 0
	for _, ln := range l.Lines {
		total += len(ln.Text)
	}
	if total > maxKeptBytes || len(l.Lines) > MaxLyricsLines {
		t.Fatalf("kept %d bytes in %d lines", total, len(l.Lines))
	}
	plain := ParsePlain(strings.Repeat(strings.Repeat("y", maxLineRunes)+"\n", 250))
	total = 0
	for _, ln := range plain.Lines {
		total += len(ln.Text)
	}
	if total > maxKeptBytes {
		t.Fatalf("plain kept %d bytes", total)
	}
}
