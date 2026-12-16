package router

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwt"

	"github.com/occamist/nawa/config"
)

func signedToken(t *testing.T, secret string, exp time.Time) string {
	t.Helper()
	token, err := jwt.NewBuilder().Subject("admin").Expiration(exp).Build()
	if err != nil {
		t.Fatalf("failed to build token: %v", err)
	}
	signed, err := jwt.Sign(token, jwt.WithKey(jwa.HS256(), []byte(secret)))
	if err != nil {
		t.Fatalf("failed to sign token: %v", err)
	}
	return string(signed)
}

var testConfig = config.Config{JWTSecret: "test-secret", CookieName: "test_token"}

func recordAuthRequest(t *testing.T, token string, next http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	if token != "" {
		req.AddCookie(&http.Cookie{Name: testConfig.CookieName, Value: token}) //nolint:gosec // request cookie in a test
	}
	mw := AuthMiddleware(testConfig)
	handler := mw(next)

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func TestAuthMiddleware_Rejects(t *testing.T) {
	tests := map[string]string{
		"no cookie":    "",
		"garbage":      "not-a-token",
		"wrong secret": signedToken(t, "another-secret", time.Now().Add(time.Hour)),
		"expired":      signedToken(t, testConfig.JWTSecret, time.Now().Add(-time.Minute)),
	}
	for name, token := range tests {
		t.Run(name, func(t *testing.T) {
			w := recordAuthRequest(t, token, func(http.ResponseWriter, *http.Request) {
				t.Error("handler ran for a request that should be rejected")
			})
			if !cmp.Equal(http.StatusUnauthorized, w.Code) {
				t.Errorf("want status = %d, got status = %d", http.StatusUnauthorized, w.Code)
			}
		})
	}
}

func TestAuthMiddleware_ContextEndsWhenTokenExpires(t *testing.T) {
	exp := time.Now().Add(2 * time.Second)
	token := signedToken(t, testConfig.JWTSecret, exp)

	called := false
	w := recordAuthRequest(t, token, func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)

		// tokens carry whole seconds, so the deadline can be up to a second before exp
		deadline, ok := r.Context().Deadline()
		if !ok || deadline.After(exp) || exp.Sub(deadline) > time.Second {
			t.Errorf("want a deadline within a second before %v, got %v (set: %v)", exp, deadline, ok)
		}
		if err := r.Context().Err(); err != nil {
			t.Errorf("context ended before the token expired: %v", err)
		}

		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
			t.Fatal("context did not end when the token expired")
		}
		if err := r.Context().Err(); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("want error = %v, got %v", context.DeadlineExceeded, err)
		}
	})
	if !called || !cmp.Equal(http.StatusNoContent, w.Code) {
		t.Errorf("want handler to run with status = %d, called = %v, got status = %d", http.StatusNoContent, called, w.Code)
	}
}
