# Nawa (นาวา)

[![Version](https://img.shields.io/github/tag/occamist/nawa.svg)](https://github.com/occamist/nawa/tags)
[![CI Build](https://github.com/occamist/nawa/actions/workflows/test.yaml/badge.svg?branch=main)](https://github.com/occamist/nawa/actions/workflows/test.yaml)
[![Codecov](https://codecov.io/github/occamist/nawa/graph/badge.svg)](https://codecov.io/github/occamist/nawa)
[![Image](https://img.shields.io/badge/ghcr.io-nawa-blue?logo=docker)](https://github.com/occamist/nawa/pkgs/container/nawa)
[![License](https://img.shields.io/github/license/occamist/nawa)](LICENSE)

A self-hosted container management for single host machines, served as a single binary. Nawa means a ship or a vessel in Thai. 

I have built it solely for personal uses. Inspired by the designs of minimalist dockge & eyecandy arcane. I just wanted the best of both worlds for myself.

## Getting Started

Save below as `compose.yaml`. Replace the `replace-me` values and `your-user`. Then run `docker compose up -d`. Open
http://localhost:5555 and log in as `admin`. To get the password, run
`sudo cat /home/your-user/nawa/initial-admin-password`.

```yaml
services:
  nawa:
    image: ghcr.io/occamist/nawa:latest
    restart: unless-stopped
    environment:
      JWT_SECRET: replace-me # Run "openssl rand -hex 32"
      ENCRYPTION_KEY: replace-me # Run "openssl rand -hex 32" again
      DATA_DIR: /home/your-user/nawa # Replace your-user, here and in the volume
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      # ⚠️ READ IT CAREFULLY. If you did it wrong, nawa will not start.
      # ⚠️ 1. FULL path only. No relative path (MUST)
      # ⚠️ 2. Left path === Right path (MUST)
      - /home/your-user/nawa:/home/your-user/nawa
    network_mode: host
```

For HTTPS with Traefik, see [Production](#production-configuration-with-traefik-proxy).

## Configuration

If you use an HTTPS reverse proxy, set COOKIE_SECURE=true. The proxy must not change the Host header. Traefik does not change it by default. If nawa or the proxy is in a container, or on a different machine, also set HOST=0.0.0.0.

Each stack is a DATA_DIR/stacks/{name}/compose.yaml file. nawa keeps the history of this file. To add a stack manually, put the file there. Then refresh the compose page. Set the environment values in nawa. Do not add .env files manually.

All configuration is via environment variables.

| Variable         | Required | Default      | Description                                                |
|------------------|----------|--------------|------------------------------------------------------------|
| `JWT_SECRET`     | yes      |              | Signs the login tokens. Use a minimum of 64 chars          |
| `ENCRYPTION_KEY` | yes      |              | Encrypts stack env values, 64 chars. Back it up            |
| `HOST`           | no       | `127.0.0.1`  | Address that nawa listens on                               |
| `PORT`           | no       | `5555`       | Port that nawa listens on                                  |
| `ADMIN_USERNAME` | no       | `admin`      | Name of the admin user                                     |
| `ADMIN_PASSWORD` | no       | random       | Password of the admin user. A later change has no effect   |
| `DATA_DIR`       | no       | `data`       | Folder for the database, the stacks and the first password |
| `DISK_PATH`      | no       | `/`          | The dashboard shows the disk usage of this path            |
| `COOKIE_NAME`    | no       | `nawa_token` | Name of the session cookie                                 |
| `COOKIE_SECURE`  | no       | `false`      | Set to `true` if you use HTTPS                             |

## Production Configuration with Traefik Proxy

Use this file for HTTPS with Traefik. Replace `replace-me`, `vX.Y.Z`, `your-user`, `nawa.example.com` and
`you@example.com`. Point the domain to your machine, and open ports 80 and 443. If you already run Traefik, remove the
`traefik` service and set `external: true` on its network.

```yaml
services:
  traefik:
    image: traefik:v3.8.3
    restart: unless-stopped
    command:
      - --global.checknewversion=false
      - --global.sendanonymoususage=false
      - --log.level=WARN
      - --providers.docker=true
      - --providers.docker.exposedbydefault=false
      - --entrypoints.web.address=:80
      - --entrypoints.websecure.address=:443
      - --certificatesresolvers.leresolver.acme.email=you@example.com
      - --certificatesresolvers.leresolver.acme.storage=/letsencrypt/acme.json
      # Let's Encrypt must make sure that you control the domain. Use A or B. Do not use the two.
      # A: use this if you use the Cloudflare proxy, or if you are not sure. Do open ports 80 and 443.
      - --certificatesresolvers.leresolver.acme.httpchallenge=true
      - --certificatesresolvers.leresolver.acme.httpchallenge.entrypoint=web
      # B: use this if you open only port 443, and you do not use the Cloudflare proxy.
      #    Remove the first "#" from the B line. Add a "#" to the two A lines.
      # - --certificatesresolvers.leresolver.acme.tlschallenge=true
      # For a test with untrusted certificates, add this line. After the test, delete the letsencrypt volume.
      # - --certificatesresolvers.leresolver.acme.caserver=https://acme-staging-v02.api.letsencrypt.org/directory
    ports:
      - "80:80"
      - "443:443"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - letsencrypt:/letsencrypt
    networks:
      - traefik-network

  nawa:
    image: ghcr.io/occamist/nawa:vX.Y.Z
    restart: unless-stopped
    environment:
      JWT_SECRET: replace-me # Run "openssl rand -hex 32"
      ENCRYPTION_KEY: replace-me # Run "openssl rand -hex 32" again
      DATA_DIR: /home/your-user/nawa # Replace your-user, here and in the volume
      HOST: 0.0.0.0
      COOKIE_SECURE: "true" # set to "false" if you use plain HTTP
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      # ⚠️ READ IT CAREFULLY. If you did it wrong, nawa will not start.
      # ⚠️ 1. FULL path only. No relative path (MUST)
      # ⚠️ 2. Left path === Right path (MUST)
      - /home/your-user/nawa:/home/your-user/nawa
    ports:
      - "127.0.0.1:5555:5555"
    healthcheck:
      test: ["CMD", "wget", "-qO-", "http://127.0.0.1:5555/healthz"]
    networks:
      - traefik-network
    labels:
      traefik.enable: "true"
      traefik.http.routers.nawa.rule: Host(`nawa.example.com`)
      traefik.http.services.nawa.loadbalancer.server.port: "5555"
      traefik.http.routers.nawa.service: nawa
      # Without TLS, change "websecure" to "web" and remove the tls lines below and set COOKIE_SECURE to "false".
      traefik.http.routers.nawa.entrypoints: websecure
      traefik.http.routers.nawa.tls: "true"
      traefik.http.routers.nawa.tls.certresolver: leresolver

networks:
  traefik-network:
    name: traefik-network

volumes:
  letsencrypt:
```

## Development

Install Go, NodeJS, pnpm, and Docker Compose. Then run below:

```sh
go install github.com/air-verse/air@latest
go install github.com/jandelgado/gcov2lcov@latest
git clone https://github.com/occamist/nawa
cd nawa
sudo systemctl start docker
make dev
```

Open http://localhost:4321 and log in as `admin`. The password is in `data/initial-admin-password`.
