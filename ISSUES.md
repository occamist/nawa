# Known Issues

## Backend

- Login rate limiting has gaps (handlers/auth.go:49-51):
It keys on RemoteAddr. Behind a reverse proxy every user shares one IP key, so 5 failures from anyone lock everyone out. There is no trusted-proxy handling.
Allow is checked before bcrypt, but failures are recorded afterwards. A burst of parallel requests all passes the check, so the limit can be exceeded.
The username key lets an attacker keep the only admin account locked out indefinitely, at 5 requests per 15 minutes from a single IP.

## Frontend

### `web/src/stores/auth.ts`

- `logout()` swallows fetch errors — user gets stuck
- `isAuthenticated` localStorage flag is a UX gate, not documented as such

### Pages

- `dashboard.astro`: No 401 check on images fetch; container links all go to `/containers`
- `containers/logs.astro`: Execution continues after redirect when `!id`; no SSE reconnection; unbounded DOM growth
- `images/index.astro`: `tag.split(':')` breaks on registry ports; 401 race condition
