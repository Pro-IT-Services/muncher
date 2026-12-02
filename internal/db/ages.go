package db

import "muncher/internal/ratings"

// ContentAge is the minimum age a content rating stands for, nil when the
// rating is missing or not understood.
func ContentAge(rating string) *int {
	if a, ok := ratings.Age(rating); ok {
		return &a
	}
	return nil
}

// WriteModeOrDefault keeps libraries read-only unless they are explicitly managed.
func WriteModeOrDefault(m string) string {
	if m == "managed" {
		return m
	}
	return "readonly"
}
