package stacks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/occamist/nawa/store"
)

// Versions returns the history of a stack's YAML, newest first.
func (c *Catalog) Versions(ctx context.Context, name string) ([]store.StackVersionSummary, error) {
	if !validName.MatchString(name) {
		return nil, ErrInvalidName
	}
	list, err := c.db.QueryStackVersions(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("failed to query versions for stack(%q): %w", name, err)
	}
	// every stack has at least its first version
	if len(list) == 0 {
		return nil, ErrStackNotFound
	}
	return list, nil
}

var ErrStackVersionNotFound = errors.New("stack version not found")

// Version returns one version from the history of a stack.
func (c *Catalog) Version(ctx context.Context, name, id string) (store.StackVersion, error) {
	if !validName.MatchString(name) {
		return store.StackVersion{}, ErrInvalidName
	}
	var v store.StackVersion
	err := c.db.WithTx(ctx, func(tx *store.Tx) (err error) {
		v, err = tx.QueryStackVersion(ctx, name, id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrStackVersionNotFound
		} else if err != nil {
			return fmt.Errorf("failed to query version(%q) of stack(%q): %w", id, name, err)
		}
		return nil
	})
	if err != nil {
		return store.StackVersion{}, fmt.Errorf("transaction on stack(%q) failed: %w", name, err)
	}
	return v, nil
}

// Restore saves the YAML of an earlier version as a new one. The env stays as it is, and restoring
// the YAML that the stack already has adds nothing. contentHash is as for Update.
func (c *Catalog) Restore(ctx context.Context, name, id, contentHash string) (Stack, error) {
	// held over the reads too, so that the env can't change before it is saved back
	c.mu.Lock()
	defer c.mu.Unlock()

	old, err := c.Version(ctx, name, id)
	if err != nil {
		return Stack{}, fmt.Errorf("failed to read version of stack(%q): %w", name, err)
	}
	current, err := c.Read(ctx, name)
	if err != nil {
		return Stack{}, fmt.Errorf("failed to read stack(%q): %w", name, err)
	}
	return c.save(ctx, name, old.Compose, current.Env, contentHash, old.ID)
}
