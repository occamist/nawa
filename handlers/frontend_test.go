package handlers

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/occamist/nawa/config"
	"github.com/occamist/nawa/webdist"
)

func recordFrontendRequest(t *testing.T, h http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil))
	return w
}

func TestFrontend_Dev(t *testing.T) {
	h, err := Frontend(config.Config{Dev: true})
	if err != nil {
		t.Fatalf("Frontend() error = %v", err)
	}

	w := recordFrontendRequest(t, h, "/dashboard")
	if !cmp.Equal(http.StatusNotFound, w.Code) {
		t.Errorf("want status = %d, got status = %d", http.StatusNotFound, w.Code)
	}
	if want := "development frontend is at " + devFrontendURL + "\n"; !cmp.Equal(want, w.Body.String()) {
		t.Errorf("want body = %q, got body = %q", want, w.Body.String())
	}
}

func TestFrontend_Production(t *testing.T) {
	h, err := Frontend(config.Config{})
	if err != nil {
		t.Fatalf("Frontend() error = %v", err)
	}

	for target, wantCode := range map[string]int{
		"/.gitkeep":          http.StatusOK,
		"/does-not-exist.js": http.StatusNotFound,
	} {
		if w := recordFrontendRequest(t, h, target); !cmp.Equal(wantCode, w.Code) || strings.Contains(w.Body.String(), devFrontendURL) {
			t.Errorf("GET %s: want status = %d, got status = %d, body = %q", target, wantCode, w.Code, w.Body.String())
		}
	}

	for _, target := range []string{"/../go.mod", "/%2e%2e/go.mod", "/..%2fgo.mod"} {
		if strings.Contains(recordFrontendRequest(t, h, target).Body.String(), "module github.com/occamist/nawa") {
			t.Errorf("GET %s: served a file from outside dist", target)
		}
	}

	// only embedded when the frontend has been built
	if index, err := fs.ReadFile(webdist.FS, "dist/index.html"); err == nil {
		if w := recordFrontendRequest(t, h, "/"); w.Code != http.StatusOK || w.Body.String() != string(index) {
			t.Errorf("GET /: want the embedded index.html, got status = %d", w.Code)
		}
	}
}
