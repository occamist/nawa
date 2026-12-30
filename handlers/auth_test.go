package handlers

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/occamist/nawa/config"
	"github.com/occamist/nawa/store"
)

func TestLogin(t *testing.T) {
	db, err := store.New(t.Context(), filepath.Join(t.TempDir(), "nawa.db"))
	if err != nil {
		t.Fatalf("store.New() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Seed(t.Context(), "admin", "right-password"); err != nil {
		t.Fatalf("Seed() error = %v", err)
	}
	login := Login(db, config.Config{JWTSecret: strings.Repeat("s", 64), CookieName: "nawa_token"})

	tests := []struct {
		name       string
		username   string
		password   string
		wantStatus int
	}{
		{"right password", "admin", "right-password", http.StatusOK},
		{"wrong password", "admin", "wrong-password", http.StatusUnauthorized},
		// the same answer as a wrong password, so that it doesn't tell which users exist
		{"unknown user", "nobody", "right-password", http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := send(t, login, http.MethodPost, "/api/v1/auth/login", loginRequest{Username: tt.username, Password: tt.password})

			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.wantStatus, w.Body)
			}
			signedIn := len(w.Result().Cookies()) == 1
			if want := tt.wantStatus == http.StatusOK; signedIn != want {
				t.Errorf("got a cookie = %v, want %v", signedIn, want)
			}
		})
	}
}
