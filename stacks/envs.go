package stacks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/dotenv"
	"github.com/compose-spec/compose-go/v2/template"
	"go.yaml.in/yaml/v4"

	"github.com/occamist/nawa/store"
)

// ReadGlobalEnv returns the env shared by all stacks, empty until set, and its hash for WriteGlobalEnv.
func (c *Catalog) ReadGlobalEnv(ctx context.Context) (env, contentHash string, err error) {
	err = c.db.WithTx(ctx, func(tx *store.Tx) (err error) {
		env, err = c.readEnv(ctx, tx, "")
		return err
	})
	if err != nil {
		return "", "", fmt.Errorf("transaction on global env failed: %w", err)
	}
	return env, sha256Hex(env), nil
}

var ErrStaleGlobalEnv = errors.New("global env was changed since it was loaded")

// WriteGlobalEnv replaces the global env and returns its new hash. contentHash is the one of the
// env the caller loaded.
func (c *Catalog) WriteGlobalEnv(ctx context.Context, env, contentHash string) (string, error) {
	if _, err := ParseEnv("", env); err != nil {
		return "", err
	}
	err := c.db.WithTx(ctx, func(tx *store.Tx) error {
		old, err := c.readEnv(ctx, tx, "")
		if err != nil {
			return err
		}
		if sha256Hex(old) != contentHash {
			return ErrStaleGlobalEnv
		}
		// skipped when unchanged, so updated_at is the time of the last real change
		if old == env {
			return nil
		}
		return c.writeEnv(ctx, tx, "", env)
	})
	if err != nil {
		return "", fmt.Errorf("transaction on global env failed: %w", err)
	}
	return sha256Hex(env), nil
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

// the only part of a parse error that is kept, as the rest quotes the env, which holds secrets
var errorLine = regexp.MustCompile(`line \d+`)

var ErrInvalidEnv = errors.New("invalid env")

func invalidEnv(scope string, err error) error {
	line := cmp.Or(errorLine.FindString(err.Error()), "an unknown line")
	return fmt.Errorf("failed to parse the %s env at %s: %w", scope, line, ErrInvalidEnv)
}

// EnvValues are what compose gets. Blank values are left out, so they count as not set.
type EnvValues struct {
	Stack    map[string]string // the stack's own, for env_file: .env
	Global   map[string]string // the global ones, for env_file: .global.env
	Resolved map[string]string // for ${VAR}, where the stack's values win over the global ones
}

var ErrReservedKey = errors.New("PATH and DOCKER_* are set by nawa and can't be set in env")

// ParseEnv parses the env of a stack and the global one, which the stack's can refer to.
func ParseEnv(stackEnv, globalEnv string) (EnvValues, error) {
	global, err := dotenv.UnmarshalWithLookup(globalEnv, nil)
	if err != nil {
		return EnvValues{}, invalidEnv("global", err)
	}
	// parsed once to learn which names the stack sets
	stack, err := dotenv.UnmarshalWithLookup(stackEnv, func(name string) (string, bool) {
		value, ok := global[name]
		return value, ok
	})
	if err != nil {
		return EnvValues{}, invalidEnv("stack", err)
	}
	// and again on top of the global values, so that its own values come first in ${VAR}
	all := maps.Clone(global)
	if err := dotenv.ParseWithFormat(strings.NewReader(stackEnv), "", all, nil, dotenv.DotEnv); err != nil {
		return EnvValues{}, invalidEnv("stack", err)
	}
	for name := range stack {
		stack[name] = all[name]
	}

	blank := func(_, value string) bool { return strings.TrimSpace(value) == "" }
	maps.DeleteFunc(stack, blank)
	maps.DeleteFunc(global, blank)
	resolved := maps.Clone(global)
	maps.Copy(resolved, stack)
	for name := range resolved {
		if name == "PATH" || strings.HasPrefix(name, "DOCKER_") {
			return EnvValues{}, fmt.Errorf("failed to accept %s: %w: %w", name, ErrInvalidEnv, ErrReservedKey)
		}
	}
	return EnvValues{Stack: stack, Global: global, Resolved: resolved}, nil
}

var ErrInvalidCompose = errors.New("invalid compose file")

// matches $$, ${VAR} and $VAR. $$ is there so that what follows it is left alone.
var plainReference = regexp.MustCompile(`\$\$|\$\{[_a-zA-Z][_a-zA-Z0-9]*\}|\$[_a-zA-Z][_a-zA-Z0-9]*`)

// MissingVariables returns the variables that the YAML needs and env lacks.
func MissingVariables(compose string, env map[string]string) ([]string, error) {
	lookup := func(name string) (string, bool) {
		if name == "COMPOSE_PROJECT_NAME" {
			return name, true // compose sets it itself
		}
		value, ok := env[name]
		return value, ok
	}
	missing := map[string]bool{}

	var walk func(node any) error
	walk = func(node any) error {
		var children []any
		switch node := node.(type) {
		case string:
			// ${VAR?} fails when VAR isn't set, which makes compose-go name it, while following
			// its own rules for defaults and nesting
			text := plainReference.ReplaceAllStringFunc(node, func(match string) string {
				if match == "$$" {
					return match
				}
				return "${" + strings.Trim(match, "${}") + "?}"
			})
			_, err := template.SubstituteWithOptions(text, lookup)
			if err == nil {
				return nil
			}
			failures := []error{err}
			if joined, ok := err.(interface{ Unwrap() []error }); ok {
				failures = joined.Unwrap()
			}
			for _, failure := range failures {
				required, ok := errors.AsType[*template.MissingRequiredError](failure)
				if !ok {
					return fmt.Errorf("failed to substitute variables: %w: %w", ErrInvalidCompose, failure)
				}
				missing[required.Variable] = true
			}
		case map[string]any:
			children = slices.Collect(maps.Values(node))
		case map[any]any:
			children = slices.Collect(maps.Values(node))
		case []any:
			children = node
		}
		for _, child := range children {
			if err := walk(child); err != nil {
				return err
			}
		}
		return nil
	}

	decoder := yaml.NewDecoder(strings.NewReader(compose))
	for {
		var document any
		if err := decoder.Decode(&document); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("failed to decode YAML: %w: %w", ErrInvalidCompose, err)
		}
		if err := walk(document); err != nil {
			return nil, err
		}
	}
	return slices.Sorted(maps.Keys(missing)), nil
}
