package smartpl

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"muncher/internal/domain"
)

func rule(field, op string, v any) domain.SmartRule {
	return domain.SmartRule{Field: field, Op: op, Value: v}
}

func TestCompileAccepts(t *testing.T) {
	in := domain.SmartRules{Rules: []domain.SmartRule{
		rule("genre", "is", "  Rock "), rule("artist", "contains", "50%_off"), rule("album_artist", "is_not", "X"),
		rule("album", "not_contains", "y"), rule("year", "between", 1990.0), rule("added", "within", int64(7)),
		rule("played", "not_within", 30.0), rule("play_count", "gte", 3.0), rule("favorite", "is", true),
		rule("length", "lt", 300.0), rule("rating", "is_not", "down"),
	}}
	in.Rules[4].Value2 = 2000.0
	canon, plan, err := Compile(in)
	if err != nil {
		t.Fatal(err)
	}
	if canon.Kind != "song" || canon.Match != "all" || canon.Sort != "title" || plan.Any || plan.Limit != domain.MaxSmartResults {
		t.Fatalf("defaults: %+v %+v", canon, plan)
	}
	if v := canon.Rules[0].Value; v != "Rock" {
		t.Fatalf("value not trimmed: %q", v)
	}
	if c := plan.Conds[0]; c.Fold != "rock" || c.Like != "rock" {
		t.Fatalf("genre cond: %+v", c)
	}
	if c := plan.Conds[1]; c.Like != `%50\%\_off%` {
		t.Fatalf("wildcards not escaped: %q", c.Like)
	}
	if c := plan.Conds[4]; c.N1 != 1990 || c.N2 != 2000 {
		t.Fatalf("between: %+v", c)
	}
	// What is stored reads back and compiles to the same thing.
	enc, err := Encode(&canon)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Decode(enc)
	if err != nil || back == nil {
		t.Fatal(err)
	}
	again, _, err := Compile(*back)
	if err != nil {
		t.Fatal(err)
	}
	b1, _ := json.Marshal(canon)
	b2, _ := json.Marshal(again)
	if string(b1) != string(b2) {
		t.Fatalf("round trip: %s vs %s", b1, b2)
	}
	if s, err := Encode(nil); s != "" || err != nil {
		t.Fatalf("no rules: %q %v", s, err)
	}
	if r, err := Decode(""); r != nil || err != nil {
		t.Fatalf("empty: %v %v", r, err)
	}
	if r := DecodeLoose("{not json"); r == nil || r.Kind != "?" {
		t.Fatalf("loose: %+v", r)
	}
	if _, _, err := Compile(*DecodeLoose("{not json")); err == nil {
		t.Fatal("a broken smart playlist ran")
	}
}

