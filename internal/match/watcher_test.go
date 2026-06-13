package match

import (
	"testing"
	"time"

	"hackrf-ftc-logger/internal/ftc"
)

func newWatcher(cfg Config) *Watcher {
	return &Watcher{
		cfg:        cfg,
		lastAnchor: map[string]int64{},
		active:     map[string]int64{},
		now:        func() time.Time { return time.UnixMilli(2_000_000) },
	}
}

func TestPlanBuildsWindow(t *testing.T) {
	w := newWatcher(Config{
		EventCode: "USCMP", StartEvent: "MATCH_START",
		PreRollMs: 5000, PostRollMs: 10000, MatchDurationMs: 150000,
	})
	ev := ftc.Event{UpdateTime: 1_000_000, UpdateType: "MATCH_START"}
	ev.Payload.Number = 4
	ev.Payload.ShortName = "Q4"
	ev.Payload.Field = 2

	req, _, ok := w.plan(ev)
	if !ok {
		t.Fatal("expected plan to fire on MATCH_START")
	}
	if *req.StartMs != 1_000_000-5000 {
		t.Errorf("start = %d, want anchor-preroll", *req.StartMs)
	}
	if *req.EndMs != 1_000_000+150000 {
		t.Errorf("end = %d, want anchor+matchDuration", *req.EndMs)
	}
	if req.PostRollMs != 10000 {
		t.Errorf("postRoll = %d, want 10000", req.PostRollMs)
	}
	if req.Code != "USCMP" || req.Label != "Q4" {
		t.Errorf("unexpected request fields: %+v", req)
	}
	if req.Metadata["matchNumber"] != 4 || req.Metadata["field"] != 2 {
		t.Errorf("metadata match/field = %v/%v, want 4/2", req.Metadata["matchNumber"], req.Metadata["field"])
	}
}

func TestPlanIgnoresNonStartAndOtherFields(t *testing.T) {
	w := newWatcher(Config{StartEvent: "MATCH_START", Field: 1, MatchDurationMs: 150000})

	if _, _, ok := w.plan(ftc.Event{UpdateType: "SHOW_PREVIEW"}); ok {
		t.Error("non-start event should not fire")
	}
	// Field filter: event on field 2 while watching field 1.
	ev := ftc.Event{UpdateType: "MATCH_START"}
	ev.Payload.Field = 2
	if _, _, ok := w.plan(ev); ok {
		t.Error("event on other field should be ignored")
	}
}

func TestPlanDeduplicatesRepeatedStart(t *testing.T) {
	w := newWatcher(Config{StartEvent: "MATCH_START", MatchDurationMs: 150000})
	ev := ftc.Event{UpdateTime: 1_000_000, UpdateType: "MATCH_START"}
	ev.Payload.Number = 1
	ev.Payload.Field = 1

	if _, _, ok := w.plan(ev); !ok {
		t.Fatal("first start should fire")
	}
	// Same match, ~1s later -> duplicate, suppressed.
	ev.UpdateTime = 1_001_000
	if _, _, ok := w.plan(ev); ok {
		t.Error("duplicate start within a match window should be suppressed")
	}
	// Well after the match window -> a genuine new match instance fires.
	ev.UpdateTime = 1_000_000 + 200_000
	if _, _, ok := w.plan(ev); !ok {
		t.Error("start after the match window should fire again")
	}
}
