// Package match turns FTC Scorekeeper stream events into hackrf-logger capture
// calls. The Resolver maps each match to its teams' 5 GHz channels (so captures
// focus on just those bands) and the Watcher applies the capture-window policy.
package match

import (
	"context"
	"log"
	"sort"
	"strconv"
	"sync"
	"time"

	"hackrf-ftc-logger/internal/capture"
	"hackrf-ftc-logger/internal/ftc"
)

// channelCenterHz returns the center frequency of a 5 GHz Wi-Fi channel:
// 5000 MHz + 5 MHz * channel.
func channelCenterHz(channel int) int64 {
	return int64(5000+5*channel) * 1_000_000
}

// TeamChannel describes one team in a match and its 5 GHz channel/frequency.
type TeamChannel struct {
	Team     int    `json:"team"`
	Alliance string `json:"alliance"` // "red" | "blue"
	Station  int    `json:"station"`  // 1 | 2
	Channel  int    `json:"channel"`  // 5 GHz channel (0 = unknown)
	CenterHz int64  `json:"centerHz,omitempty"`
	LowHz    int64  `json:"lowHz,omitempty"`
	HighHz   int64  `json:"highHz,omitempty"`
}

// MatchInfo is the resolved teams/channels for a match plus the focus ranges to
// restrict the capture to.
type MatchInfo struct {
	MatchName string
	Teams     []TeamChannel
	Channels  []int
	Focus     []capture.FreqRange
}

// Resolver looks up the teams in a match and their Wi-Fi channels, caching the
// schedule and assignments and lazily refreshing on a miss.
type Resolver struct {
	sched          *ftc.SchedClient
	event          string
	channelWidthHz int64
	log            *log.Logger

	mu            sync.Mutex
	wifi          map[int]int          // team -> channel
	byName        map[string]ftc.Match // matchName -> match
	byNumberField map[string]ftc.Match // "field:number" -> match
	loaded        bool
	lastRefresh   time.Time

	now func() time.Time
}

// NewResolver builds a Resolver for the given event, focusing each channel to a
// band of channelWidthHz centered on its 5 GHz center frequency.
func NewResolver(sched *ftc.SchedClient, event string, channelWidthHz int64, logger *log.Logger) *Resolver {
	return &Resolver{
		sched:          sched,
		event:          event,
		channelWidthHz: channelWidthHz,
		log:            logger,
		now:            time.Now,
	}
}

// refresh fetches the Wi-Fi assignments and match schedule and rebuilds indexes.
func (r *Resolver) refresh(ctx context.Context) error {
	wifi, err := r.sched.Wifi(ctx, r.event)
	if err != nil {
		return err
	}
	matches, err := r.sched.Matches(ctx, r.event)
	if err != nil {
		return err
	}
	byName := make(map[string]ftc.Match, len(matches))
	byNF := make(map[string]ftc.Match, len(matches))
	for _, m := range matches {
		byName[m.MatchName] = m
		byNF[matchKey(m.MatchNumber, m.Field)] = m
	}
	r.mu.Lock()
	r.wifi, r.byName, r.byNumberField = wifi, byName, byNF
	r.loaded = true
	r.lastRefresh = r.now()
	r.mu.Unlock()
	r.log.Printf("loaded %d matches and %d wifi assignments for event %q", len(matches), len(wifi), r.event)
	return nil
}

// Prime loads the schedule/assignments once at startup (best effort).
func (r *Resolver) Prime(ctx context.Context) error {
	return r.refresh(ctx)
}

// resolve finds the match for an event and builds its team/channel focus info.
// It refreshes once (subject to a cooldown) if the match or a team is unknown,
// to tolerate schedule/assignment changes during an event.
func (r *Resolver) resolve(ctx context.Context, ev ftc.Event) (MatchInfo, bool) {
	info, ok := r.tryResolve(ev)
	if ok && info.completeFocus() {
		return info, true
	}
	// Miss or partial: refresh (cooldown) and retry once.
	if r.cooldownElapsed() {
		if err := r.refresh(ctx); err != nil {
			r.log.Printf("schedule refresh failed: %v", err)
		}
		info, ok = r.tryResolve(ev)
	}
	return info, ok
}

func (r *Resolver) cooldownElapsed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastRefresh.IsZero() || r.now().Sub(r.lastRefresh) > 15*time.Second
}

// tryResolve looks up the match in the cache and builds MatchInfo.
func (r *Resolver) tryResolve(ev ftc.Event) (MatchInfo, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loaded {
		return MatchInfo{}, false
	}
	m, ok := r.byName[ev.Payload.ShortName]
	if !ok {
		m, ok = r.byNumberField[matchKey(ev.Payload.Number, ev.Payload.Field)]
	}
	if !ok {
		return MatchInfo{}, false
	}

	teams := []struct {
		team     int
		alliance string
		station  int
	}{
		{m.Red.Team1, "red", 1}, {m.Red.Team2, "red", 2},
		{m.Blue.Team1, "blue", 1}, {m.Blue.Team2, "blue", 2},
	}

	half := r.channelWidthHz / 2
	var out MatchInfo
	out.MatchName = m.MatchName
	channelSet := map[int]bool{}
	for _, t := range teams {
		if t.team == 0 {
			continue
		}
		tc := TeamChannel{Team: t.team, Alliance: t.alliance, Station: t.station}
		if ch, has := r.wifi[t.team]; has && ch > 0 {
			tc.Channel = ch
			tc.CenterHz = channelCenterHz(ch)
			tc.LowHz = tc.CenterHz - half
			tc.HighHz = tc.CenterHz + half
			channelSet[ch] = true
		}
		out.Teams = append(out.Teams, tc)
	}

	for ch := range channelSet {
		out.Channels = append(out.Channels, ch)
	}
	sort.Ints(out.Channels)
	for _, ch := range out.Channels {
		c := channelCenterHz(ch)
		out.Focus = append(out.Focus, capture.FreqRange{LowHz: c - half, HighHz: c + half})
	}
	return out, true
}

// completeFocus reports whether every known team got a channel (so a partial
// result can trigger one refresh in case assignments were just published).
func (m MatchInfo) completeFocus() bool {
	if len(m.Teams) == 0 {
		return false
	}
	for _, t := range m.Teams {
		if t.Channel == 0 {
			return false
		}
	}
	return true
}

// matchKey identifies a match by field and number, the join used for both the
// schedule index and the watcher's per-match dedup/abort tracking.
func matchKey(number, field int) string {
	return strconv.Itoa(field) + ":" + strconv.Itoa(number)
}