func TestCompileRefuses(t *testing.T) {
	many := domain.SmartRules{}
	for i := 0; i <= MaxRules; i++ {
		many.Rules = append(many.Rules, rule("favorite", "is", true))
	}
	between := rule("year", "between", 2000.0)
	between.Value2 = 1990.0
	extra := rule("year", "eq", 1990.0)
	extra.Value2 = 1991.0
	cases := map[string]domain.SmartRules{
		"too many rules":        many,
		"unknown field":         {Rules: []domain.SmartRule{rule("id", "is", "x")}},
		"sql in field":          {Rules: []domain.SmartRule{rule("genre) OR (1=1", "is", "x")}},
		"rating number op":      {Rules: []domain.SmartRule{rule("rating", "gt", 3.0)}},
		"rating number":         {Rules: []domain.SmartRule{rule("rating", "is", 1.0)}},
		"rating unknown value":  {Rules: []domain.SmartRule{rule("rating", "is", "five")}},
		"rating bool":           {Rules: []domain.SmartRule{rule("rating", "is", true)}},
		"unknown operator":      {Rules: []domain.SmartRule{rule("genre", "regex", "x")}},
		"sql in operator":       {Rules: []domain.SmartRule{rule("year", "= 1 OR 1=", 5.0)}},
		"operator of other typ": {Rules: []domain.SmartRule{rule("year", "contains", 5.0)}},
		"text for number":       {Rules: []domain.SmartRule{rule("year", "eq", "1990")}},
		"number for text":       {Rules: []domain.SmartRule{rule("genre", "is", 5.0)}},
		"fraction":              {Rules: []domain.SmartRule{rule("year", "eq", 1990.5)}},
		"year too big":          {Rules: []domain.SmartRule{rule("year", "eq", 10000.0)}},
		"negative count":        {Rules: []domain.SmartRule{rule("play_count", "gt", -1.0)}},
		"days zero":             {Rules: []domain.SmartRule{rule("added", "within", 0.0)}},
		"days too many":         {Rules: []domain.SmartRule{rule("added", "within", 36501.0)}},
		"bool as text":          {Rules: []domain.SmartRule{rule("favorite", "is", "true")}},
		"nil value":             {Rules: []domain.SmartRule{rule("genre", "is", nil)}},
		"empty text":            {Rules: []domain.SmartRule{rule("genre", "is", "   ")}},
		"long text":             {Rules: []domain.SmartRule{rule("album", "is", strings.Repeat("é", MaxTextRunes+1))}},
		"control character":     {Rules: []domain.SmartRule{rule("album", "is", "a\x00b")}},
		"newline":               {Rules: []domain.SmartRule{rule("album", "is", "a\nb")}},
		"genre of no letters":   {Rules: []domain.SmartRule{rule("genre", "is", "%%")}},
		"backwards range":       {Rules: []domain.SmartRule{between}},
		"missing second value":  {Rules: []domain.SmartRule{rule("year", "between", 1990.0)}},
		"second value":          {Rules: []domain.SmartRule{extra}},
		"movies":                {Kind: "movie"},
		"match":                 {Match: "most"},
		"sort":                  {Sort: "title; DROP TABLE items"},
		"limit both":            {Limit: domain.SmartLimit{Count: 1, Minutes: 1}},
		"limit count":           {Limit: domain.SmartLimit{Count: domain.MaxSmartResults + 1}},
		"limit minutes":         {Limit: domain.SmartLimit{Minutes: 60001}},
		"limit negative":        {Limit: domain.SmartLimit{Count: -1}},
	}
	for name, in := range cases {
		_, _, err := Compile(in)
		var se *Error
		if !errors.As(err, &se) {
			t.Errorf("%s: error %v, want a rule error", name, err)
		}
	}
	if _, err := Encode(&domain.SmartRules{Kind: "tv"}); err == nil {
		t.Error("Encode stored bad rules")
	}
	// The error text quotes a field only briefly, so a long name is not echoed in full.
	_, _, err := Compile(domain.SmartRules{Rules: []domain.SmartRule{rule(strings.Repeat("x", 500), "is", "x")}})
	if err == nil || len(err.Error()) > 120 {
		t.Errorf("error echoes the field: %v", err)
	}
}

func TestLimits(t *testing.T) {
	_, p, err := Compile(domain.SmartRules{Limit: domain.SmartLimit{Count: 25}})
	if err != nil || p.Limit != 25 || p.MaxMs != 0 {
		t.Fatalf("count: %+v %v", p, err)
	}
	_, p, err = Compile(domain.SmartRules{Limit: domain.SmartLimit{Minutes: 90}, Match: "any"})
	if err != nil || p.Limit != domain.MaxSmartResults || p.MaxMs != 90*60000 || !p.Any {
		t.Fatalf("minutes: %+v %v", p, err)
	}
	var max domain.SmartRules
	for i := 0; i < MaxRules; i++ {
		max.Rules = append(max.Rules, rule("favorite", "is", false))
	}
	if _, _, err := Compile(max); err != nil {
		t.Fatalf("%d rules refused: %v", MaxRules, err)
	}
}

func TestRatingRule(t *testing.T) {
	want := map[string]int{"up": 1, "down": -1, "none": 0}
	for v, n := range want {
		_, plan, err := Compile(domain.SmartRules{Rules: []domain.SmartRule{rule("rating", "is", v)}})
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		if c := plan.Conds[0]; c.Field != "rating" || c.Rating != n || c.Op != "is" {
			t.Errorf("%s: %+v", v, c)
		}
	}
}
