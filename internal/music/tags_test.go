package music

import (
	"reflect"
	"testing"
)

func TestFromTags(t *testing.T) {
	tr := FromTags(map[string]string{
		"TITLE": "Paranoid Android", "ARTIST": "Radiohead", "album_artist": "Radiohead", "ALBUM": "OK Computer",
		"track": "2/12", "disc": "1/1", "DATE": "1997-05-21", "GENRE": "Alternative Rock;Art Rock",
		"MUSICBRAINZ_ALBUMID":               "B8A6E5B8-1234-4321-ABCD-0123456789AB",
		"MusicBrainz Release Group Id":      "b8a6e5b8-1234-4321-abcd-0123456789ac",
		"musicbrainz_albumartistid":         "a74b1b7f-71a5-4011-9441-d0b5e4122711",
		"MUSICBRAINZ_TRACKID":               "not-an-id",
		"iTunes_CDDB_1":                     "ignored",
		"ARTISTS":                           "Radiohead",
		"MusicBrainz Artist Id":             "a74b1b7f-71a5-4011-9441-d0b5e4122711",
		"musicbrainz_releasetrackid_ignore": "x",
	})
	want := Track{
		Title: "Paranoid Android", Artists: []string{"Radiohead"}, AlbumArtist: "Radiohead", Album: "OK Computer",
		Number: 2, Disc: 1, Year: 1997, Date: "1997-05-21", Genres: []string{"Alternative Rock", "Art Rock"},
		MBRelease: "b8a6e5b8-1234-4321-abcd-0123456789ab", MBReleaseGroup: "b8a6e5b8-1234-4321-abcd-0123456789ac",
		MBArtist: "a74b1b7f-71a5-4011-9441-d0b5e4122711", MBAlbumArtist: "a74b1b7f-71a5-4011-9441-d0b5e4122711",
	}
	if !reflect.DeepEqual(tr, want) {
		t.Fatalf("got  %+v\nwant %+v", tr, want)
	}
	if c := FromTags(map[string]string{"artist": "AC/DC; Brian Johnson", "compilation": "1"}); !c.Compilation ||
		!reflect.DeepEqual(c.Artists, []string{"AC/DC", "Brian Johnson"}) || c.AlbumArtistName() != VariousArtists {
		t.Fatalf("compilation: %+v", c)
	}
}

func TestFromPath(t *testing.T) {
	cases := []struct {
		rel  string
		want Track
	}{
		{"Radiohead/OK Computer (1997)/02 - Paranoid Android.flac",
			Track{Title: "Paranoid Android", AlbumArtist: "Radiohead", Album: "OK Computer", Number: 2, Year: 1997}},
		{"Pink Floyd/The Wall/CD 2/1-03 Hey You.mp3",
			Track{Title: "Hey You", AlbumArtist: "Pink Floyd", Album: "The Wall", Number: 3, Disc: 1}},
		{"Pink Floyd/The Wall/Disc 2/03. Hey You.mp3",
			Track{Title: "Hey You", AlbumArtist: "Pink Floyd", Album: "The Wall", Number: 3, Disc: 2}},
		{"Daft Punk - Discovery/01 One More Time.m4a",
			Track{Title: "One More Time", AlbumArtist: "Daft Punk", Album: "Discovery", Number: 1}},
		{"1999 - Something/4 Song.mp3", Track{Title: "Song", Album: "Something", Number: 4, Year: 1999}},
		{"Some Artist - Lone Song.mp3", Track{Title: "Lone Song", Artists: []string{"Some Artist"}}},
	}
	for _, c := range cases {
		if got := FromPath(c.rel); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got  %+v\n want %+v", c.rel, got, c.want)
		}
	}
}

func TestMerge(t *testing.T) {
	// Untagged file: folders give everything.
	m := Merge(Track{}, FromPath("Björk/Homogenic/01 Hunter.mp3"))
	if m.Title != "Hunter" || m.AlbumArtistName() != "Björk" || m.AlbumName() != "Homogenic" || m.Artists[0] != "Björk" {
		t.Fatalf("untagged: %+v", m)
	}
	// Tags win; the path fills the track number.
	m = Merge(Track{Title: "Joga", Artists: []string{"Björk"}, Album: "Homogenic"}, FromPath("x/y/02 whatever.mp3"))
	if m.Title != "Joga" || m.Number != 2 || m.AlbumArtistName() != "Björk" {
		t.Fatalf("tagged: %+v", m)
	}
	if Fold("AC/DC") != Fold("acdc") || Fold("!!!") != "!!!" {
		t.Fatal("fold")
	}
}
