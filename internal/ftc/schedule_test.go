package ftc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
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

func newSchedTestServer(t *testing.T) *SchedClient {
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
	return NewSchedClient(u.Host, false)
}

func TestSchedClientFetch(t *testing.T) {
	c := newSchedTestServer(t)
	wifi, err := c.Wifi(context.Background(), "test")
	if err != nil {
		t.Fatalf("Wifi: %v", err)
	}
	if wifi[18158] != 153 || wifi[16895] != 36 {
		t.Errorf("wifi map wrong: %v", wifi)
	}
	matches, err := c.Matches(context.Background(), "test")
	if err != nil {
		t.Fatalf("Matches: %v", err)
	}
	if len(matches) != 2 || matches[0].MatchName != "Q1" || matches[0].Red.Team1 != 18158 {
		t.Errorf("matches wrong: %+v", matches)
	}
}
