package manager

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// Report kinds.
const (
	ReportDuplicates       = "duplicates"
	ReportUnmatched        = "unmatched"
	ReportBroken           = "broken"
	ReportLowQuality       = "low_quality"
	ReportMissingSubtitles = "missing_subtitles"
	ReportMissingEpisodes  = "missing_episodes"
)

// ReportItem is one finding.
type ReportItem struct {
	ItemID string `json:"itemId"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

// EpisodeGuide lists the episodes a show has aired: season → episode
// numbers. Missing episodes are those it lists that the library lacks.
type EpisodeGuide interface {
	Aired(ctx context.Context, tmdbID string, before time.Time) (map[int][]int, error)
}

// ReportOptions tune the reports.
type ReportOptions struct {
	SubtitleLanguage string // missing subtitles in this language (ISO 639, "sk" or "slk")
	MinHeight        int    // low quality below this; 0 means 720
	Guide            EpisodeGuide
}

// Reports looks through a library for things worth fixing.
func Reports(ctx context.Context, store db.Store, libraryID, userID string, opt ReportOptions) (map[string][]ReportItem, error) {
	if opt.MinHeight <= 0 {
		opt.MinHeight = 720
	}
	out := map[string][]ReportItem{}
	for _, k := range []string{ReportDuplicates, ReportUnmatched, ReportBroken, ReportLowQuality, ReportMissingSubtitles, ReportMissingEpisodes} {
		out[k] = []ReportItem{}
	}
	add := func(kind string, it *domain.Item, title, detail string) {
		out[kind] = append(out[kind], ReportItem{ItemID: it.ID, Title: title, Detail: detail})
	}
	lang := strings.ToLower(strings.TrimSpace(opt.SubtitleLanguage))

	checkPlayable := func(it *domain.Item, title string) error {
		versions, err := store.Media().ListVersions(ctx, it.ID)
		if err != nil {
			return err
		}
		if len(versions) > 1 {
			var labels []string
			for _, v := range versions {
				labels = append(labels, firstNonEmpty(v.Label, v.VersionKey))
			}
			add(ReportDuplicates, it, title, fmt.Sprintf("%d versions: %s", len(versions), strings.Join(labels, ", ")))
		}
		best := 0
		hasSub := false
		for _, v := range versions {
			if v.Height != nil && *v.Height > best {
				best = *v.Height
			}
			files, err := store.Media().ListFilesByVersion(ctx, v.ID)
			if err != nil {
				return err
			}
			for _, f := range files {
				switch {
				case f.MissingSince != nil:
					add(ReportBroken, it, title, "file missing: "+f.Path)
				case f.ProbeError != "":
					add(ReportBroken, it, title, "cannot be read: "+f.Path)
				}
				if lang != "" && !hasSub && f.MissingSince == nil && subtitleFileFor(f.Path, lang) {
					hasSub = true
				}
				if lang != "" && !hasSub {
					streams, err := store.Media().ListStreams(ctx, f.ID)
					if err != nil {
						return err
					}
					for _, s := range streams {
						if s.Kind == "subtitle" && sameLanguage(s.Language, lang) {
							hasSub = true
						}
					}
				}
			}
		}
		if best > 0 && best < opt.MinHeight {
			add(ReportLowQuality, it, title, fmt.Sprintf("best version is %dp", best))
		}
		if lang != "" && !hasSub {
			add(ReportMissingSubtitles, it, title, "no "+lang+" subtitles")
		}
		return nil
	}

	ids, err := store.Manager().TopItems(ctx, libraryID)
	if err != nil {
		return nil, err
	}
	{
		for _, id := range ids {
			it, err := store.Items().Get(ctx, id)
			if err != nil {
				return nil, err
			}
			if it.MatchState == domain.MatchUnmatched {
				add(ReportUnmatched, it, it.Title, "no match with a metadata provider")
			}
			if it.Kind == domain.ItemMovie {
				if err := checkPlayable(it, it.Title); err != nil {
					return nil, err
				}
				continue
			}
			episodes, err := store.Metadata().ShowEpisodes(ctx, it.ID)
			if err != nil {
				return nil, err
			}
			have := map[[2]int]bool{}
			for _, ep := range episodes {
				if ep.ParentIndexNumber != nil && ep.IndexNumber != nil {
					end := *ep.IndexNumber
					if ep.IndexNumberEnd != nil {
						end = *ep.IndexNumberEnd
					}
					for n := *ep.IndexNumber; n <= end; n++ {
						have[[2]int{*ep.ParentIndexNumber, n}] = true
					}
				}
				if !ep.Available {
					continue
				}
				label := it.Title
				if ep.ParentIndexNumber != nil && ep.IndexNumber != nil {
					label = fmt.Sprintf("%s S%02dE%02d", it.Title, *ep.ParentIndexNumber, *ep.IndexNumber)
				}
				if err := checkPlayable(ep, label); err != nil {
					return nil, err
				}
			}
			if opt.Guide != nil {
				ids, err := store.Metadata().ExternalIDs(ctx, it.ID)
				if err != nil {
					return nil, err
				}
				if ids["tmdb"] == "" {
					continue
				}
				aired, err := opt.Guide.Aired(ctx, ids["tmdb"], time.Now())
				if err != nil {
					return nil, fmt.Errorf("episode list for %s: %w", it.Title, err)
				}
				var seasons []int
				for s := range aired {
					seasons = append(seasons, s)
				}
				sort.Ints(seasons)
				for _, s := range seasons {
					if s == 0 {
						continue // specials are rarely collected
					}
					var missing []string
					for _, e := range aired[s] {
						if !have[[2]int{s, e}] {
							missing = append(missing, fmt.Sprintf("E%02d", e))
						}
					}
					if len(missing) > 0 {
						add(ReportMissingEpisodes, it, fmt.Sprintf("%s season %d", it.Title, s), strings.Join(missing, ", "))
					}
				}
			}
		}
	}
	return out, nil
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// sameLanguage compares ISO 639-1 and -2 codes loosely ("sk", "slk", "slo").
func sameLanguage(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	if alias[a] != "" {
		a = alias[a]
	}
	if alias[b] != "" {
		b = alias[b]
	}
	return a == b
}

var alias = map[string]string{
	"eng": "en", "slk": "sk", "slo": "sk", "ces": "cs", "cze": "cs", "deu": "de", "ger": "de", "fra": "fr", "fre": "fr",
	"spa": "es", "ita": "it", "pol": "pl", "hun": "hu", "jpn": "ja", "por": "pt", "rus": "ru", "nld": "nl", "dut": "nl",
	"swe": "sv", "nor": "no", "dan": "da", "fin": "fi", "ukr": "uk", "hrv": "hr", "slv": "sl", "ron": "ro", "rum": "ro",
	"chi": "zh", "zho": "zh", "kor": "ko", "tur": "tr", "gre": "el", "ell": "el", "heb": "he", "ara": "ar",
}

// subtitleFileFor reports whether a subtitle file in a language sits next to
// the video ("Film.sk.srt", "Film.slk.forced.ass"), recorded or not.
func subtitleFileFor(video, lang string) bool {
	vb := base(filepath.Base(video))
	for _, sc := range sidecars(video) {
		switch strings.ToLower(filepath.Ext(sc)) {
		case ".srt", ".ass", ".ssa", ".vtt", ".sub", ".sup":
		default:
			continue
		}
		rest := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(sc), vb), filepath.Ext(sc))
		for _, tok := range strings.Split(rest, ".") {
			if sameLanguage(tok, lang) {
				return true
			}
		}
	}
	return false
}
