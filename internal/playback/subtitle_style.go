package playback

import (
	"fmt"
	"slices"
)

// SubtitleStyle is how text subtitles look in Muncher's players: the
// server's default, which each viewer may replace with their own. Styled
// (ASS and SSA) subtitles keep the look their authors gave them, and
// picture subtitles are drawn as they are.
type SubtitleStyle struct {
	// Size is a percentage of the normal size (50 to 200).
	Size int `json:"size"`
	// Position is the gap under the lowest line, as a percentage of the
	// picture's height (0 is the very bottom, at most 40).
	Position int `json:"position"`
	// Color of the text: white, yellow, cyan or green.
	Color string `json:"color"`
	// Background is the opacity of a dark box behind the text (0 for none,
	// up to 100).
	Background int `json:"background"`
	// Outline draws a dark edge and shadow around the letters.
	Outline bool `json:"outline"`
	// Font is sans, serif or mono.
	Font string `json:"font"`
}

// DefaultSubtitleStyle: white letters with a dark edge, a little above the
// bottom of the picture.
var DefaultSubtitleStyle = SubtitleStyle{Size: 100, Position: 8, Color: "white", Background: 0, Outline: true, Font: "sans"}

// Validate checks a style from an admin or a viewer.
func (s SubtitleStyle) Validate() error {
	switch {
	case s.Size < 50 || s.Size > 200:
		return fmt.Errorf("subtitle size must be 50 to 200 percent")
	case s.Position < 0 || s.Position > 40:
		return fmt.Errorf("subtitle position must be 0 to 40 percent from the bottom")
	case !slices.Contains([]string{"white", "yellow", "cyan", "green"}, s.Color):
		return fmt.Errorf("subtitle colour must be white, yellow, cyan or green")
	case s.Background < 0 || s.Background > 100:
		return fmt.Errorf("subtitle background must be 0 to 100 percent")
	case !slices.Contains([]string{"sans", "serif", "mono"}, s.Font):
		return fmt.Errorf("subtitle font must be sans, serif or mono")
	}
	return nil
}
