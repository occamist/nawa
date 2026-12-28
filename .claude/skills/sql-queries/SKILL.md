---
name: sql-queries
description: How to write SQL in nawa's Go code, as a commented const above the function that runs it, in the store package. Use whenever adding, changing, moving or reviewing any SELECT, INSERT, UPDATE or DELETE, including a one-line query, a new store method, a new table's queries, or a handler or feature package that needs data from the database.
---

# SQL queries in nawa

Each query is a `const` directly above the function that runs it, with SQL comments where the statement isn't obvious. A reader then sees the whole statement without picking it out of Go code, and the reason behind the parts that need one.

## Rules

- **Queries live in the `store` package.** Feature packages and handlers call store methods. For queries that must see each other's changes, make them methods on `store.Tx` and run them inside `Store.WithTx`.
- **One `const` per statement**, named after what it does with a `Query` suffix, such as `upsertEnvFileQuery`. This applies to short queries too, so there is one place to look.
- **Put it directly above its function**, not in a block at the top of the file.
- **Put the backticks on their own lines.** The SQL starts on the line after the opening one, indented by a tab, and the closing one stands alone. Every line of the statement then lines up.
- **Comment only what isn't obvious, inside the SQL with `--`**, such as `ON CONFLICT`, a subquery or a `NULL` comparison. Explain why the clause is there rather than repeating its keywords. A statement that reads plainly, such as a simple `INSERT` or `DELETE`, gets no comment.
- **Pass values through `?` placeholders**, never by building the string.
- **An insert never swallows an error.** Don't use `OR IGNORE` or `DO NOTHING`, which hide a row that wasn't written. Use a plain `INSERT` and return what fails. If callers need to tell a duplicate apart, wrap `ErrDuplicateStack` along with the original error, as `InsertStack` does. An upsert is fine, since it still writes the row.
- **Don't use backticks in SQL comments.** They end the Go raw string.
- **Say what failed in the error**, and for which record: `fmt.Errorf("failed to select env_file for stack(%q): %w", stack, err)`.

## Example

```go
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
```

## Not covered

- `store/schema.sql` is already a SQL file and keeps its own comments.
- Queries that tests use to inspect rows can stay inline.

