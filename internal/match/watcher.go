package match

import (
	"context"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"hackrf-ftc-logger/internal/capture"
	"hackrf-ftc-logger/internal/ftc"
)

// Config holds the capture-window policy.
type Config struct {
	EventCode       string
	StartEvent      string
	AbortEvent      string
	Field           int // 0 = all fields
	PreRollMs       int64
	PostRollMs      int64
	MatchDurationMs int64
}

// Watcher turns stream events into capture API calls.
type Watcher struct {
	cfg      Config
	client   *capture.Client
	resolver *Resolver // nil when focusing is disabled
	log      *log.Logger

	mu         sync.Mutex
	lastAnchor map[string]int64 // dedup: match key -> last anchor ms
	active     map[string]int64 // match key -> open capture id (for abort)

	now func() time.Time
}

// NewWatcher builds a Watcher. res may be nil to disable channel focusing
// (capturing the full swept band for every match).
func NewWatcher(cfg Config, client *capture.Client, res *Resolver, logger *log.Logger) *Watcher {
	return &Watcher{
		cfg:        cfg,
		client:     client,
		resolver:   res,
		log:        logger,
		lastAnchor: map[string]int64{},
		active:     map[string]int64{},
		now:        time.Now,
	}
}

// Handle reacts to one event: start a capture, end one early on abort, or log.
func (w *Watcher) Handle(ctx context.Context, ev ftc.Event) {
	if w.cfg.AbortEvent != "" && ev.UpdateType == w.cfg.AbortEvent {
		w.handleAbort(ctx, ev)
		return
	}

	req, k, ok := w.plan(ev)
	if !ok {
		w.log.Printf("event %s match %d field %d (ignored)", ev.UpdateType, ev.Payload.Number, ev.Payload.Field)
		return
	}

	focusDesc := "full band"
	if w.resolver != nil {
		if info, found := w.resolver.resolve(ctx, ev); found {
			w.enrich(&req, info)
			if len(info.Channels) > 0 {
				focusDesc = "ch " + joinInts(info.Channels)
			} else {
				focusDesc = "no wifi assignment -> full band"
			}
		} else {
			w.log.Printf("no schedule entry for %s (match %d field %d); capturing full band",
				ev.Payload.ShortName, ev.Payload.Number, ev.Payload.Field)
		}
	}

	id, err := w.client.CreateCapture(ctx, req)
	if err != nil {
		w.log.Printf("capture for match %d failed: %v", ev.Payload.Number, err)
		return
	}
	w.mu.Lock()
	w.active[k] = id
	w.mu.Unlock()
	w.log.Printf("match %d (%s) field %d -> capture #%d [%s] (window %ds: -%ds .. +%ds)",
		ev.Payload.Number, ev.Payload.ShortName, ev.Payload.Field, id, focusDesc,
		(w.cfg.PreRollMs+w.cfg.MatchDurationMs+w.cfg.PostRollMs)/1000,
		w.cfg.PreRollMs/1000, (w.cfg.MatchDurationMs+w.cfg.PostRollMs)/1000)
}

// enrich adds focus ranges and team/channel metadata to a capture request.
func (w *Watcher) enrich(req *capture.Request, info MatchInfo) {
	req.FocusRanges = info.Focus
	if req.Metadata == nil {
		req.Metadata = map[string]any{}
	}
	if info.MatchName != "" {
		req.Metadata["matchName"] = info.MatchName
	}
	req.Metadata["teams"] = info.Teams
	req.Metadata["channels"] = info.Channels
}

// plan decides whether an event should start a capture and builds the request.
// It returns the match key for tracking. It deduplicates repeated starts of the
// same match within one match length.
func (w *Watcher) plan(ev ftc.Event) (capture.Request, string, bool) {
	if ev.UpdateType != w.cfg.StartEvent {
		return capture.Request{}, "", false
	}
	if w.cfg.Field > 0 && ev.Payload.Field != w.cfg.Field {
		return capture.Request{}, "", false
	}

	anchor := ev.UpdateTime
	if anchor <= 0 {
		anchor = w.now().UnixMilli()
	}
	k := matchKey(ev.Payload.Number, ev.Payload.Field)

	w.mu.Lock()
	if last, seen := w.lastAnchor[k]; seen && abs64(anchor-last) < w.cfg.MatchDurationMs {
		w.mu.Unlock()
		return capture.Request{}, "", false // duplicate start
	}
	w.lastAnchor[k] = anchor
	w.mu.Unlock()

	start := anchor - w.cfg.PreRollMs
	end := anchor + w.cfg.MatchDurationMs

	// The logger is domain-agnostic, so FTC specifics ride in metadata.
	req := capture.Request{
		Label:      ev.Payload.ShortName,
		Code:       w.cfg.EventCode,
		StartMs:    &start,
		EndMs:      &end,
		PostRollMs: w.cfg.PostRollMs,
		Metadata: map[string]any{
			"updateType":     ev.UpdateType,
			"updateTime":     ev.UpdateTime,
			"matchShortName": ev.Payload.ShortName,
			"matchNumber":    ev.Payload.Number,
			"field":          ev.Payload.Field,
		},
	}
	return req, k, true
}

func (w *Watcher) handleAbort(ctx context.Context, ev ftc.Event) {
	k := matchKey(ev.Payload.Number, ev.Payload.Field)
	w.mu.Lock()
	id, ok := w.active[k]
	delete(w.active, k)
	w.mu.Unlock()
	if !ok {
		return
	}
	if err := w.client.CloseCapture(ctx, id, w.cfg.PostRollMs); err != nil {
		w.log.Printf("abort: close capture #%d failed: %v", id, err)
		return
	}
	w.log.Printf("match %d aborted -> capture #%d closed early", ev.Payload.Number, id)
}

func joinInts(xs []int) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = strconv.Itoa(x)
	}
	return strings.Join(parts, ",")
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
