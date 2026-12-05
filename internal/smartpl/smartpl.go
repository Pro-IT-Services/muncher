// Package smartpl checks smart playlist rules and turns them into a plan the
// database adapters run. Rules are user input, so nothing here or in the
// adapters puts a rule's text into SQL: the fields, operators and sorts below
// are a fixed list, each adapter has one fixed SQL fragment per field, and
// values only ever travel as bound parameters.
//
// To add a field: add it to fields, give each adapter's
// smartCond a case for it, and add a test. Stored rules need no change.
package smartpl

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"muncher/internal/domain"
	"muncher/internal/library/naming"
)

// Limits on what a person can send.
const (
	MaxRules     = 20
	MaxTextRunes = 200
	maxCount     = domain.MaxSmartResults
	maxMinutes   = 60000
)

// Field types.
const (
	typText = "text"
	typNum  = "num"
	typDays = "days"
	typBool = "bool"
	typRate = "rate"
)

type fieldSpec struct {
	typ      string
	ops      []string
	min, max int64
}

var (
	textOps = []string{"is", "is_not", "contains", "not_contains"}
	numOps  = []string{"eq", "ne", "lt", "lte", "gt", "gte", "between"}
	dayOps  = []string{"within", "not_within"}
	boolOps = []string{"is"}
	rateOps = []string{"is", "is_not"}
)

// ratingValues are the values of a "rating" rule: the owner's thumbs up, thumbs
// down, or no thumb. "Not thumbs down" is is_not with "down".
var ratingValues = map[string]int{"up": 1, "down": -1, "none": 0}

// fields are the names a rule may use.
var fields = map[string]fieldSpec{
	"genre":        {typ: typText, ops: textOps},
	"artist":       {typ: typText, ops: textOps}, // the song's artists, or its album artist
	"album_artist": {typ: typText, ops: textOps},
	"album":        {typ: typText, ops: textOps},
	"year":         {typ: typNum, ops: numOps, min: 1, max: 3000},
	"added":        {typ: typDays, ops: dayOps, min: 1, max: 36500},
	"played":       {typ: typDays, ops: dayOps, min: 1, max: 36500},
	"play_count":   {typ: typNum, ops: numOps, min: 0, max: 1000000},
	"favorite":     {typ: typBool, ops: boolOps},
	"rating":       {typ: typRate, ops: rateOps},                     // the owner's thumbs: up, down or none
	"length":       {typ: typNum, ops: numOps, min: 0, max: 1000000}, // seconds
}

// sorts are the orders a smart playlist may have.
var sorts = []string{"random", "added", "played", "title", "artist", "year", "play_count"}

// Cond is one checked condition. Adapters switch on Field and Op, which are
// always from the lists above, and bind the other members.
type Cond struct {
	Field string
	Op    string
	// Like is a lower-case LIKE pattern (wildcards in the person's text escaped with a
	// backslash) for text fields except genre; FoldLike is the same for
	// genre, over the folded name.
	Like     string
	FoldLike string
	Fold     string // genre: the folded name, for "is"
	N1, N2   int64  // numbers; days and seconds as given
	Bool     bool
	Rating   int // rating: 1 thumbs up, -1 thumbs down, 0 not rated
}

// Plan is a checked set of rules.
type Plan struct {
	Any   bool
	Conds []Cond
	Sort  string
	Desc  bool
	Limit int   // songs, 1 to MaxSmartResults
	MaxMs int64 // stop after this much music; 0 for none
}

