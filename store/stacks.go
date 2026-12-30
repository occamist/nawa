package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type StackSummary struct {
	Name    string // e.g. "web"
	Version string // id of the latest stack version, e.g. "9f86d081..."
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
	-- returning the name tells a stack that doesn't exist
	DELETE FROM stacks WHERE name = ? RETURNING name
`

// DeleteStack returns the deleted name, or an error wrapping sql.ErrNoRows if there is no such stack.
func (t *Tx) DeleteStack(ctx context.Context, name string) (string, error) {
	var deleted string
	if err := t.tx.QueryRowContext(ctx, deleteStackQuery, name).Scan(&deleted); err != nil {
		return "", fmt.Errorf("failed to delete stack(%q): %w", name, err)
	}
	return deleted, nil
}

var ErrDuplicateStack = errors.New("row already exists for the stack")

const insertStackQuery = `
	INSERT INTO stacks (name) VALUES (?)
`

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

type StackVersion struct {
	ID           string    // sha256 in hex, e.g. "9f86d081..."
	Seq          int       // order of the history, 1 for the first one
	Compose      string    // the YAML, e.g. "services:\n  web:\n    image: nginx\n"
	RestoredFrom string    // id of the version it brought back, "" if it isn't a restore
	CreatedAt    time.Time // set by the database, in UTC
}

const selectStackVersionQuery = `
	-- the stack is matched too, so that an id only works on its own stack
	SELECT id, seq, compose, restored_from, created_at FROM stack_versions WHERE stack_name = ? AND id = ?
`

// QueryStackVersion returns an error wrapping sql.ErrNoRows if the stack has no such version.
func (t *Tx) QueryStackVersion(ctx context.Context, stack, id string) (StackVersion, error) {
	var v StackVersion
	err := t.tx.QueryRowContext(ctx, selectStackVersionQuery, stack, id).
		Scan(&v.ID, &v.Seq, &v.Compose, &v.RestoredFrom, &v.CreatedAt)
	if err != nil {
		return StackVersion{}, fmt.Errorf("failed to select stack_version(%q) for stack(%q): %w", id, stack, err)
	}
	return v, nil
}

const selectLatestStackVersionQuery = `
	SELECT id, seq, compose FROM stack_versions WHERE stack_name = ? ORDER BY seq DESC LIMIT 1
`

// QueryLatestStackVersion returns an error wrapping sql.ErrNoRows if there is no such stack.
// It fills only ID, Seq and Compose.
func (t *Tx) QueryLatestStackVersion(ctx context.Context, stack string) (StackVersion, error) {
	var v StackVersion
	err := t.tx.QueryRowContext(ctx, selectLatestStackVersionQuery, stack).Scan(&v.ID, &v.Seq, &v.Compose)
	if err != nil {
		return StackVersion{}, fmt.Errorf("failed to select latest stack_version for stack(%q): %w", stack, err)
	}
	return v, nil
}

const insertStackVersionQuery = `
	INSERT INTO stack_versions (id, stack_name, seq, compose, restored_from) VALUES (?, ?, ?, ?, ?)
`

func (t *Tx) InsertStackVersion(ctx context.Context, stack string, v StackVersion) error {
	_, err := t.tx.ExecContext(ctx, insertStackVersionQuery, v.ID, stack, v.Seq, v.Compose, v.RestoredFrom)
	if err != nil {
		return fmt.Errorf("failed to insert stack_version for stack(%q): %w", stack, err)
	}
	return nil
}

// StackVersionSummary is a version in the history, without its YAML.
type StackVersionSummary struct {
	ID           string
	RestoredFrom string
	CreatedAt    time.Time
}

const selectStackVersionsQuery = `
	-- without the YAML, which adds up over a long history
	SELECT id, restored_from, created_at FROM stack_versions WHERE stack_name = ? ORDER BY seq DESC
`

// QueryStackVersions returns the history of a stack, newest first, empty if there is no such stack.
func (s *Store) QueryStackVersions(ctx context.Context, stack string) ([]StackVersionSummary, error) {
	rows, err := s.QueryContext(ctx, selectStackVersionsQuery, stack)
	if err != nil {
		return nil, fmt.Errorf("failed to query stack_versions for stack(%q): %w", stack, err)
	}
	defer func() { _ = rows.Close() }()

	list := []StackVersionSummary{}
	for rows.Next() {
		var v StackVersionSummary
		if err := rows.Scan(&v.ID, &v.RestoredFrom, &v.CreatedAt); err != nil {
			return nil, fmt.Errorf("failed to scan stack_version for stack(%q): %w", stack, err)
		}
		list = append(list, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to scan stack_versions for stack(%q): %w", stack, err)
	}
	return list, nil
}

const updateStackVersionDeployedQuery = `
	-- returning the id tells a version that is gone, such as with its stack
	UPDATE stack_versions SET deployed_at = strftime('%Y-%m-%d %H:%M:%f', 'now'), deployed_service_hashes = ?
	WHERE id = ? RETURNING id
`

// UpdateStackVersionDeployed records that a version was deployed just now, with the hashes of its
// services. It returns an error wrapping sql.ErrNoRows if there is no such version.
func (s *Store) UpdateStackVersionDeployed(ctx context.Context, id, hashes string) error {
	var updated string
	if err := s.QueryRowContext(ctx, updateStackVersionDeployedQuery, hashes, id).Scan(&updated); err != nil {
		return fmt.Errorf("failed to set deployed_at of stack_version(%q): %w", id, err)
	}
	return nil
}

type DeployedStackVersion struct {
	ID            string
	Compose       string    // the YAML
	DeployedAt    time.Time // set by the database, in UTC
	ServiceHashes string    // compose's hash of each service at that deploy
}

const selectDeployedStackVersionQuery = `
	-- the one deployed last, which isn't always the newest
	SELECT id, compose, deployed_at, deployed_service_hashes FROM stack_versions
	WHERE stack_name = ? AND deployed_at IS NOT NULL ORDER BY deployed_at DESC LIMIT 1
`

// QueryDeployedStackVersion returns an error wrapping sql.ErrNoRows if the stack was never deployed.
func (t *Tx) QueryDeployedStackVersion(ctx context.Context, stack string) (DeployedStackVersion, error) {
	var v DeployedStackVersion
	err := t.tx.QueryRowContext(ctx, selectDeployedStackVersionQuery, stack).Scan(&v.ID, &v.Compose, &v.DeployedAt, &v.ServiceHashes)
	if err != nil {
		return DeployedStackVersion{}, fmt.Errorf("failed to select deployed stack_version for stack(%q): %w", stack, err)
	}
	return v, nil
}
