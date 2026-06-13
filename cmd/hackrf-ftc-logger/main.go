// Command hackrf-ftc-logger bridges an FTC Scorekeeper event stream to the
// hackrf-logger capture API. It listens for match-transition WebSocket events
// and, on each match start, marks a capture window on the logger that spans a
// little before the start, through the match, and a little after the end — so
// the RF around every match is densely recorded for later analysis.
//
// It is a standalone client: it talks to the logger only over HTTP and shares
// no code with the capture system. The bridge logic lives in internal/ packages
// (ftc, capture, match, web); this command wires them together from flags.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"hackrf-ftc-logger/internal/capture"
	"hackrf-ftc-logger/internal/ftc"
	"hackrf-ftc-logger/internal/match"
	"hackrf-ftc-logger/internal/web"
)

type options struct {
	ftcHost      string
	ftcTLS       bool
	eventCode    string
	loggerBase   string
	apiToken     string
	preRoll      time.Duration
	postRoll     time.Duration
	matchLen     time.Duration
	startEvent   string
	abortEvent   string
	pingInterval time.Duration
	field        int
	channelWidth int
	noFocus      bool
	addr         string
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("hackrf-ftc-logger: ")

	var o options
	flag.StringVar(&o.ftcHost, "ftc-host", "", "FTC Scorekeeper host or host:port (required), e.g. 10.0.0.5 or scorekeeper.local:80")
	flag.BoolVar(&o.ftcTLS, "ftc-tls", false, "use wss:// (TLS) to reach the FTC server")
	flag.StringVar(&o.eventCode, "event", "", "FTC event code (required), used in the stream URL and as the capture code")
	flag.StringVar(&o.loggerBase, "logger", "http://localhost:8080", "hackrf-logger base URL")
	flag.StringVar(&o.apiToken, "api-token", "", "bearer token for the logger capture API (if it requires one)")
	flag.DurationVar(&o.preRoll, "preroll", 5*time.Second, "record this long before match start")
	flag.DurationVar(&o.postRoll, "postroll", 10*time.Second, "keep recording this long after match end")
	flag.DurationVar(&o.matchLen, "match-duration", 2*time.Minute+38*time.Second, "assumed match length (start to end)")
	flag.StringVar(&o.startEvent, "start-event", "MATCH_START", "stream updateType that triggers a capture")
	flag.StringVar(&o.abortEvent, "abort-event", "MATCH_ABORT", "stream updateType that ends a capture early (empty to disable)")
	flag.DurationVar(&o.pingInterval, "ping-interval", 10*time.Second, "keepalive ping interval (0 disables)")
	flag.IntVar(&o.field, "field", 0, "only capture matches on this field number (0 = all fields)")
	flag.IntVar(&o.channelWidth, "channel-width", 20, "assumed 5 GHz channel width in MHz (for the focus bands)")
	flag.BoolVar(&o.noFocus, "no-focus", false, "capture the full swept band instead of focusing on the match teams' channels")
	flag.StringVar(&o.addr, "addr", ":8090", "address for the capture review dashboard (empty to disable)")
	flag.Parse()

	if err := run(o); err != nil {
		log.Fatal(err)
	}
}

func run(o options) error {
	if o.ftcHost == "" || o.eventCode == "" {
		return fmt.Errorf("both -ftc-host and -event are required")
	}

	streamURL := buildStreamURL(o.ftcHost, o.eventCode, o.ftcTLS)
	client := capture.NewClient(o.loggerBase, o.apiToken)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Best-effort reachability check (don't fail hard; the logger may start later).
	if err := client.Health(ctx); err != nil {
		log.Printf("warning: logger not reachable yet at %s (%v)", o.loggerBase, err)
	} else {
		log.Printf("logger reachable at %s", o.loggerBase)
	}

	// Resolver maps each match to its teams' 5 GHz channels so captures focus on
	// just those bands. Disabled with -no-focus.
	var res *match.Resolver
	if !o.noFocus {
		sched := ftc.NewSchedClient(o.ftcHost, o.ftcTLS)
		res = match.NewResolver(sched, o.eventCode, int64(o.channelWidth)*1_000_000, log.Default())
		if err := res.Prime(ctx); err != nil {
			log.Printf("warning: could not load schedule/wifi yet (%v); will retry on first match", err)
		}
	}

	watcher := match.NewWatcher(match.Config{
		EventCode:       o.eventCode,
		StartEvent:      o.startEvent,
		AbortEvent:      o.abortEvent,
		Field:           o.field,
		PreRollMs:       o.preRoll.Milliseconds(),
		PostRollMs:      o.postRoll.Milliseconds(),
		MatchDurationMs: o.matchLen.Milliseconds(),
	}, client, res, log.Default())

	// Review dashboard (optional). All capture list/display/review lives here.
	var hs *http.Server
	webErr := make(chan error, 1)
	if o.addr != "" {
		hs = web.Serve(ctx, o.addr, web.NewServer(client, o.eventCode), webErr)
		log.Printf("review dashboard on %s", displayAddr(o.addr))
	}

	sub := &ftc.Subscriber{
		URL:          streamURL,
		PingInterval: o.pingInterval,
		Log:          log.Default(),
		OnEvent:      func(ev ftc.Event) { watcher.Handle(ctx, ev) },
	}

	log.Printf("watching event %q on field %s; window = -%s .. +(%s+%s)",
		o.eventCode, fieldLabel(o.field), o.preRoll, o.matchLen, o.postRoll)

	go func() {
		if err := <-webErr; err != nil {
			log.Printf("dashboard server error: %v", err)
			stop()
		}
	}()

	sub.Run(ctx)

	if hs != nil {
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = hs.Shutdown(shutCtx)
	}
	log.Print("shutting down")
	return nil
}

// displayAddr renders a listen address as a browsable URL.
func displayAddr(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "http://localhost" + addr
	}
	return "http://" + addr
}

// buildStreamURL constructs the FTC stream URL:
//
//	ws[s]://<host>/api/v2/stream/?code=<eventCode>
func buildStreamURL(host, code string, tls bool) string {
	scheme := "ws"
	if tls {
		scheme = "wss"
	}
	u := url.URL{Scheme: scheme, Host: host, Path: "/api/v2/stream/"}
	u.RawQuery = url.Values{"code": {code}}.Encode()
	return u.String()
}

func fieldLabel(field int) string {
	if field <= 0 {
		return "all"
	}
	return strconv.Itoa(field)
}
