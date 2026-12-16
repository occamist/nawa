# Known Issues

## Backend

### Higher priority

- Host stats show a spike after an idle period. Sampler.netStats (hoststats/sampler.go:91-113) keeps prevNet while the sampler is idle. After 10 minutes with no subscribers, the next sample divides 10 minutes of bytes by s.interval (1 second), so the rate is wildly wrong. Reset prevNet when the subscriber count drops to 0. It would also be better to measure real elapsed time than to assume interval. A related problem is that latest is never cleared, so a new subscriber first receives the old snapshot from before the idle period.
- Login rate limiting has gaps (handlers/auth.go:49-51):
It keys on RemoteAddr. Behind a reverse proxy every user shares one IP key, so 5 failures from anyone lock everyone out. There is no trusted-proxy handling.
Allow is checked before bcrypt, but failures are recorded afterwards. A burst of parallel requests all passes the check, so the limit can be exceeded.
The username key lets an attacker keep the only admin account locked out indefinitely, at 5 requests per 15 minutes from a single IP.
- Auth and critical paths are untested. Login, Logout, AuthMiddleware, the router and the store have no tests. handlers coverage is 64%, and router, store and cmd are at 0%.

### Medium

- Docker errors all become HTTP 500. Not-found, conflict (removing an in-use volume, network or image) and bad input are indistinguishable. images_test.go:172 even asserts a 500 for a missing image. Map errdefs.IsNotFound to 404 and errdefs.IsConflict to 409.
- http.Server has only ReadHeaderTimeout. Add IdleTimeout, and a body read timeout through http.ResponseController or ReadTimeout on non-streaming routes.
- Volume listing is slow. ListVolumes calls DiskUsage on every request (volumes.go:50), which walks every volume and can take many seconds. It runs sequentially, under the 30-second timeout.

### Low and nits

- After a failed Encode, the code calls http.Error, which produces a “superfluous WriteHeader” warning. The same happens in stats.go:42 when an error arrives mid-SSE-stream. Log and return instead.
- Success responses are JSON but errors are text/plain, and only some handlers log errors (images.go doesn’t). Pick one error format.
- There are no security headers (CSP, nosniff, frame-ancestors). SameSite=Strict already mitigates most CSRF and clickjacking, so this is hardening only.
- The sampler loop could spin if Collect fails instantly while subscribers are connected.

## Frontend

### `web/src/stores/auth.ts`

- `logout()` swallows fetch errors — user gets stuck
- `isAuthenticated` localStorage flag is a UX gate, not documented as such

### Pages

- `dashboard.astro`: No 401 check on images fetch; container links all go to `/containers`
- `containers/logs.astro`: Execution continues after redirect when `!id`; no SSE reconnection; unbounded DOM growth
- `images/index.astro`: `tag.split(':')` breaks on registry ports; 401 race condition
