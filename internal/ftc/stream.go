// Package ftc speaks the FTC Scorekeeper protocols: the WebSocket event stream
// (match transitions) and the REST API for an event's match schedule and Wi-Fi
// channel assignments.
package ftc

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// Event is one FTC Scorekeeper stream message. The stream also carries bare
// "ping"/"pong" keepalive text, which parseMessage filters out.
//
// Example:
//
//	{"updateTime":1781305309922,"updateType":"MATCH_START",
//	 "payload":{"number":1,"shortName":"P1","field":1}}
type Event struct {
	UpdateTime int64  `json:"updateTime"`
	UpdateType string `json:"updateType"`
	Payload    struct {
		Number    int    `json:"number"`
		ShortName string `json:"shortName"`
		Field     int    `json:"field"`
	} `json:"payload"`
}

// parseMessage parses a raw stream message. ok is false for keepalives or any
// non-event text, so callers can ignore those.
func parseMessage(raw []byte) (Event, bool) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "ping" || s == "pong" || s[0] != '{' {
		return Event{}, false
	}
	var e Event
	if err := json.Unmarshal([]byte(s), &e); err != nil || e.UpdateType == "" {
		return Event{}, false
	}
	return e, true
}

// Subscriber connects to an FTC Scorekeeper event stream and delivers parsed
// events to OnEvent. It reconnects with backoff and sends periodic "ping"
// keepalives.
type Subscriber struct {
	URL          string
	PingInterval time.Duration
	OnEvent      func(Event)
	Log          *log.Logger
}

// Run connects and reads until ctx is cancelled, reconnecting on failure.
func (s *Subscriber) Run(ctx context.Context) {
	const (
		minBackoff = time.Second
		maxBackoff = 30 * time.Second
	)
	backoff := minBackoff
	for ctx.Err() == nil {
		start := time.Now()
		err := s.session(ctx)
		if ctx.Err() != nil {
			return
		}
		// A session that lasted a while indicates a healthy connection; reset
		// backoff so a later blip doesn't inherit a long delay.
		if time.Since(start) > 10*time.Second {
			backoff = minBackoff
		}
		s.Log.Printf("stream disconnected (%v); reconnecting in %s", err, backoff)
		if !sleepCtx(ctx, backoff) {
			return
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

// session runs one connection until it errors or ctx is cancelled.
func (s *Subscriber) session(ctx context.Context) error {
	c, _, err := websocket.Dial(ctx, s.URL, nil)
	if err != nil {
		return err
	}
	defer c.Close(websocket.StatusNormalClosure, "")
	c.SetReadLimit(1 << 20)
	s.Log.Printf("connected to %s", s.URL)

	pingCtx, stopPing := context.WithCancel(ctx)
	defer stopPing()
	go s.keepAlive(pingCtx, c)

	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			return err
		}
		if typ != websocket.MessageText {
			continue
		}
		if ev, ok := parseMessage(data); ok {
			s.OnEvent(ev)
		}
	}
}

// keepAlive sends a "ping" text message periodically so the server keeps the
// connection open (it replies with "pong", which we ignore).
func (s *Subscriber) keepAlive(ctx context.Context, c *websocket.Conn) {
	if s.PingInterval <= 0 {
		return
	}
	t := time.NewTicker(s.PingInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := c.Write(ctx, websocket.MessageText, []byte("ping")); err != nil {
				return
			}
		}
	}
}

// sleepCtx sleeps for d or until ctx is cancelled; returns false if cancelled.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
