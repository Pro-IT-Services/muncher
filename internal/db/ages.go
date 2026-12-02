package db

import (
	"muncher/internal/domain"
	"muncher/internal/ratings"
)

// ContentAge is the minimum age a content rating stands for, nil when the
// rating is missing or not understood.
func ContentAge(rating string) *int {
	if a, ok := ratings.Age(rating); ok {
		return &a
	}
	return nil
}

// ItemContentAge is the age stored for an item: music and books without a
// rating are for everyone, so age limits that block unrated titles do not
// hide them.
func ItemContentAge(kind domain.ItemKind, rating string) *int {
	age := ContentAge(rating)
	if age == nil && (kind.Music() || kind.Book() || kind.Photo()) {
		zero := 0
		return &zero
	}
	return age
}

// WriteModeOrDefault keeps libraries read-only unless they are explicitly managed.
func WriteModeOrDefault(m string) string {
	if m == "managed" {
		return m
	}
	return "readonly"
}
