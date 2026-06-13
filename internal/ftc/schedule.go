package ftc

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// SchedClient reads the FTC Scorekeeper REST API for an event's match schedule
// and Wi-Fi channel assignments.
type SchedClient struct {
	base string
	hc   *http.Client
}

// NewSchedClient builds a REST client for the scorekeeper at host[:port].
func NewSchedClient(host string, tls bool) *SchedClient {
	scheme := "http"
	if tls {
		scheme = "https"
	}
	return &SchedClient{
		base: scheme + "://" + host,
		hc:   &http.Client{Timeout: 10 * time.Second},
	}
}

// WifiAssignment maps a team to its 5 GHz channel.
//
//	{"team":16366,"assignment5":36}
type WifiAssignment struct {
	Team        int `json:"team"`
	Assignment5 int `json:"assignment5"`
}

// Alliance is the team pairing for one alliance in a match.
type Alliance struct {
	Team1 int `json:"team1"`
	Team2 int `json:"team2"`
}

// Match is one scheduled match.
//
//	{"matchName":"Q1","matchNumber":1,"field":1,
//	 "red":{"team1":18158,"team2":16895}, "blue":{"team1":16399,"team2":16418}}
type Match struct {
	MatchName   string   `json:"matchName"`
	MatchNumber int      `json:"matchNumber"`
	Field       int      `json:"field"`
	Red         Alliance `json:"red"`
	Blue        Alliance `json:"blue"`
}

// Wifi returns a team -> 5 GHz channel map for the event.
func (c *SchedClient) Wifi(ctx context.Context, event string) (map[int]int, error) {
	var out struct {
		Assignments []WifiAssignment `json:"assignments"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf("/api/v1/events/%s/wifi/", url.PathEscape(event)), &out); err != nil {
		return nil, err
	}
	m := make(map[int]int, len(out.Assignments))
	for _, a := range out.Assignments {
		m[a.Team] = a.Assignment5
	}
	return m, nil
}

// Matches returns the event's match schedule.
func (c *SchedClient) Matches(ctx context.Context, event string) ([]Match, error) {
	var out struct {
		Matches []Match `json:"matches"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf("/api/v1/events/%s/matches/", url.PathEscape(event)), &out); err != nil {
		return nil, err
	}
	return out.Matches, nil
}

func (c *SchedClient) getJSON(ctx context.Context, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("GET %s: %s: %s", path, resp.Status, body)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(v)
}
