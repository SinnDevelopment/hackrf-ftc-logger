package match

import (
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"hackrf-ftc-logger/internal/ftc"
)

// sample payloads mirror the real scorekeeper API responses.
const sampleWifi = `{"assignments":[
	{"team":18158,"assignment5":153},
	{"team":16895,"assignment5":36},
	{"team":16399,"assignment5":36},
	{"team":16418,"assignment5":36},
	{"team":9999,"assignment5":153}
]}`

const sampleMatches = `{"matches":[
	{"matchName":"Q1","matchNumber":1,"field":1,
	 "red":{"team1":18158,"team2":16895},"blue":{"team1":16399,"team2":16418}},
	{"matchName":"Q2","matchNumber":2,"field":1,
	 "red":{"team1":9999,"team2":18158},"blue":{"team1":16399,"team2":16895}}
]}`

func newSchedTestServer(t *testing.T) *ftc.SchedClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/events/test/wifi/":
			w.Write([]byte(sampleWifi))
		case "/api/v1/events/test/matches/":
			w.Write([]byte(sampleMatches))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return ftc.NewSchedClient(u.Host, false)
}

func TestChannelCenterHz(t *testing.T) {
	cases := map[int]int64{36: 5_180_000_000, 153: 5_765_000_000, 149: 5_745_000_000}
	for ch, want := range cases {
		if got := channelCenterHz(ch); got != want {
			t.Errorf("channelCenterHz(%d) = %d, want %d", ch, got, want)
		}
	}
}

func TestResolveByMatchName(t *testing.T) {
	r := NewResolver(newSchedTestServer(t), "test", 20_000_000, log.Default())
	if err := r.Prime(context.Background()); err != nil {
		t.Fatal(err)
	}

	ev := ftc.Event{UpdateType: "MATCH_START"}
	ev.Payload.Number = 1
	ev.Payload.ShortName = "Q1"
	ev.Payload.Field = 1

	info, ok := r.resolve(context.Background(), ev)
	if !ok {
		t.Fatal("expected to resolve Q1")
	}
	if info.MatchName != "Q1" {
		t.Errorf("matchName = %q", info.MatchName)
	}
	// Teams 18158(153), 16895(36), 16399(36), 16418(36) -> channels {36,153}.
	if len(info.Channels) != 2 || info.Channels[0] != 36 || info.Channels[1] != 153 {
		t.Errorf("channels = %v, want [36 153]", info.Channels)
	}
	if len(info.Teams) != 4 {
		t.Errorf("teams = %d, want 4", len(info.Teams))
	}
	if len(info.Focus) != 2 {
		t.Fatalf("focus ranges = %d, want 2", len(info.Focus))
	}
	// ch36 center 5180 +/-10 MHz.
	if info.Focus[0].LowHz != 5_170_000_000 || info.Focus[0].HighHz != 5_190_000_000 {
		t.Errorf("ch36 range = %+v", info.Focus[0])
	}
	// ch153 center 5765 +/-10 MHz.
	if info.Focus[1].LowHz != 5_755_000_000 || info.Focus[1].HighHz != 5_775_000_000 {
		t.Errorf("ch153 range = %+v", info.Focus[1])
	}
}

func TestResolveByNumberFieldFallback(t *testing.T) {
	r := NewResolver(newSchedTestServer(t), "test", 20_000_000, log.Default())
	r.Prime(context.Background())

	ev := ftc.Event{UpdateType: "MATCH_START"}
	ev.Payload.Number = 2
	ev.Payload.ShortName = "" // no name -> fall back to number+field
	ev.Payload.Field = 1

	info, ok := r.resolve(context.Background(), ev)
	if !ok || info.MatchName != "Q2" {
		t.Fatalf("number+field fallback failed: ok=%v info=%+v", ok, info)
	}
}

func TestResolveUnknownMatch(t *testing.T) {
	r := NewResolver(newSchedTestServer(t), "test", 20_000_000, log.Default())
	r.Prime(context.Background())

	ev := ftc.Event{UpdateType: "MATCH_START"}
	ev.Payload.Number = 999
	ev.Payload.ShortName = "Q999"
	ev.Payload.Field = 1
	if _, ok := r.resolve(context.Background(), ev); ok {
		t.Error("unknown match should not resolve")
	}
}
