package manager

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type guide map[int][]int

func (g guide) Aired(context.Context, string, time.Time) (map[int][]int, error) { return g, nil }

func titlesIn(items []ReportItem) string {
	var s []string
	for _, it := range items {
		s = append(s, it.Title+" ("+it.Detail+")")
	}
	return strings.Join(s, "; ")
}

func TestReports(t *testing.T) {
	_, movies, tv := messy(t)
	l := scanned(t, movies, tv)
	l.retitle(t, "tv", "lost", "Lost", 2004)
	// Lost is matched to TMDb, which knows three episodes and a special.
	cards, _ := l.store.Items().TopCards(bg, l.user.ID, l.libs["tv"].ID, "title", "", 10, 0)
	for _, c := range cards {
		if c.Title == "Lost" {
			must(t, l.store.Metadata().SetExternalIDs(bg, c.ID, map[string]string{"tmdb": "4607"}))
		}
	}
	// A film goes missing.
	os.Remove(filepath.Join(movies, "heat.1995.mkv"))
	l.scan(t, false)

	m, err := Reports(bg, l.store, l.libs["movies"].ID, l.user.ID, ReportOptions{SubtitleLanguage: "eng"})
	must(t, err)
	if s := titlesIn(m[ReportBroken]); !strings.Contains(s, "file missing") {
		t.Errorf("broken: %s", s)
	}
	subs := titlesIn(m[ReportMissingSubtitles])
	if strings.Contains(strings.ToLower(subs), "alien") || !strings.Contains(strings.ToLower(subs), "blade runner") {
		t.Errorf("missing English subtitles (Alien has en.srt): %s", subs)
	}
	if len(m[ReportUnmatched]) == 0 {
		t.Error("unmatched films not reported")
	}

	tvr, err := Reports(bg, l.store, l.libs["tv"].ID, l.user.ID, ReportOptions{Guide: guide{0: {1}, 1: {1, 2, 3}, 2: {1, 2}}})
	must(t, err)
	got := titlesIn(tvr[ReportMissingEpisodes])
	if !strings.Contains(got, "Lost season 1 (E03)") || !strings.Contains(got, "Lost season 2 (E01, E02)") || strings.Contains(got, "season 0") {
		t.Errorf("missing episodes: %s", got)
	}
}
