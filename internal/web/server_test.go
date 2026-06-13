package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hackrf-ftc-logger/internal/capture"
)

func TestServerProxiesWithToken(t *testing.T) {
	var gotAuth, gotPath, gotQuery string
	logger := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true}`))
	}))
	defer logger.Close()

	ws := NewServer(capture.NewClient(logger.URL, "sekret"), "USCMP")
	h := ws.handler()

	// Capture list proxied with token + forwarded query.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/captures?code=USCMP&limit=5", nil))
	if rec.Code != 200 {
		t.Fatalf("captures proxy code = %d", rec.Code)
	}
	if gotPath != "/api/v1/captures" {
		t.Errorf("proxied path = %q", gotPath)
	}
	if gotQuery != "code=USCMP&limit=5" {
		t.Errorf("forwarded query = %q", gotQuery)
	}
	if gotAuth != "Bearer sekret" {
		t.Errorf("token not injected: %q", gotAuth)
	}

	// Frames path with id + query.
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/captures/7/frames?step=2&full=1", nil))
	if gotPath != "/api/v1/captures/7/frames" {
		t.Errorf("frames path = %q", gotPath)
	}
	if gotQuery != "step=2&full=1" {
		t.Errorf("frames query = %q", gotQuery)
	}
}

func TestServerInvalidID(t *testing.T) {
	ws := NewServer(capture.NewClient("http://example.invalid", ""), "E")
	rec := httptest.NewRecorder()
	ws.handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/captures/abc", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid id code = %d, want 400", rec.Code)
	}
}

func TestServerIndexAndInfo(t *testing.T) {
	ws := NewServer(capture.NewClient("http://logger.local:8080", ""), "USCMP")
	h := ws.handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "FTC Capture Review") {
		t.Errorf("index not served: code=%d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/info", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `"event":"USCMP"`) || !strings.Contains(body, `"logger":"http://logger.local:8080"`) {
		t.Errorf("info wrong: %s", body)
	}
}
