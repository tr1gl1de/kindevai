package db

import (
	"context"
	"fmt"
	"strings"
)

// lookupBatch keeps one IN (...) list well under SQLite's bound-parameter limit (32766 since 3.32).
const lookupBatch = 500

// Lookup reads `idCol → valCol` of table for the given ids with one query per lookupBatch ids (KIN-181), instead of
// one query per id. Unknown ids are left out of the map. table and the columns are the caller's constants, never input.
func Lookup(ctx context.Context, ex Executor, table, idCol, valCol string, ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	for start := 0; start < len(ids); start += lookupBatch {
		chunk := ids[start:min(start+lookupBatch, len(ids))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		q := "SELECT " + idCol + ", " + valCol + " FROM " + table + " WHERE " + idCol +
			" IN (" + strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",") + ")"
		if err := scanPairs(ctx, ex, q, args, out); err != nil {
			return nil, fmt.Errorf("looking up %s.%s: %w", table, valCol, err)
		}
	}
	return out, nil
}

func scanPairs(ctx context.Context, ex Executor, q string, args []any, out map[string]string) error {
	rows, err := ex.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, v string
		if err := rows.Scan(&id, &v); err != nil {
			return err
		}
		out[id] = v
	}
	return rows.Err()
}
