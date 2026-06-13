// Package web serves the capture review dashboard and proxies read-only capture
// data from the logger (injecting the logger's bearer token so the browser never
// needs it). All FTC-aware presentation lives here, not in the logger.
package web

import (
	"context"
	"embed"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"hackrf-ftc-logger/internal/capture"
)

//go:embed assets/review.html
var reviewAssets embed.FS

// Server serves the capture review dashboard (Gin) and proxies read-only capture
// data from the logger.
type Server struct {
	logger *capture.Client
	event  string
}

// NewServer builds a dashboard server for the given event, proxying to logger.
func NewServer(logger *capture.Client, event string) *Server {
	return &Server{logger: logger, event: event}
}

func (s *Server) handler() http.Handler {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())

	r.GET("/", s.index)
	r.GET("/api/info", s.info)
	r.GET("/api/status", func(c *gin.Context) { s.proxy(c, "/api/v1/status") })
	r.GET("/api/captures", func(c *gin.Context) { s.proxy(c, "/api/v1/captures") })
	r.GET("/api/captures/:id", func(c *gin.Context) {
		if id, ok := captureID(c); ok {
			s.proxy(c, "/api/v1/captures/"+id)
		}
	})
	r.GET("/api/captures/:id/frames", func(c *gin.Context) {
		if id, ok := captureID(c); ok {
			s.proxy(c, "/api/v1/captures/"+id+"/frames")
		}
	})
	return r
}

func (s *Server) index(c *gin.Context) {
	data, err := reviewAssets.ReadFile("assets/review.html")
	if err != nil {
		c.String(http.StatusInternalServerError, "dashboard unavailable")
		return
	}
	c.Data(http.StatusOK, "text/html; charset=utf-8", data)
}

// info exposes companion context the dashboard needs (event code, logger URL).
func (s *Server) info(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"event": s.event, "logger": s.logger.Base()})
}

// proxy forwards a GET to the logger and streams the response back.
func (s *Server) proxy(c *gin.Context, loggerPath string) {
	resp, err := s.logger.Get(c.Request.Context(), loggerPath, c.Request.URL.RawQuery)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "logger unreachable"})
		return
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		c.Header("Content-Type", ct)
	}
	c.Header("Cache-Control", "no-store")
	c.Status(resp.StatusCode)
	io.Copy(c.Writer, resp.Body)
}

// captureID validates the {id} path value is a positive integer before it is
// interpolated into a logger URL.
func captureID(c *gin.Context) (string, bool) {
	id := c.Param("id")
	if n, err := strconv.ParseInt(id, 10, 64); err != nil || n <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid capture id"})
		return "", false
	}
	return id, true
}

// Serve runs the dashboard HTTP server until ctx is cancelled. It returns the
// server so the caller can shut it down; fatal listen errors arrive on errc.
func Serve(ctx context.Context, addr string, srv *Server, errc chan<- error) *http.Server {
	hs := &http.Server{Addr: addr, Handler: srv.handler()}
	go func() {
		if err := hs.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errc <- err
		}
	}()
	return hs
}
