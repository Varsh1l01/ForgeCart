package migrate

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"
)

func TestRunAppliesInOrderAndRetries(t *testing.T) {
	fsys := fstest.MapFS{
		"migrations/002_b.sql": {Data: []byte("B")},
		"migrations/001_a.sql": {Data: []byte("A")},
		"migrations/readme.md": {Data: []byte("ignored")},
	}
	var applied []string
	fails := 1
	exec := func(_ context.Context, sql string, _ ...any) (int, error) {
		if sql == "A" && fails > 0 {
			fails--
			return 0, errors.New("db starting")
		}
		applied = append(applied, sql)
		return 0, nil
	}
	if err := Run(context.Background(), exec, fsys); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(applied) != 2 || applied[0] != "A" || applied[1] != "B" {
		t.Fatalf("applied = %v, want [A B]", applied)
	}
}
