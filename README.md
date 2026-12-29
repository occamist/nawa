# Nawa (นาวา)

[![Version](https://img.shields.io/github/tag/occamist/nawa.svg)](https://github.com/occamist/nawa/tags)
[![CI Build](https://github.com/occamist/nawa/actions/workflows/test.yaml/badge.svg?branch=main)](https://github.com/occamist/nawa/actions/workflows/test.yaml)
[![Codecov](https://codecov.io/github/occamist/nawa/graph/badge.svg)](https://codecov.io/github/occamist/nawa)
[![License](https://img.shields.io/github/license/occamist/nawa)](LICENSE)

A self-hosted container management for single host machines, served as a single binary. Nawa means a ship or a vessel in Thai. 

I have built it solely for personal uses. Inspired by the designs of dockge (minimalist) & arcane (pragmatic). I just wanted the best of both worlds for myself.

## Building the Binary

```sh
cd web
pnpm install && pnpm run build
cd ..
go build -o nawa ./cmd/nawa
```

## Configuration

All configuration is via environment variables.

| Variable         | Required | Default            | Description                                                                 |
|------------------|----------|--------------------|-----------------------------------------------------------------------------|
| `JWT_SECRET`     | yes      |                    | Secret used to sign JWT tokens, at least 64 characters                      |
| `ENCRYPTION_KEY` | yes      |                    | Encrypts the env values only, 64 hex characters |
| `HOST`           | no       | `127.0.0.1`        | Address to listen on                                                        |
| `PORT`           | no       | `5555`             | Port to listen on                                                           |
| `ADMIN_USERNAME` | no       | `admin`            | Admin username                                                              |
| `ADMIN_PASSWORD` | no       | generated if unset | Admin password                                                              |
| `DATA_DIR`       | no       | `data`             | Directory for DB and the generated initial password                         |
| `DISK_PATH`      | no       | `/`                | Path whose disk usage is shown on the dashboard                             |
| `COOKIE_NAME`    | no       | `nawa_token`       | Name of the session cookie                                                  |
| `COOKIE_SECURE`  | no       | `false`            | Set to `true` when served over HTTPS, a warning is logged when it is `false`|

Behind a reverse proxy, or inside a container where the proxy reaches it over the network, set `HOST=0.0.0.0` and `COOKIE_SECURE=true`. The proxy must pass the `Host` header through, as Traefik does by default.

## Compose stacks

Each stack is a folder in `DATA_DIR/stacks`. The `compose.yaml` file in this folder is the active file. nawa keeps
the history of this file.

To add or change a stack manually:

1. To add a stack, make the file `DATA_DIR/stacks/<name>/compose.yaml`. To change a stack, edit its `compose.yaml`
   file. For `<name>`, use a maximum of 64 characters. Use only lowercase letters, digits, hyphens (`-`) and
   underscores (`_`). Start the name with a letter or a digit. Do not use a link as the stack folder.
2. Refresh the compose page. nawa then records the file as a new version.

Environment values:

- Do not put a `.env` file or a `.global.env` file in a stack folder.
- Set the environment values in nawa. nawa does not write these values to disk.
- If you run `docker compose` manually, it does not get these values.

## Getting Started

If you have the binary, below will run on localhost:5555. On first run, if no admin password is set via config, 
one will be generated and written to `data/initial-admin-password`. Password is never printed to the logs.

```sh
openssl rand -hex 32 # run once, and keep the output as your ENCRYPTION_KEY
JWT_SECRET=$(openssl rand -hex 32) ENCRYPTION_KEY=paste-your-key-here nawa
```

Use the same `ENCRYPTION_KEY` on every run and **MUST** back it up. Stored env values can't be read with any other key.

## Development

You can start the dev servers together on localhost:4321

```sh
make dev
```
