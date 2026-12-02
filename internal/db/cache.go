package db

import (
	"context"
	"time"
)

// Cache keeps provider responses (TMDb, OMDb, fanart.tv) for a while. It
// lives in its own file, cache.db, holds nothing that cannot be fetched
// again, and is never backed up: deleting it is always safe.
type Cache interface {
	// Get returns a value that has not expired; ok is false otherwise.
	Get(ctx context.Context, key string) (value []byte, ok bool, err error)
	Put(ctx context.Context, key string, value []byte, ttl time.Duration) error
	// Prune removes expired entries and, past the size limit, the ones
	// closest to expiring.
	Prune(ctx context.Context) (int64, error)
	Close() error
}
