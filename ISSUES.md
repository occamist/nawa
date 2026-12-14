# Known Issues

## Frontend

### `web/src/stores/auth.ts`

- `logout()` swallows fetch errors — user gets stuck
- `isAuthenticated` localStorage flag is a UX gate, not documented as such

### Pages

- `dashboard.astro`: No 401 check on images fetch; container links all go to `/containers`
- `containers/logs.astro`: Execution continues after redirect when `!id`; no SSE reconnection; unbounded DOM growth
- `images/index.astro`: `tag.split(':')` breaks on registry ports; 401 race condition
