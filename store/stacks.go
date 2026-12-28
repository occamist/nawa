package store

import (
	"context"
	"errors"
	"fmt"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type StackSummary struct {
	Name    string // e.g. "web"
	Version string // id of the latest stack version, e.g. "9f86d081..."
}

type StackVersion struct {
	ID      string // sha256 in hex, e.g. "9f86d081..."
	Seq     int    // order of the history, 1 for the first one
	Compose string // the YAML, e.g. "services:\n  web:\n    image: nginx\n"
}

const selectStacksQuery = `
	SELECT stack_name, id FROM stack_versions v
	-- only the latest version of each stack
	WHERE seq = (SELECT MAX(seq) FROM stack_versions WHERE stack_name = v.stack_name)
	ORDER BY stack_name
`

// QueryStacks returns every stack, ordered by name.
func (s *Store) QueryStacks(ctx context.Context) ([]StackSummary, error) {
	rows, err := s.QueryContext(ctx, selectStacksQuery)
	if err != nil {
		return nil, fmt.Errorf("failed to query stacks: %w", err)
	}
	defer func() { _ = rows.Close() }()

	list := []StackSummary{}
	for rows.Next() {
		var summary StackSummary
		if err := rows.Scan(&summary.Name, &summary.Version); err != nil {
			return nil, fmt.Errorf("failed to scan stack: %w", err)
		}
		list = append(list, summary)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to scan stacks: %w", err)
	}
	return list, nil
}

const deleteStackQuery = `
	DELETE FROM stacks WHERE name = ? RETURNING name
`

// DeleteStack returns the deleted name, or an error wrapping sql.ErrNoRows if there is no such stack.
func (s *Store) DeleteStack(ctx context.Context, name string) (string, error) {
	var deleted string
	if err := s.QueryRowContext(ctx, deleteStackQuery, name).Scan(&deleted); err != nil {
		return "", fmt.Errorf("failed to delete stack(%q): %w", name, err)
	}
	return deleted, nil
}

const insertStackQuery = `
	INSERT INTO stacks (name) VALUES (?)
`

var ErrDuplicateStack = errors.New("row already exists for the stack")

// InsertStack returns an error wrapping ErrDuplicateStack if the name is taken.
func (t *Tx) InsertStack(ctx context.Context, name string) error {
	_, err := t.tx.ExecContext(ctx, insertStackQuery, name)
	if serr, ok := errors.AsType[*sqlite.Error](err); ok && serr.Code() == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY {
		return fmt.Errorf("failed to insert stack(%q): %w: %w", name, ErrDuplicateStack, err)
	}
	if err != nil {
		return fmt.Errorf("failed to insert stack(%q): %w", name, err)
	}
	return nil
}

const selectLatestStackVersionQuery = `
	SELECT id, seq, compose FROM stack_versions WHERE stack_name = ? ORDER BY seq DESC LIMIT 1
`

// LatestStackVersion returns an error wrapping sql.ErrNoRows if there is no such stack.
func (t *Tx) LatestStackVersion(ctx context.Context, stack string) (StackVersion, error) {
	var v StackVersion
	err := t.tx.QueryRowContext(ctx, selectLatestStackVersionQuery, stack).Scan(&v.ID, &v.Seq, &v.Compose)
	if err != nil {
		return StackVersion{}, fmt.Errorf("failed to select latest stack_version for stack(%q): %w", stack, err)
	}
	return v, nil
}

const insertStackVersionQuery = `
	INSERT INTO stack_versions (id, stack_name, seq, compose) VALUES (?, ?, ?, ?)
`

func (t *Tx) InsertStackVersion(ctx context.Context, stack string, v StackVersion) error {
	_, err := t.tx.ExecContext(ctx, insertStackVersionQuery, v.ID, stack, v.Seq, v.Compose)
	if err != nil {
		return fmt.Errorf("failed to insert stack_version for stack(%q): %w", stack, err)
	}
	return nil
}
