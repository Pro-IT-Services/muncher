package postgres_test

import (
	"testing"

	"muncher/internal/db"
	"muncher/internal/db/pgtest"
	"muncher/internal/db/storetest"
)

// TestConformance runs the shared suite; each test gets its own database.
func TestConformance(t *testing.T) {
	pgtest.AdminDSN(t)
	storetest.Run(t, func(t *testing.T) db.Store { return pgtest.OpenTemp(t) })
}
