package subtitle

import (
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

func TestSRTToVTT(t *testing.T) {
	srt := "\xef\xbb\xbf1\r\n00:00:01,500 --> 00:00:03,000\r\nHello\r\nthere\r\n\r\n2\r\n00:01:02,003 --> 00:01:04,000\r\n<i>Bye</i>\r\n"
	got := string(SRTToVTT([]byte(srt), "en"))
	want := "WEBVTT\n\n00:00:01.500 --> 00:00:03.000\nHello\nthere\n\n00:01:02.003 --> 00:01:04.000\n<i>Bye</i>\n\n"
	if got != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestLegacyEncodings(t *testing.T) {
	slovak := "Ďakujem, že ste prišli. Šťastnú cestu!"
	cp1250, _ := charmap.Windows1250.NewEncoder().String(slovak)
	if got := string(ToUTF8([]byte(cp1250), "sk")); got != slovak {
		t.Fatalf("cp1250: %q", got)
	}
	french := "Ça va très bien, merci."
	cp1252, _ := charmap.Windows1252.NewEncoder().String(french)
	if got := string(ToUTF8([]byte(cp1252), "fr")); got != french {
		t.Fatalf("cp1252: %q", got)
	}
	if got := string(ToUTF8([]byte("už UTF-8"), "sk")); got != "už UTF-8" {
		t.Fatal("valid UTF-8 changed")
	}
	if !strings.HasPrefix(string(VTT([]byte("00:00.000 --> 00:01.000\nx"), "")), "WEBVTT") {
		t.Fatal("VTT header")
	}
}
