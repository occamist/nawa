package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const selectEnvFileQuery = `
	-- IS, as the global env has a NULL stack_name, which = never matches
	SELECT data FROM env_files WHERE stack_name IS ?
`

// QueryEnvFile returns the encrypted env of a stack, or the global one if stack is "". It is nil if never set.
func (t *Tx) QueryEnvFile(ctx context.Context, stack string) ([]byte, error) {
	var data []byte
	err := t.tx.QueryRowContext(ctx, selectEnvFileQuery,
		sql.NullString{String: stack, Valid: stack != ""}).Scan(&data)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("failed to select env_file for stack(%q): %w", stack, err)
	}
	return data, nil
}

const upsertEnvFileQuery = `
	-- try to add a row
	INSERT INTO env_files (stack_name, is_global, data) VALUES (?, ?, ?)
	-- the stack already has a row, so update it. excluded.data is the value just tried
	ON CONFLICT (stack_name) DO UPDATE
	SET data = excluded.data, updated_at = strftime('%Y-%m-%d %H:%M:%f', 'now')
	-- the global row already exists, so update it. Its NULL stack_name never clashes above
	ON CONFLICT (is_global) WHERE is_global = 1 DO UPDATE
	SET data = excluded.data, updated_at = strftime('%Y-%m-%d %H:%M:%f', 'now')
`

// UpsertEnvFile stores the encrypted env of a stack, or the global one if stack is "".
func (t *Tx) UpsertEnvFile(ctx context.Context, stack string, data []byte) error {
	_, err := t.tx.ExecContext(ctx, upsertEnvFileQuery,
		sql.NullString{String: stack, Valid: stack != ""}, stack == "", data)
	if err != nil {
		return fmt.Errorf("failed to insert env_file for stack(%q): %w", stack, err)
	}
	return nil
}
