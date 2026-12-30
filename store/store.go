package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"uuid"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var fs embed.FS

type Store struct {
	*sql.DB
}

func New(ctx context.Context, dsn string) (*Store, error) {
	db, err := sql.Open("sqlite", dsn+"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)")
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	db.SetMaxOpenConns(1)

	s := &Store{DB: db}
	if err := s.apply(ctx); err != nil {
		defer func() { _ = s.Close() }()
		return nil, fmt.Errorf("apply db: %w", err)
	}
	return s, nil
}

func (s *Store) apply(ctx context.Context) error {
	schema, err := fs.ReadFile("schema.sql")
	if err != nil {
		return fmt.Errorf("read schema: %w", err)
	}
	if _, err := s.ExecContext(ctx, string(schema)); err != nil {
		return fmt.Errorf("exec schema: %w", err)
	}
	return nil
}

// Tx is a transaction, for queries that must see each other's changes.
type Tx struct {
	tx   *sql.Tx
	undo []func() error // run if the transaction doesn't commit
}

// OnRollback runs fn if the transaction doesn't commit, to undo what the database can't.
func (t *Tx) OnRollback(fn func() error) {
	t.undo = append(t.undo, fn)
}

// WithTx runs fn in a transaction. fn must only use tx, as the store has a single connection.
func (s *Store) WithTx(ctx context.Context, fn func(tx *Tx) error) (err error) {
	sqlTx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	tx := &Tx{tx: sqlTx}
	committed := false
	defer func() {
		// ErrTxDone is expected: Commit ends the transaction, even when it fails
		if rbErr := sqlTx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("rollback: %w", rbErr))
		}
		if !committed {
			for _, undo := range tx.undo {
				err = errors.Join(err, undo())
			}
		}
	}()

	if err := fn(tx); err != nil {
		return err
	}
	if err := sqlTx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	committed = true
	return nil
}

const selectUserCountQuery = `
	SELECT COUNT(*) FROM users WHERE username = ?
`

func (s *Store) UserExists(ctx context.Context, username string) (bool, error) {
	var count int
	err := s.QueryRowContext(ctx, selectUserCountQuery, username).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("failed to select user count for user(%q): %w", username, err)
	}
	return count > 0, nil
}

const selectPasswordHashQuery = `
	SELECT password_hash FROM users WHERE username = ?
`

// QueryPasswordHash returns an error wrapping sql.ErrNoRows if there is no such user.
func (s *Store) QueryPasswordHash(ctx context.Context, username string) (string, error) {
	var hash string
	if err := s.QueryRowContext(ctx, selectPasswordHashQuery, username).Scan(&hash); err != nil {
		return "", fmt.Errorf("failed to select password_hash for user(%q): %w", username, err)
	}
	return hash, nil
}

const insertUserQuery = `
	INSERT INTO users (id, username, password_hash) VALUES (?, ?, ?)
`

func (s *Store) Seed(ctx context.Context, username, password string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	_, err = s.ExecContext(ctx, insertUserQuery, uuid.New().String(), username, string(hash))
	if err != nil {
		return fmt.Errorf("failed to insert user(%q): %w", username, err)
	}
	return nil
}
