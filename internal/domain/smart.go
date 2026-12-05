package domain

// MaxSmartResults caps what a smart playlist returns, whatever its limit.
const MaxSmartResults = 5000

// SmartRules is a smart playlist's definition, as people send and read it
// and as it is stored (JSON in playlists.rules). Rules are user input: they
// are checked by smartpl.Compile before they are stored or run, and only
// the fields and operators listed there exist.
type SmartRules struct {
	// Kind is what the rules select. Only "song" works now; the field is
	// there so movies and episodes can follow without a schema change.
	Kind  string      `json:"kind"`
	Match string      `json:"match"` // "all" or "any"
	Rules []SmartRule `json:"rules"`
	Sort  string      `json:"sort"`
	Desc  bool        `json:"desc"`
	Limit SmartLimit  `json:"limit"`
}

// SmartRule is one condition. Value is a string for text fields, a whole
// number for numbers and days, a boolean for flags; Value2 is the upper end
// of "between".
type SmartRule struct {
	Field  string `json:"field"`
	Op     string `json:"op"`
	Value  any    `json:"value"`
	Value2 any    `json:"value2,omitempty"`
}

// SmartLimit stops the list after Count songs or Minutes of music; both
// zero is no limit (up to MaxSmartResults songs).
type SmartLimit struct {
	Count   int `json:"count,omitempty"`
	Minutes int `json:"minutes,omitempty"`
}

// SmartHit is a song a smart playlist picked.
type SmartHit struct {
	ID        string
	RuntimeMs int64
}

// Playlists a person may keep, and how many of them may be smart (each smart
// playlist runs a query when listed).
const (
	MaxPlaylists      = 500
	MaxSmartPlaylists = 100
)
