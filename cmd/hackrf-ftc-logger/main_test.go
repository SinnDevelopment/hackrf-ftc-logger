package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/coder/websocket"

	"hackrf-ftc-logger/internal/capture"
	"hackrf-ftc-logger/internal/ftc"
	"hackrf-ftc-logger/internal/match"
)

func TestBuildStreamURL(t *testing.T) {
	got := buildStreamURL("10.0.0.5:80", "USCMP", false)
	want := "ws://10.0.0.5:80/api/v2/stream/?code=USCMP"
	if got != want {
		t.Errorf("buildStreamURL = %q, want %q", got, want)
	}
	if got := buildStreamURL("host", "E", true); got != "wss://host/api/v2/stream/?code=E" {
		t.Errorf("tls url = %q", got)
	}
}

// sampleStream mirrors the real FTC stream: keepalives interleaved with events.
var sampleStream = []string{
	`{"updateTime":1781305297591,"updateType":"SHOW_PREVIEW","payload":{"number":1,"shortName":"P1","field":1}}`,
	"pong",
	`{"updateTime":1781305308274,"updateType":"SHOW_RANDOM","payload":{"number":1,"shortName":"P1","field":1}}`,
	`{"updateTime":1781305308963,"updateType":"SHOW_MATCH","payload":{"number":1,"shortName":"P1","field":1}}`,
	`{"updateTime":1781305309922,"updateType":"MATCH_START","payload":{"number":1,"shortName":"P1","field":1}}`,
	"pong",
	"pong",
}

// TestCompanionEndToEnd drives the whole companion pipeline: a real WebSocket
// server streams the sample messages, the Subscriber reads and parses them, the
// match.Watcher plans a capture, and the capture client POSTs it to a mock logger.
func TestCompanionEndToEnd(t *testing.T) {
	created := make(chan capture.Request, 1)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/captures" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var req capture.Request
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &req)
		created <- req
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"id":1,"status":"open"}`))
	}))
	defer api.Close()

	ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.Close(websocket.StatusNormalClosure, "")
		ctx := r.Context()
		for _, m := range sampleStream {
			if err := c.Write(ctx, websocket.MessageText, []byte(m)); err != nil {
				return
			}
		}
		<-ctx.Done() // hold the connection open
	}))
	defer ws.Close()

	host := mustHost(t, ws.URL)
	watcher := match.NewWatcher(match.Config{
		EventCode: "USCMP", StartEvent: "MATCH_START",
		PreRollMs: 5000, PostRollMs: 10000, MatchDurationMs: 150000,
	}, capture.NewClient(api.URL, ""), nil, log.Default())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sub := &ftc.Subscriber{
		URL:     buildStreamURL(host, "USCMP", false),
		Log:     log.Default(),
		OnEvent: func(ev ftc.Event) { watcher.Handle(ctx, ev) },
	}
	go sub.Run(ctx)

	select {
	case req := <-created:
		if req.Code != "USCMP" || req.Metadata["matchNumber"] != float64(1) {
			t.Errorf("unexpected capture request: %+v", req)
		}
		if req.StartMs == nil || *req.StartMs != 1781305309922-5000 {
			t.Errorf("start = %v, want anchor-preroll", req.StartMs)
		}
		if req.EndMs == nil || *req.EndMs != 1781305309922+150000 {
			t.Errorf("end = %v, want anchor+matchDuration", req.EndMs)
		}
	case <-ctx.Done():
		t.Fatal("no capture created from the sample stream within timeout")
	}
}

func mustHost(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Host
}
