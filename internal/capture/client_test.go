package capture

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCreateCapture(t *testing.T) {
	var gotBody Request
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/captures" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &gotBody)
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"id":42,"status":"open"}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "sekret")
	start, end := int64(1000), int64(2000)
	id, err := c.CreateCapture(context.Background(), Request{
		Label: "Q7", Code: "USCMP", StartMs: &start, EndMs: &end, PostRollMs: 5000,
		Metadata: map[string]any{"matchNumber": 7},
	})
	if err != nil {
		t.Fatalf("CreateCapture: %v", err)
	}
	if id != 42 {
		t.Errorf("id = %d, want 42", id)
	}
	if gotAuth != "Bearer sekret" {
		t.Errorf("auth header = %q", gotAuth)
	}
	if gotBody.Code != "USCMP" || gotBody.PostRollMs != 5000 {
		t.Errorf("server received unexpected body: %+v", gotBody)
	}
	if mn, _ := gotBody.Metadata["matchNumber"].(float64); mn != 7 {
		t.Errorf("metadata.matchNumber = %v, want 7", gotBody.Metadata["matchNumber"])
	}
}

func TestCreateCaptureError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte(`{"error":"no active capture session yet"}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "")
	if _, err := c.CreateCapture(context.Background(), Request{}); err == nil {
		t.Fatal("expected error on 409 response")
	}
}

func TestCloseCapture(t *testing.T) {
	var path string
	var body map[string]int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &body)
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"id":9,"status":"open"}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "")
	if err := c.CloseCapture(context.Background(), 9, 3000); err != nil {
		t.Fatalf("CloseCapture: %v", err)
	}
	if path != "/api/v1/captures/9/close" {
		t.Errorf("path = %q", path)
	}
	if body["postRollMs"] != 3000 {
		t.Errorf("postRollMs = %d, want 3000", body["postRollMs"])
	}
}

func TestHealth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	if err := NewClient(srv.URL, "").Health(context.Background()); err != nil {
		t.Errorf("Health: %v", err)
	}
}
