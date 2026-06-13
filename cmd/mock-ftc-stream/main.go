// Command mock-ftc-stream is a tiny stand-in for the FTC Scorekeeper server, for
// developing/testing hackrf-ftc-logger without a real scorekeeper. On :8099 it
// serves:
//
//	GET /api/v1/events/<code>/wifi/      team -> 5 GHz channel assignments
//	GET /api/v1/events/<code>/matches/   the match schedule
//	WS  /api/v2/stream/?code=<code>      emits SHOW_MATCH then MATCH_START (Q1),
//	                                     then periodic pong keepalives
//
// Usage: go run ./cmd/mock-ftc-stream   (then point hackrf-ftc-logger at :8099)
package main

import (
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// Sample data: match Q1's four teams and their 5 GHz channels (channels 36 + 153).
const wifiJSON = `{"assignments":[` +
	`{"team":18158,"assignment5":153},` +
	`{"team":16895,"assignment5":36},` +
	`{"team":16399,"assignment5":36},` +
	`{"team":16418,"assignment5":36}]}`

const matchesJSON = `{"matches":[` +
	`{"matchName":"Q1","matchNumber":1,"field":1,` +
	`"red":{"team1":18158,"team2":16895},"blue":{"team1":16399,"team2":16418}}]}`

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/stream/", streamHandler)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/wifi/"):
			w.Write([]byte(wifiJSON))
		case strings.HasSuffix(r.URL.Path, "/matches/"):
			w.Write([]byte(matchesJSON))
		default:
			http.NotFound(w, r)
		}
	})
	log.Println("mock FTC scorekeeper on :8099 (REST + ws://.../api/v2/stream/)")
	log.Fatal(http.ListenAndServe(":8099", mux))
}

func streamHandler(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer c.Close(websocket.StatusNormalClosure, "")
	ctx := r.Context()
	now := time.Now().UnixMilli()
	ev := func(ms int64, typ string) string {
		return `{"updateTime":` + strconv.FormatInt(ms, 10) + `,"updateType":"` + typ +
			`","payload":{"number":1,"shortName":"Q1","field":1}}`
	}
	for _, m := range []string{ev(now-2000, "SHOW_MATCH"), ev(now, "MATCH_START")} {
		if c.Write(ctx, websocket.MessageText, []byte(m)) != nil {
			return
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
			if c.Write(ctx, websocket.MessageText, []byte("pong")) != nil {
				return
			}
		}
	}
}
