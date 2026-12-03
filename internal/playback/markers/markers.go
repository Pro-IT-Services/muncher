// Package markers finds the parts of a video viewers may want to skip:
// intros, credits, recaps and previews (media segments).
//
// Evidence is used in this order (docs/segments.md has the comparison with
// other servers that led to it):
//
//  1. Chapter titles, when the file has them ("Opening", "End Credits").
//  2. Audio fingerprints (Chromaprint, through FFmpeg) of an episode's
//     first and last minutes, compared with its neighbours in the season:
//     the theme tune is the same stretch of audio at different times. A
//     stretch counts only when several neighbours agree on it, and how many
//     do gives the confidence. Without a result in the season, episodes of
//     the show's other seasons are tried.
//  3. Credits in the picture: dark frames with text, found in keyframes of
//     the last minutes. This also finds the credits of movies, and a scene
//     after the credits ends them, so skipping lands on it.
//  4. Black frames and silence near each edge move it to where the picture
//     changes.
//
// Fingerprints are cached per file and analyses recorded per version, so
// only new and changed files are decoded again.
package markers

import (
	"regexp"
	"strings"

	"muncher/internal/domain"
)

// ── chapters ─────────────────────────────────────────────────────────────

// Chapter titles that name a segment. Anchored, so ordinary titles that
// merely contain a word ("Introduction to physics") are not taken; a
// number before or after ("01 - Opening", "OP2") is allowed.
var chapterKinds = []struct {
	kind string
	re   *regexp.Regexp
}{
	{domain.MarkerIntro, regexp.MustCompile(`(?i)^(?:intro|opening(?: credits| theme| titles| song)?|op|title sequence|main titles?|theme song)(?:\s*\d+)?$`)},
	{domain.MarkerCredits, regexp.MustCompile(`(?i)^(?:credits|end(?:ing)? credits|end titles|ending(?: theme| song)?|ed|closing(?: credits)?|outro)(?:\s*\d+)?$`)},
	{domain.MarkerRecap, regexp.MustCompile(`(?i)^(?:recap|previously(?: on.*)?|last time(?: on.*)?)$`)},
	{domain.MarkerPreview, regexp.MustCompile(`(?i)^(?:preview|next episode(?: preview)?|next time(?: on.*)?|coming up(?: next)?)$`)},
}

// chapterNumber is a leading "3. " or "03 - " that some muxers add.
var chapterNumber = regexp.MustCompile(`^\d{1,3}\s*[.:\-–]\s*`)

// ChapterKind returns the segment kind a chapter title names, or "".
func ChapterKind(title string) string {
	title = strings.TrimSpace(chapterNumber.ReplaceAllString(strings.TrimSpace(title), ""))
	for _, k := range chapterKinds {
		if k.re.MatchString(title) {
			return k.kind
		}
	}
	return ""
}

// FromChapters turns named chapters into markers. A chapter without an end
// lasts until the next one or the end of the file.
func FromChapters(chapters []*domain.Chapter, durationMs int64) []domain.Marker {
	var out []domain.Marker
	seen := map[string]bool{}
	for i, c := range chapters {
		kind := ChapterKind(c.Title)
		if kind == "" || seen[kind] {
			continue
		}
		end := c.EndMs
		if end <= c.StartMs {
			end = durationMs
			if i+1 < len(chapters) {
				end = chapters[i+1].StartMs
			}
		}
		if end > c.StartMs {
			out = append(out, domain.Marker{Kind: kind, StartMs: c.StartMs, EndMs: end, Source: domain.MarkerFromChapter,
				Confidence: 1, Detail: "chapter"})
			seen[kind] = true
		}
	}
	return out
}
