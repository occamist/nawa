CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS stacks (
    name TEXT NOT NULL PRIMARY KEY
);

CREATE TABLE IF NOT EXISTS stack_versions (
    id TEXT NOT NULL PRIMARY KEY, -- sha256, see stacks.newStackVersion
    stack_name TEXT NOT NULL REFERENCES stacks(name) ON DELETE CASCADE,
    seq INTEGER NOT NULL, -- order of the history
    compose TEXT NOT NULL,
    restored_from TEXT NOT NULL DEFAULT '', -- empty if not a restore
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, -- UTC time
    deployed_at DATETIME, -- last successful deploy, UTC time, NULL if never
    deployed_service_hashes TEXT NOT NULL DEFAULT '', -- compose's hash of each service at that deploy
    UNIQUE (stack_name, seq)
);

CREATE TABLE IF NOT EXISTS env_files (
    id INTEGER PRIMARY KEY,
    stack_name TEXT UNIQUE REFERENCES stacks(name) ON DELETE CASCADE,
    is_global BOOLEAN NOT NULL,
    data BLOB NOT NULL, -- encrypted data
    updated_at DATETIME NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f', 'now')), -- UTC time
    CHECK (is_global = (stack_name IS NULL))
);

CREATE UNIQUE INDEX IF NOT EXISTS env_files_one_global ON env_files(is_global) WHERE is_global = 1;
