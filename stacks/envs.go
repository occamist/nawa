package stacks

import (
	"context"
	"fmt"

	"github.com/occamist/nawa/store"
)

// ReadGlobalEnv is shared by all stacks. It is empty until set.
func (c *Catalog) ReadGlobalEnv(ctx context.Context) (env string, err error) {
	err = c.db.WithTx(ctx, func(tx *store.Tx) (err error) {
		env, err = c.readEnv(ctx, tx, "")
		return err
	})
	if err != nil {
		return "", fmt.Errorf("transaction on global env failed: %w", err)
	}
	return env, nil
}

func (c *Catalog) WriteGlobalEnv(ctx context.Context, env string) error {
	err := c.db.WithTx(ctx, func(tx *store.Tx) error {
		old, err := c.readEnv(ctx, tx, "")
		// skipped when unchanged, so updated_at is the time of the last real change
		if err != nil || old == env {
			return err
		}
		return c.writeEnv(ctx, tx, "", env)
	})
	if err != nil {
		return fmt.Errorf("transaction on global env failed: %w", err)
	}
	return nil
}

func (c *Catalog) readEnv(ctx context.Context, tx *store.Tx, stack string) (string, error) {
	data, err := tx.QueryEnvFile(ctx, stack)
	if err != nil {
		return "", fmt.Errorf("failed to query env_file for stack(%q): %w", stack, err)
	}
	if data == nil {
		return "", nil
	}
	env, err := c.cipher.Decrypt(data, stack)
	if err != nil {
		return "", fmt.Errorf("failed to decrypt env_file for stack(%q), was ENCRYPTION_KEY changed? %w", stack, err)
	}
	return string(env), nil
}

// writeEnv encrypts env with the stack name, "" for the global env, so it only decrypts for that stack.
func (c *Catalog) writeEnv(ctx context.Context, tx *store.Tx, stack, env string) error {
	if err := tx.UpsertEnvFile(ctx, stack, c.cipher.Encrypt([]byte(env), stack)); err != nil {
		return fmt.Errorf("failed to upsert env_file for stack(%q): %w", stack, err)
	}
	return nil
}