// Error is a rule the person can fix.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func bad(format string, a ...any) error { return &Error{Msg: fmt.Sprintf(format, a...)} }

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Compile checks the rules and returns them in their canonical form (to
// store) and as a plan (to run).
func Compile(in domain.SmartRules) (domain.SmartRules, *Plan, error) {
	out := domain.SmartRules{Kind: in.Kind, Match: in.Match, Sort: in.Sort, Desc: in.Desc, Limit: in.Limit, Rules: []domain.SmartRule{}}
	if out.Kind == "" {
		out.Kind = "song"
	}
	if out.Kind != "song" {
		return out, nil, bad("only songs can be picked by rules for now")
	}
	if out.Match == "" {
		out.Match = "all"
	}
	if out.Match != "all" && out.Match != "any" {
		return out, nil, bad("match is all or any")
	}
	if out.Sort == "" {
		out.Sort = "title"
	}
	if !has(sorts, out.Sort) {
		return out, nil, bad("unknown sort %q", truncate(out.Sort))
	}
	if len(in.Rules) > MaxRules {
		return out, nil, bad("at most %d rules", MaxRules)
	}
	l := in.Limit
	switch {
	case l.Count < 0 || l.Minutes < 0 || l.Count > maxCount || l.Minutes > maxMinutes:
		return out, nil, bad("the limit is 1 to %d songs or 1 to %d minutes", maxCount, maxMinutes)
	case l.Count > 0 && l.Minutes > 0:
		return out, nil, bad("limit by songs or by minutes, not both")
	}
	p := &Plan{Any: out.Match == "any", Sort: out.Sort, Desc: out.Desc, Limit: domain.MaxSmartResults, MaxMs: int64(l.Minutes) * 60000}
	if l.Count > 0 {
		p.Limit = l.Count
	}
	for i, r := range in.Rules {
		spec, ok := fields[r.Field]
		if !ok {
			return out, nil, bad("rule %d: unknown field %q", i+1, truncate(r.Field))
		}
		if !has(spec.ops, r.Op) {
			return out, nil, bad("rule %d: %q cannot be used with %s", i+1, truncate(r.Op), r.Field)
		}
		c := Cond{Field: r.Field, Op: r.Op}
		cr := domain.SmartRule{Field: r.Field, Op: r.Op}
		var err error
		switch spec.typ {
		case typText:
			s, e := text(r.Value)
			if e != nil {
				return out, nil, bad("rule %d: %v", i+1, e)
			}
			if r.Value2 != nil {
				return out, nil, bad("rule %d: no second value here", i+1)
			}
			cr.Value = s
			contains := r.Op == "contains" || r.Op == "not_contains"
			c.Like = escapeLike(strings.ToLower(s))
			if contains {
				c.Like = "%" + c.Like + "%"
			}
			if r.Field == "genre" {
				f := naming.Fold(s)
				if f == "" {
					return out, nil, bad("rule %d: a genre has letters or digits", i+1)
				}
				c.Fold, c.FoldLike = f, escapeLike(f)
				if contains {
					c.FoldLike = "%" + c.FoldLike + "%"
				}
			}
		case typNum, typDays:
			if c.N1, err = whole(r.Value, spec); err != nil {
				return out, nil, bad("rule %d: %v", i+1, err)
			}
			cr.Value = c.N1
			if r.Op == "between" {
				if c.N2, err = whole(r.Value2, spec); err != nil {
					return out, nil, bad("rule %d: the second value: %v", i+1, err)
				}
				if c.N2 < c.N1 {
					return out, nil, bad("rule %d: the range runs backwards", i+1)
				}
				cr.Value2 = c.N2
			} else if r.Value2 != nil {
				return out, nil, bad("rule %d: no second value here", i+1)
			}
		case typRate:
			v, ok := r.Value.(string)
			n, known := ratingValues[v]
			if !ok || !known || r.Value2 != nil {
				return out, nil, bad("rule %d: rating is up, down or none", i+1)
			}
			c.Rating, cr.Value = n, v
		case typBool:
			b, ok := r.Value.(bool)
			if !ok || r.Value2 != nil {
				return out, nil, bad("rule %d: %s is true or false", i+1, r.Field)
			}
			c.Bool, cr.Value = b, b
		}
		p.Conds = append(p.Conds, c)
		out.Rules = append(out.Rules, cr)
	}
	return out, p, nil
}

// Encode checks the rules and returns the JSON to store; nil rules are the
// empty string, a playlist of the person's own picking.
func Encode(r *domain.SmartRules) (string, error) {
	if r == nil {
		return "", nil
	}
	canon, _, err := Compile(*r)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(canon)
	return string(b), err
}

// Decode reads stored rules; the empty string is no rules.
func Decode(s string) (*domain.SmartRules, error) {
	if s == "" {
		return nil, nil
	}
	var r domain.SmartRules
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func truncate(s string) string {
	if utf8.RuneCountInString(s) > 40 {
		return string([]rune(s)[:40]) + "…"
	}
	return s
}

func text(v any) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("a text value is needed")
	}
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return "", fmt.Errorf("a value is needed")
	case utf8.RuneCountInString(s) > MaxTextRunes:
		return "", fmt.Errorf("a value has up to %d characters", MaxTextRunes)
	case !utf8.ValidString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0:
		return "", fmt.Errorf("a value has no control characters")
	}
	return s, nil
}

// whole reads a whole number within the field's range; JSON numbers arrive
// as float64, and as int64 when the rules come back from storage.
func whole(v any, spec fieldSpec) (int64, error) {
	var n int64
	switch x := v.(type) {
	case float64:
		if x != math.Trunc(x) || math.IsInf(x, 0) || math.IsNaN(x) || math.Abs(x) > 1e12 {
			return 0, fmt.Errorf("a whole number is needed")
		}
		n = int64(x)
	case int64:
		n = x
	case int:
		n = int64(x)
	default:
		return 0, fmt.Errorf("a whole number is needed")
	}
	if n < spec.min || n > spec.max {
		return 0, fmt.Errorf("the number is %d to %d", spec.min, spec.max)
	}
	return n, nil
}

// escapeLike makes s match itself and nothing more in a LIKE pattern with
// ESCAPE '\'.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// DecodeLoose reads stored rules for a playlist row. Rules that no longer
// parse stay a smart playlist (kind "?"), which fails when run, instead of
// quietly turning into an empty list of the person's own.
func DecodeLoose(s string) *domain.SmartRules {
	r, err := Decode(s)
	if err != nil {
		return &domain.SmartRules{Kind: "?"}
	}
	return r
}
