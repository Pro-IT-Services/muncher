package probe

import "strings"

// Audio format badges, from ffprobe's codec name and profile. The codes are
// part of the item API; clients draw their own label.
const (
	FormatAtmos   = "atmos"   // Dolby Atmos in TrueHD or E-AC-3 (JOC)
	FormatDTSX    = "dtsx"    // DTS:X
	FormatDTSHDMA = "dtshdma" // DTS-HD Master Audio
	FormatDTS     = "dts"     // DTS core, DTS-ES, DTS 96/24, DTS-HD HRA
	FormatTrueHD  = "truehd"  // Dolby TrueHD without Atmos
	FormatEAC3    = "eac3"    // Dolby Digital Plus without Atmos
)

// FormatLabels are the badge texts, in English; they are names of
// formats, so most are the same in every language.
var FormatLabels = map[string]string{
	FormatAtmos: "Dolby Atmos", FormatDTSX: "DTS:X", FormatDTSHDMA: "DTS-HD MA",
	FormatDTS: "DTS", FormatTrueHD: "Dolby TrueHD", FormatEAC3: "E-AC-3",
}

// titleSaysAtmos trusts a track title only when ffprobe gave no profile at
// all (older builds), and not for titles that say the opposite ("no Atmos",
// "Atmos downmix").
func titleSaysAtmos(profile, title string) bool {
	if profile != "" {
		return false
	}
	t := strings.ToLower(title)
	return strings.Contains(t, "atmos") && !strings.Contains(t, "no atmos") && !strings.Contains(t, "downmix")
}

// AudioFormat names the badge an audio stream earns, or "" for formats that
// get none (AAC, AC-3, FLAC and the like). Recent FFmpeg writes the object
// layer into the profile ("Dolby TrueHD + Dolby Atmos", "Dolby Digital Plus
// + Dolby Atmos", "DTS-HD MA + DTS:X"); older builds say nothing, so for
// TrueHD and E-AC-3 a track title that says Atmos is believed too, since
// rips usually name it so.
func AudioFormat(codec, profile, title string) string {
	p := strings.ToLower(profile)
	switch strings.ToLower(codec) {
	case "truehd":
		if strings.Contains(p, "atmos") || titleSaysAtmos(profile, title) {
			return FormatAtmos
		}
		return FormatTrueHD
	case "eac3":
		if strings.Contains(p, "atmos") || strings.Contains(p, "joc") || titleSaysAtmos(profile, title) {
			return FormatAtmos
		}
		return FormatEAC3
	case "dts":
		switch {
		case strings.Contains(p, "dts:x") || strings.Contains(p, "dts-x"):
			return FormatDTSX
		case strings.Contains(p, "dts-hd ma"):
			return FormatDTSHDMA
		}
		return FormatDTS
	}
	return ""
}
