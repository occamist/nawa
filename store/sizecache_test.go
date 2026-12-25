package store

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestSizeCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const ttl = 10 * time.Minute
		calls, size := 0, int64(1)
		var fail error
		cache := NewSizeCache(ttl, 5*time.Minute, func(context.Context) (map[string]int64, error) {
			calls++
			time.Sleep(time.Minute) // a slow walk
			return map[string]int64{"data": size}, fail
		})
		check := func(wantSize int64, wantCalls int) {
			t.Helper()
			synctest.Wait() // let a finished refresh store its result
			got := cache.Sizes(t.Context())["data"]
			synctest.Wait() // let a started refresh reach its sleep
			if got != wantSize || calls != wantCalls {
				t.Errorf("want size %d after %d calls, got size %d after %d calls", wantSize, wantCalls, got, calls)
			}
		}

		check(0, 1) // nothing measured yet
		check(0, 1) // only one refresh at a time
		time.Sleep(time.Minute)
		check(1, 1)

		size = 2
		time.Sleep(ttl)
		check(1, 2) // stale sizes are served while refreshing
		time.Sleep(time.Minute)
		check(2, 2)

		fail = errors.New("daemon unavailable")
		size = 3
		time.Sleep(ttl)
		check(2, 3)
		time.Sleep(time.Minute)
		check(2, 4) // a failure keeps the old sizes and is retried
		time.Sleep(time.Minute)
	})
}
