// Package migrate applies a service's embedded SQL migrations at start-up.
package migrate

import (
	"context"
	"fmt"
	"io/fs"
	"log"
	"sort"
	"time"
)

// Run executes every migrations/*.sql file in fsys in lexical order.
// Migrations must be idempotent (CREATE ... IF NOT EXISTS) because they run on
// every start. exec is typically (*pgxpool.Pool).Exec; it is retried while the
// database is still starting.
func Run[T any](ctx context.Context, exec func(context.Context, string, ...any) (T, error), fsys fs.FS) error {
	names, err := fs.Glob(fsys, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)

	for _, name := range names {
		sql, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}

		var lastErr error
		for attempt := 1; attempt <= 10; attempt++ {
			if _, lastErr = exec(ctx, string(sql)); lastErr == nil {
				break
			}
			log.Printf("migration %s attempt %d failed: %v", name, attempt, lastErr)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		if lastErr != nil {
			return fmt.Errorf("migration %s: %w", name, lastErr)
		}
		log.Printf("Applied migration %s", name)
	}
	return nil
}
